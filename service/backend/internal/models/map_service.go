package models

import "github.com/addp/common/engine/plugin"

type MapDefinition struct {
	Name            string `gorm:"size:63;not null;uniqueIndex" json:"name" validate:"required"`
	Title           string `gorm:"size:200;not null" json:"title" binding:"required,max=200"`
	ServingEngineID uint   `gorm:"not null" json:"serving_engine_id" binding:"required"`
	SourceItemID    uint   `gorm:"not null" json:"source_item_id" binding:"required"`
	MapName         string `gorm:"size:200;not null" json:"map_name" binding:"required,max=200"`
}

// MapService retains the provisioned identity before activating the WMS. A retry
// uses the same objects and the same approved source targets.
type MapService struct {
	ID            uint `gorm:"primaryKey" json:"id"`
	TenantID      uint `gorm:"not null;index" json:"-"`
	MapDefinition `gorm:"embedded"`
	PublisherID   uint                       `gorm:"not null;default:0" json:"-"`
	RemoteName    string                     `gorm:"size:37;not null;default:''" json:"-"`
	WorkspacePath string                     `gorm:"type:text;not null;default:''" json:"-"`
	UpstreamStore string                     `gorm:"type:text;not null;default:''" json:"-"`
	Targets       []plugin.EngineCatalogPath `gorm:"serializer:json;type:jsonb" json:"-"`
	Published     bool                       `gorm:"not null;default:false" json:"published"`
	Offline       bool                       `gorm:"not null;default:false" json:"offline"`
}

func (MapService) TableName() string { return "service.map_services" }
