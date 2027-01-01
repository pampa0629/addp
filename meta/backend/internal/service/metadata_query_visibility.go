package service

import (
	"context"
	"database/sql"
	"errors"
	metaErrors "github.com/addp/meta/internal/errors"

	"gorm.io/gorm"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/resourcetree"
	"github.com/addp/meta/internal/metaquery"
	"github.com/addp/meta/internal/models"
)

// FilterMetadataItems projects a complete candidate list before the API returns it.
// It uses owner-stored parent identities, never splits a display path into a target.
func (s *ResourceTreeService) FilterMetadataItems(ctx context.Context, tenantID uint, items []models.MetaItemLite) ([]models.MetaItemLite, error) {
	check, userQuery := metadataVisibility(ctx)
	if !userQuery {
		return items, nil
	}
	if s == nil || s.engineService == nil || s.metadataQueryService == nil || check == nil {
		return nil, commonapi.ErrForbidden
	}
	byEngine := map[uint][]models.MetaItemLite{}
	for _, item := range items {
		if item.TenantID != tenantID {
			return nil, commonapi.ErrForbidden
		}
		byEngine[item.EngineID] = append(byEngine[item.EngineID], item)
	}
	projected := map[uint]models.MetaItemLite{}
	for engineID, candidates := range byEngine {
		engine, err := s.getEngine(engineID, tenantID)
		if err != nil {
			return nil, err
		}
		_ = engine // getEngine above establishes the exact Tenant owner.
		targets := []plugin.EngineCatalogPath{}
		keys := map[uint]string{}
		seen := map[string]bool{}
		ids := make([]uint, 0, len(candidates))
		for _, candidate := range candidates {
			ids = append(ids, candidate.ID)
		}
		targetsByID, err := s.metadataItemVisibilityTargets(ctx, tenantID, engineID, ids)
		if err != nil {
			return nil, err
		}
		for _, candidate := range candidates {
			target, ok := targetsByID[candidate.ID]
			if !ok {
				continue
			}
			key, err := authorization.EncodeSharingTarget(target)
			if err != nil {
				return nil, commonapi.ErrForbidden
			}
			keys[candidate.ID] = string(key)
			if !seen[string(key)] {
				targets = append(targets, target)
				seen[string(key)] = true
			}
		}
		visibility, err := observeMetadataVisibility(ctx, targets, check)
		if err != nil {
			return nil, err
		}
		for _, item := range candidates {
			if key, ok := keys[item.ID]; ok && visibility[key] {
				safe := metaquery.MetadataOnlyItem(item)
				// Project only the typed identity that was just authorized. A
				// flattened file path cannot distinguish Git refs. Never copy
				// the original storage map, even for a visible document.
				target := targetsByID[item.ID]
				if resourcetree.CatalogPathHasProviderSpecificSegments(target) {
					if item.ItemType != "file" || item.FullName != target.StoragePath() {
						continue
					}
					safe.Attributes["storage"] = map[string]any{"catalog_path": target}
				}
				projected[item.ID] = safe
			}
		}
	}
	result := make([]models.MetaItemLite, 0, len(items))
	for _, item := range items {
		if safe, ok := projected[item.ID]; ok {
			result = append(result, safe)
		}
	}
	return result, nil
}

// FilterMetadataNodes keeps only navigation nodes with visible descendants.
// Counts come from the same filtered tree, not from raw subtree aggregates.
func (s *ResourceTreeService) FilterMetadataNodes(ctx context.Context, tenantID uint, nodes []models.MetaNodeLite) ([]models.MetaNodeLite, error) {
	if _, userQuery := metadataVisibility(ctx); !userQuery {
		return nodes, nil
	}
	if s == nil || s.engineService == nil {
		return nil, commonapi.ErrForbidden
	}
	indexes := map[uint]map[uint]*resourcetree.TreeNode{}
	result := make([]models.MetaNodeLite, 0, len(nodes))
	for _, node := range nodes {
		if node.TenantID != tenantID {
			return nil, commonapi.ErrForbidden
		}
		if _, checked := indexes[node.EngineID]; !checked {
			tree, err := s.GetTree(ctx, tenantID, node.EngineID, -1)
			if errors.Is(err, metaErrors.ErrNodeNotFound) {
				indexes[node.EngineID] = map[uint]*resourcetree.TreeNode{}
				continue
			}
			if err != nil {
				return nil, err
			}
			indexes[node.EngineID], _ = metadataTreeIdentityIndex(tree)
		}
		if visible, ok := indexes[node.EngineID][node.ID]; ok {
			count, _ := visible.Metadata["item_count"].(int)
			result = append(result, metaquery.MetadataOnlyNode(node, count, visible.HasChildren))
		}
	}
	return result, nil
}

func (s *ResourceTreeService) FilterMetadataTree(ctx context.Context, tenantID, engineID uint, tree *models.MetadataTreeResponse) (*models.MetadataTreeResponse, error) {
	check, userQuery := metadataVisibility(ctx)
	if !userQuery {
		return tree, nil
	}
	if s == nil || s.engineService == nil || tree == nil {
		return nil, commonapi.ErrForbidden
	}
	engine, err := s.getEngine(engineID, tenantID)
	if err != nil {
		return nil, err
	}
	built, err := s.treeBuilder.BuildFromMetadataTree(engine, commonMetadataTree(tree))
	if err != nil {
		return nil, err
	}
	visible, err := s.filterMetadataTree(ctx, built, tenantID, engineID, check)
	if err != nil {
		return nil, err
	}
	nodes, items := metadataTreeIdentityIndex(visible)
	safeNodes := func(input []models.MetaNodeLite) []models.MetaNodeLite {
		output := make([]models.MetaNodeLite, 0, len(input))
		for _, node := range input {
			if safe, ok := nodes[node.ID]; ok {
				count, _ := safe.Metadata["item_count"].(int)
				output = append(output, metaquery.MetadataOnlyNode(node, count, safe.HasChildren))
			}
		}
		return output
	}
	result := &models.MetadataTreeResponse{TopNodes: safeNodes(tree.TopNodes), ChildNodes: safeNodes(tree.ChildNodes), Items: []models.MetaItemLite{}}
	for _, item := range tree.Items {
		if items[item.ID] {
			result.Items = append(result.Items, metaquery.MetadataOnlyItem(item))
		}
	}
	return result, nil
}

func metadataTreeIdentityIndex(root *resourcetree.TreeNode) (map[uint]*resourcetree.TreeNode, map[uint]bool) {
	nodes := map[uint]*resourcetree.TreeNode{}
	items := map[uint]bool{}
	var walk func(*resourcetree.TreeNode)
	walk = func(node *resourcetree.TreeNode) {
		if node == nil {
			return
		}
		loc, err := resourcetree.ParseURI(node.Locator)
		if err != nil {
			return
		}
		if loc.ItemID != nil {
			items[*loc.ItemID] = true
		} else if loc.NodeID != nil {
			nodes[*loc.NodeID] = node
		}
		for _, child := range node.Children {
			walk(child)
		}
	}
	walk(root)
	return nodes, items
}

// CountVisibleMetadataItems counts the same authorized identity set as item queries.
// Source row counts, samples and attributes are not needed for this count.
func (s *ResourceTreeService) CountVisibleMetadataItems(ctx context.Context, tenantID uint) (int64, error) {
	if s == nil || s.metadataQueryService == nil {
		return 0, commonapi.ErrForbidden
	}
	if _, userQuery := metadataVisibility(ctx); !userQuery {
		return s.metadataQueryService.CountItems(tenantID)
	}
	var items []models.MetaItem
	err := s.metadataQueryService.db.WithContext(ctx).Select("id", "tenant_id", "engine_id", "node_id", "item_type", "name", "full_name", "fingerprint").Where("tenant_id = ? AND deleted_at IS NULL", tenantID).Find(&items).Error
	if err != nil {
		return 0, err
	}
	candidates := make([]models.MetaItemLite, len(items))
	for i, item := range items {
		candidates[i] = metaquery.ToMetaItemLite(item)
	}
	visible, err := s.FilterMetadataItems(ctx, tenantID, candidates)
	if err != nil {
		return 0, err
	}
	return int64(len(visible)), nil
}

// FilterMetadataEngineStats preserves engine selection facts while recomputing
// scan counts from visible branches only. It never changes stored scan statistics.
func (s *ResourceTreeService) FilterMetadataEngineStats(ctx context.Context, tenantID uint, engines []*models.ResourceWithStats) ([]*models.ResourceWithStats, error) {
	if _, userQuery := metadataVisibility(ctx); !userQuery {
		return engines, nil
	}
	if s == nil || s.metadataQueryService == nil {
		return nil, commonapi.ErrForbidden
	}
	result := make([]*models.ResourceWithStats, 0, len(engines))
	for _, engine := range engines {
		if engine == nil {
			continue
		}
		// The engine list is also used as the first step of the resource picker.
		// Keep non-PostgreSQL engines selectable without building their complete
		// visibility tree here. Their resource-tree endpoints still apply the
		// same user visibility check before returning nodes or items. Returning a
		// zeroed summary avoids exposing raw counts and prevents an unrelated
		// catalog shape from making the complete engine list fail.
		if engine.ResourceType != "postgresql" {
			safe := *engine
			safe.TotalCatalogNodes, safe.ScannedCatalogNodes, safe.UnscannedCatalogNodes = 0, 0, 0
			safe.ScannedAt, safe.CheckMessage = "", ""
			result = append(result, &safe)
			continue
		}
		tree, err := s.metadataQueryService.GetMetadataTreeForVisibility(ctx, tenantID, engine.EngineID)
		if err != nil {
			return nil, err
		}
		safeTree, err := s.FilterMetadataTree(ctx, tenantID, engine.EngineID, tree)
		if err != nil {
			return nil, err
		}
		visibleIDs := map[uint]bool{}
		roots := map[uint]bool{}
		for _, node := range safeTree.TopNodes {
			roots[node.ID] = true
		}
		for _, node := range safeTree.ChildNodes {
			visibleIDs[node.ID] = true
		}
		safe := *engine
		safe.TotalCatalogNodes, safe.ScannedCatalogNodes, safe.UnscannedCatalogNodes = 0, 0, 0
		safe.ScannedAt, safe.CheckMessage = "", ""
		for _, node := range tree.ChildNodes {
			if !visibleIDs[node.ID] || node.ParentNodeID == nil || !roots[*node.ParentNodeID] {
				continue
			}
			safe.TotalCatalogNodes++
			if node.ScanStatus == "completed" {
				safe.ScannedCatalogNodes++
			}
			if node.ScannedAt != nil && *node.ScannedAt > safe.ScannedAt {
				safe.ScannedAt = *node.ScannedAt
			}
		}
		safe.UnscannedCatalogNodes = safe.TotalCatalogNodes - safe.ScannedCatalogNodes
		result = append(result, &safe)
	}
	return result, nil
}

// CheckMetadataBranch applies the same absent/hidden result to scoped list roots.
func (s *ResourceTreeService) CheckMetadataBranch(ctx context.Context, tenantID, engineID uint, branch string) error {
	if _, userQuery := metadataVisibility(ctx); !userQuery {
		return nil
	}
	if s == nil || s.engineService == nil || s.metadataQueryService == nil {
		return commonapi.ErrForbidden
	}
	engine, err := s.getEngine(engineID, tenantID)
	if err != nil {
		return err
	}
	_ = engine
	node, err := s.metadataQueryService.GetNodeByCatalogPath(tenantID, engineID, branch)
	if err != nil {
		return err
	}
	visible, err := s.FilterMetadataNodes(ctx, tenantID, []models.MetaNodeLite{*node})
	if err != nil {
		return err
	}
	if len(visible) != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// Lists and trees resolve the same persisted typed identity. Locator display
// spelling is never parsed to reconstruct an authorization target.
func (s *ResourceTreeService) metadataItemVisibilityTargets(ctx context.Context, tenantID, engineID uint, ids []uint) (map[uint]plugin.EngineCatalogPath, error) {
	result := map[uint]plugin.EngineCatalogPath{}
	// Bound SQL parameters and ancestor frontiers independently of catalog size.
	for offset := 0; offset < len(ids); offset += 200 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := offset + 200
		if end > len(ids) {
			end = len(ids)
		}
		err := s.metadataQueryService.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var items []models.MetaItem
			if err := tx.Select("id", "tenant_id", "engine_id", "node_id", "item_type", "name", "full_name", "fingerprint", "attributes").Where("tenant_id=? AND engine_id=? AND id IN ? AND deleted_at IS NULL", tenantID, engineID, ids[offset:end]).Find(&items).Error; err != nil {
				return err
			}
			lookup, err := loadMetadataIdentityNodes(tx, tenantID, items)
			if err != nil {
				return err
			}
			for _, item := range items {
				target, err := metadataItemTarget(lookup, item)
				if err == errMetadataItemIdentity {
					continue
				}
				if err != nil {
					return err
				}
				result[item.ID] = target
			}
			return nil
		}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (s *ResourceTreeService) filterMetadataTree(ctx context.Context, root *resourcetree.TreeNode, tenantID, engineID uint, check MetadataVisibilityCheck) (*resourcetree.TreeNode, error) {
	if s == nil || s.metadataQueryService == nil {
		return nil, commonapi.ErrForbidden
	}
	ids := []uint{}
	var collect func(*resourcetree.TreeNode) error
	collect = func(n *resourcetree.TreeNode) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if n == nil {
			return nil
		}
		loc, err := resourcetree.ParseURI(n.Locator)
		if err != nil || loc.EngineID != engineID {
			return commonapi.ErrForbidden
		}
		if loc.ItemID != nil {
			ids = append(ids, *loc.ItemID)
		}
		for _, child := range n.Children {
			if err := collect(child); err != nil {
				return err
			}
		}
		return nil
	}
	if err := collect(root); err != nil {
		return nil, err
	}
	targets, err := s.metadataItemVisibilityTargets(ctx, tenantID, engineID, ids)
	if err != nil {
		return nil, err
	}
	return filterMetadataResourceTree(ctx, root, engineID, func(c context.Context, id uint) (plugin.EngineCatalogPath, error) {
		if err := c.Err(); err != nil {
			return plugin.EngineCatalogPath{}, err
		}
		if target, ok := targets[id]; ok {
			return target, nil
		}
		return plugin.EngineCatalogPath{}, errMetadataItemIdentity
	}, check)
}
