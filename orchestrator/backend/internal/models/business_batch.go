package models

import (
	"strings"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/common/scheduler"
)

// BusinessBatch survives execution retention. Its key deliberately excludes
// the release, so changing the schedule cannot replay a completed interval.
type BusinessBatch struct {
	TenantID      uint      `gorm:"primaryKey;autoIncrement:false"`
	TaskID        uint      `gorm:"primaryKey;autoIncrement:false"`
	Period        string    `gorm:"size:8;primaryKey"`
	StartUnix     int64     `gorm:"primaryKey;autoIncrement:false"`
	EndUnix       int64     `gorm:"primaryKey;autoIncrement:false"`
	BatchID       string    `gorm:"size:36;not null"`
	ExecutionID   string    `gorm:"size:36;not null"`
	ReleaseNumber int64     `gorm:"not null"`
	PlannedAt     time.Time `gorm:"not null"`
}

func (BusinessBatch) TableName() string { return "orchestrator.business_batches" }

type BatchSlot struct {
	execution.BusinessBatch
	ExecutionID   string `json:"execution_id,omitempty"`
	ReleaseNumber int64  `json:"release_number,omitempty"`
	Status        string `json:"status"`
}
type BatchPage struct {
	Items  []BatchSlot `json:"items"`
	Before *time.Time  `json:"before,omitempty"`
}

// BusinessLocation accepts exactly one fixed local trigger per period.
// Keep the shared scheduler as the single authority for numeric ranges.
func BusinessLocation(expr, period, zone string) (*time.Location, error) {
	if period == "" && zone == "" {
		return nil, nil
	}
	invalid := execution.ErrReleaseUnavailable
	if len(zone) == 0 || len(zone) > 64 || zone == "Local" {
		return nil, invalid
	}
	f := strings.Fields(expr)
	fixed := func(value string) bool {
		return len(value) > 0 && len(value) <= 2 && strings.Trim(value, "0123456789") == ""
	}
	if len(f) != 5 || !fixed(f[0]) || f[3] != "*" || f[4] != "*" {
		return nil, invalid
	}
	switch period {
	case "hour":
		if f[1] != "*" || f[2] != "*" {
			return nil, invalid
		}
	case "day":
		if !fixed(f[1]) || f[2] != "*" {
			return nil, invalid
		}
	case "month":
		if !fixed(f[1]) || f[2] != "1" {
			return nil, invalid
		}
	default:
		return nil, invalid
	}
	if err := scheduler.NewExpressionBuilder().Validate(expr); err != nil {
		return nil, err
	}
	return time.LoadLocation(zone)
}
