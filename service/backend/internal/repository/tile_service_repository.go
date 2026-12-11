package repository

import (
	"context"
	"errors"
	"strings"

	commonapi "github.com/addp/common/api"
	commonrepo "github.com/addp/common/repository"
	"github.com/addp/service/internal/models"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

// ============================================================================
// TileServiceRepository 瓦片服务仓储层
// ============================================================================

type TileServiceRepository struct {
	db *gorm.DB
}

func NewTileServiceRepository(db *gorm.DB) *TileServiceRepository {
	return &TileServiceRepository{db: db}
}

// ============================================================================
// 瓦片服务 CRUD
// ============================================================================

// CreateService 创建瓦片服务
func (r *TileServiceRepository) CreateService(service *models.TileService) error {
	err := r.db.Create(service).Error
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "unique_tile_service_name" {
		return commonapi.ErrConflict
	}
	var myErr *mysql.MySQLError
	if errors.As(err, &myErr) && myErr.Number == 1062 {
		message, _, _ := strings.Cut(myErr.Message, "\n")
		if strings.HasSuffix(message, ".unique_tile_service_name'") || strings.HasSuffix(message, "'unique_tile_service_name'") {
			return commonapi.ErrConflict
		}
	}
	return err
}

// GetServiceByIDAndTenant 在当前租户读取瓦片服务。
func (r *TileServiceRepository) GetServiceByIDAndTenant(id, tenantID uint) (*models.TileService, error) {
	var service models.TileService
	err := r.db.Preload("Layers").Where("id = ? AND tenant_id = ?", id, tenantID).First(&service).Error
	if err != nil {
		return nil, commonrepo.WrapDBError(err)
	}
	return &service, nil
}

// GetServiceForConsumption loads the service and the layers exposed by its protocols.
func (r *TileServiceRepository) GetServiceForConsumption(serviceName string) (*models.TileService, error) {
	var service models.TileService
	err := r.db.Preload("Layers", "enabled = ?", true).Where("service_name = ?", serviceName).First(&service).Error
	if err != nil {
		return nil, commonrepo.WrapDBError(err)
	}
	return &service, nil
}

// GetServiceByNameAndTenant 根据服务名称和租户 ID 获取服务
func (r *TileServiceRepository) GetServiceByNameAndTenant(serviceName string, tenantID uint) (*models.TileService, error) {
	var service models.TileService
	err := r.db.Preload("Layers").
		Where("service_name = ? AND tenant_id = ?", serviceName, tenantID).
		First(&service).Error
	if err != nil {
		return nil, commonrepo.WrapDBError(err)
	}
	return &service, nil
}

// ListServices 列出租户下的所有瓦片服务
func (r *TileServiceRepository) ListServices(tenantID uint, offset int, limit int) ([]models.TileService, int64, error) {
	var services []models.TileService
	var total int64

	query := r.db.Where("tenant_id = ?", tenantID)
	if err := query.Model(&models.TileService{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err := query.Preload("Layers").Offset(offset).Limit(limit).Order("created_at DESC").Find(&services).Error; err != nil {
		return nil, 0, err
	}

	return services, total, nil
}

// UpdateService 更新瓦片服务
func (r *TileServiceRepository) UpdateService(id, tenantID uint, updates map[string]interface{}) error {
	result := r.db.Model(&models.TileService{}).Where("id = ? AND tenant_id = ?", id, tenantID).Updates(updates)
	if result.Error != nil {
		return commonrepo.WrapDBError(result.Error)
	}
	if result.RowsAffected == 0 {
		return commonapi.ErrNotFound
	}
	return nil
}

// DeleteService 删除瓦片服务（会级联删除图层）
func (r *TileServiceRepository) DeleteService(id, tenantID uint) error {
	result := r.db.Where("id = ? AND tenant_id = ?", id, tenantID).Delete(&models.TileService{})
	if result.Error != nil {
		return commonrepo.WrapDBError(result.Error)
	}
	if result.RowsAffected == 0 {
		return commonapi.ErrNotFound
	}
	return nil
}

// SearchServices 搜索瓦片服务
func (r *TileServiceRepository) SearchServices(tenantID uint, keyword string, offset int, limit int) ([]models.TileService, int64, error) {
	var services []models.TileService
	var total int64

	query := r.db.Where("tenant_id = ? AND (LOWER(title) LIKE LOWER(?) OR LOWER(service_name) LIKE LOWER(?))", tenantID, "%"+keyword+"%", "%"+keyword+"%")
	if err := query.Model(&models.TileService{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err := query.Preload("Layers").Offset(offset).Limit(limit).Order("created_at DESC").Find(&services).Error; err != nil {
		return nil, 0, err
	}

	return services, total, nil
}

// UpdateServiceStatus 更新服务状态
func (r *TileServiceRepository) UpdateServiceStatus(id uint, status string, errorMessage string) error {
	updates := map[string]interface{}{
		"status": status,
	}
	if errorMessage != "" {
		updates["error_message"] = errorMessage
	}
	return r.db.Model(&models.TileService{}).Where("id = ?", id).Updates(updates).Error
}

// ============================================================================
// 瓦片服务图层 CRUD
// ============================================================================

// CreateLayer 创建图层
func (r *TileServiceRepository) CreateLayer(layer *models.TileServiceLayer) error {
	return r.db.Create(layer).Error
}

func (r *TileServiceRepository) tenantLayerQuery(serviceID, tenantID uint) *gorm.DB {
	ownedService := r.db.Model(&models.TileService{}).Select("id").Where("id = ? AND tenant_id = ?", serviceID, tenantID)
	return r.db.Where("service_id = ? AND service_id IN (?)", serviceID, ownedService)
}

// GetLayerByIDAndTenant 验证图层、路径父服务和租户属于同一资源。
func (r *TileServiceRepository) GetLayerByIDAndTenant(id, serviceID, tenantID uint) (*models.TileServiceLayer, error) {
	var layer models.TileServiceLayer
	err := r.tenantLayerQuery(serviceID, tenantID).Where("id = ?", id).First(&layer).Error
	if err != nil {
		return nil, commonrepo.WrapDBError(err)
	}
	return &layer, nil
}

// GetLayerByServiceAndName 根据服务 ID 和图层名称获取图层
func (r *TileServiceRepository) GetLayerByServiceAndName(serviceID uint, layerName string) (*models.TileServiceLayer, error) {
	var layer models.TileServiceLayer
	err := r.db.Where("service_id = ? AND layer_name = ?", serviceID, layerName).First(&layer).Error
	if err != nil {
		return nil, commonrepo.WrapDBError(err)
	}
	return &layer, nil
}

// ListLayers 列出服务下的所有图层
func (r *TileServiceRepository) ListLayers(serviceID, tenantID uint) ([]models.TileServiceLayer, error) {
	var layers []models.TileServiceLayer
	err := r.tenantLayerQuery(serviceID, tenantID).Order("display_order ASC, created_at ASC").Find(&layers).Error
	if err != nil {
		return nil, err
	}
	return layers, nil
}

// UpdateLayer 更新图层
func (r *TileServiceRepository) UpdateLayer(id, serviceID, tenantID uint, updates map[string]interface{}) error {
	result := r.tenantLayerQuery(serviceID, tenantID).Model(&models.TileServiceLayer{}).Where("id = ?", id).Updates(updates)
	if result.Error != nil {
		return commonrepo.WrapDBError(result.Error)
	}
	if result.RowsAffected == 0 {
		return commonapi.ErrNotFound
	}
	return nil
}

// DeleteLayer 删除图层
func (r *TileServiceRepository) DeleteLayer(id, serviceID, tenantID uint) error {
	result := r.tenantLayerQuery(serviceID, tenantID).Where("id = ?", id).Delete(&models.TileServiceLayer{})
	if result.Error != nil {
		return commonrepo.WrapDBError(result.Error)
	}
	if result.RowsAffected == 0 {
		return commonapi.ErrNotFound
	}
	return nil
}

// CheckLayerNameUnique 检查图层名称是否唯一（同一服务下）
func (r *TileServiceRepository) CheckLayerNameUnique(serviceID uint, layerName string, excludeID *uint) (bool, error) {
	var count int64
	query := r.db.Model(&models.TileServiceLayer{}).Where("service_id = ? AND layer_name = ?", serviceID, layerName)
	if excludeID != nil {
		query = query.Where("id != ?", *excludeID)
	}
	err := query.Count(&count).Error
	if err != nil {
		return false, err
	}
	return count == 0, nil
}

// CountLayersByService 统计服务下的图层数量
func (r *TileServiceRepository) CountLayersByService(serviceID uint) (int64, error) {
	var count int64
	err := r.db.Model(&models.TileServiceLayer{}).Where("service_id = ?", serviceID).Count(&count).Error
	return count, err
}

// BindUnassignedNativeServices writes the first native serving binding for historical tile definitions.
func (r *TileServiceRepository) BindUnassignedNativeServices(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Model(&models.TileService{}).Where("serving_engine_id IS NULL").UpdateColumn("serving_engine_id", id).Error
}
