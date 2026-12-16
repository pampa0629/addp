package repository

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	commonExecution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/manager/internal/models"
	"gorm.io/gorm"
)

// TileCacheRepository 维护瓦片缓存任务定义和产物状态。
type TileCacheRepository struct {
	db *gorm.DB
}

func NewTileCacheRepository(db *gorm.DB) *TileCacheRepository {
	return &TileCacheRepository{db: db}
}

func (r *TileCacheRepository) CreateTask(ctx context.Context, task *models.TileCacheTask) error {
	return createTaskDefinition(ctx, r.db, commonExecution.TaskTypeVectorTileCacheGeneration, task)
}

func (r *TileCacheRepository) GetTask(ctx context.Context, id uint, tenantID uint) (*models.TileCacheTask, error) {
	var task models.TileCacheTask
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND task_type = ?", id, tenantID, commonExecution.TaskTypeVectorTileCacheGeneration).
		First(&task).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &task, err
}

func (r *TileCacheRepository) GetTileCacheTaskByID(ctx context.Context, id uint) (*models.TileCacheTask, error) {
	var task models.TileCacheTask
	err := r.db.WithContext(ctx).
		Where("id = ? AND task_type = ?", id, commonExecution.TaskTypeVectorTileCacheGeneration).
		First(&task).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &task, err
}

func (r *TileCacheRepository) GetTaskByTargetFingerprintAndProfile(ctx context.Context, tenantID uint, itemFingerprint, profileHash string, excludeTaskID uint) (*models.TileCacheTask, error) {
	itemFingerprint = strings.TrimSpace(itemFingerprint)
	profileHash = strings.TrimSpace(profileHash)
	if itemFingerprint == "" || profileHash == "" {
		return nil, nil
	}
	query := r.db.WithContext(ctx).
		Where(
			"tenant_id = ? AND task_type = ? AND "+previewJSONText(r.db, "config", "target.item_fingerprint")+" = ? AND "+previewJSONText(r.db, "config", "profile_hash")+" = ?",
			tenantID,
			commonExecution.TaskTypeVectorTileCacheGeneration,
			itemFingerprint,
			profileHash,
		)
	if excludeTaskID > 0 {
		query = query.Where("id <> ?", excludeTaskID)
	}
	var task models.TileCacheTask
	err := query.Order("updated_at DESC, id DESC").First(&task).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &task, err
}

func (r *TileCacheRepository) ListTasks(ctx context.Context, tenantID uint, page, pageSize int) ([]*models.TileCacheTask, int64, error) {
	query := r.db.WithContext(ctx).Model(&models.TileCacheTask{}).Where("tenant_id = ? AND task_type = ?", tenantID, commonExecution.TaskTypeVectorTileCacheGeneration)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var tasks []*models.TileCacheTask
	err := query.
		Order("created_at DESC, id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&tasks).Error
	return tasks, total, err
}

func (r *TileCacheRepository) UpdateTask(ctx context.Context, task *models.TileCacheTask) error {
	return updateTaskDefinition(ctx, r.db, commonExecution.TaskTypeVectorTileCacheGeneration, task)
}

func (r *TileCacheRepository) DeleteTask(ctx context.Context, id uint, tenantID uint) error {
	return deleteTaskDefinition(ctx, r.db, commonExecution.TaskTypeVectorTileCacheGeneration, id, tenantID)
}

func (r *TileCacheRepository) ListAllTasks(ctx context.Context, tenantID uint) ([]*models.TileCacheTask, error) {
	var tasks []*models.TileCacheTask
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND task_type = ?", tenantID, commonExecution.TaskTypeVectorTileCacheGeneration).
		Order("updated_at DESC, id DESC").
		Find(&tasks).Error
	return tasks, err
}

func (r *TileCacheRepository) DisableTaskForCleanup(ctx context.Context, tenantID uint, id uint, reason string) error {
	return r.db.WithContext(ctx).
		Model(&models.TileCacheTask{}).
		Where("tenant_id = ? AND id = ? AND task_type = ?", tenantID, id, commonExecution.TaskTypeVectorTileCacheGeneration).
		Updates(map[string]interface{}{
			"enabled":               false,
			"next_run_at":           nil,
			"last_execution_status": strings.TrimSpace(reason),
			"updated_at":            time.Now(),
		}).Error
}

func (r *TileCacheRepository) ClaimExecution(ctx context.Context, taskID, tenantID uint, execution *commonExecution.TaskExecution, overwriteExistingResult bool) (*models.TileCacheTask, error) {
	var task models.TileCacheTask
	err := newTaskExecutionLifecycle(r.db).Claim(ctx, taskID, tenantID, execution, taskExecutionClaimSpec{
		TaskModel:      &task,
		TaskType:       commonExecution.TaskTypeVectorTileCacheGeneration,
		TaskTypeColumn: true,
		TaskLabel:      "vector tile cache",
		TaskName:       func() string { return task.Name },
		TaskConfig: func() commonModels.JSONMap {
			return task.Config
		},
		CurrentResultModel:      &models.TileCache{},
		OverwriteExistingResult: overwriteExistingResult,
	})
	if err != nil {
		return nil, err
	}
	task.LastExecutionID = &execution.ExecutionID
	status := commonExecution.ExecutionStatusPending
	task.LastExecutionStatus = &status
	return &task, nil
}

func (r *TileCacheRepository) ValidateClaim(ctx context.Context, taskID, tenantID uint, executionID string) error {
	return newTaskExecutionLifecycle(r.db).ValidateClaim(
		ctx, taskID, tenantID, executionID, &models.TileCacheTask{}, "vector tile cache",
	)
}

func (r *TileCacheRepository) CompleteExecution(
	ctx context.Context,
	taskID, tenantID uint,
	executionID string,
	tileCacheID uint,
	tileCacheFields map[string]interface{},
	executionFields map[string]interface{},
	completedAt time.Time,
) error {
	return newTaskExecutionLifecycle(r.db).Complete(ctx, taskID, tenantID, executionID, completedAt, taskExecutionCompletionSpec{
		TaskModel:       &models.TileCacheTask{},
		ResultModel:     &models.TileCache{},
		ResultID:        tileCacheID,
		ResultFields:    tileCacheFields,
		ExecutionFields: executionFields,
	}, "vector tile cache")
}

type TileCacheFilter struct {
	TenantID        uint
	ItemID          uint
	ItemFingerprint string
	TaskID          uint
	Status          string
	Q               string
	Page            int
	PageSize        int
}

func (r *TileCacheRepository) CreateTileCache(ctx context.Context, artifact *models.TileCache) error {
	return r.db.WithContext(ctx).Create(artifact).Error
}

func (r *TileCacheRepository) GetTileCacheByFingerprintAndProfile(ctx context.Context, tenantID uint, itemFingerprint, profileHash string) (*models.TileCache, error) {
	var artifact models.TileCache
	err := r.db.WithContext(ctx).
		Where(
			"tenant_id = ? AND item_fingerprint = ? AND profile_hash = ?",
			tenantID,
			strings.TrimSpace(itemFingerprint),
			strings.TrimSpace(profileHash),
		).
		First(&artifact).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &artifact, err
}

func (r *TileCacheRepository) GetLatestReadyTileCacheByFingerprint(ctx context.Context, tenantID uint, itemFingerprint string) (*models.TileCache, error) {
	itemFingerprint = strings.TrimSpace(itemFingerprint)
	if itemFingerprint == "" {
		return nil, nil
	}
	var artifact models.TileCache
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND item_fingerprint = ? AND status = ?", tenantID, itemFingerprint, models.TileCacheStatusReady).
		Order("updated_at DESC").
		First(&artifact).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &artifact, err
}

func (r *TileCacheRepository) GetReusableTileCache(ctx context.Context, tenantID uint, itemFingerprint, sourceVersion, profileHash string) (*models.TileCache, error) {
	var artifact models.TileCache
	err := r.db.WithContext(ctx).Where("tenant_id = ? AND item_fingerprint = ? AND source_version = ? AND profile_hash = ? AND status = ?", tenantID, strings.TrimSpace(itemFingerprint), strings.TrimSpace(sourceVersion), strings.TrimSpace(profileHash), models.TileCacheStatusReady).Order("updated_at DESC").First(&artifact).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &artifact, err
}

func (r *TileCacheRepository) ListReadyTileCachesByFingerprint(ctx context.Context, tenantID uint, itemFingerprint string) ([]*models.TileCache, error) {
	itemFingerprint = strings.TrimSpace(itemFingerprint)
	if itemFingerprint == "" {
		return nil, nil
	}
	var artifacts []*models.TileCache
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND item_fingerprint = ? AND status = ?", tenantID, itemFingerprint, models.TileCacheStatusReady).
		Order("updated_at DESC").
		Find(&artifacts).Error
	return artifacts, err
}

func (r *TileCacheRepository) GetTileCache(ctx context.Context, id uint, tenantID uint) (*models.TileCache, error) {
	var artifact models.TileCache
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenantID).
		First(&artifact).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &artifact, err
}

func (r *TileCacheRepository) ListTileCache(ctx context.Context, filter TileCacheFilter) ([]*models.TileCache, int64, error) {
	query := r.db.WithContext(ctx).
		Model(&models.TileCache{}).
		Where("tenant_id = ?", filter.TenantID)
	if filter.ItemID > 0 {
		query = query.Where("item_id = ?", filter.ItemID)
	}
	if itemFingerprint := strings.TrimSpace(filter.ItemFingerprint); itemFingerprint != "" {
		query = query.Where("item_fingerprint = ?", itemFingerprint)
	}
	if filter.TaskID > 0 {
		query = query.Where("task_id = ?", filter.TaskID)
	}
	if strings.TrimSpace(filter.Status) != "" {
		query = query.Where("status = ?", strings.TrimSpace(filter.Status))
	}
	if q := strings.TrimSpace(filter.Q); q != "" {
		like := "%" + q + "%"
		query = query.Where("LOWER(locator) LIKE LOWER(?) OR LOWER(item_fingerprint) LIKE LOWER(?) OR LOWER(storage_ref) LIKE LOWER(?) OR LOWER(error_message) LIKE LOWER(?)", like, like, like, like)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	page := filter.Page
	if page < 1 {
		page = 1
	}
	pageSize := filter.PageSize
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	var artifacts []*models.TileCache
	err := query.
		Order("updated_at DESC, id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&artifacts).Error
	return artifacts, total, err
}

func (r *TileCacheRepository) UpdateTileCache(ctx context.Context, artifact *models.TileCache) error {
	return r.db.WithContext(ctx).Save(artifact).Error
}

func (r *TileCacheRepository) UpdateTileCacheFields(ctx context.Context, id uint, tenantID uint, fields map[string]interface{}) error {
	return r.db.WithContext(ctx).
		Model(&models.TileCache{}).
		Where("id = ? AND tenant_id = ?", id, tenantID).
		Updates(fields).Error
}

func (r *TileCacheRepository) DeleteTileCache(ctx context.Context, id uint, tenantID uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.TileCache{}).
			Where("id = ? AND tenant_id = ?", id, tenantID).
			Update("status", models.TileCacheStatusDeleted).Error; err != nil {
			return err
		}
		return tx.Where("id = ? AND tenant_id = ?", id, tenantID).
			Delete(&models.TileCache{}).Error
	})
}

func (r *TileCacheRepository) ListTileCacheByItem(ctx context.Context, tenantID uint, itemID uint) ([]*models.TileCache, error) {
	var artifacts []*models.TileCache
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND item_id = ?", tenantID, itemID).
		Order("updated_at DESC").
		Find(&artifacts).Error
	return artifacts, err
}

func (r *TileCacheRepository) ListAllTileCaches(ctx context.Context, tenantID uint) ([]*models.TileCache, error) {
	var artifacts []*models.TileCache
	err := r.db.WithContext(ctx).
		Where("tenant_id = ?", tenantID).
		Order("updated_at DESC, id DESC").
		Find(&artifacts).Error
	return artifacts, err
}

func (r *TileCacheRepository) ListTileCachesByEngine(ctx context.Context, tenantID uint, engineID uint) ([]*models.TileCache, error) {
	var artifacts []*models.TileCache
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND locator LIKE ?", tenantID, "addp://engine/"+uintString(engineID)+"/%").
		Order("updated_at DESC, id DESC").
		Find(&artifacts).Error
	return artifacts, err
}

func uintString(value uint) string {
	return strconv.FormatUint(uint64(value), 10)
}
