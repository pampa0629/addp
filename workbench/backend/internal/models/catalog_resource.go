package models

import (
	"time"

	commonModels "github.com/addp/common/models"
)

const (
	CatalogResourceChangesSchemaVersion = "workbench.catalog_resource_changes/v1"
	CatalogSourceTypeDataApplication    = "data_application"
)

// CatalogResourceChangeRow is Workbench's append-only professional-resource feed.
// Snapshot contains only the current published revision's minimal catalog summary.
type CatalogResourceChangeRow struct {
	FeedSeq        int64                `gorm:"->;-:migration"`
	ID             int64                `gorm:"primaryKey;autoIncrement"`
	TenantID       int64                `gorm:"not null"`
	SourceType     string               `gorm:"size:32;not null"`
	SourceIdentity string               `gorm:"type:uuid;not null"`
	Operation      string               `gorm:"size:16;not null"`
	Snapshot       commonModels.JSONMap `gorm:"type:jsonb;serializer:json;not null"`
	ObservedAt     time.Time            `gorm:"not null"`
}

func (CatalogResourceChangeRow) TableName() string { return "workbench.catalog_resource_changes" }

type CatalogResourceChange struct {
	ChangeID       string         `json:"change_id"`
	SourceType     string         `json:"source_type"`
	SourceIdentity string         `json:"source_identity"`
	Operation      string         `json:"operation"`
	SourceVersion  string         `json:"source_version"`
	ObservedAt     time.Time      `json:"observed_at"`
	Snapshot       map[string]any `json:"snapshot"`
}

type CatalogResourceChangesResponse struct {
	SchemaVersion string                  `json:"schema_version"`
	Changes       []CatalogResourceChange `json:"changes"`
	NextCursor    string                  `json:"next_cursor"`
	HasMore       bool                    `json:"has_more"`
}

type CatalogReference struct {
	SourceType     string `json:"source_type" binding:"required"`
	SourceIdentity string `json:"source_identity" binding:"required"`
}

type ResolveCatalogReferencesRequest struct {
	References []CatalogReference `json:"references" binding:"required,min=1,max=200,dive"`
}

type CatalogReferenceResolution struct {
	SourceType     string         `json:"source_type"`
	SourceIdentity string         `json:"source_identity"`
	Found          bool           `json:"found"`
	Status         string         `json:"status,omitempty"`
	Version        int64          `json:"version,omitempty"`
	Summary        map[string]any `json:"summary,omitempty"`
	DetailPath     string         `json:"detail_path,omitempty"`
}

type ResolveCatalogReferencesResponse struct {
	Results []CatalogReferenceResolution `json:"results"`
}

type CatalogDataApplicationRecord struct {
	ID                    string
	PublicationStatus     string
	CurrentRevisionNumber int64
	RevisionName          string
	RevisionDescription   string
	PublishedAt           time.Time
}
