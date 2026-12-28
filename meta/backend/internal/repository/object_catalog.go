package repository

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	commonclient "github.com/addp/common/client"
	"github.com/addp/common/infra/database"
	"github.com/addp/meta/internal/metapath"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanresource"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *ScanRepository) EnsureObjectCatalogPrefixPath(
	tenantID, engineID uint,
	bucketNode *models.MetaNode,
	prefix string,
) (*models.MetaNode, error) {
	chain, err := r.EnsureObjectCatalogPrefixChain(tenantID, engineID, bucketNode, prefix)
	if err != nil {
		return nil, err
	}
	return chain[len(chain)-1], nil
}

// EnsureObjectCatalogPrefixChain 构造 bucket 内规范路径的完整父链，不接受扫描起点。
func (r *ScanRepository) EnsureObjectCatalogPrefixChain(
	tenantID, engineID uint,
	bucketNode *models.MetaNode,
	prefix string,
) ([]*models.MetaNode, error) {
	if bucketNode == nil || bucketNode.NodeType != "bucket" || bucketNode.TenantID != tenantID || bucketNode.EngineID != engineID {
		return nil, fmt.Errorf("object prefix chain requires a bucket in tenant %d engine %d", tenantID, engineID)
	}
	chain := []*models.MetaNode{bucketNode}
	prefixSegments := strings.Split(metapath.SanitizeObjectPath(prefix), "/")
	currentParent := bucketNode
	for idx, segment := range prefixSegments {
		if segment == "" {
			continue
		}
		fullName := metapath.ComposeNodeFullName(segment, currentParent, "/")
		pathSoFar := strings.Join(prefixSegments[:idx+1], "/")
		attrs := scanresource.ObjectPrefixNodeAttributes(bucketNode.Name, pathSoFar+"/")
		childNode, err := r.UpsertNode(tenantID, engineID, currentParent, "prefix", segment, &fullName, attrs)
		if err != nil {
			return nil, err
		}
		currentParent = childNode
		chain = append(chain, childNode)
	}
	return chain, nil
}

// Bound SQL round trips independently of Manager's per-operation limit.
// All batches in a scope still commit together.
const inventoryBatchSize = 800

// Competing inventories wait for all batches of the current writer. A
// 1,601-item inventory held item locks past a ten-second statement budget.
const inventoryStatementTimeout = 30 * time.Second

// SoftDeleteMissingObjectItems reconciles the complete inventory of a bucket or prefix.
func (r *ScanRepository) SoftDeleteMissingObjectItems(ctx context.Context, root *models.MetaNode, observed map[string]bool) error {
	const scope = `WITH RECURSIVE scope(id) AS (
		SELECT id FROM meta.meta_node WHERE id = ? AND tenant_id = ? AND engine_id = ? AND deleted_at IS NULL
		UNION SELECT n.id FROM meta.meta_node n JOIN scope s ON n.parent_node_id = s.id
		WHERE n.tenant_id = ? AND n.engine_id = ? AND n.deleted_at IS NULL
	) SELECT id FROM scope`
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Establish the tenant-level lock order before taking item locks.
		// OceanBase otherwise lets concurrent inventories hold many item rows
		// while waiting on the trigger-owned authorization/catalog rows, which
		// can exhaust the statement timeout. The locks remain in this transaction
		// and preserve the all-or-nothing inventory update.
		if database.IsOceanBase(tx) {
			for _, table := range []string{"meta.authorization_basis_revisions", "meta.catalog_feed_position"} {
				var ids []uint
				q := tx.Table(table).Select("tenant_id").Where("tenant_id = ?", root.TenantID)
				if err := database.BatchStatementTimeout(q, inventoryStatementTimeout).
					Clauses(clause.Locking{Strength: "UPDATE"}).Find(&ids).Error; err != nil {
					return err
				}
			}
		}
		// Discover scope without locking a recursive scan. Lock only missing
		// candidates in primary key order and recheck their identity after waiting.
		type candidate struct {
			ID, NodeID  uint
			Fingerprint string
		}
		var candidates []candidate
		if err := tx.Model(&models.MetaItem{}).Select("id", "node_id", "fingerprint").Where("tenant_id = ? AND engine_id = ?", root.TenantID, root.EngineID).
			Where("node_id IN ("+scope+")", root.ID, root.TenantID, root.EngineID, root.TenantID, root.EngineID).
			Order("id").Find(&candidates).Error; err != nil {
			return err
		}
		candidates = slices.DeleteFunc(candidates, func(row candidate) bool { return observed[row.Fingerprint] })
		missing := make([]string, 0, len(candidates))
		// Retain matches in ID order in the consumed part of candidates.
		locked := candidates[:0]
		for batch := range slices.Chunk(candidates, inventoryBatchSize) {
			ids := make([]uint, len(batch))
			for i, row := range batch {
				ids[i] = row.ID
			}
			var rows []candidate
			if err := database.BatchStatementTimeout(database.PrimaryBatch(tx, &models.MetaItem{}, ids), inventoryStatementTimeout).Select("id", "node_id", "fingerprint").
				Where("tenant_id = ? AND engine_id = ?", root.TenantID, root.EngineID).
				Order("id").Clauses(clause.Locking{Strength: "UPDATE"}).Find(&rows).Error; err != nil {
				return err
			}
			for _, row := range rows {
				// Rows can disappear, move, or be renamed between the two reads.
				if i, ok := slices.BinarySearch(ids, row.ID); ok && row == batch[i] {
					missing = append(missing, row.Fingerprint)
					locked = append(locked, row)
				}
			}
		}
		// Lock the inventory first, then stage *all* deletion records before
		// item triggers take tenant-wide authorization and Catalog locks.
		// Delivery cannot see this staging until the whole inventory commits.
		slices.Sort(missing)
		operations := make(map[string]string, len(missing))
		for batch := range slices.Chunk(missing, inventoryBatchSize) {
			var prior []models.ObjectIndexDeletion
			if err := database.BatchStatementTimeout(database.PrimaryBatch(tx, &models.ObjectIndexDeletion{}, batch), inventoryStatementTimeout).Select("fingerprint", "confirmed", "operation_id", "tenant_id", "engine_id").
				Clauses(clause.Locking{Strength: "UPDATE"}).Order("fingerprint").Find(&prior).Error; err != nil {
				return err
			}

			for _, d := range prior {
				if d.TenantID != root.TenantID || d.EngineID != root.EngineID {
					return fmt.Errorf("object inventory deletion: fingerprint belongs to a different scope")
				}
				if !d.Confirmed {
					operations[d.Fingerprint] = d.OperationID
				}
			}
			deletions := make([]models.ObjectIndexDeletion, 0, len(batch))
			for members := range slices.Chunk(batch, commonclient.ManagerContentBatchLimit) {
				operationID := uuid.NewString()
				for _, fingerprint := range members {
					if _, pending := operations[fingerprint]; !pending {
						operations[fingerprint] = operationID
						deletions = append(deletions, models.ObjectIndexDeletion{
							Fingerprint: fingerprint, TenantID: root.TenantID, EngineID: root.EngineID, OperationID: operationID,
						})
					}
				}
			}
			if len(deletions) > 0 {
				if err := tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "fingerprint"}},
					DoUpdates: clause.AssignmentColumns([]string{"operation_id", "confirmed", "restored"}),
				}).Create(&deletions).Error; err != nil {
					return err
				}
			}
		}
		// Build bounded assignments from locked rows before taking tenant locks.
		// One arm per Manager operation avoids a remote lookup per updated item.
		type update struct {
			ids       []uint
			operation any
		}
		var updates []update
		for batch := range slices.Chunk(locked, inventoryBatchSize) {
			ids := make([]uint, 0, len(batch))
			byOperation := make(map[string][]uint)
			var order []string
			for _, row := range batch {
				id := operations[row.Fingerprint]
				if _, ok := byOperation[id]; !ok {
					order = append(order, id)
				}
				byOperation[id] = append(byOperation[id], row.ID)
				ids = append(ids, row.ID)
			}
			args := make([]any, 0, len(order)*2)
			for _, id := range order {
				args = append(args, byOperation[id], id)
			}
			if database.IsOceanBase(tx) {
				// OceanBase executes row triggers and maintains distributed indexes for
				// every affected row. A single wide CASE expression makes one
				// statement hold all item locks while repeatedly evaluating every arm.
				// Keep the outer transaction atomic, but issue one bounded update per
				// Manager operation so each statement has a small, stable SQL shape.
				for _, operationID := range order {
					updates = append(updates, update{ids: byOperation[operationID], operation: operationID})
				}
			} else {
				updates = append(updates, update{
					ids:       ids,
					operation: gorm.Expr("CASE"+strings.Repeat(" WHEN id IN ? THEN ?", len(order))+" END", args...),
				})
			}
		}
		now := time.Now()
		for _, batch := range updates {
			ids := batch.ids
			result := database.BatchStatementTimeout(database.PrimaryBatch(tx, &models.MetaItem{}, ids), inventoryStatementTimeout).
				Where("tenant_id = ? AND engine_id = ?", root.TenantID, root.EngineID).
				Updates(map[string]any{"deleted_at": now, "index_delete_operation_id": batch.operation})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != int64(len(ids)) {
				return fmt.Errorf("object inventory deletion: updated %d of %d locked items", result.RowsAffected, len(ids))
			}
		}
		return nil
	})
}

func (r *ScanRepository) FindItemByFingerprintUnscoped(fingerprint string) (*models.MetaItem, bool, error) {
	var item models.MetaItem
	err := r.db.Unscoped().Where("fingerprint = ?", fingerprint).First(&item).Error
	if err == nil {
		return &item, true, nil
	}
	if err == gorm.ErrRecordNotFound {
		return nil, false, nil
	}
	return nil, false, err
}
