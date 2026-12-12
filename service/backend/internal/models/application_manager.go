package models

// ApplicationManager designates a tenant member for a single service.
// The assignment is effective only with service.application_access.update.
type ApplicationManager struct {
	TenantID     uint   `gorm:"primaryKey;autoIncrement:false"`
	ServiceType  string `gorm:"size:16;primaryKey"`
	ServiceID    uint   `gorm:"primaryKey;autoIncrement:false"`
	MembershipID uint   `gorm:"primaryKey;autoIncrement:false"`
}

func (ApplicationManager) TableName() string { return "service.application_managers" }
