package repository

import (
	"context"
	"fmt"
	"slices"

	"github.com/addp/common/dataitem"
	"github.com/addp/common/format"
	"github.com/addp/common/infra/database"
	commonjson "github.com/addp/common/jsonmap"
	"github.com/addp/meta/internal/metaattr"
	"github.com/addp/meta/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

const wholeDescendants = `WITH RECURSIVE scope(id) AS (
		SELECT id FROM meta.meta_node WHERE id = ? AND tenant_id = ? AND engine_id = ?
		UNION SELECT n.id FROM meta.meta_node n JOIN scope s ON n.parent_node_id = s.id
		WHERE n.tenant_id = ? AND n.engine_id = ?
	) SELECT id FROM scope`

// LockComposition takes existing component and primary rows before any
// item trigger advances the tenant counters. Use the same item order as
// inventory reconciliation, then nodes. Cleanup still decides membership.
func (r *ScanRepository) LockComposition(ctx context.Context, root *models.MetaNode, primary models.MetaItem, claims []string, whole bool) error {
	if !whole && len(claims) == 0 {
		return nil
	}
	db := r.db.WithContext(ctx)
	target := db.Where("id = ?", primary.ID)
	if primary.ID == 0 {
		fp, err := r.generateFingerprint(root.EngineID, root, primary.ItemType, primary.Name, primary.FullName, metaattr.Normalize(primary.Attributes))
		if err != nil {
			return err
		}
		target = db.Where("fingerprint = ?", fp)
	}
	if len(claims) > 0 {
		target = target.Or("item_type = ? AND full_name IN ?", primary.ItemType, claims)
	}
	args := []any{root.ID, root.TenantID, root.EngineID, root.TenantID, root.EngineID}
	if whole {
		target = target.Or("node_id IN ("+wholeDescendants+")", args...)
	}
	lock := func(model schema.Tabler, filter *gorm.DB) error {
		var ids []uint
		if err := db.Unscoped().Model(model).Where("tenant_id = ? AND engine_id = ?", root.TenantID, root.EngineID).
			Where(filter).Order("id").Pluck("id", &ids).Error; err != nil {
			return err
		}
		for batch := range slices.Chunk(ids, 256) {
			var locked []uint
			if err := database.PrimaryBatch(db.Unscoped(), model, batch).Where("tenant_id = ? AND engine_id = ?", root.TenantID, root.EngineID).
				Order("id").Clauses(clause.Locking{Strength: "UPDATE"}).Pluck("id", &locked).Error; err != nil {
				return err
			}
		}
		return nil
	}
	if err := lock(&models.MetaItem{}, target); err != nil {
		return err
	}
	if whole {
		return lock(&models.MetaNode{}, db.Where("id IN ("+wholeDescendants+") AND id <> ?", append(args, root.ID)...))
	}
	return nil
}

// DeleteClaimedSingleItems removes only independent components claimed by a persisted item.
// Call in the same transaction as persistence; fullNames is an exact visible claim set.
func (r *ScanRepository) DeleteClaimedSingleItems(item *models.MetaItem, fullNames []string) ([]models.MetaItem, error) {
	if len(fullNames) == 0 {
		return nil, nil
	}
	var candidates []models.MetaItem
	if err := r.db.Unscoped().Where("tenant_id = ? AND engine_id = ? AND item_type = ? AND id <> ?", item.TenantID, item.EngineID, item.ItemType, item.ID).
		Where("full_name IN ?", fullNames).Find(&candidates).Error; err != nil {
		return nil, err
	}
	removed := []models.MetaItem{}
	for _, candidate := range candidates {
		layout := dataitem.DescriptorFromAttributes(candidate.Attributes).Layout
		if layout != "" && layout != format.LayoutSingle {
			continue
		}
		removed = append(removed, candidate)
	}
	// Keep each statement bounded while preserving the caller's transaction and row triggers.
	const deleteBatchSize = 256
	for start := 0; start < len(removed); start += deleteBatchSize {
		end := min(len(removed), start+deleteBatchSize)
		ids := make([]uint, 0, end-start)
		for _, item := range removed[start:end] {
			ids = append(ids, item.ID)
		}
		if err := r.db.Unscoped().Where("tenant_id = ? AND engine_id = ? AND id IN ?", item.TenantID, item.EngineID, ids).Delete(&models.MetaItem{}).Error; err != nil {
			return nil, err
		}
	}
	return removed, nil
}

// ReconcileWholeScope removes obsolete independent resources inside an identified
// whole scope. The caller persists the item in the same transaction. Membership
// follows tenant/engine-bound parent edges, never cached node.path or LIKE names.
func (r *ScanRepository) ReconcileWholeScope(item *models.MetaItem) ([]models.MetaItem, error) {
	if item == nil || commonjson.String(item.Attributes, "item", "layout") != "whole" {
		return nil, fmt.Errorf("whole scope item required")
	}
	var root models.MetaNode
	if err := r.db.Where("id = ? AND tenant_id = ? AND engine_id = ?", item.NodeID, item.TenantID, item.EngineID).First(&root).Error; err != nil {
		return nil, err
	}
	if root.Name != item.Name || root.FullName != item.FullName ||
		!((item.ItemType == "object" && root.NodeType == "prefix") || (item.ItemType == "file" && root.NodeType == "dir")) {
		return nil, fmt.Errorf("whole scope owner mismatch")
	}
	args := []interface{}{root.ID, item.TenantID, item.EngineID, item.TenantID, item.EngineID}
	query := "node_id IN (" + wholeDescendants + ") AND tenant_id = ? AND engine_id = ? AND id <> ?"
	itemArgs := append(append([]interface{}{}, args...), item.TenantID, item.EngineID, item.ID)
	var removed []models.MetaItem
	if err := r.db.Unscoped().Where(query, itemArgs...).Find(&removed).Error; err != nil {
		return nil, err
	}
	if err := r.db.Unscoped().Where(query, itemArgs...).Delete(&models.MetaItem{}).Error; err != nil {
		return nil, err
	}
	nodeArgs := append(append([]interface{}{}, args...), root.ID)
	if err := r.db.Unscoped().Where("id IN ("+wholeDescendants+") AND id <> ?", nodeArgs...).Delete(&models.MetaNode{}).Error; err != nil {
		return nil, err
	}
	return removed, nil
}

// SoftDeleteItemsByNodeExceptFullNames 标记目录扫描中缺失的数据项，保留血缘身份。
func (r *ScanRepository) SoftDeleteItemsByNodeExceptFullNames(nodeID uint, keepFullNames map[string]bool) (int64, error) {
	query := r.db.Where("node_id = ?", nodeID)
	if len(keepFullNames) > 0 {
		names := make([]string, 0, len(keepFullNames))
		for name := range keepFullNames {
			names = append(names, name)
		}
		query = query.Where("full_name NOT IN ?", names)
	}
	result := query.Delete(&models.MetaItem{})
	return result.RowsAffected, result.Error
}

// HardDeleteItemsByNodeFullNames 硬删除当前节点下指定 full_name 的数据项。
func (r *ScanRepository) HardDeleteItemsByNodeFullNames(nodeID uint, fullNames map[string]bool) error {
	if len(fullNames) == 0 {
		return nil
	}
	names := make([]string, 0, len(fullNames))
	for name := range fullNames {
		names = append(names, name)
	}
	return r.db.Unscoped().
		Where("node_id = ?", nodeID).
		Where("full_name IN ?", names).
		Delete(&models.MetaItem{}).Error
}

// SoftDeleteChildNodesExceptFullNames marks missing direct children and their subtrees.
func (r *ScanRepository) SoftDeleteChildNodesExceptFullNames(ctx context.Context, parent *models.MetaNode, keepFullNames map[string]bool) (int64, error) {
	return r.softDeleteChildSubtrees(ctx, parent, "full_name NOT IN ?", keepFullNames)
}

// SoftDeleteChildNodesByFullNames marks subtrees excluded by the current scan.
func (r *ScanRepository) SoftDeleteChildNodesByFullNames(ctx context.Context, parent *models.MetaNode, fullNames map[string]bool) (int64, error) {
	if len(fullNames) == 0 {
		return 0, nil
	}
	return r.softDeleteChildSubtrees(ctx, parent, "full_name IN ?", fullNames)
}

func (r *ScanRepository) softDeleteChildSubtrees(ctx context.Context, parent *models.MetaNode, nameFilter string, fullNames map[string]bool) (int64, error) {
	names := make([]string, 0, len(fullNames))
	for name := range fullNames {
		names = append(names, name)
	}
	var removed int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		roots := tx.Model(&models.MetaNode{}).Select("id").
			Where("tenant_id = ? AND engine_id = ? AND parent_node_id = ?", parent.TenantID, parent.EngineID, parent.ID)
		if len(names) > 0 {
			roots = roots.Where(nameFilter, names)
		}
		const subtree = `WITH RECURSIVE scope(id) AS (
			?
			UNION
			SELECT child.id FROM meta.meta_node child JOIN scope ON child.parent_node_id = scope.id
			WHERE child.tenant_id = ? AND child.engine_id = ?
		) SELECT id FROM scope`
		items := tx.Where("tenant_id = ? AND engine_id = ?", parent.TenantID, parent.EngineID).
			Where("node_id IN ("+subtree+")", roots, parent.TenantID, parent.EngineID).
			Delete(&models.MetaItem{})
		if items.Error != nil {
			return items.Error
		}
		removed = items.RowsAffected
		return tx.Where("id IN ("+subtree+")", roots, parent.TenantID, parent.EngineID).
			Delete(&models.MetaNode{}).Error
	})
	if err != nil {
		return 0, err
	}
	return removed, nil
}
