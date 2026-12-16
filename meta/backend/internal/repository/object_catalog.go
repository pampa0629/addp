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

// SoftDeleteMissingObjectItems reconciles the complete inventory of a bucket or prefix.
func (r *ScanRepository) SoftDeleteMissingObjectItems(ctx context.Context, root *models.MetaNode, observed map[string]bool) error {
	const scope = `WITH RECURSIVE scope(id) AS (
		SELECT id FROM meta.meta_node WHERE id = ? AND tenant_id = ? AND engine_id = ? AND deleted_at IS NULL
		UNION SELECT n.id FROM meta.meta_node n JOIN scope s ON n.parent_node_id = s.id
		WHERE n.tenant_id = ? AND n.engine_id = ? AND n.deleted_at IS NULL
	) SELECT id FROM scope`
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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
		locked := make(map[string]uint, len(candidates))
		for batch := range slices.Chunk(candidates, commonclient.ManagerContentBatchLimit) {
			ids := make([]uint, len(batch))
			for i, row := range batch {
				ids[i] = row.ID
			}
			var rows []candidate
			if err := database.PrimaryBatch(tx, &models.MetaItem{}, ids).Select("id", "node_id", "fingerprint").
				Where("tenant_id = ? AND engine_id = ?", root.TenantID, root.EngineID).
				Order("id").Clauses(clause.Locking{Strength: "UPDATE"}).Find(&rows).Error; err != nil {
				return err
			}
			for _, row := range rows {
				// Rows can disappear, move, or be renamed between the two reads.
				if i, ok := slices.BinarySearch(ids, row.ID); ok && row == batch[i] {
					missing = append(missing, row.Fingerprint)
					locked[row.Fingerprint] = row.ID
				}
			}
		}
		// Lock the inventory first, then stage *all* deletion records before
		// item triggers take tenant-wide authorization and Catalog locks.
		// Delivery cannot see this staging until the whole inventory commits.
		slices.Sort(missing)
		type itemBatch struct {
			keys      []string
			operation any
		}
		var updates []itemBatch
		for batch := range slices.Chunk(missing, commonclient.ManagerContentBatchLimit) {
			var prior []models.ObjectIndexDeletion
			if err := database.PrimaryBatch(tx, &models.ObjectIndexDeletion{}, batch).
				Clauses(clause.Locking{Strength: "UPDATE"}).Order("fingerprint").Find(&prior).Error; err != nil {
				return err
			}
			pending := make(map[string]string, len(prior))
			for _, deletion := range prior {
				if !deletion.Confirmed {
					pending[deletion.Fingerprint] = deletion.OperationID
				}
			}
			operationID := uuid.NewString()
			var args []any
			var deletions []models.ObjectIndexDeletion
			for _, fingerprint := range batch {
				if id := pending[fingerprint]; id != "" {
					args = append(args, fingerprint, id)
				} else {
					deletions = append(deletions, models.ObjectIndexDeletion{
						Fingerprint: fingerprint, TenantID: root.TenantID, EngineID: root.EngineID, OperationID: operationID,
					})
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
			var operation any = operationID
			if len(args) > 0 {
				// Pending members must remain in their original Manager operation.
				operation = gorm.Expr("CASE fingerprint"+strings.Repeat(" WHEN ? THEN ?", len(args)/2)+" ELSE ? END", append(args, operationID)...)
			}
			updates = append(updates, itemBatch{batch, operation})
		}
		now := time.Now()
		for _, update := range updates {
			batchIDs := make([]uint, len(update.keys))
			for i, key := range update.keys {
				batchIDs[i] = locked[key]
			}
			result := database.PrimaryBatch(tx, &models.MetaItem{}, batchIDs).
				Where("tenant_id = ? AND engine_id = ? AND fingerprint IN ?", root.TenantID, root.EngineID, update.keys).
				Updates(map[string]any{"deleted_at": now, "index_delete_operation_id": update.operation})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != int64(len(update.keys)) {
				return fmt.Errorf("object inventory deletion: updated %d of %d locked items", result.RowsAffected, len(update.keys))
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
