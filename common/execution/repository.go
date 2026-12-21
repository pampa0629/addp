package execution

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/infra/database"
	"gorm.io/gorm"
)

// NewestFirst resolves creation time ties without assuming ID allocation order across nodes.
const NewestFirst = "created_at DESC, id DESC"

// LatestRootIDs ranks roots within the caller's scope, before any mode or status
// filter. Otherwise a task that changed mode could expose an obsolete execution.
func LatestRootIDs(scope *gorm.DB) *gorm.DB {
	ranked := scope.Session(&gorm.Session{}).Model(&TaskExecution{}).
		Select("id, ROW_NUMBER() OVER (PARTITION BY tenant_id, module, task_type, source_task_id ORDER BY " + NewestFirst + ") AS rn").
		Where("parent_execution_id IS NULL AND source_task_id IS NOT NULL AND source_task_id <> ''")
	return scope.Session(&gorm.Session{NewDB: true}).Table("(?) AS ranked_roots", ranked).Select("id").Where("rn = 1")
}

// TaskExecutionRepository 统一执行记录仓库
type TaskExecutionRepository struct {
	db *gorm.DB
}

// NewTaskExecutionRepository 创建执行记录仓库
func NewTaskExecutionRepository(db *gorm.DB) *TaskExecutionRepository {
	return &TaskExecutionRepository{db: db}
}

// ReadSnapshot composes authorized observation reads without lifecycle locks.
// Owner HTTP decisions must already be present in ctx before opening it.
func (r *TaskExecutionRepository) ReadSnapshot(ctx context.Context, read func(*TaskExecutionRepository, time.Time) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now, err := DatabaseNow(tx)
		if err != nil {
			return err
		}
		return read(NewTaskExecutionRepository(tx), now)
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
}

// ForCurrentActor restricts every read, including list totals and statistics,
// to immutable execution origin facts matched against the current identity.
// Invalid or missing facts produce an empty scope, never an internal read.
func (r *TaskExecutionRepository) ForCurrentActor(tenantID int, principalID, membershipID, version int64) *TaskExecutionRepository {
	query := r.db
	if tenantID <= 0 || principalID <= 0 || membershipID <= 0 || version <= 0 {
		query = query.Where("1 = 0")
	} else {
		query = query.Where("tenant_id = ? AND triggered_by = ? AND actor_principal_id = ? AND actor_tenant_membership_id = ? AND issued_authorization_version = ?", tenantID, principalID, principalID, membershipID, version)
	}
	return NewTaskExecutionRepository(query)
}

// Create 创建执行记录
func (r *TaskExecutionRepository) Create(ctx context.Context, exec *TaskExecution) error {
	return r.db.WithContext(ctx).Create(exec).Error
}

// CreateOrchestratorChild verifies the parent execution and persists the child
// with inherited actor facts in one transaction.
func (r *TaskExecutionRepository) CreateOrchestratorChild(ctx context.Context, exec *TaskExecution) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := InheritOrchestratorActor(tx, exec); err != nil {
			return err
		}
		return tx.Create(exec).Error
	})
}

// Update 更新执行记录
func (r *TaskExecutionRepository) Update(ctx context.Context, exec *TaskExecution) error {
	return r.db.WithContext(ctx).Save(exec).Error
}

// UpdateFields 部分更新字段
func (r *TaskExecutionRepository) UpdateFields(ctx context.Context, executionID string, tenantID int, fields map[string]interface{}) error {
	if lease, ok := LeaseFromContext(ctx); ok {
		if lease.ExecutionID != executionID || lease.TenantID != tenantID {
			return fmt.Errorf("%w: execution lease does not match execution_id=%s tenant_id=%d", commonapi.ErrConflict, executionID, tenantID)
		}
		return UpdateWithLease(ctx, r.db, lease, fields)
	}
	result := r.db.WithContext(ctx).
		Model(&TaskExecution{}).
		Where("execution_id = ? AND tenant_id = ?", executionID, tenantID).
		Updates(fields)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("%w: execution_id=%s tenant_id=%d", commonapi.ErrNotFound, executionID, tenantID)
	}
	return nil
}

// UpdateWithLease updates a running bounded execution only while the exact
// attempt-scoped lease in ctx still owns it.
func (r *TaskExecutionRepository) UpdateWithLease(ctx context.Context, lease Lease, fields map[string]interface{}) error {
	return UpdateWithLease(ctx, r.db, lease, fields)
}

// UpdateWithEvent commits a closed process event with its matching leased update.
func (r *TaskExecutionRepository) UpdateWithEvent(ctx context.Context, lease Lease, fields map[string]interface{}, event EventInput) error {
	return UpdateWithEvent(ctx, r.db, lease, fields, event)
}

// CompleteWithLease writes a terminal state only while the exact bounded
// execution attempt still owns its lease.
func (r *TaskExecutionRepository) CompleteWithLease(ctx context.Context, lease Lease, status string, fields map[string]interface{}) error {
	return CompleteWithLease(ctx, r.db, lease, status, fields)
}

// GetByID 根据 ID 查询
func (r *TaskExecutionRepository) GetByID(ctx context.Context, id int64, tenantID int) (*TaskExecution, error) {
	var exec TaskExecution
	query := r.db.WithContext(ctx).Where("id = ?", id)

	// 如果 tenantID > 0，则进行租户过滤；否则不过滤（用于内部调用）
	if tenantID > 0 {
		query = query.Where("tenant_id = ?", tenantID)
	}

	err := ApplyReadScopes(ctx, query).First(&exec).Error
	return &exec, wrapDBError(err)
}

// GetByExecutionID 根据 UUID 查询
func (r *TaskExecutionRepository) GetByExecutionID(ctx context.Context, executionID string, tenantID int) (*TaskExecution, error) {
	var exec TaskExecution
	query := r.db.WithContext(ctx).Where("execution_id = ?", executionID)
	if tenantID != 0 {
		query = query.Where("tenant_id = ?", tenantID)
	}
	err := ApplyReadScopes(ctx, query).First(&exec).Error
	return &exec, wrapDBError(err)
}

// OwnerByExecutionID locates only the internal identity needed for an Owner
// decision. It grants no read scope and never reads private execution payloads.
func (r *TaskExecutionRepository) OwnerByExecutionID(ctx context.Context, executionID string, tenantID int) (string, error) {
	if tenantID <= 0 {
		return "", commonapi.ErrNotFound
	}
	var identity struct{ Module string }
	err := r.db.WithContext(ctx).Model(&TaskExecution{}).Select("module").
		Where("execution_id = ? AND tenant_id = ?", executionID, tenantID).Take(&identity).Error
	return identity.Module, wrapDBError(err)
}

// ListChildrenByParentExecutionID 根据父执行 UUID 查询直接子执行
func (r *TaskExecutionRepository) ListChildrenByParentExecutionID(ctx context.Context, parentExecutionID string, tenantID, limit int) ([]*TaskExecution, error) {
	if limit <= 0 || limit > 201 {
		return nil, fmt.Errorf("child query limit must be between 1 and 201")
	}
	var executions []*TaskExecution
	query := r.db.WithContext(ctx).
		Where("parent_execution_id = ?", parentExecutionID)
	if tenantID > 0 {
		query = query.Where("tenant_id = ?", tenantID)
	}
	err := ApplyReadScopes(ctx, query).
		Order("created_at ASC, id ASC").Limit(limit).
		Find(&executions).Error
	return executions, err
}

// List 分页查询（支持多种过滤条件）
func (r *TaskExecutionRepository) List(ctx context.Context, filter TaskExecutionFilter) ([]*TaskExecution, int64, error) {
	var total int64
	var executions []*TaskExecution
	read := func(tx *gorm.DB) error {
		query := NewTaskExecutionRepository(tx).buildFilterQuery(ctx, filter)
		if err := query.Count(&total).Error; err != nil {
			return err
		}
		return query.Order(NewestFirst).
			Offset((filter.Page - 1) * filter.PageSize).
			Limit(filter.PageSize).
			Find(&executions).Error
	}

	if err := database.ReadSnapshot(ctx, r.db, read); err != nil {
		return nil, 0, err
	}
	return executions, total, nil
}

// GetStatistics 获取执行统计信息
func (r *TaskExecutionRepository) GetStatistics(ctx context.Context, filter TaskExecutionFilter) (*ExecutionStatistics, error) {
	stats := &ExecutionStatistics{}

	// 同一次读取中状态计数与耗时必须来自同一批可见记录。
	err := r.buildFilterQuery(ctx, filter).Select(`
		COUNT(*) AS total,
		COUNT(CASE WHEN status = ? THEN 1 END) AS success_count,
		COUNT(CASE WHEN status = ? THEN 1 END) AS failed_count,
		COUNT(CASE WHEN status = ? THEN 1 END) AS running_count,
		COUNT(CASE WHEN status = ? THEN 1 END) AS pending_count,
		COALESCE(AVG(execution_time_ms), 0) AS avg_execution_time_ms`,
		ExecutionStatusSuccess, ExecutionStatusFailed, ExecutionStatusRunning, ExecutionStatusPending).
		Scan(stats).Error
	if err != nil {
		return nil, err
	}

	// 成功率
	if stats.Total > 0 {
		stats.SuccessRate = float64(stats.SuccessCount) / float64(stats.Total) * 100
	}

	return stats, nil
}

func (r *TaskExecutionRepository) buildFilterQuery(ctx context.Context, filter TaskExecutionFilter) *gorm.DB {
	query := r.db.WithContext(ctx).Model(&TaskExecution{})

	// 租户过滤（必须）
	query = query.Where("tenant_id = ?", filter.TenantID)

	if filter.Module != "" {
		query = query.Where("module = ?", filter.Module)
	}
	if filter.TaskType != "" {
		query = query.Where("task_type = ?", filter.TaskType)
	} else if len(filter.TaskTypes) > 0 {
		query = query.Where("task_type IN ?", filter.TaskTypes)
	}
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.TriggerType != "" {
		query = query.Where("trigger_type = ?", filter.TriggerType)
	}
	if filter.Source != "" {
		query = query.Where("source = ?", filter.Source)
	}
	if filter.SourceTaskID != nil {
		query = query.Where("source_task_id = ?", *filter.SourceTaskID)
	}
	if filter.ExecutionID != "" {
		query = query.Where("execution_id = ?", filter.ExecutionID)
	}
	if filter.SourceTaskName != "" {
		query = query.Where("LOWER(source_task_name) LIKE LOWER(?)", "%"+filter.SourceTaskName+"%")
	}
	if filter.StartDate != nil {
		query = query.Where("created_at >= ?", *filter.StartDate)
	}
	if filter.EndDate != nil {
		query = query.Where("created_at <= ?", *filter.EndDate)
	}

	return ApplyReadScopes(ctx, query)
}

// GetTrendData 获取趋势数据（按天聚合）
func (r *TaskExecutionRepository) GetTrendData(ctx context.Context, tenantID int, module string, days int) ([]TrendDataPoint, error) {
	cutoff := "NOW() - INTERVAL '1 day' * ?"
	if r.db.Dialector.Name() == "mysql" {
		cutoff = "DATE_SUB(NOW(6), INTERVAL ? DAY)"
	}
	query := `
		SELECT
			DATE(created_at) as date,
			COUNT(*) as total,
			SUM(CASE WHEN status = 'success' THEN 1 ELSE 0 END) as success_count,
			SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END) as failed_count,
			AVG(CASE WHEN execution_time_ms IS NOT NULL THEN execution_time_ms ELSE NULL END) as avg_time_ms
		FROM common.task_executions
		WHERE tenant_id = ?
		  AND created_at >= ` + cutoff + `
		  AND (? = '' OR module = ?)
		  AND /*EXECUTION_READ_SCOPE*/
		GROUP BY DATE(created_at)
		ORDER BY date ASC
	`

	var results []TrendDataPoint
	predicate, readArgs := ReadPredicate(ctx)
	if predicate == "" {
		predicate = "1 = 1"
	}
	query = strings.ReplaceAll(query, "/*EXECUTION_READ_SCOPE*/", predicate)
	args := append([]interface{}{tenantID, days, module, module}, readArgs...)
	err := r.db.WithContext(ctx).Raw(query, args...).Scan(&results).Error
	return results, err
}

// GetRunningExecutions 获取待执行和正在运行的执行；tenantID 为 0 时查询所有租户。
func (r *TaskExecutionRepository) GetRunningExecutions(ctx context.Context, tenantID int) ([]*TaskExecution, error) {
	var executions []*TaskExecution
	query := r.db.WithContext(ctx).
		Where("status IN (?, ?)", ExecutionStatusPending, ExecutionStatusRunning)
	if tenantID > 0 {
		query = query.Where("tenant_id = ?", tenantID)
	}
	err := query.
		Order(NewestFirst).
		Find(&executions).Error
	return executions, err
}

// StartExecution 原子地将待执行记录切换为运行中，并写入真实开始时间。
func (r *TaskExecutionRepository) StartExecution(ctx context.Context, executionID string, tenantID int, startedAt time.Time) error {
	result := r.db.WithContext(ctx).
		Model(&TaskExecution{}).
		Where("execution_id = ? AND tenant_id = ? AND status = ?", executionID, tenantID, ExecutionStatusPending).
		Updates(map[string]interface{}{
			"status":     ExecutionStatusRunning,
			"started_at": startedAt,
			"updated_at": startedAt,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("%w: execution_id=%s tenant_id=%d is not pending", commonapi.ErrConflict, executionID, tenantID)
	}
	return nil
}

// UpdateStatus 原子更新状态（防止并发冲突）
func (r *TaskExecutionRepository) UpdateStatus(ctx context.Context, executionID string, tenantID int, fromStatus, toStatus string) error {
	result := r.db.WithContext(ctx).
		Model(&TaskExecution{}).
		Where("execution_id = ? AND tenant_id = ? AND status = ?", executionID, tenantID, fromStatus).
		Update("status", toStatus)

	if result.RowsAffected == 0 {
		return fmt.Errorf("status update failed: current status is not %s", fromStatus)
	}
	return result.Error
}

// TaskExecutionFilter 查询过滤器
type TaskExecutionFilter struct {
	TenantID       int
	Module         string
	TaskType       string
	TaskTypes      []string
	ExecutionID    string
	Status         string
	TriggerType    string
	Source         string
	SourceTaskID   *string
	SourceTaskName string
	StartDate      *time.Time
	EndDate        *time.Time
	Page           int
	PageSize       int
}

// ExecutionStatistics 执行统计
type ExecutionStatistics struct {
	Total              int64   `json:"total"`
	SuccessCount       int64   `json:"success_count"`
	FailedCount        int64   `json:"failed_count"`
	RunningCount       int64   `json:"running_count"`
	PendingCount       int64   `json:"pending_count"`
	SuccessRate        float64 `json:"success_rate"`
	AvgExecutionTimeMs float64 `json:"avg_execution_time_ms"`
}

// TrendDataPoint 趋势数据点
type TrendDataPoint struct {
	Date         time.Time `json:"date"`
	Total        int64     `json:"total"`
	SuccessCount int64     `json:"success_count"`
	FailedCount  int64     `json:"failed_count"`
	AvgTimeMs    float64   `json:"avg_time_ms"`
}

func wrapDBError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return commonapi.ErrNotFound
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return commonapi.ErrConflict
	}
	return err
}
