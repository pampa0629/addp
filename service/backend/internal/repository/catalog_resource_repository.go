package repository

import (
	"context"
	"fmt"

	"github.com/addp/common/infra/database"
	"github.com/addp/service/internal/models"
	"gorm.io/gorm"
)

type CatalogResourceRepository struct{ db *gorm.DB }

func NewCatalogResourceRepository(db *gorm.DB) *CatalogResourceRepository {
	return &CatalogResourceRepository{db: db}
}

func (r *CatalogResourceRepository) ListChanges(ctx context.Context, tenantID, afterSeq int64, limit int) ([]models.CatalogResourceChangeRow, error) {
	var rows []models.CatalogResourceChangeRow
	err := r.db.WithContext(ctx).Raw(`
		SELECT feed_seq, id, tenant_id, source_type, source_identity, operation, snapshot, observed_at
		FROM service.catalog_resource_changes
		WHERE tenant_id = ? AND feed_seq > ?
		ORDER BY feed_seq ASC
		LIMIT ?
	`, tenantID, afterSeq, limit).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list Service catalog resource changes: %w", err)
	}
	return rows, nil
}

func (r *CatalogResourceRepository) listQueryServices(ctx context.Context, tenantID int64, ids []int64) ([]models.QueryService, error) {
	var rows []models.QueryService
	if len(ids) == 0 {
		return rows, nil
	}
	if err := r.db.WithContext(ctx).Where("tenant_id = ? AND id IN ?", tenantID, ids).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("resolve Service catalog Query Services: %w", err)
	}
	return rows, nil
}

func (r *CatalogResourceRepository) LatestChangeVersions(ctx context.Context, tenantID int64, ids []int64) (map[int64]int64, error) {
	versions := make(map[int64]int64, len(ids))
	if len(ids) == 0 {
		return versions, nil
	}
	var rows []struct {
		SourceIdentity int64
		Version        int64
	}
	if err := r.db.WithContext(ctx).Raw(`
		SELECT source_identity, MAX(feed_seq) AS version
		FROM service.catalog_resource_changes
		WHERE tenant_id = ? AND source_type = ? AND source_identity IN ?
		GROUP BY source_identity
	`, tenantID, models.CatalogSourceTypeQueryService, ids).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("resolve Service catalog Query Service versions: %w", err)
	}
	for _, row := range rows {
		versions[row.SourceIdentity] = row.Version
	}
	return versions, nil
}

func (r *CatalogResourceRepository) ListQueryServicesWithVersions(ctx context.Context, tenantID int64, ids []int64) ([]models.QueryService, map[int64]int64, error) {
	var rows []models.QueryService
	var versions map[int64]int64
	err := database.ReadSnapshot(ctx, r.db, func(tx *gorm.DB) error {
		view := NewCatalogResourceRepository(tx)
		var err error
		rows, err = view.listQueryServices(ctx, tenantID, ids)
		if err != nil {
			return err
		}
		versions, err = view.LatestChangeVersions(ctx, tenantID, ids)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return rows, versions, nil
}
