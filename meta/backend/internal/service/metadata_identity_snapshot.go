package service

import (
	"github.com/addp/meta/internal/models"
	"gorm.io/gorm"
)

// A request-local committed technical snapshot. It holds no authorization result.
type metadataNodeLookup func(tenant, engine, id uint) (models.MetaNode, error)

func loadMetadataIdentityNodes(tx *gorm.DB, tenant uint, items []models.MetaItem) (metadataNodeLookup, error) {
	nodes := map[uint]models.MetaNode{}
	seen := map[uint]bool{}
	engines := map[uint]bool{}
	pending := []uint{}
	for _, item := range items {
		engines[item.EngineID] = true
		if item.NodeID != 0 && !seen[item.NodeID] {
			seen[item.NodeID] = true
			pending = append(pending, item.NodeID)
		}
	}
	engineIDs := make([]uint, 0, len(engines))
	for id := range engines {
		engineIDs = append(engineIDs, id)
	}
	if len(pending) == 1 && len(engineIDs) == 1 {
		// Single files and siblings share one chain. A recursive frontier with
		// many distinct starting nodes costs more than batched level reads.
		var chain []models.MetaNode
		if err := tx.Raw(identityChainSQL, tenant, engineIDs[0], pending[0], maxIdentityLevels).Scan(&chain).Error; err != nil {
			return nil, err
		}
		for _, n := range chain {
			nodes[n.ID] = n
		}
	} else if err := loadIdentityLevels(tx, tenant, engineIDs, pending, seen, nodes); err != nil {
		return nil, err
	}
	return func(owner, engine, id uint) (models.MetaNode, error) {
		n, ok := nodes[id]
		if !ok || owner != tenant || n.TenantID != owner || n.EngineID != engine {
			return models.MetaNode{}, gorm.ErrRecordNotFound
		}
		return n, nil
	}, nil
}

const maxIdentityLevels = 64

// Follow only live parent edges in the original tenant and engine. Even a
// cyclic chain produces at most maxIdentityLevels rows, keyed by ID above.
const identityChainSQL = `WITH RECURSIVE parents AS (
	SELECT id, tenant_id, engine_id, parent_node_id, name, node_type, full_name, 1 AS lvl
	FROM meta.meta_node
	WHERE tenant_id = ? AND engine_id = ? AND id = ? AND deleted_at IS NULL
	UNION ALL
	SELECT n.id, n.tenant_id, n.engine_id, n.parent_node_id, n.name, n.node_type, n.full_name, p.lvl + 1
	FROM parents p JOIN meta.meta_node n ON n.id = p.parent_node_id
	WHERE p.lvl < ? AND n.id <> 0 AND n.tenant_id = p.tenant_id
	  AND n.engine_id = p.engine_id AND n.deleted_at IS NULL
)
SELECT id, tenant_id, engine_id, parent_node_id, name, node_type, full_name FROM parents`

func loadIdentityLevels(tx *gorm.DB, tenant uint, engineIDs, pending []uint, seen map[uint]bool, nodes map[uint]models.MetaNode) error {
	for depth := 0; len(pending) > 0 && depth < maxIdentityLevels; depth++ {
		if err := tx.Statement.Context.Err(); err != nil {
			return err
		}
		var level []models.MetaNode
		// Each caller bounds its item batch; the node frontier is no larger.
		err := tx.Select("id", "tenant_id", "engine_id", "parent_node_id", "name", "node_type", "full_name").Where("tenant_id=? AND engine_id IN ? AND id IN ? AND deleted_at IS NULL", tenant, engineIDs, pending).Find(&level).Error
		if err != nil {
			return err
		}
		pending = nil
		for _, n := range level {
			nodes[n.ID] = n
			if n.ParentNodeID != nil && *n.ParentNodeID != 0 && !seen[*n.ParentNodeID] {
				seen[*n.ParentNodeID] = true
				pending = append(pending, *n.ParentNodeID)
			}
		}
	}
	return nil
}
