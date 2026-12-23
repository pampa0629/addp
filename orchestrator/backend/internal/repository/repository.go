package repository

import (
	"context"
	"time"

	"github.com/addp/orchestrator/internal/models"
	"gorm.io/gorm"
)

// OrchestrationRepository 编排数据访问
type OrchestrationRepository struct {
	db *gorm.DB
}

// NewOrchestrationRepository 创建编排仓库
func NewOrchestrationRepository(db *gorm.DB) *OrchestrationRepository {
	return &OrchestrationRepository{db: db}
}

// Create 创建编排
func (r *OrchestrationRepository) Create(orch *models.Orchestration) error {
	return r.db.Create(orch).Error
}

// GetByIDInternal loads by globally unique ID for the owner scheduler only.
func (r *OrchestrationRepository) GetByIDInternal(ctx context.Context, id uint) (*models.Orchestration, error) {
	var orch models.Orchestration
	if err := r.db.WithContext(ctx).Omit("steps", "editor_layout").First(&orch, id).Error; err != nil {
		return nil, err
	}
	return &orch, nil
}

// GetByIDAndTenant 根据 ID 和租户获取编排。
func (r *OrchestrationRepository) GetByIDAndTenant(id uint, tenantID uint) (*models.Orchestration, error) {
	var orch models.Orchestration
	if err := r.db.Where("id = ? AND tenant_id = ?", id, tenantID).First(&orch).Error; err != nil {
		return nil, err
	}
	return &orch, nil
}

// List 列出租户的编排
func (r *OrchestrationRepository) List(tenantID uint) ([]models.Orchestration, error) {
	var orchs []models.Orchestration
	err := r.db.Where("tenant_id = ?", tenantID).Order("created_at DESC").Find(&orchs).Error
	return orchs, err
}

// ListPaged 分页列出租户的编排。
func (r *OrchestrationRepository) ListPaged(tenantID uint, page, pageSize int) ([]models.Orchestration, int64, error) {
	var total int64
	query := r.db.Model(&models.Orchestration{}).Where("tenant_id = ?", tenantID)
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var orchs []models.Orchestration
	err := query.
		Order("created_at DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&orchs).Error
	return orchs, total, err
}

// ListEnabled 列出所有启用的编排
func (r *OrchestrationRepository) ListEnabled() ([]models.Orchestration, error) {
	var orchs []models.Orchestration
	err := r.db.Where("enabled = ?", true).Find(&orchs).Error
	return orchs, err
}

func (r *OrchestrationRepository) ListMissingNextRun(ctx context.Context) ([]models.Orchestration, error) {
	var orchs []models.Orchestration
	err := r.db.WithContext(ctx).
		Omit("steps", "editor_layout").Where("enabled = ? AND schedule <> '' AND next_run_at IS NULL", true).
		Find(&orchs).Error
	if err != nil {
		return nil, err
	}
	for i := range orchs {
		if orchs[i].ReleaseNumber > 0 {
			if err := LoadProduction(r.db.WithContext(ctx), &orchs[i], orchs[i].ReleaseNumber, nil); err != nil {
				return nil, err
			}
		}
	}
	return orchs, nil
}

func (r *OrchestrationRepository) InitializeNextRunAt(ctx context.Context, task models.Orchestration, nextRunAt time.Time) error {
	return r.db.WithContext(ctx).
		Model(&models.Orchestration{}).
		Where("id = ? AND tenant_id = ? AND enabled = ? AND schedule = ? AND next_run_at IS NULL AND release_number = ?", task.ID, task.TenantID, true, task.Schedule, task.ReleaseNumber).
		Update("next_run_at", nextRunAt).Error
}

func (r *OrchestrationRepository) ListDueIDs(ctx context.Context, now time.Time, limit int) ([]uint, error) {
	if limit <= 0 {
		limit = 100
	}
	var ids []uint
	err := r.db.WithContext(ctx).
		Model(&models.Orchestration{}).
		Where("enabled = ? AND schedule <> '' AND next_run_at IS NOT NULL AND next_run_at <= ?", true, now).
		Order("next_run_at ASC").
		Limit(limit).
		Pluck("id", &ids).Error
	return ids, err
}

func (r *OrchestrationRepository) UpdateForTenant(orch *models.Orchestration) error {
	expected := orch.Version
	orch.Version++
	result := r.db.Model(&models.Orchestration{}).
		Where("id = ? AND tenant_id = ? AND version = ?", orch.ID, orch.TenantID, expected).
		Select("name", "description", "steps", "editor_layout", "draft_enabled", "draft_schedule", "business_period", "business_timezone", "base_revision", "version", "updated_at").Updates(orch)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// DeleteForTenant soft-deletes an orchestration only within one tenant.
func (r *OrchestrationRepository) DeleteForTenant(id, tenantID uint) error {
	result := r.db.Where("id = ? AND tenant_id = ? AND online = ?", id, tenantID, false).Delete(&models.Orchestration{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// 注意：ExecutionRepository 已废弃，现在使用统一的 ExecutionService
// 统一执行记录存储在 common.task_executions 表中

// Production commands need identity and the active generation, never draft JSON.
func (r *OrchestrationRepository) ReleaseIdentity(ctx context.Context, id, tenant uint) (*models.Orchestration, error) {
	var o models.Orchestration
	err := r.db.WithContext(ctx).Omit("steps", "editor_layout").Where("id=? AND tenant_id=?", id, tenant).Take(&o).Error
	return &o, err
}
