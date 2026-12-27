package repository

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	commonExecution "github.com/addp/common/execution"
	"github.com/addp/develop/backend/internal/models"
	"gorm.io/gorm"
)

var ErrDevTaskConcurrentUpdate = errors.New("dev task changed concurrently")

// DevTaskRepository 开发任务数据访问层
type DevTaskRepository struct {
	db *gorm.DB
}

// NewDevTaskRepository 创建开发任务Repository
func NewDevTaskRepository(db *gorm.DB) *DevTaskRepository {
	return &DevTaskRepository{db: db}
}

// Create 创建开发任务
func (r *DevTaskRepository) Create(item *models.DevTask) error {
	return r.db.Create(item).Error
}

// Update 更新开发任务
func (r *DevTaskRepository) Update(item *models.DevTask) error {
	return r.updateDraft(r.db, item, "name", "display_name", "content", "execution_config", "editor_layout", "timeout", "description", "tags", "status")
}

// UpdateEnvironment never re-encodes the development SQL, DAG or parameter defaults.
func (r *DevTaskRepository) UpdateEnvironment(ctx context.Context, item *models.DevTask) error {
	return r.updateDraft(r.db.WithContext(ctx), item)
}

func (r *DevTaskRepository) updateDraft(db *gorm.DB, item *models.DevTask, definitionFields ...string) error {
	next := *item
	next.UpdatedAt = time.Now()
	next.Version++
	fields := append(definitionFields, "version", "production_bindings", "updated_by", "updated_at")
	result := db.Model(&models.DevTask{}).Where("tenant_id = ? AND id = ? AND version = ?", item.TenantID, item.ID, item.Version).
		Select(fields).Updates(&next)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrDevTaskConcurrentUpdate
	}
	*item = next
	return nil
}

// UpdateNotebookRuntimeBinding 原子更新 Notebook 当前任务的运行时绑定。
func (r *DevTaskRepository) UpdateNotebookRuntimeBinding(item *models.DevTask, userID uint) error {
	updatedAt := time.Now()
	result := r.db.Model(&models.DevTask{}).
		Where("id = ? AND tenant_id = ? AND version = ?", item.ID, item.TenantID, item.Version).
		Updates(map[string]interface{}{
			"version":          item.Version + 1,
			"content":          item.Content,
			"execution_config": item.ExecutionConfig,
			"updated_by":       userID,
			"updated_at":       updatedAt,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	item.UpdatedBy = &userID
	item.Version++
	item.UpdatedAt = updatedAt
	return nil
}

// UpdateWorkflowStorageEngineBindings 只在任务未并发变化时原子更新工作流内容。
func (r *DevTaskRepository) UpdateWorkflowStorageEngineBindings(item *models.DevTask, userID uint, expectedUpdatedAt time.Time) error {
	updatedAt := time.Now()
	result := r.db.Model(&models.DevTask{}).
		Where("id = ? AND tenant_id = ? AND updated_at = ? AND version = ?", item.ID, item.TenantID, expectedUpdatedAt, item.Version).
		Updates(map[string]interface{}{
			"version":    item.Version + 1,
			"content":    item.Content,
			"updated_by": userID,
			"updated_at": updatedAt,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrDevTaskConcurrentUpdate
	}
	item.UpdatedBy = &userID
	item.Version++
	item.UpdatedAt = updatedAt
	return nil
}

// FindByID 根据ID获取开发任务
func (r *DevTaskRepository) FindByID(id uint, tenantID uint) (*models.DevTask, error) {
	var item models.DevTask
	if err := r.db.Where("id = ? AND tenant_id = ?", id, tenantID).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

// FindByName 根据名称获取开发任务
func (r *DevTaskRepository) FindByName(name string, tenantID uint) (*models.DevTask, error) {
	var item models.DevTask
	if err := r.db.Where("name = ? AND tenant_id = ?", name, tenantID).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

// List 查询开发任务列表（支持分页和过滤）
func (r *DevTaskRepository) List(req *models.ListDevTasksRequest, tenantID uint) ([]models.DevTask, int64, error) {
	var items []models.DevTask
	var total int64

	query := r.db.Model(&models.DevTask{}).Where("tenant_id = ?", tenantID)

	// 类型过滤
	if req.DevType != "" {
		query = query.Where("dev_type = ?", req.DevType)
	}

	// 状态过滤
	if req.Status != "" {
		query = query.Where("status = ?", req.Status)
	}

	// 标签过滤 (PostgreSQL array contains)
	if req.Tag != "" {
		query = taskTagFilter(query, req.Tag)
	}

	// 关键词搜索（名称或描述）
	if req.Keyword != "" {
		keyword := "%" + req.Keyword + "%"
		query = query.Where("LOWER(name) LIKE LOWER(?) OR LOWER(description) LIKE LOWER(?)", keyword, keyword)
	}

	// A changed task is an online query/workflow whose current draft snapshot
	// differs from the content hash recorded by the current release. The draft
	// hash is produced by Go's canonical JSON encoder, so this comparison cannot
	// be expressed safely as a database predicate. Load the complete filtered
	// candidate set, populate each release summary, then count and page the
	// changed rows. Paging before this comparison would report an incorrect total
	// and omit changed tasks that occur after the current page.
	if req.Production == "changed" {
		query = query.Where("dev_type IN ?", []string{"query", "workflow"})
		if err := query.Order("created_at DESC").Find(&items).Error; err != nil {
			return nil, 0, err
		}
		if err := r.populateProduction(items, tenantID); err != nil {
			return nil, 0, err
		}
		changed := make([]models.DevTask, 0, len(items))
		for _, item := range items {
			if item.Production != nil && item.Production.State == "online" && item.Production.Changed {
				changed = append(changed, item)
			}
		}
		total = int64(len(changed))
		offset := (req.Page - 1) * req.PageSize
		if offset >= len(changed) {
			return []models.DevTask{}, total, nil
		}
		end := offset + req.PageSize
		if end > len(changed) {
			end = len(changed)
		}
		return changed[offset:end], total, nil
	}

	if req.Production != "" && req.Production != "all" {
		query = query.Where("dev_type IN ?", []string{"query", "workflow"})
		heads := currentEvents(r.db, tenantID)
		switch req.Production {
		case "online":
			query = query.Where("id IN (?)", heads.Select("task_id").Where("action <> ?", "offline"))
		case "offline":
			query = query.Where("id IN (?)", heads.Select("task_id").Where("action = ?", "offline"))
		case "unpublished":
			query = query.Where("id NOT IN (?)", heads.Select("task_id"))
		}
	}
	// 查询总数
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// 分页查询
	offset := (req.Page - 1) * req.PageSize
	if err := query.Order("created_at DESC").
		Limit(req.PageSize).
		Offset(offset).
		Find(&items).Error; err != nil {
		return nil, 0, err
	}

	if req.Production != "" {
		if err := r.populateProduction(items, tenantID); err != nil {
			return nil, 0, err
		}
	}
	return items, total, nil
}

// ListNotebookScripts 查询由 Notebook 形态承载的脚本任务。
func (r *DevTaskRepository) ListNotebookScripts(req *models.ListDevTasksRequest, tenantID uint) ([]models.DevTask, int64, error) {
	var items []models.DevTask
	var total int64

	locator := "content->>'notebook_locator'"
	if r.db.Dialector.Name() == "mysql" {
		locator = "NULLIF(JSON_UNQUOTE(JSON_EXTRACT(content,'$.notebook_locator')),'null')"
	}

	query := r.db.Model(&models.DevTask{}).
		Where("tenant_id = ? AND dev_type = ? AND "+locator+" IS NOT NULL", tenantID, "script")

	if req.Status != "" {
		query = query.Where("status = ?", req.Status)
	}

	if req.Tag != "" {
		query = taskTagFilter(query, req.Tag)
	}

	if req.Keyword != "" {
		keyword := "%" + req.Keyword + "%"
		query = query.Where("LOWER(name) LIKE LOWER(?) OR LOWER(description) LIKE LOWER(?)", keyword, keyword)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (req.Page - 1) * req.PageSize
	if err := query.Order("created_at DESC").
		Limit(req.PageSize).
		Offset(offset).
		Find(&items).Error; err != nil {
		return nil, 0, err
	}

	return items, total, nil
}

// Delete 删除开发任务（软删除）
func (r *DevTaskRepository) Delete(id uint, tenantID uint) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		head, err := lockRelease(tx, tenantID, id, false)
		if err != nil {
			return err
		}
		if head.Number > 0 && head.Action != "offline" {
			return ErrReleaseConflict
		}
		return tx.Where("id = ? AND tenant_id = ?", id, tenantID).Delete(&models.DevTask{}).Error
	})
}

// UpdateLastExecution 更新最后执行信息
func (r *DevTaskRepository) UpdateLastExecution(id uint, tenantID uint, executionID string, status string, executedAt time.Time) error {
	return r.db.Model(&models.DevTask{}).
		Where("id = ? AND tenant_id = ?", id, tenantID).
		Updates(map[string]interface{}{
			"last_execution_id":     executionID,
			"last_execution_status": status,
			"last_run_at":           executedAt,
		}).Error
}

// UpdateStatus 更新开发任务状态
func (r *DevTaskRepository) UpdateStatus(id uint, tenantID uint, status string) error {
	return r.db.Model(&models.DevTask{}).
		Where("id = ? AND tenant_id = ?", id, tenantID).
		Updates(map[string]interface{}{"status": status, "version": gorm.Expr("version + 1")}).Error
}

// ExistsByName 检查名称是否已存在
func (r *DevTaskRepository) ExistsByName(name string, tenantID uint, excludeID *uint) (bool, error) {
	var count int64
	query := r.db.Model(&models.DevTask{}).Where("name = ? AND tenant_id = ?", name, tenantID)

	if excludeID != nil {
		query = query.Where("id != ?", *excludeID)
	}

	if err := query.Count(&count).Error; err != nil {
		return false, err
	}

	return count > 0, nil
}

// CountByType 统计各类型的开发任务数量
func (r *DevTaskRepository) CountByType(tenantID uint) (map[string]int64, error) {
	type Result struct {
		DevType string
		Count   int64
	}

	var results []Result
	if err := r.db.Model(&models.DevTask{}).
		Select("dev_type, COUNT(*) as count").
		Where("tenant_id = ? AND deleted_at IS NULL", tenantID).
		Group("dev_type").
		Scan(&results).Error; err != nil {
		return nil, err
	}

	counts := make(map[string]int64)
	for _, result := range results {
		counts[result.DevType] = result.Count
	}

	return counts, nil
}

// BatchUpdateStatus 批量更新状态
func (r *DevTaskRepository) BatchUpdateStatus(ids []uint, tenantID uint, status string) error {
	if len(ids) == 0 {
		return fmt.Errorf("ids cannot be empty")
	}

	return r.db.Model(&models.DevTask{}).
		Where("id IN ? AND tenant_id = ?", ids, tenantID).
		Updates(map[string]interface{}{"status": status, "version": gorm.Expr("version + 1")}).Error
}

// PopulateLatestExecutions projects one bounded batch from authoritative execution facts.
// Runtime summary columns remain private bookkeeping, never a fallback for this read.
func (r *DevTaskRepository) PopulateLatestExecutions(items []models.DevTask, tenantID uint) error {
	return r.populateLatestExecutions(items, tenantID, nil, nil)
}

// PopulateLatestExecutionsForActor projects only executions that the current
// authenticated actor can read. Release evidence is bound to the actor that
// created the development run, so a tenant-wide latest run must not become a
// different user's default test_execution_id.
func (r *DevTaskRepository) PopulateLatestExecutionsForActor(items []models.DevTask, tenantID uint, principalID, membershipID, authorizationVersion int64, taskTypes ...string) error {
	if len(taskTypes) == 0 {
		for i := range items {
			items[i].LastExecutionID = nil
			items[i].LastExecutionStatus = ""
			items[i].LastRunAt = nil
		}
		return nil
	}
	return r.populateLatestExecutions(items, tenantID, &executionActorScope{
		principalID:          principalID,
		membershipID:         membershipID,
		authorizationVersion: authorizationVersion,
	}, taskTypes)
}

type executionActorScope struct {
	principalID          int64
	membershipID         int64
	authorizationVersion int64
}

func (r *DevTaskRepository) populateLatestExecutions(items []models.DevTask, tenantID uint, actor *executionActorScope, taskTypes []string) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, 0, len(items))
	byTask := make(map[string]*models.DevTask, len(items))
	for i := range items {
		item := &items[i]
		id := strconv.FormatUint(uint64(item.ID), 10)
		ids = append(ids, id)
		byTask[item.DevType+"/"+id] = item
		item.LastExecutionID = nil
		item.LastExecutionStatus = ""
		item.LastRunAt = nil
	}
	var rows []struct {
		SourceTaskID string
		TaskType     string
		ExecutionID  string
		Status       string
		CreatedAt    time.Time
	}
	ranked := r.db.Model(&commonExecution.TaskExecution{}).
		Select("source_task_id, task_type, execution_id, status, created_at, row_number() OVER (PARTITION BY source_task_id, task_type ORDER BY created_at DESC, id DESC) AS position").
		Where("tenant_id = ? AND module = ? AND source_task_id IN ?", tenantID, commonExecution.ModuleDevelop, ids)
	if actor != nil {
		ranked = ranked.Where("triggered_by = ? AND actor_principal_id = ? AND actor_tenant_membership_id = ? AND issued_authorization_version = ?", actor.principalID, actor.principalID, actor.membershipID, actor.authorizationVersion)
	}
	if len(taskTypes) > 0 {
		ranked = ranked.Where("task_type IN ?", taskTypes)
	}
	if err := r.db.Table("(?) AS latest", ranked).Where("position = 1").Scan(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		if item := byTask[row.TaskType+"/"+row.SourceTaskID]; item != nil {
			id, at := row.ExecutionID, row.CreatedAt
			item.LastExecutionID = &id
			item.LastExecutionStatus = row.Status
			item.LastRunAt = &at
		}
	}
	return nil
}

func taskTagFilter(query *gorm.DB, tag string) *gorm.DB {
	if query.Dialector.Name() == "mysql" {
		return query.Where("JSON_CONTAINS(tags,JSON_QUOTE(?))", tag)
	}
	return query.Where("? = ANY(tags)", tag)
}
