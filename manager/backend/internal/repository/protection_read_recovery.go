package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ProtectionReadRecovery identifies one persisted read whose owner process has
// been independently confirmed as stopped. It is deliberately narrower than a
// tenant-wide cleanup operation.
type ProtectionReadRecovery struct {
	TenantID          int64
	ReadID            string
	ProcessInstanceID string
}

func stoppedManagerInstance(status, stopReason string) bool {
	return status == "down" && (stopReason == "lease_expired" || stopReason == "graceful")
}

// RecoverStoppedProtectionRead removes exactly one read registration after
// checking the System runtime record for the owning Manager process. It does
// not infer termination from age or lease expiry alone and never touches
// projection, grant, execution, or output history.
func RecoverStoppedProtectionRead(ctx context.Context, db *gorm.DB, input ProtectionReadRecovery) error {
	if db == nil || input.TenantID <= 0 || strings.TrimSpace(input.ReadID) == "" || strings.TrimSpace(input.ProcessInstanceID) == "" {
		return errors.New("tenant_id, read_id and process_instance_id are required")
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var runtime struct {
			Status         string
			StopReason     string
			LeaseExpiresAt time.Time
		}
		err := tx.Table("system.module_runtime_instances AS i").
			Select("i.status, i.stop_reason, i.lease_expires_at").
			Joins("JOIN system.module_definitions AS d ON d.id = i.module_definition_id").
			Where("d.module_name = ? AND i.instance_id = ?", "manager", input.ProcessInstanceID).
			Take(&runtime).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("manager process instance %q was not found", input.ProcessInstanceID)
			}
			return fmt.Errorf("read manager process instance: %w", err)
		}
		if !stoppedManagerInstance(runtime.Status, runtime.StopReason) {
			return fmt.Errorf("manager process instance %q is not confirmed stopped", input.ProcessInstanceID)
		}
		result := tx.Exec("DELETE FROM manager.protection_reads WHERE tenant_id = ? AND read_id = ? AND process_instance_id = ?", input.TenantID, input.ReadID, input.ProcessInstanceID)
		if result.Error != nil {
			return fmt.Errorf("remove stopped protection read: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("protection read %q was not found for tenant %d and process instance %q", input.ReadID, input.TenantID, input.ProcessInstanceID)
		}
		return nil
	})
}
