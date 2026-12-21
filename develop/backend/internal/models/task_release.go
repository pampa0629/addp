package models

import "time"

type TaskRelease struct {
	ManualOnly      bool      `gorm:"-" json:"manual_only,omitempty"`
	TenantID        uint      `gorm:"primaryKey;autoIncrement:false" json:"-"`
	TaskID          uint      `gorm:"primaryKey;autoIncrement:false" json:"-"`
	Number          int64     `gorm:"primaryKey;autoIncrement:false" json:"number"`
	Action          string    `gorm:"size:16;not null" json:"action"`
	RevisionNumber  int64     `gorm:"not null" json:"revision_number"`
	RollbackFrom    int64     `gorm:"not null" json:"rollback_from,omitempty"`
	ContentHash     string    `gorm:"size:64;not null" json:"content_hash"`
	PlanHash        string    `gorm:"size:64;not null" json:"plan_hash"`
	TestExecutionID string    `gorm:"size:36;not null" json:"test_execution_id"`
	Message         string    `gorm:"size:500;not null" json:"message"`
	ActorID         uint      `gorm:"not null" json:"actor_id"`
	CreatedAt       time.Time `gorm:"not null" json:"created_at"`
}

func (TaskRelease) TableName() string { return "develop.dev_task_releases" }

type TaskReleaseRequest struct {
	ExpectedHead    *int64 `json:"expected_head" binding:"required,gte=0"`
	Action          string `json:"action" binding:"required,oneof=publish rollback offline"`
	RevisionNumber  int64  `json:"revision_number,omitempty"`
	RollbackFrom    int64  `json:"rollback_from,omitempty"`
	TestExecutionID string `json:"test_execution_id,omitempty"`
	Message         string `json:"message" binding:"required,max=500"`
	PlanHash        string `json:"plan_hash,omitempty"`
}

// TableWriteReview describes a compiled plan. It carries no authorization.
type TableWriteReview struct {
	Node    string `json:"node,omitempty"`
	Target  string `json:"target,omitempty"`
	Mode    string `json:"mode,omitempty" enums:"append,overwrite,replace,fail"`
	Blocker string `json:"blocker" enums:"multiple,effects,provider,source,overlap,mode,terminal,authorization"`
}
type TaskReleasePreview struct {
	TableWrite *TableWriteReview `json:"table_write,omitempty"`
	Release    TaskRelease       `json:"release"`
	Slots      []EnvironmentSlot `json:"slots"`
	Effects    []string          `json:"effects"`
}

type TaskReleaseList struct {
	Data []TaskRelease `json:"data"`
	Head int64         `json:"head"`
}
type TaskReleaseRun struct {
	ExecutionID string `json:"execution_id"`
}
