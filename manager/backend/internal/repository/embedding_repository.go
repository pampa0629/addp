package repository

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	commonAPI "github.com/addp/common/api"
	commonExecution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/manager/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// EmbeddingRepository 维护 Manager 向量化结果 artifact state 和向量化任务定义。
type EmbeddingRepository struct {
	db *gorm.DB
}

func NewEmbeddingRepository(db *gorm.DB) *EmbeddingRepository {
	return &EmbeddingRepository{db: db}
}

func (r *EmbeddingRepository) ClaimTaskExecution(ctx context.Context, taskID, tenantID uint, execution *commonExecution.TaskExecution) error {
	task := &models.EmbeddingTask{}
	return newTaskExecutionLifecycle(r.db).Claim(ctx, taskID, tenantID, execution, taskExecutionClaimSpec{
		TaskModel: task, TaskType: commonExecution.TaskTypeEmbedding, TaskLabel: "embedding",
		TaskName: func() string { return task.Name }, TaskConfig: func() commonModels.JSONMap { return task.Config },
	})
}

func (r *EmbeddingRepository) CompleteTaskExecution(ctx context.Context, taskID, tenantID uint, executionID string, fields map[string]interface{}, completedAt time.Time) error {
	return newTaskExecutionLifecycle(r.db).Complete(ctx, taskID, tenantID, executionID, completedAt, taskExecutionCompletionSpec{
		TaskModel: &models.EmbeddingTask{}, ExecutionFields: fields,
	}, "embedding")
}

// CompleteAdHocExecution keeps the terminal event atomic with the no-definition execution.
func (r *EmbeddingRepository) CompleteAdHocExecution(ctx context.Context, lease commonExecution.Lease, status string, fields map[string]interface{}) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var item commonExecution.TaskExecution
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("execution_id = ? AND tenant_id = ?", lease.ExecutionID, lease.TenantID).First(&item).Error; err != nil {
			return err
		}
		if item.Module != commonExecution.ModuleManager || item.TaskType != commonExecution.TaskTypeEmbedding || item.SourceTaskID != nil {
			return fmt.Errorf("%w: execution is not an ad-hoc Manager embedding", commonAPI.ErrConflict)
		}
		return commonExecution.CompleteWithEvent(ctx, tx, lease, status, fields)
	})
}

type EmbeddingSimilarityResult struct {
	Embedding *models.Embedding
	Distance  float64
}

type EmbeddingListFilter struct {
	TenantID uint
	EngineID uint
	NodeID   uint
	ItemID   uint
	ItemIDs  []uint
	Status   string
	Query    string
	Page     int
	PageSize int
}

func (r *EmbeddingRepository) GetByItemFingerprint(ctx context.Context, tenantID uint, itemFingerprint string) (*models.Embedding, error) {
	var emb models.Embedding
	err := r.db.WithContext(ctx).
		Select("id", "tenant_id", "item_fingerprint", "item_id", "engine_id", "locator", "source_version", "model_profile_id", "profile_version", "deployment_id", "dimension", "status", "status_reason", "error_message", "last_execution_id", "vectorized_at", "created_at", "updated_at").
		Where("tenant_id = ? AND item_fingerprint = ?", tenantID, itemFingerprint).
		First(&emb).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &emb, err
}

func (r *EmbeddingRepository) GetByItemID(ctx context.Context, tenantID uint, itemID uint) (*models.Embedding, error) {
	var emb models.Embedding
	err := r.db.WithContext(ctx).
		Select("id", "tenant_id", "item_fingerprint", "item_id", "engine_id", "locator", "source_version", "model_profile_id", "profile_version", "deployment_id", "dimension", "status", "status_reason", "error_message", "last_execution_id", "vectorized_at", "created_at", "updated_at").
		Where("tenant_id = ? AND item_id = ?", tenantID, itemID).
		First(&emb).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &emb, err
}

func (r *EmbeddingRepository) UpsertEmbeddingState(ctx context.Context, embedding *models.Embedding) error {
	if embedding == nil {
		return errors.New("embedding state is nil")
	}
	if embedding.TenantID == 0 || strings.TrimSpace(embedding.ItemFingerprint) == "" {
		return errors.New("tenant_id and item_fingerprint are required")
	}
	if strings.TrimSpace(embedding.Status) == "" {
		return errors.New("embedding status is required")
	}

	now := time.Now()
	if embedding.Status == models.EmbeddingStatusReady && embedding.VectorizedAt == nil {
		embedding.VectorizedAt = &now
	}

	vectorSQL := "NULL"
	if embedding.Status == models.EmbeddingStatusReady {
		if len(embedding.Embedding) == 0 {
			return errors.New("ready embedding state requires vector")
		}
		vectorSQL = fmt.Sprintf("'%s'::manager.vector", vectorToString(embedding.Embedding))
	}

	sql := fmt.Sprintf(`
		INSERT INTO manager.embeddings
			(tenant_id, item_fingerprint, item_id, engine_id, locator, source_version, embedding, model_profile_id, profile_version, deployment_id, dimension, status, status_reason, error_message, last_execution_id, vectorized_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, %s, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (tenant_id, item_fingerprint) DO UPDATE
		SET item_id = EXCLUDED.item_id,
		    engine_id = EXCLUDED.engine_id,
		    locator = EXCLUDED.locator,
		    source_version = EXCLUDED.source_version,
		    embedding = EXCLUDED.embedding,
		    model_profile_id = EXCLUDED.model_profile_id,
		    profile_version = EXCLUDED.profile_version,
		    deployment_id = EXCLUDED.deployment_id,
		    dimension = EXCLUDED.dimension,
		    status = EXCLUDED.status,
		    status_reason = EXCLUDED.status_reason,
		    error_message = EXCLUDED.error_message,
		    last_execution_id = EXCLUDED.last_execution_id,
		    vectorized_at = EXCLUDED.vectorized_at,
		    updated_at = EXCLUDED.updated_at
	`, vectorSQL)

	write := func(tx *gorm.DB) error {
		return tx.WithContext(ctx).Exec(sql,
			embedding.TenantID,
			embedding.ItemFingerprint,
			embedding.ItemID,
			embedding.EngineID,
			embedding.Locator,
			embedding.SourceVersion,
			embedding.ModelProfileID,
			embedding.ProfileVersion,
			embedding.DeploymentID,
			embedding.Dimension,
			embedding.Status,
			emptyToNil(embedding.StatusReason),
			emptyToNil(embedding.ErrorMessage),
			embedding.LastExecutionID,
			embedding.VectorizedAt,
			now,
			now,
		).Error
	}
	token, ok := ctx.Value(embeddingCleanupContextKey{}).(CleanupTargetToken)
	if !ok || token.Key != (CleanupTargetKey{TenantID: embedding.TenantID, Kind: CleanupTargetEmbedding, Identity: embedding.ItemFingerprint}) {
		return commonAPI.ErrConflict
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if lease, ok := commonExecution.LeaseFromContext(ctx); ok {
			if err := commonExecution.UpdateWithLease(ctx, tx, lease, nil); err != nil {
				return err
			}
		}
		if err := GuardCleanupTargetWrite(ctx, tx, token); err != nil {
			return err
		}
		return write(tx)
	})
}

func (r *EmbeddingRepository) ListEmbeddings(ctx context.Context, filter EmbeddingListFilter) ([]*models.Embedding, int64, error) {
	if filter.TenantID == 0 {
		return nil, 0, errors.New("tenant_id is required")
	}
	if filter.Page < 1 {
		filter.Page = 1
	}
	if filter.PageSize < 1 || filter.PageSize > 100 {
		filter.PageSize = 20
	}

	query := r.db.WithContext(ctx).Model(&models.Embedding{}).Where("tenant_id = ?", filter.TenantID)
	if filter.EngineID > 0 {
		query = query.Where("engine_id = ?", filter.EngineID)
	}
	if filter.ItemID > 0 {
		query = query.Where("item_id = ?", filter.ItemID)
	}
	if len(filter.ItemIDs) > 0 {
		query = query.Where("item_id IN ?", filter.ItemIDs)
	}
	if strings.TrimSpace(filter.Status) != "" {
		query = query.Where("status = ?", strings.TrimSpace(filter.Status))
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		like := "%" + q + "%"
		query = query.Where("LOWER(locator) LIKE LOWER(?) OR LOWER(item_fingerprint) LIKE LOWER(?) OR LOWER(error_message) LIKE LOWER(?)", like, like, like)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var items []*models.Embedding
	err := query.
		Select("id", "tenant_id", "item_fingerprint", "item_id", "engine_id", "locator", "source_version", "model_profile_id", "profile_version", "deployment_id", "dimension", "status", "status_reason", "error_message", "last_execution_id", "vectorized_at", "created_at", "updated_at").
		Order("updated_at DESC, id DESC").
		Offset((filter.Page - 1) * filter.PageSize).
		Limit(filter.PageSize).
		Find(&items).Error
	return items, total, err
}

func (r *EmbeddingRepository) DeleteEmbedding(ctx context.Context, tenantID uint, id uint) error {
	return r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&models.Embedding{}).Error
}

func (r *EmbeddingRepository) ListAllEmbeddings(ctx context.Context, tenantID uint) ([]*models.Embedding, error) {
	var embeddings []*models.Embedding
	err := r.db.WithContext(ctx).
		Select("id", "tenant_id", "item_fingerprint", "item_id", "engine_id", "locator", "source_version", "model_profile_id", "profile_version", "deployment_id", "dimension", "status", "status_reason", "error_message", "last_execution_id", "vectorized_at", "created_at", "updated_at").
		Where("tenant_id = ?", tenantID).
		Order("updated_at DESC, id DESC").
		Find(&embeddings).Error
	return embeddings, err
}

func (r *EmbeddingRepository) MarkEmbeddingMissingSource(ctx context.Context, tenantID uint, id uint, reason string) error {
	return r.db.WithContext(ctx).
		Model(&models.Embedding{}).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Updates(map[string]interface{}{
			"status":        models.EmbeddingStatusMissingSource,
			"status_reason": models.EmbeddingReasonSourceMissing,
			"error_message": strings.TrimSpace(reason),
			"updated_at":    time.Now(),
		}).Error
}

func (r *EmbeddingRepository) DeleteEmbeddingsByItemFingerprints(ctx context.Context, tenantID uint, itemFingerprints []string) error {
	if len(itemFingerprints) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).
		Where("tenant_id = ? AND item_fingerprint IN ?", tenantID, itemFingerprints).
		Delete(&models.Embedding{}).Error
}

func (r *EmbeddingRepository) DeleteEmbeddingsByEngine(ctx context.Context, tenantID uint, engineID uint) error {
	return r.db.WithContext(ctx).
		Where("tenant_id = ? AND engine_id = ?", tenantID, engineID).
		Delete(&models.Embedding{}).Error
}

func vectorToString(v []float32) string {
	if len(v) == 0 {
		return "[]"
	}
	parts := make([]string, 0, len(v))
	for _, val := range v {
		parts = append(parts, fmt.Sprintf("%f", val))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func emptyToNil(v string) any {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return v
}

// ===== 任务定义相关方法 =====

func (r *EmbeddingRepository) CreateEmbeddingTask(ctx context.Context, task *models.EmbeddingTask) error {
	return r.db.WithContext(ctx).Create(task).Error
}

func (r *EmbeddingRepository) GetEmbeddingTask(ctx context.Context, id uint, tenantID uint) (*models.EmbeddingTask, error) {
	var task models.EmbeddingTask
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenantID).
		First(&task).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &task, err
}

func (r *EmbeddingRepository) GetEmbeddingTaskByID(ctx context.Context, id uint) (*models.EmbeddingTask, error) {
	var task models.EmbeddingTask
	err := r.db.WithContext(ctx).
		Where("id = ?", id).
		First(&task).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &task, err
}

func (r *EmbeddingRepository) ListEmbeddingTasks(ctx context.Context, tenantID uint, page, pageSize int) ([]*models.EmbeddingTask, int64, error) {
	query := r.db.WithContext(ctx).Model(&models.EmbeddingTask{}).Where("tenant_id = ?", tenantID)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var tasks []*models.EmbeddingTask
	err := query.
		Order("created_at DESC, id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&tasks).Error
	return tasks, total, err
}

func (r *EmbeddingRepository) UpdateEmbeddingTask(ctx context.Context, task *models.EmbeddingTask) error {
	return r.db.WithContext(ctx).Save(task).Error
}

func (r *EmbeddingRepository) DeleteEmbeddingTask(ctx context.Context, id uint, tenantID uint) error {
	return r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenantID).
		Delete(&models.EmbeddingTask{}).Error
}

func (r *EmbeddingRepository) ListAllEmbeddingTasks(ctx context.Context, tenantID uint) ([]*models.EmbeddingTask, error) {
	var tasks []*models.EmbeddingTask
	err := r.db.WithContext(ctx).
		Where("tenant_id = ?", tenantID).
		Order("updated_at DESC, id DESC").
		Find(&tasks).Error
	return tasks, err
}

func (r *EmbeddingRepository) DisableEmbeddingTaskForCleanup(ctx context.Context, tenantID uint, id uint, reason string) error {
	return r.db.WithContext(ctx).
		Model(&models.EmbeddingTask{}).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Updates(map[string]interface{}{
			"enabled":               false,
			"next_run_at":           nil,
			"last_execution_status": strings.TrimSpace(reason),
			"updated_at":            time.Now(),
		}).Error
}

func (r *EmbeddingRepository) UpdateEmbeddingTaskLastExecution(ctx context.Context, id uint, executionID, status string, runAt time.Time) error {
	return r.db.WithContext(ctx).
		Model(&models.EmbeddingTask{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"last_execution_id":     executionID,
			"last_execution_status": status,
			"last_run_at":           runAt,
		}).Error
}

func (r *EmbeddingRepository) ListEmbeddingTasksMissingNextRun(ctx context.Context) ([]models.EmbeddingTask, error) {
	var tasks []models.EmbeddingTask
	err := r.db.WithContext(ctx).
		Where("enabled = ? AND schedule <> '' AND next_run_at IS NULL", true).
		Find(&tasks).Error
	return tasks, err
}

func (r *EmbeddingRepository) InitializeEmbeddingTaskNextRun(ctx context.Context, task models.EmbeddingTask, nextRunAt *time.Time) error {
	return r.db.WithContext(ctx).Model(&models.EmbeddingTask{}).
		Where("id = ? AND tenant_id = ? AND enabled = ? AND schedule = ? AND next_run_at IS NULL", task.ID, task.TenantID, true, task.Schedule).
		Update("next_run_at", nextRunAt).Error
}

func (r *EmbeddingRepository) ListDueEmbeddingTaskIDs(ctx context.Context, now time.Time, limit int) ([]uint, error) {
	if limit <= 0 {
		limit = 100
	}
	var taskIDs []uint
	err := r.db.WithContext(ctx).
		Model(&models.EmbeddingTask{}).
		Where("enabled = ? AND schedule <> '' AND next_run_at IS NOT NULL AND next_run_at <= ?", true, now).
		Order("next_run_at ASC").
		Limit(limit).
		Pluck("id", &taskIDs).Error
	return taskIDs, err
}

// ClaimDueEmbeddingTask advances exactly the observed occurrence together
// with its execution and owner summary. Failed commits leave the task due.
func (r *EmbeddingRepository) ClaimDueEmbeddingTask(ctx context.Context, observed *models.EmbeddingTask, now, next time.Time, exec *commonExecution.TaskExecution) (bool, error) {
	if observed == nil || observed.NextRunAt == nil || !next.After(now) || exec == nil ||
		exec.Module != commonExecution.ModuleManager || exec.TaskType != commonExecution.TaskTypeEmbedding ||
		exec.Source != commonExecution.ModuleManager || exec.TriggerType != commonExecution.TriggerTypeScheduled ||
		exec.TenantID != int(observed.TenantID) || exec.SourceTaskID == nil || *exec.SourceTaskID != *commonExecution.NewSourceTaskIDFromUint(observed.ID) ||
		(exec.Status != commonExecution.ExecutionStatusPending && (exec.Status != commonExecution.ExecutionStatusFailed || exec.CompletedAt == nil)) {
		return false, commonAPI.ErrConflict
	}
	claimed := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var task models.EmbeddingTask
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("id = ? AND tenant_id = ? AND enabled = ? AND schedule = ? AND next_run_at = ? AND next_run_at <= ?", observed.ID, observed.TenantID, true, observed.Schedule, observed.NextRunAt, now).
			First(&task).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if !task.UpdatedAt.Equal(observed.UpdatedAt) || !reflect.DeepEqual(task.Config, observed.Config) {
			return nil
		}
		repo := NewEmbeddingRepository(tx)
		if exec.Status == commonExecution.ExecutionStatusFailed {
			if err := tx.Create(exec).Error; err != nil {
				return err
			}
			if err := repo.UpdateEmbeddingTaskLastExecution(ctx, task.ID, exec.ExecutionID, exec.Status, *exec.CompletedAt); err != nil {
				return err
			}
		} else if err := repo.ClaimTaskExecution(ctx, task.ID, task.TenantID, exec); err != nil {
			return err
		}
		result := tx.Model(&task).Update("next_run_at", next)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return commonAPI.ErrConflict
		}
		claimed = true
		return nil
	})
	return claimed && err == nil, err
}
