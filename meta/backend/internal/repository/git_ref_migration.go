package repository

import (
	"github.com/addp/common/dataitem/authorizationfacts"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/meta/internal/models"
	"gorm.io/gorm"
)

// Revision 12 rekeys only proven Git identities. Never infer a ref kind from
// a flat name, even for a repository that currently has only one branch.
// The schema owner runs this and the revision publication in one transaction.
func migrateGitRefIdentities(tx *gorm.DB, previous int64) error {
	if previous >= 12 {
		return nil
	}
	var sources []struct{ TenantID, EngineID uint }
	if err := tx.Unscoped().Model(&models.MetaNode{}).Distinct("tenant_id", "engine_id").Where("node_type = ?", "ref").Find(&sources).Error; err != nil {
		return err
	}
	for _, source := range sources {
		scope := func() *gorm.DB {
			return tx.Unscoped().Where("tenant_id = ? AND engine_id = ?", source.TenantID, source.EngineID)
		}
		var nodes []models.MetaNode
		if err := scope().Select("id,node_type,name,full_name,attributes").Where("node_type IN ?", []string{"ref", "dir"}).FindInBatches(&nodes, 128, func(_ *gorm.DB, _ int) error {
			for _, n := range nodes {
				p, ok := resourcetree.CatalogPathFromAttributes(n.Attributes)
				if !ok || p.EngineID != source.EngineID || !authorizationfacts.IsGitNodeIdentityTarget(*p) || n.FullName != p.StringPath() {
					continue
				}
				last := p.Segments[len(p.Segments)-1]
				if n.Name != last.Name {
					continue
				}
				name := n.Name
				switch {
				case n.NodeType == "ref" && last.Term == "ref":
					name = last.GitRefNodeName()
				case n.NodeType == "dir" && last.Term == "directory":
				default:
					continue
				}
				if err := scope().Model(&models.MetaNode{}).Where("id = ?", n.ID).UpdateColumns(map[string]any{"name": name, "full_name": p.StoragePath()}).Error; err != nil {
					return err
				}
			}
			return nil
		}).Error; err != nil {
			return err
		}
		var items []models.MetaItem
		if err := scope().Select("id,node_id,name,full_name,fingerprint,attributes").Where("item_type = ?", "file").FindInBatches(&items, 128, func(_ *gorm.DB, _ int) error {
			for _, i := range items {
				p, ok := resourcetree.CatalogPathFromAttributes(i.Attributes)
				if !ok || p.EngineID != source.EngineID || !authorizationfacts.IsGitFileTarget(*p) || i.FullName != p.StringPath() || i.Name != p.Segments[len(p.Segments)-1].Name || i.Fingerprint != commonmodels.GenerateItemFingerprint(source.EngineID, i.FullName) {
					continue
				}
				parent := *p
				parent.Segments = parent.Segments[:len(parent.Segments)-1]
				owners := scope().Model(&models.MetaNode{}).Select("id").Where("id = ? AND full_name = ?", i.NodeID, parent.StoragePath())
				name := p.StoragePath()
				if err := scope().Model(&models.MetaItem{}).Where("id = ? AND node_id IN (?)", i.ID, owners).UpdateColumns(map[string]any{"full_name": name, "fingerprint": commonmodels.GenerateItemFingerprint(source.EngineID, name)}).Error; err != nil {
					return err
				}
			}
			return nil
		}).Error; err != nil {
			return err
		}
	}
	return nil
}
