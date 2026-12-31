package service

import (
	"context"
	"errors"
	"fmt"
	"gorm.io/gorm"

	commonJSON "github.com/addp/common/jsonmap"
	"github.com/addp/meta/internal/metaquery"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/repository"
)

func (s *MetadataQueryService) GetMetadataTree(ctx context.Context, tenantID, engineID uint) (*models.MetadataTreeResponse, error) {
	return s.getMetadataTree(ctx, tenantID, engineID, true)
}

// GetMetadataTreeForVisibility returns the metadata facts required to build and
// authorize a resource tree for an ordinary user. Visibility filtering derives
// item counts and child state from the current authorization result, so source
// node statistics are redundant for this path. Avoiding the aggregate scans
// keeps the response contract intact while removing two queries that otherwise
// walk every node on every lazy expansion.
func (s *MetadataQueryService) GetMetadataTreeForVisibility(ctx context.Context, tenantID, engineID uint) (*models.MetadataTreeResponse, error) {
	return s.getMetadataTree(ctx, tenantID, engineID, false)
}

func (s *MetadataQueryService) getMetadataTree(ctx context.Context, tenantID, engineID uint, includeStatistics bool) (*models.MetadataTreeResponse, error) {
	db := s.db.WithContext(ctx)
	scoped := NewMetadataQueryService(db)
	nodeSelect := "*"
	itemSelect := "*"
	if !includeStatistics {
		// Tree visibility only needs identity, path and whole-scope layout. Keep
		// provider-owned catalog identity so a canonical ResourceLocator can be
		// reconstructed, then project the JSONB to that identity below.
		nodeSelect = "id, tenant_id, engine_id, parent_node_id, node_type, name, depth, path, full_name, attributes"
		itemSelect = "id, tenant_id, engine_id, node_id, item_type, name, full_name, fingerprint, attributes"
	}
	var topNodes []models.MetaNode
	if err := db.Select(nodeSelect).Where("tenant_id = ? AND engine_id = ? AND parent_node_id IS NULL AND full_name = '' AND deleted_at IS NULL", tenantID, engineID).
		Find(&topNodes).Error; err != nil {
		return nil, fmt.Errorf("failed to query top nodes: %w", err)
	}

	var childNodes []models.MetaNode
	if err := db.Select(nodeSelect).Where("tenant_id = ? AND engine_id = ? AND parent_node_id IS NOT NULL AND deleted_at IS NULL", tenantID, engineID).
		Find(&childNodes).Error; err != nil {
		return nil, fmt.Errorf("failed to query child nodes: %w", err)
	}

	var items []models.MetaItem
	if err := db.Select(itemSelect).Where("tenant_id = ? AND engine_id = ? AND deleted_at IS NULL AND node_id IN (SELECT id FROM meta.meta_node WHERE tenant_id = ? AND engine_id = ? AND deleted_at IS NULL)",
		tenantID, engineID, tenantID, engineID).
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("failed to query items: %w", err)
	}

	topNodesLite := make([]models.MetaNodeLite, len(topNodes))
	for i, node := range topNodes {
		topNodesLite[i] = metaquery.ToMetaNodeLite(node)
		if !includeStatistics {
			topNodesLite[i].Attributes = providerCatalogIdentityAttributes(node.Attributes)
		}
	}

	childNodesLite := make([]models.MetaNodeLite, len(childNodes))
	for i, node := range childNodes {
		childNodesLite[i] = metaquery.ToMetaNodeLite(node)
		if !includeStatistics {
			childNodesLite[i].Attributes = providerCatalogIdentityAttributes(node.Attributes)
		}
	}
	if includeStatistics {
		if err := scoped.populateMetaNodeStatistics(tenantID, topNodesLite); err != nil {
			return nil, err
		}
		if err := scoped.populateMetaNodeStatistics(tenantID, childNodesLite); err != nil {
			return nil, err
		}
	}

	itemsLite := make([]models.MetaItemLite, len(items))
	for i, item := range items {
		itemsLite[i] = metaquery.ToMetaItemLite(item)
	}

	return &models.MetadataTreeResponse{
		TopNodes:   topNodesLite,
		ChildNodes: childNodesLite,
		Items:      itemsLite,
	}, nil
}

// providerCatalogIdentityAttributes keeps the provider-owned path required to
// build canonical locators while excluding unrelated source metadata from the
// ordinary-user resource tree projection.
func providerCatalogIdentityAttributes(attrs models.JSONMap) map[string]interface{} {
	storage := commonJSON.Section(map[string]interface{}(attrs), "storage")
	if storage == nil {
		return nil
	}
	path, ok := storage["catalog_path"]
	if !ok || path == nil {
		return nil
	}
	return map[string]interface{}{
		"storage": map[string]interface{}{"catalog_path": path},
	}
}

func (s *MetadataQueryService) GetNodeByCatalogPath(tenantID, engineID uint, catalogPath string) (*models.MetaNodeLite, error) {
	var node models.MetaNode

	for _, candidate := range catalogPathCandidates(catalogPath) {
		err := s.db.Where("tenant_id = ? AND engine_id = ? AND full_name = ? AND deleted_at IS NULL", tenantID, engineID, candidate).
			First(&node).Error
		if err == nil {
			result := []models.MetaNodeLite{metaquery.ToMetaNodeLite(node)}
			if err := s.populateMetaNodeStatistics(tenantID, result); err != nil {
				return nil, err
			}
			return &result[0], nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}

	trimmed := normalizeCatalogPath(catalogPath)
	if trimmed != "" {
		err := s.db.Where("tenant_id = ? AND engine_id = ? AND name = ? AND parent_node_id IS NULL AND deleted_at IS NULL", tenantID, engineID, trimmed).
			First(&node).Error
		if err == nil {
			result := []models.MetaNodeLite{metaquery.ToMetaNodeLite(node)}
			if err := s.populateMetaNodeStatistics(tenantID, result); err != nil {
				return nil, err
			}
			return &result[0], nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}

	return nil, gorm.ErrRecordNotFound
}

func (s *MetadataQueryService) GetNodeChildren(tenantID, nodeID uint) ([]models.MetaNodeLite, error) {
	var nodes []models.MetaNode

	var parentNode models.MetaNode
	if err := s.db.Where("tenant_id = ? AND id = ? AND deleted_at IS NULL", tenantID, nodeID).First(&parentNode).Error; err != nil {
		return nil, fmt.Errorf("parent node not found: %w", err)
	}

	if err := s.db.Where("tenant_id = ? AND engine_id = ? AND parent_node_id = ? AND deleted_at IS NULL", tenantID, parentNode.EngineID, nodeID).
		Order("name").
		Find(&nodes).Error; err != nil {
		return nil, fmt.Errorf("failed to query child nodes: %w", err)
	}

	result := make([]models.MetaNodeLite, len(nodes))
	for i, node := range nodes {
		result[i] = metaquery.ToMetaNodeLite(node)
	}
	if err := s.populateMetaNodeStatistics(tenantID, result); err != nil {
		return nil, err
	}

	return result, nil
}

func (s *MetadataQueryService) GetMetaNodeByID(tenantID, nodeID uint) (*models.MetaNodeLite, error) {
	var node models.MetaNode

	if err := s.db.Where("tenant_id = ? AND id = ? AND deleted_at IS NULL", tenantID, nodeID).First(&node).Error; err != nil {
		return nil, fmt.Errorf("node not found: %w", err)
	}

	result := []models.MetaNodeLite{metaquery.ToMetaNodeLite(node)}
	if err := s.populateMetaNodeStatistics(tenantID, result); err != nil {
		return nil, err
	}
	return &result[0], nil
}

func (s *MetadataQueryService) GetNodeAncestors(tenantID, nodeID uint) ([]models.MetaNodeLite, error) {
	var target models.MetaNode
	if err := s.db.Where("tenant_id = ? AND id = ? AND deleted_at IS NULL", tenantID, nodeID).First(&target).Error; err != nil {
		return nil, fmt.Errorf("node not found: %w", err)
	}

	nodes, err := s.nodeAncestorChain(tenantID, target)
	if err != nil {
		return nil, err
	}
	result := make([]models.MetaNodeLite, len(nodes))
	for i, node := range nodes {
		result[i] = metaquery.ToMetaNodeLite(node)
	}
	if err := s.populateMetaNodeStatistics(tenantID, result); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *MetadataQueryService) populateMetaNodeStatistics(tenantID uint, nodes []models.MetaNodeLite) error {
	if len(nodes) == 0 {
		return nil
	}
	engineID := nodes[0].EngineID
	nodeIDs := make([]uint, len(nodes))
	for i := range nodes {
		if nodes[i].EngineID != engineID || nodes[i].TenantID != tenantID {
			return fmt.Errorf("node statistics require one tenant and engine scope")
		}
		nodeIDs[i] = nodes[i].ID
	}
	stats, err := repository.QueryNodeStatistics(s.db, tenantID, engineID, nodeIDs)
	if err != nil {
		return fmt.Errorf("failed to query node statistics: %w", err)
	}
	byID := make(map[uint]repository.NodeStatistics, len(stats))
	for _, stat := range stats {
		byID[stat.NodeID] = stat
	}
	for i := range nodes {
		stat := byID[nodes[i].ID]
		nodes[i].ItemCount = stat.ItemCount
		nodes[i].TotalSizeBytes = stat.TotalSizeBytes
		nodes[i].HasChildren = stat.HasChildren
	}
	return nil
}

func (s *MetadataQueryService) nodeAncestorChain(tenantID uint, target models.MetaNode) ([]models.MetaNode, error) {
	reversed := []models.MetaNode{target}
	seen := map[uint]bool{target.ID: true}
	current := target

	for current.ParentNodeID != nil {
		parentID := *current.ParentNodeID
		if seen[parentID] {
			return nil, fmt.Errorf("node ancestor cycle detected at node %d", parentID)
		}

		var parent models.MetaNode
		if err := s.db.Where("tenant_id = ? AND id = ? AND engine_id = ? AND deleted_at IS NULL", tenantID, parentID, target.EngineID).First(&parent).Error; err != nil {
			return nil, fmt.Errorf("node ancestor missing for node %d: %w", current.ID, err)
		}
		reversed = append(reversed, parent)
		seen[parent.ID] = true
		current = parent
	}

	chain := make([]models.MetaNode, len(reversed))
	for i := range reversed {
		chain[i] = reversed[len(reversed)-1-i]
	}
	return chain, nil
}
