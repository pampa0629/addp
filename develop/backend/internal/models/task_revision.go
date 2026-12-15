package models

import (
	"time"

	commonModels "github.com/addp/common/models"
)

// TaskDraft contains only fields that restore may replace.
type TaskDraft struct {
	ProductionBindings []TaskBinding        `json:"production_bindings,omitempty"`
	DevType            string               `json:"dev_type"`
	Content            DevTaskContent       `json:"content" swaggertype:"object"`
	ExecutionConfig    DevTaskContent       `json:"execution_config" swaggertype:"object"`
	EditorLayout       commonModels.JSONMap `json:"editor_layout" swaggertype:"object"`
	Timeout            int                  `json:"timeout"`
}

type TaskRevisionInfo struct {
	RevisionNumber int64     `gorm:"primaryKey;autoIncrement:false" json:"revision_number"`
	ContentHash    string    `gorm:"size:64;not null" json:"content_hash"`
	Message        string    `gorm:"size:500;not null" json:"message"`
	SubmittedBy    uint      `gorm:"not null" json:"submitted_by"`
	SubmittedAt    time.Time `gorm:"not null" json:"submitted_at"`
}

type DevTaskRevision struct {
	TenantID         uint `gorm:"primaryKey;autoIncrement:false"`
	TaskID           uint `gorm:"primaryKey;autoIncrement:false"`
	TaskRevisionInfo `gorm:"embedded"`
	// Exact JSON bytes are retained so the digest is independent of database JSON normalization.
	Snapshot string `gorm:"type:text;not null"`
}

func (DevTaskRevision) TableName() string { return "develop.dev_task_revisions" }

type TaskRevisionDetail struct {
	TaskRevisionInfo
	Draft TaskDraft `json:"draft"`
}

type TaskRevisionList struct {
	Data       []TaskRevisionInfo `json:"data"`
	Total      int64              `json:"total"`
	Page       int                `json:"page"`
	PageSize   int                `json:"page_size"`
	TotalPages int                `json:"total_pages"`
}

type SubmitTaskRevision struct {
	Version int64  `json:"version" binding:"required,gt=0"`
	Message string `json:"message" binding:"required,max=500"`
}

type TaskRevisionResult struct {
	Version int64 `json:"version"`
	TaskRevisionInfo
}

type RestoreTaskRevision struct {
	Version int64 `json:"version" binding:"required,gt=0"`
}
