package models

import "time"

type QueryAccessRule struct {
	TenantID       uint       `gorm:"primaryKey;autoIncrement:false" json:"-"`
	QueryServiceID uint       `gorm:"primaryKey;autoIncrement:false" json:"-"`
	MembershipID   uint       `gorm:"primaryKey;autoIncrement:false" json:"membership_id,string"`
	OwnerID        uint       `gorm:"not null" json:"-"`
	Permission     string     `gorm:"size:64;not null" json:"-"`
	Effect         string     `gorm:"size:16;not null" json:"-"`
	GrantedAt      time.Time  `gorm:"not null" json:"granted_at"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty"`
}

func (QueryAccessRule) TableName() string { return "service.query_access_rules" }
