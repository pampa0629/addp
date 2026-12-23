package models

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/addp/common/execution"
	"time"
)

type VersionContent struct {
	Definition OrchestrationDefinitionRequest  `json:"definition"`
	Pins       map[string]execution.ReleaseRef `json:"pins"`
}

func (v VersionContent) Encode() (string, string, error) {
	b, err := json.Marshal(v)
	return string(b), fmt.Sprintf("%x", sha256.Sum256(b)), err
}

type Revision struct {
	TenantID  uint      `gorm:"primaryKey;autoIncrement:false" json:"-"`
	TaskID    uint      `gorm:"primaryKey;autoIncrement:false" json:"task_id"`
	Number    int64     `gorm:"primaryKey;autoIncrement:false" json:"number"`
	Digest    string    `gorm:"size:64;not null" json:"digest"`
	Snapshot  string    `gorm:"not null" json:"-"`
	ActorID   uint      `gorm:"not null" json:"actor_id"`
	Message   string    `gorm:"size:500;not null" json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

func (Revision) TableName() string { return "orchestrator.orchestration_revisions" }

type Release struct {
	FirstDueAt   *time.Time `json:"first_due_at,omitempty"`
	TenantID     uint       `gorm:"primaryKey;autoIncrement:false" json:"-"`
	TaskID       uint       `gorm:"primaryKey;autoIncrement:false" json:"task_id"`
	Number       int64      `gorm:"primaryKey;autoIncrement:false" json:"number"`
	Action       string     `gorm:"size:16;not null" json:"action"`
	Revision     int64      `gorm:"not null" json:"revision"`
	Digest       string     `gorm:"size:64;not null" json:"digest"`
	RollbackFrom int64      `json:"rollback_from,omitempty"`
	ActorID      uint       `gorm:"not null" json:"actor_id"`
	Message      string     `gorm:"size:500;not null" json:"message"`
	CreatedAt    time.Time  `json:"created_at"`
}

func (Release) TableName() string { return "orchestrator.orchestration_releases" }
func (r Release) Ref() execution.ReleaseRef {
	return execution.ReleaseRef{Module: execution.ModuleOrchestrator, TaskType: execution.TaskTypeOrchestration, TaskID: r.TaskID, Number: r.Number, Revision: r.Revision, Digest: r.Digest}
}

type VersionCommand struct {
	Version int64            `json:"version"`
	Action  string           `json:"action"`
	Number  int64            `json:"number"`
	Message string           `json:"message"`
	Upgrade map[string]int64 `json:"upgrade"`
	Digest  string           `json:"digest"`
}
type VersionHistory struct {
	Resumable bool                            `json:"resumable"`
	Task      Orchestration                   `json:"task"`
	Draft     VersionContent                  `json:"draft"`
	Latest    map[string]execution.ReleaseRef `json:"latest"`
	Revisions []Revision                      `json:"revisions"`
	Releases  []Release                       `json:"releases"`
}

type UpgradeCommand struct {
	Action        string `json:"action" binding:"required,oneof=check apply check_rollback apply_rollback"`
	Version       int64  `json:"version" binding:"required,min=1"`
	ReleaseNumber int64  `json:"release_number" binding:"required,min=1"`
	Module        string `json:"module" binding:"required,oneof=develop orchestrator"`
	TaskID        uint   `json:"task_id" binding:"required,min=1"`
	Number        int64  `json:"number" binding:"required,min=1"`
	Revision      int64  `json:"revision" binding:"required,min=1"`
	Digest        string `json:"digest,omitempty"`
	Message       string `json:"message,omitempty"`
}

func (c UpgradeCommand) Applying() bool { return c.Action == "apply" || c.Action == "apply_rollback" }
func (c UpgradeCommand) RollingBack() bool {
	return c.Action == "check_rollback" || c.Action == "apply_rollback"
}
