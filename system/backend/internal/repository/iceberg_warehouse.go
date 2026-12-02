package repository

import (
	"context"
	"fmt"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/icebergrest"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type WarehouseOverlap struct{ Catalog, Bucket, Prefix string }

func (e *WarehouseOverlap) Error() string {
	return fmt.Sprintf("warehouse overlaps %s at %s/%s", e.Catalog, e.Bucket, e.Prefix)
}

// The selected storage engine serializes all claims on that store. Keeping
// the check and catalog insert/update in one transaction covers concurrent
// registrations of distinct, overlapping prefixes on PostgreSQL and MySQL.
func (r *EngineRepository) saveCatalogBinding(engine *models.Engine, save func(*gorm.DB) error) error {
	if engine.EngineType != icebergrest.Type || engine.LifecycleState == models.EngineLifecycleDeleted {
		return save(r.db)
	}
	if engine.TenantID == nil || *engine.TenantID == 0 || engine.IsBuiltin {
		return commonapi.ErrForbidden
	}
	binding, err := icebergrest.Binding(plugin.ConnectionInfo(engine.ConnectionInfo))
	if err != nil {
		return err
	}
	return r.db.Transaction(func(tx *gorm.DB) error {
		var storage models.Engine
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND tenant_id = ? AND is_builtin = ? AND lifecycle_state = ? AND engine_type IN ?", binding.StorageEngineID, *engine.TenantID, false, models.EngineLifecycleActive, []string{"minio", "s3", "rustfs"}).Take(&storage).Error; err != nil {
			return err
		}
		if bucket, _ := storage.ConnectionInfo["bucket"].(string); bucket != "" && bucket != binding.Bucket {
			return commonapi.ErrForbidden
		}
		var catalogs []models.Engine
		q := tx.Select("id", "name", "connection_info").Where("tenant_id = ? AND engine_type = ? AND lifecycle_state <> ?", *engine.TenantID, icebergrest.Type, models.EngineLifecycleDeleted)
		if engine.ID != 0 {
			q = q.Where("id <> ?", engine.ID)
		}
		if err := q.Find(&catalogs).Error; err != nil {
			return err
		}
		for _, catalog := range catalogs {
			other, err := icebergrest.Binding(plugin.ConnectionInfo(catalog.ConnectionInfo))
			if err != nil {
				return err
			}
			if binding.Overlaps(other) {
				return &WarehouseOverlap{catalog.Name, other.Bucket, other.Prefix}
			}
		}
		if err := engineaccess.NewRepository(tx).CheckWarehouseGrants(tx.Statement.Context, *engine.TenantID, binding); err != nil {
			return err
		}
		return save(tx)
	})
}

func (r *EngineRepository) PopulateCatalogWarehouses(ctx context.Context, e *models.Engine) error {
	if !icebergrest.SupportsStorage(e.EngineType) || e.TenantID == nil {
		return nil
	}
	bounds, err := engineaccess.NewRepository(r.db).WarehouseBindings(ctx, *e.TenantID, e.ID)
	e.CatalogWarehouses = bounds
	return err
}
