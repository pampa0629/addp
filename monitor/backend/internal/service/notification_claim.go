package service

import (
	"context"
	"time"

	"github.com/addp/common/infra/database"
	"gorm.io/gorm"
)

// claimNotificationDelivery returns the stored delivery after taking its lease.
// Keep the row lock through the update and readback, and release it before sending.
func claimNotificationDelivery[T any](ctx context.Context, db *gorm.DB, now, expires time.Time, leaseFields map[string]any, channels []string) (*T, error) {
	var claimed *T
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var delivery T
		candidates := tx.Model(&delivery).Where(
			"((status = 'pending' AND next_attempt_at <= ?) OR (status = 'delivering' AND lease_expires_at <= ?))", now, now)
		if len(channels) > 0 {
			candidates = candidates.Where("channel IN ?", channels)
		}
		// An expired lease may have no next attempt. Preserve NULLS FIRST on both databases.
		order := database.QueueOrder[int64, time.Time]{Key: "id", Position: "next_attempt_at", NullsFirst: true}
		if found, err := database.LockFirstQueued(candidates.Select("id"), order, &delivery); err != nil || !found {
			return err
		}
		leaseFields["status"] = "delivering"
		leaseFields["lease_expires_at"] = expires
		leaseFields["attempt_count"] = gorm.Expr("attempt_count + 1")
		if err := tx.Model(&delivery).UpdateColumns(leaseFields).Error; err != nil {
			return err
		}
		if err := tx.First(&delivery).Error; err != nil {
			return err
		}
		claimed = &delivery
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}
