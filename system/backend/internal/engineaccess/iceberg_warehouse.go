package engineaccess

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/icebergrest"
	"github.com/addp/system/internal/models"
	"gorm.io/gorm/clause"
)

type WarehouseGrantConflict struct{ Path string }

func (e *WarehouseGrantConflict) Error() string {
	return fmt.Sprintf("warehouse overlaps an active source grant at %s", e.Path)
}

// The catalog registration already holds the storage engine's write lock.
// Read the immutable rules and their current revocations in that transaction.
func (r *Repository) CheckWarehouseGrants(ctx context.Context, tenant uint, bound icebergrest.WarehouseBinding) error {
	now, err := r.wallClock(ctx)
	if err != nil {
		return err
	}
	var grants []sourceGrant
	err = r.db.WithContext(ctx).Table("system.engine_access_grants AS g").Select("g.catalog_path,g.node_recursive,g.file_composition,g.metadata_target,g.scope_boundary").
		Where("g.tenant_id = ? AND g.engine_id = ? AND g.granted_at <= ? AND (g.expires_at IS NULL OR g.expires_at > ?)", tenant, bound.StorageEngineID, now, now).
		Where("NOT EXISTS (SELECT 1 FROM system.engine_access_grant_revocations r WHERE r.request_id = g.request_id)").Find(&grants).Error
	if err != nil {
		return err
	}
	for i := range grants {
		if err := grants[i].checkWarehouse(bound); err != nil {
			return err
		}
	}
	return nil
}

func (g *sourceGrant) checkWarehouse(bound icebergrest.WarehouseBinding) error {
	var path plugin.EngineCatalogPath
	if err := json.Unmarshal(g.CatalogPath, &path); err != nil {
		return err
	}
	whole := len(g.ScopeBoundary) > 0
	if len(g.MetadataTarget) > 0 {
		var m authorizationfacts.MetadataBoundary
		if err := json.Unmarshal(g.MetadataTarget, &m); err != nil {
			return err
		}
		whole = m.Layout == "whole"
	}
	conflict := func(p plugin.EngineCatalogPath) bool {
		root := plugin.ObjectDirectoryPath(bound.StorageEngineID, bound.Bucket, bound.Prefix)
		if p.EngineID != bound.StorageEngineID {
			return false
		}
		bucket, key, _ := strings.Cut(p.StringPath(), "/")
		if bound.Contains(p.EngineID, bucket, key) {
			return true
		}
		if len(p.Segments) < len(root.Segments) && slices.Equal(p.Segments, root.Segments[:len(p.Segments)]) {
			return whole || (g.NodeRecursive != nil && (*g.NodeRecursive || len(root.Segments) == len(p.Segments)+1))
		}
		return false
	}
	if conflict(path) {
		return &WarehouseGrantConflict{path.StringPath()}
	}
	if len(g.FileComposition) > 0 {
		var file authorizationfacts.FileCompositionBoundary
		if err := json.Unmarshal(g.FileComposition, &file); err != nil {
			return err
		}
		for _, ref := range file.Refs {
			if conflict(ref.Target) {
				return &WarehouseGrantConflict{ref.Target.StringPath()}
			}
		}
	}
	return nil
}

// Object grant issuance holds a shared storage-engine lock through commit, so
// a competing warehouse claim either observes this grant or wins first.
func (r *Repository) checkObjectWarehouse(ctx context.Context, grant *sourceGrant) error {
	var p plugin.EngineCatalogPath
	if err := json.Unmarshal(grant.CatalogPath, &p); err != nil {
		return err
	}
	if len(p.Segments) == 0 || p.Segments[0].Term != plugin.EngineCatalogTermService {
		return nil
	}
	if len(p.Segments) > 1 && p.Segments[1].Term != plugin.EngineCatalogTermBucket {
		return nil
	}
	var storage models.Engine
	if err := r.db.WithContext(ctx).Table("system.engines").Select("id", "engine_type").Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ? AND tenant_id = ?", grant.EngineID, grant.TenantID).Take(&storage).Error; err != nil {
		return err
	}
	if !icebergrest.SupportsStorage(storage.EngineType) {
		return nil
	}
	reader := r
	if r.db.Dialector.Name() == "mysql" {
		// The Grant transaction may already have a repeatable-read snapshot
		// from before it acquired the storage lock. Read committed claims.
		reader = NewRepository(r.db.Clauses(clause.Locking{Strength: "SHARE"}))
	}
	catalogs, err := reader.WarehouseBindings(ctx, uint(grant.TenantID), uint(grant.EngineID))
	if err != nil {
		return err
	}
	for _, b := range catalogs {
		if err := grant.checkWarehouse(b); err != nil {
			return fmt.Errorf("%w: %w", commonapi.ErrConflict, err)
		}
	}
	return nil
}

// WarehouseBindings projects only the physical regions owned by non-deleted catalogs.
func (r *Repository) WarehouseBindings(ctx context.Context, tenant, storage uint) ([]icebergrest.WarehouseBinding, error) {
	var catalogs []models.Engine
	if err := r.db.WithContext(ctx).Table("system.engines").Select("connection_info").Where("tenant_id = ? AND engine_type = ? AND lifecycle_state <> ?", tenant, icebergrest.Type, models.EngineLifecycleDeleted).Find(&catalogs).Error; err != nil {
		return nil, err
	}
	var result []icebergrest.WarehouseBinding
	for _, row := range catalogs {
		b, err := icebergrest.Binding(plugin.ConnectionInfo(row.ConnectionInfo))
		if err != nil {
			return nil, err
		}
		if b.StorageEngineID == storage {
			result = append(result, b)
		}
	}
	return result, nil
}
