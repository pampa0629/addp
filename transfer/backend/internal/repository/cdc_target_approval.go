package repository

import (
	"context"
	"errors"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/addp/transfer/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CDCStartAdmission is derived by Transfer from its saved task and the actual
// starter. A capture record alone is never evidence that the first start succeeded.
type CDCStartAdmission struct {
	Target     models.CDCTargetBinding
	StarterID  int64
	CanExecute bool
}

func (a CDCStartAdmission) Check(tx *gorm.DB, task *models.TransferTask, commitStart bool) error {
	digest, err := task.DefinitionAuthorizationHash()
	if err != nil {
		return err
	}
	if a.Target.TenantID != task.TenantID || a.Target.TaskID != task.ID || a.Target.ApplyIdentity != task.ApplyIdentity || a.Target.DefinitionHash != digest || a.Target.EngineVersion <= 0 {
		return commonapi.ErrForbidden
	}
	var row models.CDCTargetApproval
	err = tx.Where("tenant_id = ? AND task_id = ?", task.TenantID, task.ID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return commonapi.ErrForbidden
	}
	if err != nil {
		return err
	}
	now, err := execution.DatabaseNow(tx)
	if err != nil {
		return err
	}
	if row.CDCTargetBinding != a.Target || row.ApproverID <= 0 || row.RevokedAt != nil || !row.ExpiresAt.After(now) {
		return commonapi.ErrForbidden
	}
	if row.FirstStartedAt == nil {
		if !a.CanExecute || a.StarterID <= 0 || a.StarterID == row.ApproverID {
			return commonapi.ErrForbidden
		}
		if commitStart {
			return tx.Model(&row).Update("first_started_at", now.UTC().Truncate(time.Microsecond)).Error
		}
	}
	return nil
}

type cdcAdmissionKey struct{}

func WithCDCStartAdmission(ctx context.Context, a CDCStartAdmission) context.Context {
	return context.WithValue(ctx, cdcAdmissionKey{}, a)
}
func CDCStartAdmissionFromContext(ctx context.Context) (CDCStartAdmission, bool) {
	a, ok := ctx.Value(cdcAdmissionKey{}).(CDCStartAdmission)
	return a, ok
}

// Bind progress to the approval actually held during DML. A later review
// can replace it before the platform position and progress are recorded.
type cdcWriteRevisionKey struct{}

func CDCWriteRevision(ctx context.Context) uint64 {
	revision, _ := ctx.Value(cdcWriteRevisionKey{}).(uint64)
	return revision
}

// WithCDCTargetWrite holds the reviewed task and approval while a single target
// operation is in flight. Revocation and definition edits serialize with it.
func (r *TaskRepository) WithCDCTargetWrite(ctx context.Context, task *models.TransferTask, engineID uint, operation func(context.Context, int64) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current models.TransferTask
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ? AND tenant_id = ?", task.ID, task.TenantID).Take(&current).Error; err != nil {
			return err
		}
		// A pause or stop can commit after the worker obtained its connection
		// but before this batch acquired the task lock.
		if current.DesiredState != models.TaskDesiredStateRunning {
			return ErrRuntimeLeaseLost
		}
		return WithLockedCDCTargetWrite(ctx, tx, &current, task, engineID, operation)
	})
}

// WithLockedCDCTargetWrite shares the live grant check with the schema approval transaction,
// which already holds the task row exclusively.
func WithLockedCDCTargetWrite(ctx context.Context, tx *gorm.DB, current, task *models.TransferTask, engineID uint, operation func(context.Context, int64) error) error {
	digest, err := current.DefinitionAuthorizationHash()
	if err != nil {
		return err
	}
	claimed, err := task.DefinitionAuthorizationHash()
	if err != nil {
		return err
	}
	var approval models.CDCTargetApproval
	err = tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("task_id = ? AND tenant_id = ?", task.ID, task.TenantID).Take(&approval).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return commonapi.ErrForbidden
	}
	if err != nil {
		return err
	}
	now, err := execution.DatabaseNow(tx)
	if err != nil {
		return err
	}
	if approval.FirstStartedAt == nil || approval.RevokedAt != nil || !approval.ExpiresAt.After(now) || current.ApplyIdentity != task.ApplyIdentity || current.ApplyIdentity != approval.ApplyIdentity || claimed != digest || digest != approval.DefinitionHash || engineID != approval.EngineID || approval.EngineVersion <= 0 {
		return commonapi.ErrForbidden
	}
	writeCtx, cancel := context.WithTimeout(ctx, approval.ExpiresAt.Sub(now))
	defer cancel()
	return operation(context.WithValue(writeCtx, cdcWriteRevisionKey{}, approval.Revision), approval.EngineVersion)
}
