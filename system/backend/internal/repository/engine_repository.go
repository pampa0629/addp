package repository

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	commonrepo "github.com/addp/common/repository"
	"github.com/addp/system/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrEngineVersionConflict = errors.New("engine version conflict")

type EngineRepository struct {
	db *gorm.DB
}

func NewEngineRepository(db *gorm.DB) *EngineRepository {
	return &EngineRepository{db: db}
}

func (r *EngineRepository) Create(engine *models.Engine) error {
	return r.saveCatalogBinding(engine, func(tx *gorm.DB) error { return tx.Create(engine).Error })
}

func (r *EngineRepository) GetByID(id uint) (*models.Engine, error) {
	var engine models.Engine
	err := r.db.First(&engine, id).Error
	if err != nil {
		return nil, commonrepo.WrapDBError(err)
	}
	return &engine, nil
}

func (r *EngineRepository) List(offset, limit int, engineType string) ([]models.Engine, int64, error) {
	var engines []models.Engine
	var total int64

	query := r.db.Where("lifecycle_state = ?", models.EngineLifecycleActive)

	if engineType != "" {
		query = query.Where("engine_type = ?", engineType)
	}

	// 先获取总数
	if err := query.Model(&models.Engine{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// 再获取分页数据
	err := query.Order("id ASC").Offset(offset).Limit(limit).Find(&engines).Error
	return engines, total, err
}

// ListHealthCheckIDs leaves connection details to the individual probe so
// queued engines use their current configuration when a slot becomes free.
func (r *EngineRepository) ListHealthCheckIDs(ctx context.Context) ([]uint, error) {
	var ids []uint
	err := r.db.WithContext(ctx).Model(&models.Engine{}).Where("lifecycle_state = ?", models.EngineLifecycleActive).
		Order("id ASC").Limit(9999).Pluck("id", &ids).Error
	return ids, err
}

func (r *EngineRepository) ListAll() ([]models.Engine, error) {
	var engines []models.Engine
	err := r.db.Where("lifecycle_state <> ?", models.EngineLifecycleDeleted).Find(&engines).Error
	return engines, err
}

// ListByTenant 查询指定租户的资源列表（包含内置资源）
func (r *EngineRepository) ListByTenant(tenantID uint, offset, limit int, engineType string) ([]models.Engine, int64, error) {
	var engines []models.Engine
	var total int64

	// 查询条件：
	// 1. 租户自己创建的资源（tenant_id = tenantID）
	// 2. 内置资源（is_builtin = true AND tenant_id IS NULL）
	query := r.db.Where(
		"(tenant_id = ? OR (is_builtin = ? AND tenant_id IS NULL)) AND lifecycle_state = ?",
		tenantID, true, models.EngineLifecycleActive,
	)

	if engineType != "" {
		query = query.Where("engine_type = ?", engineType)
	}

	// 先获取总数
	if err := query.Model(&models.Engine{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// 再获取分页数据
	err := query.Order("id ASC").Offset(offset).Limit(limit).Find(&engines).Error
	return engines, total, err
}

// ListVisibleByTenant 返回租户可见引擎，由服务层在能力过滤后统一分页。
func (r *EngineRepository) ListVisibleByTenant(tenantID uint, engineType string, lifecycleStates []string) ([]models.Engine, error) {
	var engines []models.Engine
	query := r.db.Where(
		"(tenant_id = ? OR (is_builtin = ? AND tenant_id IS NULL))",
		tenantID, true,
	)
	if len(lifecycleStates) == 0 {
		lifecycleStates = []string{models.EngineLifecycleActive}
	}
	query = query.Where("lifecycle_state IN ?", lifecycleStates)
	if engineType != "" {
		query = query.Where("engine_type = ?", engineType)
	}
	err := query.Order("id ASC").Find(&engines).Error
	return engines, err
}

func (r *EngineRepository) ListDeleting(ctx context.Context, after uint) ([]models.Engine, error) {
	var engines []models.Engine
	err := r.db.WithContext(ctx).Select("id", "deletion_scan_task_id").Where("lifecycle_state = ? AND id > ? AND deletion_error = ?", models.EngineLifecycleDeleting, after, "").Order("id ASC").Limit(64).Find(&engines).Error
	return engines, err
}

func (r *EngineRepository) Update(engine *models.Engine) error {
	if engine == nil || engine.ID == 0 || engine.Version < 1 {
		return ErrEngineVersionConflict
	}
	return r.saveCatalogBinding(engine, func(tx *gorm.DB) error {
		engine.PoolOnlySinceVersion = nil
		expectedVersion := engine.Version
		engine.Version = expectedVersion + 1
		engine.UpdatedAt = time.Now()
		result := tx.Model(&models.Engine{}).
			Where("id = ? AND version = ?", engine.ID, expectedVersion).
			Select("*").
			Omit("id", "created_at", "server_version", "server_version_checked_at").
			Updates(engine)
		if result.Error != nil {
			engine.Version = expectedVersion
			return result.Error
		}
		if result.RowsAffected != 1 {
			engine.Version = expectedVersion
			return ErrEngineVersionConflict
		}
		return nil
	})
}

// UpdatePoolPolicy preserves the first revision of a continuous run of pool-only edits.
func (r *EngineRepository) UpdatePoolPolicy(engine *models.Engine) error {
	expected := engine.Version
	from := engine.PoolOnlySinceVersion
	if from == nil {
		from = &expected
	}
	now := time.Now()
	result := r.db.Model(&models.Engine{}).Where("id = ? AND version = ?", engine.ID, expected).
		Updates(map[string]any{"connection_info": engine.ConnectionInfo, "version": expected + 1,
			"pool_only_since_version": *from, "updated_at": now})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrEngineVersionConflict
	}
	engine.Version, engine.PoolOnlySinceVersion, engine.UpdatedAt = expected+1, from, now
	return nil
}

// UpdateCapabilities uses the aggregate version without overwriting concurrent connectivity observations.
func (r *EngineRepository) UpdateCapabilities(engine *models.Engine) error {
	if engine == nil || engine.ID == 0 || engine.Version < 1 {
		return ErrEngineVersionConflict
	}
	updatedAt := time.Now()
	result := r.db.Model(&models.Engine{}).Where("id = ? AND version = ?", engine.ID, engine.Version).
		Updates(map[string]interface{}{"capabilities": engine.Capabilities, "runtime_registrar": engine.RuntimeRegistrar, "pool_only_since_version": nil, "version": gorm.Expr("version + 1"), "updated_at": updatedAt})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrEngineVersionConflict
	}
	engine.Version++
	engine.PoolOnlySinceVersion = nil
	engine.UpdatedAt = updatedAt
	return nil
}

// UpdateConnectionObservation persists the latest runtime connectivity facts
// without changing the Engine Instance aggregate version. Connectivity is an
// observation cache, not an administrator edit baseline. Only accepted online
// observations return the fields needed to determine workflow eligibility.
func (r *EngineRepository) UpdateConnectionObservation(
	engineID uint,
	status string,
	checkedAt time.Time,
	message string,
	expectedAddressKey *models.JSONString,
	serverVersion string,
) (bool, *models.Engine, error) {
	var current models.Engine
	query := r.db.Model(&current).
		Where("id = ? AND lifecycle_state <> ?", engineID, models.EngineLifecycleDeleted)
	if expectedAddressKey != nil {
		query = whereEngineIdentityKey(query, *expectedAddressKey)
	}
	observation := map[string]interface{}{
		"connection_status": status, "last_check_at": checkedAt, "check_message": message,
	}
	if status == models.EngineConnectionOnline && strings.TrimSpace(serverVersion) != "" {
		observation["server_version"] = strings.TrimSpace(serverVersion)
		observation["server_version_checked_at"] = checkedAt
	}
	online := strings.EqualFold(strings.TrimSpace(status), models.EngineConnectionOnline)
	fields := []string{"id", "name", "engine_type", "capabilities", "connection_info"}
	// Read the configuration at the write, not the one captured before the
	// probe. Capability refresh or an administrative edit can precede this write.
	returning := online && slices.Contains(r.db.Callback().Update().Clauses, "RETURNING")
	if returning {
		columns := make([]clause.Column, len(fields))
		for i, name := range fields {
			columns[i].Name = name
		}
		query = query.Clauses(clause.Returning{Columns: columns})
	}
	result := query.UpdateColumns(observation)
	if result.Error != nil || result.RowsAffected != 1 {
		return false, nil, result.Error
	}
	if !online {
		return true, nil, nil
	}
	if !returning {
		// MySQL has no UPDATE ... RETURNING.
		if err := r.db.Select(fields).First(&current, engineID).Error; err != nil {
			return true, nil, commonrepo.WrapDBError(err)
		}
	}
	return true, &current, nil
}

// MySQL compares a bound string to a JSON string unless the operand is typed as JSON.
func whereEngineIdentityKey(query *gorm.DB, key models.JSONString) *gorm.DB {
	if query.Dialector.Name() == "mysql" {
		return query.Where("identity_key = CAST(? AS JSON)", key)
	}
	return query.Where("identity_key = ?", key)
}

// FindByIdentityKey 返回当前占用该连接地址的非删除 Engine Instance。
func (r *EngineRepository) FindByIdentityKey(engineType string, tenantID *uint, identityKey models.JSONString) (*models.Engine, error) {
	var engine models.Engine
	query := whereEngineIdentityKey(r.db, identityKey).Where("lower(engine_type) = lower(?) AND lifecycle_state <> ?", engineType, models.EngineLifecycleDeleted)
	if tenantID == nil {
		query = query.Where("tenant_id IS NULL")
	} else {
		query = query.Where("tenant_id = ?", *tenantID)
	}
	if err := query.First(&engine).Error; err != nil {
		return nil, err
	}
	return &engine, nil
}

// FindByFilters 根据过滤条件查询引擎列表
func (r *EngineRepository) FindByFilters(ctx context.Context, filters map[string]interface{}) ([]*models.Engine, error) {
	var engines []*models.Engine
	query := r.db.WithContext(ctx)

	for key, value := range filters {
		query = query.Where(key+" = ?", value)
	}

	err := query.Find(&engines).Error
	if err != nil {
		return nil, err
	}

	return engines, nil
}

// CreateWithContext 创建资源（带 context）
func (r *EngineRepository) CreateWithContext(ctx context.Context, engine *models.Engine) error {
	return NewEngineRepository(r.db.WithContext(ctx)).Create(engine)
}

// FindByNameAndTenant 根据名称和租户查找资源
func (r *EngineRepository) FindByNameAndTenant(name string, tenantID uint) (*models.Engine, error) {
	var engine models.Engine
	err := r.db.Where("name = ? AND tenant_id = ? AND lifecycle_state <> ?", name, tenantID, models.EngineLifecycleDeleted).First(&engine).Error
	if err != nil {
		return nil, err
	}
	return &engine, nil
}

// GetForCleanupConnection shares the caller's IAM/P/C transaction and locks the
// exact Engine until its deleting connection decision commits.
func (r *EngineRepository) GetForCleanupConnection(ctx context.Context, id uint) (*models.Engine, error) {
	var item models.Engine
	if err := r.db.WithContext(ctx).Clauses(clause.Locking{Strength: "SHARE"}).First(&item, id).Error; err != nil {
		return nil, commonrepo.WrapDBError(err)
	}
	return &item, nil
}

// RegistrationTransaction commits the source and its replica together.
func (r *EngineRepository) RegistrationTransaction(fn func(*EngineRepository) error) error {
	return r.db.Transaction(func(tx *gorm.DB) error { return fn(NewEngineRepository(tx)) })
}

func (r *EngineRepository) LockTenantDoris(id, tenant uint) (*models.Engine, error) {
	var engine models.Engine
	err := r.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND tenant_id = ? AND engine_type = ? AND is_builtin = ? AND lifecycle_state = ?", id, tenant, "doris", false, models.EngineLifecycleActive).First(&engine).Error
	return &engine, err
}
