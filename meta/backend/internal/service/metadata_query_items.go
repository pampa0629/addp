package service

import (
	"context"
	"errors"
	"fmt"
	commonapi "github.com/addp/common/api"
	commonjson "github.com/addp/common/jsonmap"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"slices"
	"strings"

	"github.com/addp/common/dataprotection"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/meta/internal/metaquery"
	"github.com/addp/meta/internal/models"
	"gorm.io/gorm"
)

func (s *MetadataQueryService) GetDataItemSecurityFacts(tenantID uint, fingerprint string) (*dataprotection.DataItemSecurityFacts, error) {
	if tenantID == 0 || fingerprint == "" {
		return nil, fmt.Errorf("DataItem security facts identity is required")
	}
	var item models.MetaItem
	if err := s.db.Where("tenant_id = ? AND fingerprint = ? AND deleted_at IS NULL", tenantID, fingerprint).First(&item).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gorm.ErrRecordNotFound
		}
		return nil, err
	}
	fields, err := metaquery.FieldsFromMetaItem(item)
	if err != nil {
		return nil, err
	}
	if commonjson.String(item.Attributes, "item", "format") == "iceberg" {
		if err := dataprotection.RequireIcebergTable(fields, commonjson.String(item.Attributes, "type_info.table.native", "table_uuid")); err != nil {
			return nil, fmt.Errorf("DataItem security facts unavailable: %w", err)
		}
	}
	hash := ""
	if len(fields) > 0 {
		hash, err = dataprotection.TableSchemaSnapshotHash(fields)
		if err != nil {
			return nil, fmt.Errorf("DataItem security facts unavailable: %w", err)
		}
	}
	observedAt := item.CreatedAt.UTC()
	if item.ScannedAt != nil {
		observedAt = item.ScannedAt.UTC()
	}
	facts := &dataprotection.DataItemSecurityFacts{
		SchemaVersion:   dataprotection.DataItemSecurityFactsSchemaV1,
		ItemFingerprint: item.Fingerprint, ItemType: item.ItemType,
		Fields: fields, SourceSnapshotHash: hash, ObservedAt: observedAt,
	}
	if err := facts.Validate(); err != nil {
		return nil, fmt.Errorf("invalid DataItem security facts: %w", err)
	}
	return facts, nil
}

func (s *MetadataQueryService) ListItemsByEngine(engineID, tenantID uint) ([]models.MetaItemLite, error) {
	var items []models.MetaItem

	var nodeIDs []uint
	err := s.db.Model(&models.MetaNode{}).
		Where("tenant_id = ? AND engine_id = ? AND deleted_at IS NULL", tenantID, engineID).
		Pluck("id", &nodeIDs).Error
	if err != nil {
		return nil, err
	}

	if len(nodeIDs) == 0 {
		return []models.MetaItemLite{}, nil
	}

	err = s.db.Select("*").
		Where("tenant_id = ? AND node_id IN (?) AND deleted_at IS NULL", tenantID, nodeIDs).
		Order("name").
		Find(&items).Error
	if err != nil {
		return nil, err
	}

	result := make([]models.MetaItemLite, len(items))
	for i, item := range items {
		result[i] = metaquery.ToMetaItemLite(item)
	}
	return result, nil
}

func (s *MetadataQueryService) ListItemsByBranch(engineID, tenantID uint, branch string) ([]models.MetaItemLite, error) {
	rootIDs := s.db.Model(&models.MetaNode{}).Select("id").
		Where("tenant_id = ? AND engine_id = ? AND parent_node_id IS NULL AND full_name = ? AND node_type IN ? AND deleted_at IS NULL",
			tenantID, engineID, "", []string{plugin.EngineCatalogTermServer, plugin.EngineCatalogTermService, plugin.EngineCatalogTermRoot})
	var node models.MetaNode
	err := s.db.Where("tenant_id = ? AND engine_id = ? AND name = ? AND parent_node_id IN (?) AND deleted_at IS NULL",
		tenantID, engineID, branch, rootIDs).First(&node).Error
	if err != nil {
		return nil, err
	}

	var items []models.MetaItem
	err = s.db.Select("*").
		Where("tenant_id = ? AND engine_id = ? AND node_id = ? AND deleted_at IS NULL", tenantID, engineID, node.ID).
		Order("name").
		Find(&items).Error
	if err != nil {
		return nil, err
	}

	result := make([]models.MetaItemLite, len(items))
	for i, item := range items {
		result[i] = metaquery.ToMetaItemLite(item)
	}
	return result, nil
}

func (s *MetadataQueryService) GetItemByCatalogPath(tenantID, engineID uint, catalogPath string) (*models.MetaItemLite, error) {
	var item models.MetaItem

	var lastErr error
	for _, candidate := range catalogPathCandidates(catalogPath) {
		err := s.db.Where("tenant_id = ? AND engine_id = ? AND deleted_at IS NULL", tenantID, engineID).
			Where("full_name = ?", candidate).
			First(&item).Error
		if err == nil {
			result := metaquery.ToMetaItemLite(item)
			return &result, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("query metadata item: %w", err)
		}
		lastErr = err
	}

	if lastErr != nil {
		return nil, fmt.Errorf("item not found: %w", lastErr)
	}
	return nil, fmt.Errorf("item not found")
}

func (s *MetadataQueryService) GetNodeItems(tenantID, nodeID uint) ([]models.MetaItemLite, error) {
	var items []models.MetaItem

	var parentNode models.MetaNode
	if err := s.db.Where("tenant_id = ? AND id = ? AND deleted_at IS NULL", tenantID, nodeID).First(&parentNode).Error; err != nil {
		return nil, fmt.Errorf("parent node not found: %w", err)
	}

	if err := s.db.Where("tenant_id = ? AND node_id = ? AND deleted_at IS NULL", tenantID, nodeID).
		Order("name").
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("failed to query node items: %w", err)
	}

	result := make([]models.MetaItemLite, len(items))
	for i, item := range items {
		result[i] = metaquery.ToMetaItemLite(item)
	}

	return result, nil
}

func (s *MetadataQueryService) GetItemsForNodes(tenantID uint, nodeIDs []uint) ([]models.MetaItemLite, error) {
	if len(nodeIDs) == 0 {
		return []models.MetaItemLite{}, nil
	}

	var items []models.MetaItem
	if err := s.db.Where("tenant_id = ? AND node_id IN ? AND deleted_at IS NULL", tenantID, nodeIDs).
		Order("name").
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("failed to query node items: %w", err)
	}

	result := make([]models.MetaItemLite, len(items))
	for i, item := range items {
		result[i] = metaquery.ToMetaItemLite(item)
	}
	return result, nil
}

func (s *MetadataQueryService) GetItemByID(tenantID, itemID uint) (*models.MetaItemLite, error) {
	var item models.MetaItem

	if err := s.db.Where("tenant_id = ? AND id = ? AND deleted_at IS NULL", tenantID, itemID).First(&item).Error; err != nil {
		return nil, fmt.Errorf("item not found: %w", err)
	}

	result := metaquery.ToMetaItemLite(item)
	return &result, nil
}

// GetItemsByIDs loads a bounded batch of item identities in one snapshot.
// Visibility is applied by the handler after this query, using the same
// current-user projection as the single-item endpoint.
func (s *MetadataQueryService) GetItemsByIDs(tenantID uint, itemIDs []uint) ([]models.MetaItemLite, error) {
	if len(itemIDs) == 0 {
		return []models.MetaItemLite{}, nil
	}
	var items []models.MetaItem
	if err := s.db.Where("tenant_id = ? AND id IN ? AND deleted_at IS NULL", tenantID, itemIDs).
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("failed to query metadata items: %w", err)
	}
	result := make([]models.MetaItemLite, len(items))
	for i, item := range items {
		result[i] = metaquery.ToMetaItemLite(item)
	}
	return result, nil
}

func (s *MetadataQueryService) GetItemAncestors(tenantID, itemID uint) (*models.MetaItemAncestorsResponse, error) {
	var item models.MetaItem
	if err := s.db.Where("tenant_id = ? AND id = ? AND deleted_at IS NULL", tenantID, itemID).First(&item).Error; err != nil {
		return nil, fmt.Errorf("item not found: %w", err)
	}

	var parent models.MetaNode
	if err := s.db.Where("tenant_id = ? AND id = ? AND engine_id = ? AND deleted_at IS NULL", tenantID, item.NodeID, item.EngineID).First(&parent).Error; err != nil {
		return nil, fmt.Errorf("item parent node not found: %w", err)
	}

	nodes, err := s.nodeAncestorChain(tenantID, parent)
	if err != nil {
		return nil, err
	}
	ancestors := make([]models.MetaNodeLite, len(nodes))
	for i, node := range nodes {
		ancestors[i] = metaquery.ToMetaNodeLite(node)
	}

	if err := s.populateMetaNodeStatistics(tenantID, ancestors); err != nil {
		return nil, err
	}

	return &models.MetaItemAncestorsResponse{
		Item:      metaquery.ToMetaItemLite(item),
		Ancestors: ancestors,
	}, nil
}

// ResolveProtectionItem obtains the name and fingerprint from the exact Meta
// record. The caller supplies a locator to verify, never an identity to persist.
func (s *MetadataQueryService) ResolveProtectionItem(ctx context.Context, tenantID uint, raw string) (*dataprotection.SelectedItemIdentity, error) {
	loc, err := resourcetree.ParseURI(raw)
	if err != nil || tenantID == 0 || loc.EngineID == 0 || loc.ItemID == nil || loc.NodeID != nil || len(loc.Path) == 0 || resourcetree.IsRootResourceType(loc.Type) {
		return nil, commonapi.ErrBadRequest
	}
	var item models.MetaItem
	err = s.db.WithContext(ctx).Select("id", "tenant_id", "engine_id", "node_id", "item_type", "name", "full_name", "fingerprint").
		Where("tenant_id = ? AND engine_id = ? AND id = ? AND deleted_at IS NULL", tenantID, loc.EngineID, *loc.ItemID).First(&item).Error
	if err != nil {
		return nil, err
	}
	if string(loc.Type) != item.ItemType || item.Fingerprint != commonModels.GenerateItemFingerprint(item.EngineID, item.FullName) {
		return nil, gorm.ErrRecordNotFound
	}
	switch loc.Type {
	case resourcetree.TypeObject, resourcetree.TypeFile:
		if !slices.Equal(strings.Split(item.FullName, "/"), loc.Path) {
			return nil, gorm.ErrRecordNotFound
		}
	default:
		var parent models.MetaNode
		if err = s.db.WithContext(ctx).Where("tenant_id = ? AND engine_id = ? AND id = ? AND deleted_at IS NULL", tenantID, item.EngineID, item.NodeID).First(&parent).Error; err != nil {
			return nil, err
		}
		nodes, err := s.nodeAncestorChain(tenantID, parent)
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(nodes)+1)
		for _, node := range nodes {
			if node.FullName != "" {
				names = append(names, node.Name)
			}
		}
		names = append(names, item.Name)
		if !slices.Equal(names, loc.Path) {
			return nil, gorm.ErrRecordNotFound
		}
	}
	return &dataprotection.SelectedItemIdentity{TenantID: tenantID, EngineID: item.EngineID, ItemID: item.ID, ItemType: item.ItemType, FullName: item.FullName, Fingerprint: item.Fingerprint}, nil
}
