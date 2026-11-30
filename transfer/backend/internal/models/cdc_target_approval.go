package models

import "time"

// CDCTargetBinding identifies the single business table reviewed by the approver.
type CDCTargetBinding struct {
	TenantID       uint   `json:"tenant_id"`
	TaskID         uint   `gorm:"primaryKey;autoIncrement:false" json:"task_id"`
	ApplyIdentity  string `gorm:"type:uuid;not null" json:"apply_identity"`
	DefinitionHash string `gorm:"size:64;not null" json:"definition_hash"`
	EngineID       uint   `json:"engine_id"`
	EngineVersion  int64  `json:"engine_version"`
	ParentLocator  string `gorm:"not null" json:"parent_locator"`
	TableName      string `gorm:"not null" json:"table_name"`
}

type CDCTargetApproval struct {
	CDCTargetBinding `gorm:"embedded"`
	Revision         uint64     `json:"revision"`
	ApproverID       int64      `json:"approver_id"`
	ApprovedAt       time.Time  `json:"approved_at"`
	ExpiresAt        time.Time  `json:"expires_at"`
	RevokedAt        *time.Time `json:"revoked_at,omitempty"`
	FirstStartedAt   *time.Time `json:"first_started_at,omitempty"`
}

func (CDCTargetApproval) TableName() string { return "transfer.cdc_target_approvals" }

type CDCTargetReview struct {
	Target   CDCTargetBinding   `json:"target"`
	Approval *CDCTargetApproval `json:"approval,omitempty"`
}

type CDCTargetDecision struct {
	Target    CDCTargetBinding `json:"target" binding:"required"`
	Decision  string           `json:"decision" binding:"required,oneof=approve revoke"`
	ExpiresAt *time.Time       `json:"expires_at,omitempty"`
	// Compare the record displayed for replacement or revocation.
	ReviewedRevision uint64 `json:"reviewed_revision"`
}
