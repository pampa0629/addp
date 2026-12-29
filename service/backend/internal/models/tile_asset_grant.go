package models

import (
	"time"

	"github.com/google/uuid"
)

const (
	TileAssetGrantResourceType  = "tile_service"
	TileAssetGrantSubjectType   = "tenant_membership"
	TileAssetGrantPermission    = "service.data_read.execute"
	TileAssetGrantEffectAllow   = "allow"
	TileAssetGrantSourceAsset   = "asset"
	TileAssetGrantStatusActive  = "effective"
	TileAssetGrantStatusRevoked = "revoked"
)

// TileAssetGrant is the Service-owned authorization fact created by Asset.
// It is kept separate from manual Service access rules so Asset fulfillment
// cannot overwrite an operator-maintained grant.
type TileAssetGrant struct {
	ID                  uuid.UUID  `gorm:"type:uuid;primaryKey" json:"id"`
	TenantID            uint       `gorm:"not null;index:idx_tile_asset_grants_runtime,priority:1;uniqueIndex:uq_tile_asset_grants_source,priority:1" json:"-"`
	TileServiceID       uint       `gorm:"not null;index:idx_tile_asset_grants_runtime,priority:2" json:"tile_service_id"`
	MembershipID        uint       `gorm:"not null;index:idx_tile_asset_grants_runtime,priority:3" json:"membership_id,string"`
	PrincipalID         uint       `gorm:"not null" json:"-"`
	Permission          string     `gorm:"size:64;not null" json:"-"`
	Effect              string     `gorm:"size:16;not null" json:"-"`
	SourceModule        string     `gorm:"size:64;not null;uniqueIndex:uq_tile_asset_grants_source,priority:2" json:"-"`
	SourceIdentity      string     `gorm:"size:128;not null;uniqueIndex:uq_tile_asset_grants_source,priority:3" json:"source_identity"`
	ContractFingerprint string     `gorm:"size:128;not null" json:"contract_fingerprint"`
	ExpiresAt           *time.Time `gorm:"index:idx_tile_asset_grants_runtime,priority:5" json:"expires_at,omitempty"`
	RevokedAt           *time.Time `gorm:"index" json:"revoked_at,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

func (TileAssetGrant) TableName() string { return "service.tile_asset_grants" }

type AssetTileResourceGrantRequest struct {
	ResourceType        string     `json:"resource_type" binding:"required"`
	ResourceID          string     `json:"resource_id" binding:"required"`
	SubjectType         string     `json:"subject_type" binding:"required"`
	SubjectID           string     `json:"subject_id" binding:"required"`
	SubjectPrincipalID  string     `json:"subject_principal_id" binding:"required"`
	Permission          string     `json:"permission" binding:"required"`
	ContractFingerprint string     `json:"contract_fingerprint" binding:"required"`
	ExpiresAt           *time.Time `json:"expires_at,omitempty"`
}

type AssetTileResourceGrantResponse struct {
	ID                  string     `json:"id"`
	SourceIdentity      string     `json:"source_identity"`
	Status              string     `json:"status"`
	ContractFingerprint string     `json:"contract_fingerprint"`
	ExpiresAt           *time.Time `json:"expires_at,omitempty"`
	RevokedAt           *time.Time `json:"revoked_at,omitempty"`
}
