package repository

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	commonapi "github.com/addp/common/api"
	commonrepo "github.com/addp/common/repository"
	"github.com/addp/service/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type QueryServiceRepository struct {
	db *gorm.DB
}

// ListConsumerServices returns only Query Services that satisfy the current
// owner resource policy. Every row-level predicate is applied before count and
// pagination so list totals cannot disclose unavailable services.
func (r *QueryServiceRepository) ListConsumerServices(filter models.ConsumerServiceListFilter) ([]models.QueryService, int64, error) {
	var services []models.QueryService
	var total int64

	query := r.consumerServicesQuery(filter.TenantID, filter.Actor)
	if search := strings.TrimSpace(filter.Search); search != "" {
		pattern := "%" + search + "%"
		query = query.Where("LOWER(title) LIKE LOWER(?) OR LOWER(description) LIKE LOWER(?)", pattern, pattern)
	}
	geometryColumn := "COALESCE(data_config #>> '{source_snapshot,spatial,primary_geometry_column}', '')"
	// Workbench 的空间类型筛选和总数都必须以可输出的主几何列为准。
	spatial := "(" + geometryColumn + " <> '' AND (data_config->'allowed_fields' IS NULL OR data_config->'allowed_fields' @> jsonb_build_array(" + geometryColumn + ")))"
	if r.db.Dialector.Name() == "mysql" {
		// MySQL preserves JSON null on extraction; the catalog treats it like a missing column.
		geometryColumn = `COALESCE(JSON_UNQUOTE(NULLIF(JSON_EXTRACT(data_config, '$.source_snapshot.spatial.primary_geometry_column'), CAST('null' AS JSON))), '')`
		spatial = "(" + geometryColumn + " <> '' AND (JSON_EXTRACT(data_config, '$.allowed_fields') IS NULL OR JSON_CONTAINS(data_config, JSON_QUOTE(" + geometryColumn + "), '$.allowed_fields')))"
	}
	switch filter.OutputKind {
	case models.ConsumerOutputKindSpatialTabular:
		query = query.Where(spatial)
	case models.ConsumerOutputKindTabular:
		query = query.Where("NOT " + spatial)
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := query.
		Order("title ASC").
		Order("id ASC").
		Offset(filter.Offset).
		Limit(filter.Limit).
		Find(&services).Error; err != nil {
		return nil, 0, err
	}
	return services, total, nil
}

// GetConsumerServiceByID applies the same owner resource policy used by the
// catalog list. Unavailable services are therefore indistinguishable from
// missing services at the consumer boundary.
func (r *QueryServiceRepository) GetConsumerServiceByID(tenantID, serviceID uint, actor models.ServiceActor) (*models.QueryService, error) {
	var service models.QueryService
	if err := r.consumerServicesQuery(tenantID, actor).Where("id = ?", serviceID).First(&service).Error; err != nil {
		return nil, commonrepo.WrapDBError(err)
	}
	return &service, nil
}

func (r *QueryServiceRepository) consumerServicesQuery(tenantID uint, actor models.ServiceActor) *gorm.DB {
	query := ServiceScope(r.db.Model(&models.QueryService{}), actor, tenantID, "query", true).Where("status = ?", "active")
	if r.db.Dialector.Name() == "mysql" {
		return query.Where(`JSON_EXTRACT(protocols, '$.rest_api.enabled') = CAST('true' AS JSON) OR JSON_EXTRACT(protocols, '$.ogc_features.enabled') = CAST('true' AS JSON)`)
	}
	return query.Where("protocols @> ?::jsonb OR protocols @> ?::jsonb", `{"rest_api":{"enabled":true}}`, `{"ogc_features":{"enabled":true}}`)
}

func NewQueryServiceRepository(db *gorm.DB) *QueryServiceRepository {
	return &QueryServiceRepository{db}
}

func (r *QueryServiceRepository) GetByIDAndTenant(id, tenantID uint) (*models.QueryService, error) {
	var item models.QueryService
	if err := r.db.Where("id = ? AND tenant_id = ?", id, tenantID).First(&item).Error; err != nil {
		return nil, commonrepo.WrapDBError(err)
	}
	return &item, nil
}

// Create 创建查询服务
func (r *QueryServiceRepository) Create(service *models.QueryService) error {
	return r.db.Create(service).Error
}

// CreatePublication assigns the stable ID before authorization, without
// making an unbound active definition visible to concurrent readers.
func (r *QueryServiceRepository) CreatePublication(ctx context.Context, q *models.QueryService, issue func() error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(q).Error; err != nil {
			return err
		}
		if err := issue(); err != nil {
			return err
		}
		if q.SourceRevision == "" {
			return commonapi.ErrForbidden
		}
		return tx.Model(q).UpdateColumn("source_revision", q.SourceRevision).Error
	})
}

// GetByID 根据 ID 获取服务
func (r *QueryServiceRepository) GetByID(id uint) (*models.QueryService, error) {
	var service models.QueryService
	err := r.db.Where("id = ?", id).First(&service).Error
	if err != nil {
		return nil, commonrepo.WrapDBError(err)
	}
	return &service, nil
}

// GetByName 根据服务名称获取服务（用于 API 端点查询）
func (r *QueryServiceRepository) GetByName(serviceName string) (*models.QueryService, error) {
	var service models.QueryService
	err := r.db.Where("service_name = ?", serviceName).First(&service).Error
	if err != nil {
		return nil, commonrepo.WrapDBError(err)
	}
	return &service, nil
}

// GetByNameAndTenant 根据服务名称和租户 ID 获取服务
func (r *QueryServiceRepository) GetByNameAndTenant(serviceName string, tenantID uint) (*models.QueryService, error) {
	var service models.QueryService
	err := r.db.
		Where("service_name = ? AND tenant_id = ?", serviceName, tenantID).
		First(&service).Error
	if err != nil {
		return nil, commonrepo.WrapDBError(err)
	}
	return &service, nil
}

// List 列出租户下的所有查询服务
func (r *QueryServiceRepository) List(tenantID uint, offset int, limit int, filter models.QueryServiceListFilter) ([]models.QueryService, int64, error) {
	var services []models.QueryService
	var total int64

	query := ServiceScope(r.db, filter.Actor, tenantID, "query", false)
	if filter.Actor.Valid(tenantID) && filter.Actor.ManageApplications && filter.MetricSource == nil {
		managed := query.Model(&models.QueryService{}).Select("id")
		delegated := ApplicationServices(r.db, filter.Actor, "query")
		query = r.db.Where("tenant_id=? AND (id IN (?) OR id IN (?))", tenantID, managed, delegated).Select("*, id NOT IN (?) AS access_only", managed)
	}
	if filter.Search != "" {
		query = query.Where("(LOWER(title) LIKE LOWER(?) OR LOWER(service_name) LIKE LOWER(?))", "%"+filter.Search+"%", "%"+filter.Search+"%")
	}
	if source := filter.MetricSource; source != nil {
		sourceIDs := "data_config #>> '{source_snapshot,metric_source,implementation_id}' = ? AND data_config #>> '{source_snapshot,metric_source,revision_id}' = ?"
		if r.db.Dialector.Name() == "mysql" {
			sourceIDs = `data_config->>'$.source_snapshot.metric_source.implementation_id' = ? AND data_config->>'$.source_snapshot.metric_source.revision_id' = ?`
		}
		query = query.Where("config_type = ? AND "+sourceIDs, "analytical", strconv.FormatInt(source.ImplementationID, 10), strconv.FormatInt(source.RevisionID, 10))
	}
	if err := query.Model(&models.QueryService{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err := query.Offset(offset).Limit(limit).Order("created_at DESC, id DESC").Find(&services).Error; err != nil {
		return nil, 0, err
	}

	return services, total, nil
}

// ListByConfigType 根据配置类型列出租户下的查询服务
func (r *QueryServiceRepository) ListByConfigType(tenantID uint, configType string, offset int, limit int) ([]models.QueryService, int64, error) {
	var services []models.QueryService
	var total int64

	query := r.db.Where("tenant_id = ? AND config_type = ?", tenantID, configType)
	if err := query.Model(&models.QueryService{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err := query.Offset(offset).Limit(limit).Order("created_at DESC").Find(&services).Error; err != nil {
		return nil, 0, err
	}

	return services, total, nil
}

// Delete compares the tenant-scoped version before any deletion or trigger side effect.
func (r *QueryServiceRepository) Delete(ctx context.Context, id, tenantID uint, version int64) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var item models.QueryService
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND tenant_id = ?", id, tenantID).First(&item).Error; err != nil {
			return commonrepo.WrapDBError(err)
		}
		if a, scoped := ctx.Value(actorKey{}).(models.ServiceActor); scoped && !a.Owns(tenantID, item.OwnerMembershipID, item.CreatedBy) {
			return commonapi.ErrForbidden
		}
		if version <= 0 || item.Version != version {
			return commonapi.ErrConflict
		}
		if err := tx.Where("tenant_id=? AND query_service_id=?", tenantID, id).Delete(&models.QueryDraft{}).Error; err != nil {
			return err
		}
		return tx.Delete(&item).Error
	})
}

// CheckServiceNameUnique 检查服务名称是否唯一
func (r *QueryServiceRepository) CheckServiceNameUnique(serviceName string, tenantID uint, excludeID *uint) (bool, error) {
	var count int64
	query := r.db.Model(&models.QueryService{}).Where("service_name = ? AND tenant_id = ?", serviceName, tenantID)
	if excludeID != nil {
		query = query.Where("id != ?", *excludeID)
	}
	err := query.Count(&count).Error
	if err != nil {
		return false, err
	}
	return count == 0, nil
}

// GetServicesByEngine 获取特定引擎下的所有查询服务
func (r *QueryServiceRepository) GetServicesByEngine(engineID uint) ([]models.QueryService, error) {
	var services []models.QueryService
	err := r.db.Where("engine_id = ?", engineID).Find(&services).Error
	if err != nil {
		return nil, err
	}
	return services, nil
}

// GetPublicServices 获取所有公开访问的服务
func (r *QueryServiceRepository) GetPublicServices() ([]models.QueryService, error) {
	var services []models.QueryService
	err := r.db.Where("public_access = ? AND status = ?", true, "active").Find(&services).Error
	if err != nil {
		return nil, err
	}
	return services, nil
}

// CountByTenant 统计租户下的查询服务数量
func (r *QueryServiceRepository) CountByTenant(tenantID uint) (int64, error) {
	var count int64
	err := r.db.Model(&models.QueryService{}).Where("tenant_id = ?", tenantID).Count(&count).Error
	return count, err
}

// CountByEngine 统计引擎下的查询服务数量
func (r *QueryServiceRepository) CountByEngine(engineID uint) (int64, error) {
	var count int64
	err := r.db.Model(&models.QueryService{}).Where("engine_id = ?", engineID).Count(&count).Error
	return count, err
}

// ListLineagePublications is an owner-internal replay cursor, never a catalog API.
func (r *QueryServiceRepository) ListLineagePublications(ctx context.Context, afterID, upperID int64, limit int) ([]models.QueryService, error) {
	var rows []models.QueryService
	err := r.db.WithContext(ctx).Where("id > ? AND id <= ?", afterID, upperID).Order("id").Limit(limit).Find(&rows).Error
	return rows, err
}

// UpdateVersioned is the single management mutation path for the QueryService aggregate.
func (r *QueryServiceRepository) UpdateVersioned(ctx context.Context, id, tenantID uint, version int64, change func(*models.QueryService) error) (*models.QueryService, error) {
	return r.WithLockedQuery(ctx, id, tenantID, version, func(tx *gorm.DB, item *models.QueryService) error {
		if err := change(item); err != nil {
			return err
		}
		return PublishQuery(tx, item)
	})
}

func PublishQuery(tx *gorm.DB, item *models.QueryService) error {
	item.Version++
	return tx.Model(item).Select("*").Updates(item).Error
}

// WithLockedQuery serializes draft operations and publication with grants and management changes.
func (r *QueryServiceRepository) WithLockedQuery(ctx context.Context, id, tenantID uint, version int64, change func(*gorm.DB, *models.QueryService) error) (*models.QueryService, error) {
	var item models.QueryService
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND tenant_id = ?", id, tenantID).First(&item).Error; err != nil {
			return commonrepo.WrapDBError(err)
		}
		if a, scoped := ctx.Value(actorKey{}).(models.ServiceActor); scoped && !a.Owns(tenantID, item.OwnerMembershipID, item.CreatedBy) {
			ok, err := IsManager(tx, a, "query", id)
			if err != nil {
				return err
			}
			if !ok {
				return commonapi.ErrForbidden
			}
		}
		if version <= 0 || item.Version != version {
			return commonapi.ErrConflict
		}
		return change(tx, &item)
	})
	return &item, err
}

func (r *QueryServiceRepository) Draft(ctx context.Context, tenant, id uint) (*models.QueryDraftView, error) {
	return ReadDraft(r.db.WithContext(ctx), tenant, id)
}
func ReadDraft(tx *gorm.DB, tenant, id uint) (*models.QueryDraftView, error) {
	var row models.QueryDraft
	result := tx.Where("tenant_id=? AND query_service_id=?", tenant, id).Limit(1).Find(&row)
	if result.Error != nil || result.RowsAffected == 0 {
		return nil, result.Error
	}
	var view models.QueryDraftView
	decoder := json.NewDecoder(strings.NewReader(row.Payload))
	decoder.UseNumber()
	if err := decoder.Decode(&view); err != nil {
		return nil, err
	}
	view.Revision = row.Revision
	return &view, nil
}
