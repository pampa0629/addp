package models

import (
	"time"

	"github.com/addp/common/engine/plugin"
)

type MapDefinition struct {
	Name            string `gorm:"size:63;not null;uniqueIndex" json:"name" validate:"required"`
	Title           string `gorm:"size:200;not null" json:"title" binding:"required,max=200"`
	ServingEngineID uint   `gorm:"not null" json:"serving_engine_id,omitempty" binding:"required"`
	SourceItemID    uint   `gorm:"not null" json:"source_item_id,omitempty" binding:"required"`
	MapName         string `gorm:"size:200;not null" json:"map_name" binding:"required,max=200"`
}

// MapConsumerImpact is the public impact summary for a map service. Map
// definitions do not currently have an editable draft contract, so this
// reports the effects of the supported lifecycle operations explicitly.
type MapConsumerImpact struct {
	ContractFingerprint           string `json:"contract_fingerprint"`
	AddressStable                 bool   `json:"address_stable"`
	TitleChangeAffectsConsumers   bool   `json:"title_change_affects_consumers"`
	OfflineTemporarilyUnavailable bool   `json:"offline_temporarily_unavailable"`
	SourceGrantRevocationStopsMap bool   `json:"source_grant_revocation_stops_map"`
}

// MapService retains the provisioned identity before activating the WMS. A retry
// uses the same objects and the same approved source targets.
type MapService struct {
	Version           int64  `gorm:"type:bigint;not null;default:1;check:chk_map_service_version,version > 0" json:"version"`
	SourceRevision    string `gorm:"size:36;not null;default:''" json:"source_revision,omitempty"`
	CanManage         bool   `gorm:"->;-:migration" json:"can_manage"`
	ID                uint   `gorm:"primaryKey" json:"id"`
	TenantID          uint   `gorm:"not null;index" json:"-"`
	MapDefinition     `gorm:"embedded"`
	CreatedBy         uint                       `gorm:"not null;default:0" json:"-"`
	OwnerMembershipID uint                       `gorm:"not null;default:0" json:"-"`
	PublisherID       uint                       `gorm:"not null;default:0" json:"-"`
	RemoteName        string                     `gorm:"size:37;not null;default:''" json:"-"`
	WorkspacePath     string                     `gorm:"type:text;not null;default:''" json:"-"`
	UpstreamStore     string                     `gorm:"type:text;not null;default:''" json:"-"`
	Targets           []plugin.EngineCatalogPath `gorm:"serializer:json;type:jsonb" json:"-"`
	Published         bool                       `gorm:"not null;default:false" json:"published"`
	Offline           bool                       `gorm:"not null;default:false" json:"offline"`
}

func (MapService) TableName() string { return "service.map_services" }

// MapAccessRule represents a direct, until-revoked WMS invocation grant to
// one tenant user membership. MapServiceID identifies the published resource.
type MapAccessRule struct {
	TenantID     uint       `gorm:"primaryKey;autoIncrement:false" json:"-"`
	MapServiceID uint       `gorm:"primaryKey;autoIncrement:false" json:"-"`
	MembershipID uint       `gorm:"primaryKey;autoIncrement:false" json:"membership_id,string"`
	PublisherID  uint       `gorm:"not null" json:"-"`
	Permission   string     `gorm:"size:64;not null" json:"-"`
	Effect       string     `gorm:"size:16;not null" json:"-"`
	GrantedAt    time.Time  `gorm:"not null" json:"granted_at"`
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
}

func (MapAccessRule) TableName() string { return "service.map_access_rules" }
