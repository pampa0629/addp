package models

import (
	"time"

	"github.com/google/uuid"
)

const (
	QueryAssetGrantResourceType  = "query_service"
	QueryAssetGrantSubjectType   = "tenant_membership"
	QueryAssetGrantPermission    = "service.data_read.execute"
	QueryAssetGrantEffectAllow   = "allow"
	QueryAssetGrantSourceAsset   = "asset"
	QueryAssetGrantStatusActive  = "effective"
	QueryAssetGrantStatusRevoked = "revoked"
)

// QueryAssetGrant is the Service-owned resource rule created by Asset.
// Manual owner grants remain in QueryAccessRule. Keeping the two facts
// separate prevents an Asset product from overwriting a manually maintained
// rule for the same member and service.
type QueryAssetGrant struct {
	ID                  uuid.UUID  `gorm:"type:uuid;primaryKey" json:"id"`
	TenantID            uint       `gorm:"not null;index:idx_query_asset_grants_runtime,priority:1;uniqueIndex:uq_query_asset_grants_source,priority:1" json:"-"`
	QueryServiceID      uint       `gorm:"not null;index:idx_query_asset_grants_runtime,priority:2" json:"query_service_id"`
	MembershipID        uint       `gorm:"not null;index:idx_query_asset_grants_runtime,priority:3" json:"membership_id,string"`
	PrincipalID         uint       `gorm:"not null" json:"-"`
	Permission          string     `gorm:"size:64;not null" json:"-"`
	Effect              string     `gorm:"size:16;not null" json:"-"`
	SourceModule        string     `gorm:"size:64;not null;uniqueIndex:uq_query_asset_grants_source,priority:2" json:"-"`
	SourceIdentity      string     `gorm:"size:128;not null;uniqueIndex:uq_query_asset_grants_source,priority:3" json:"source_identity"`
	ContractFingerprint string     `gorm:"size:128;not null" json:"contract_fingerprint"`
	ExpiresAt           *time.Time `gorm:"index:idx_query_asset_grants_runtime,priority:5" json:"expires_at,omitempty"`
	RevokedAt           *time.Time `gorm:"index" json:"revoked_at,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

func (QueryAssetGrant) TableName() string { return "service.query_asset_grants" }

// AssetQueryResourceGrantRequest is the Service-side contract used by Asset.
// The membership is the runtime subject. The principal is retained for
// provenance and must remain a positive tenant user identity.
type AssetQueryResourceGrantRequest struct {
	ResourceType        string     `json:"resource_type" binding:"required"`
	ResourceID          string     `json:"resource_id" binding:"required"`
	SubjectType         string     `json:"subject_type" binding:"required"`
	SubjectID           string     `json:"subject_id" binding:"required"`
	SubjectPrincipalID  string     `json:"subject_principal_id" binding:"required"`
	Permission          string     `json:"permission" binding:"required"`
	ContractFingerprint string     `json:"contract_fingerprint" binding:"required"`
	ExpiresAt           *time.Time `json:"expires_at,omitempty"`
}

type AssetQueryResourceGrantResponse struct {
	ID                  string     `json:"id"`
	SourceIdentity      string     `json:"source_identity"`
	Status              string     `json:"status"`
	ContractFingerprint string     `json:"contract_fingerprint"`
	ExpiresAt           *time.Time `json:"expires_at,omitempty"`
	RevokedAt           *time.Time `json:"revoked_at,omitempty"`
}
