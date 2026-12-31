package service

import (
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/jsonmap"
	"github.com/addp/meta/internal/models"
	"gorm.io/gorm"
)

type metadataEngineTypeRow struct {
	ID         uint   `gorm:"column:id"`
	EngineType string `gorm:"column:engine_type"`
}

// loadMissingExternalTableEngineTypes supplies the technical storage type for
// legacy file items whose scanner predates storage.engine_type. The engine row
// is constrained to the same tenant and is read inside the same snapshot as
// the Meta item and its identity nodes.
func loadMissingExternalTableEngineTypes(tx *gorm.DB, tenant uint, items []models.MetaItem) (map[uint]string, error) {
	ids := make(map[uint]struct{})
	for _, item := range items {
		if item.ItemType != plugin.EngineCatalogTermFile ||
			jsonmap.String(item.Attributes, "storage", "engine_type") != "" ||
			jsonmap.String(item.Attributes, "item", "layout") != "single" ||
			jsonmap.String(item.Attributes, "item", "data_type") != "table" ||
			jsonmap.String(item.Attributes, "item.format_plugin", "id") == "" ||
			jsonmap.String(item.Attributes, "item.format_plugin", "version") == "" {
			continue
		}
		ids[item.EngineID] = struct{}{}
	}
	result := make(map[uint]string, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	engineIDs := make([]uint, 0, len(ids))
	for id := range ids {
		engineIDs = append(engineIDs, id)
	}
	var rows []metadataEngineTypeRow
	if err := tx.Table("system.engines").Select("id, engine_type").Where("tenant_id = ? AND id IN ?", tenant, engineIDs).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ID] = row.EngineType
	}
	return result, nil
}
