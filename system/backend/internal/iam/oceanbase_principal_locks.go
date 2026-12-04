package iam

import (
	"database/sql"
	"errors"
	"fmt"

	"gorm.io/gorm"
)

const oceanBasePrincipalReaderSlots = 32

const oceanBasePrincipalSlot = `SELECT slot FROM system.iam_principal_lock_slots
	WHERE principal_id = ? AND slot = ? FOR UPDATE`

// The slot row is held until the caller's transaction ends. OceanBase applies
// LIMIT before SKIP LOCKED, so address each candidate by primary key.
func lockOceanBasePrincipalReader(tx *gorm.DB, principalID int64) error {
	for candidate := 1; candidate <= oceanBasePrincipalReaderSlots; candidate++ {
		var slots []int
		if err := tx.Raw(oceanBasePrincipalSlot+" SKIP LOCKED", principalID, candidate).Scan(&slots).Error; err != nil {
			return err
		}
		if len(slots) != 0 {
			return nil
		}
	}
	var slot int
	// When all slots are busy, wait in the database under the caller's deadline.
	err := tx.Raw(oceanBasePrincipalSlot, principalID, 1).Row().Scan(&slot)
	if errors.Is(err, sql.ErrNoRows) {
		return gorm.ErrRecordNotFound
	}
	return err
}

func lockOceanBasePrincipalWriter(tx *gorm.DB, principalID int64) error {
	var slots []int
	if err := tx.Raw(`SELECT slot FROM system.iam_principal_lock_slots
		WHERE principal_id = ? ORDER BY slot FOR UPDATE`, principalID).Scan(&slots).Error; err != nil {
		return err
	}
	if len(slots) == 0 {
		return gorm.ErrRecordNotFound
	}
	if len(slots) != oceanBasePrincipalReaderSlots {
		return fmt.Errorf("principal %d: %w", principalID, errIncompletePrincipalLock)
	}
	return nil
}

var errIncompletePrincipalLock = errors.New("incomplete IAM principal row locks")
