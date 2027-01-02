package execution

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type leaseContextKey struct{}

// A lease context belongs to a single non-reusable attempt. Only an exhausted
// budget is monotonic within a UTC day. Never cache a live lease or a partial count.
type leaseContext struct {
	lease     Lease
	exhausted atomic.Pointer[exhaustedBudget]
}

func ContextWithLease(ctx context.Context, lease Lease) context.Context {
	return context.WithValue(ctx, leaseContextKey{}, &leaseContext{lease: lease})
}

func LeaseFromContext(ctx context.Context) (Lease, bool) {
	if ctx == nil {
		return Lease{}, false
	}
	state, ok := ctx.Value(leaseContextKey{}).(*leaseContext)
	if !ok {
		return Lease{}, false
	}
	return state.lease, true
}

// ClaimOptions identifies one bounded execution queue. Owner repositories may
// compose this primitive with owner-task updates in the same transaction.
type ClaimOptions struct {
	Module               string
	TaskType             string
	TaskTypes            []string
	Source               string
	WorkerID             string
	LeaseDuration        time.Duration
	RequireAuthorization bool
}

// Lease identifies one non-reusable bounded execution attempt.
type Lease struct {
	ExecutionID string
	TenantID    int
	Attempt     int
	Token       string
	Owner       string
}

type ExpiredOptions struct {
	Module    string
	TaskType  string
	TaskTypes []string
	Source    string
	Limit     int
}

// PendingIdentity binds an exact candidate before an owner acquires other locks.
type PendingIdentity struct {
	ExecutionID string
	TenantID    int
	Module      string
	TaskType    string
	Source      string
}

func ClaimNext(ctx context.Context, db *gorm.DB, options ClaimOptions) (*TaskExecution, *Lease, error) {
	return claim(ctx, db, options, nil, nil)
}

func pendingQueue(tx *gorm.DB, module, taskType string, taskTypes []string) *gorm.DB {
	query := tx.Session(&gorm.Session{}).Where("module = ? AND execution_boundary = ? AND status = ?", module, ExecutionBoundaryBounded, ExecutionStatusPending)
	return applyTaskTypeSelector(query, taskType, taskTypes)
}

// LockNextPending locks the oldest eligible bounded execution without starting
// an attempt. Pass the owner's transaction scoped with eligibility predicates
// only, then use ClaimPending on the original transaction before committing.
func LockNextPending(ctx context.Context, tx *gorm.DB, module, taskType string) (*PendingIdentity, error) {
	if tx == nil || module == "" || taskType == "" {
		return nil, fmt.Errorf("pending execution selection requires a transaction, module and task type")
	}
	query := pendingQueue(tx.WithContext(ctx), module, taskType, nil).
		Select("execution_id", "tenant_id", "module", "task_type", "source")
	rows, err := lockQueueRows(query, "created_at", 1)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	row := rows[0]
	return &PendingIdentity{
		ExecutionID: row.ExecutionID, TenantID: row.TenantID,
		Module: row.Module, TaskType: row.TaskType, Source: row.Source,
	}, nil
}

// ClaimPending must be composed after the owner has acquired its required locks.
// notAfter is an optional exclusive admission deadline, not a caller clock.
func ClaimPending(ctx context.Context, db *gorm.DB, identity PendingIdentity, options ClaimOptions, notAfter *time.Time) (*TaskExecution, *Lease, error) {
	if identity.ExecutionID == "" || identity.TenantID <= 0 || identity.Module != options.Module || identity.TaskType == "" || identity.Source == "" {
		return nil, nil, fmt.Errorf("execution claim requires an exact pending identity")
	}
	if notAfter != nil {
		deadline := notAfter.UTC().Truncate(time.Microsecond)
		notAfter = &deadline
	}
	return claim(ctx, db, options, &identity, notAfter)
}

func claim(ctx context.Context, db *gorm.DB, options ClaimOptions, identity *PendingIdentity, notAfter *time.Time) (*TaskExecution, *Lease, error) {
	// Both platform timestamp types persist microseconds. Return exactly the
	// deadline stored for the worker, including for fractional durations.
	options.LeaseDuration = options.LeaseDuration.Truncate(time.Microsecond)
	if db == nil || options.Module == "" || options.WorkerID == "" || options.LeaseDuration <= 0 {
		return nil, nil, fmt.Errorf("execution claim database, module, worker and lease duration of at least one microsecond are required")
	}
	if err := validateTaskTypeSelector(options.TaskType, options.TaskTypes); err != nil {
		return nil, nil, err
	}
	var item *TaskExecution
	var lease *Lease
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := pendingQueue(tx, options.Module, options.TaskType, options.TaskTypes)
		if options.Source != "" {
			query = query.Where("source = ?", options.Source)
		}
		if options.RequireAuthorization {
			query = query.Where("execution_authorization_id IS NOT NULL")
		}
		if identity != nil {
			query = query.Where("execution_id = ? AND tenant_id = ? AND task_type = ? AND source = ?", identity.ExecutionID, identity.TenantID, identity.TaskType, identity.Source)
		}
		var candidates []TaskExecution
		var err error
		if identity == nil {
			candidates, err = lockQueueRows(query, "created_at", 1)
		} else {
			err = query.Clauses(clause.Locking{Strength: "UPDATE"}).Limit(1).Find(&candidates).Error
		}
		if err != nil {
			return err
		}
		if len(candidates) == 0 {
			if identity != nil {
				return fmt.Errorf("%w: pending execution changed", commonapi.ErrConflict)
			}
			return nil
		}
		candidate := candidates[0]
		if candidate.StartedAt != nil || candidate.CompletedAt != nil || candidate.ExecutionTimeMs != nil || candidate.LeaseToken != nil || candidate.LeaseOwner != nil || candidate.LeaseExpiresAt != nil {
			return fmt.Errorf("%w: pending execution has running facts", commonapi.ErrConflict)
		}
		now, err := DatabaseNow(tx)
		if err != nil {
			return err
		}
		if notAfter != nil && !now.Before(*notAfter) {
			return fmt.Errorf("%w: execution admission closed", commonapi.ErrConflict)
		}
		token := uuid.NewString()
		expiresAt := now.Add(options.LeaseDuration)
		update := tx.Session(&gorm.Session{}).Model(&TaskExecution{}).Where("execution_id = ? AND tenant_id = ? AND status = ?", candidate.ExecutionID, candidate.TenantID, ExecutionStatusPending)
		if notAfter != nil {
			update = update.Where("? < ?", leaseClockValue(tx, now), *notAfter)
		}
		result := update.Updates(map[string]interface{}{"status": ExecutionStatusRunning, "started_at": now, "updated_at": now, "attempt": gorm.Expr("attempt + 1"), "lease_owner": options.WorkerID, "lease_token": token, "lease_expires_at": expiresAt})
		if err := requireOwnedRow(result, candidate.ExecutionID, "claim"); err != nil {
			return err
		}
		candidate.Status = ExecutionStatusRunning
		candidate.StartedAt = &now
		candidate.UpdatedAt = now
		candidate.Attempt++
		candidate.LeaseOwner = &options.WorkerID
		candidate.LeaseToken = &token
		candidate.LeaseExpiresAt = &expiresAt
		item = &candidate
		lease = &Lease{ExecutionID: candidate.ExecutionID, TenantID: candidate.TenantID, Attempt: candidate.Attempt, Token: token, Owner: options.WorkerID}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return item, lease, nil
}

// FindUnleasedForUpdate locks bounded running attempts with incomplete leases.
// The owner records its failure and updates the task summary in the same transaction.
func FindUnleasedForUpdate(tx *gorm.DB, module string, taskTypes []string, limit int) ([]TaskExecution, error) {
	query := tx.Session(&gorm.Session{}).Where(
		"module = ? AND task_type IN ? AND execution_boundary = ? AND status = ? AND (attempt <= 0 OR lease_token IS NULL OR lease_owner IS NULL OR lease_expires_at IS NULL)",
		module, taskTypes, ExecutionBoundaryBounded, ExecutionStatusRunning,
	)
	return lockQueueRows(query, "created_at", limit)
}

// FindUnstartedForUpdate locks old, never-started preparations. The caller
// scopes tx with the owner's source and authorization predicates.
func FindUnstartedForUpdate(tx *gorm.DB, module, taskType string, before time.Time, limit int) ([]TaskExecution, error) {
	query := tx.Session(&gorm.Session{}).Where(
		"module = ? AND task_type = ? AND execution_boundary = ? AND status = ? AND attempt = 0 AND created_at < ?",
		module, taskType, ExecutionBoundaryBounded, ExecutionStatusPending, before,
	)
	return lockQueueRows(query, "created_at", limit)
}

func lockQueueRows(query *gorm.DB, orderColumn string, limit int) ([]TaskExecution, error) {
	order := database.QueueOrder[int64, time.Time]{Key: "id", Position: orderColumn}
	return database.LockQueueRows[TaskExecution](query.Model(&TaskExecution{}), order, limit)
}

func RenewLease(ctx context.Context, db *gorm.DB, lease Lease, duration time.Duration) error {
	return RenewLeaseBefore(ctx, db, lease, duration, nil)
}

// RenewLeaseBefore checks a short-lived admission again at the database write.
// The worker's recovery lease and the authorization window are independent.
func RenewLeaseBefore(ctx context.Context, db *gorm.DB, lease Lease, duration time.Duration, notAfter *time.Time) error {
	duration = duration.Truncate(time.Microsecond)
	if duration <= 0 {
		return fmt.Errorf("execution lease duration must be at least one microsecond")
	}
	if db == nil {
		return fmt.Errorf("execution lease database is required")
	}
	renew := func(tx *gorm.DB) error {
		item, now, err := lockAttempt(ctx, tx, lease, false)
		if err != nil {
			return err
		}
		cutoff := notAfter
		guardedTransfer := cutoff != nil && item.Module == ModuleTransfer && item.TaskType == TaskTypeSync
		if guardedTransfer && (item.Source == ModuleOrchestrator || item.ParentExecutionID != nil) {
			if item.Source != ModuleOrchestrator {
				return commonapi.ErrConflict
			}
			parentUntil, err := lockTransferRenewalParent(tx, item)
			if err != nil {
				return err
			}
			if parentUntil.Before(*cutoff) {
				cutoff = &parentUntil
			}
		}
		update := ownedActiveExecution(tx, lease, now)
		if cutoff != nil {
			update = update.Where("? < ?", leaseClockValue(tx, now), cutoff.UTC().Truncate(time.Microsecond))
		}
		result := update.Updates(map[string]any{
			"lease_expires_at": now.Add(duration), "updated_at": now,
		})
		if err := requireOwnedRow(result, lease.ExecutionID, "renew"); err != nil {
			return err
		}
		// A trigger or a lock inside UPDATE can outlast an otherwise valid decision.
		if guardedTransfer {
			end, err := DatabaseNow(tx)
			if err != nil {
				return err
			}
			if !end.Before(*cutoff) || !end.Before(*item.LeaseExpiresAt) {
				return commonapi.ErrConflict
			}
		}
		return nil
	}
	return RunLeaseRenewal(ctx, db, renew)
}

// RunLeaseRenewal is exclusively for heartbeat DML. Each invocation must
// reacquire its locks, sample database time and validate the live owner.
// Never include a claim, an external write or task completion in renew.
func RunLeaseRenewal(ctx context.Context, db *gorm.DB, renew func(*gorm.DB) error) error {
	session := db.WithContext(ctx)
	_, nested := session.Statement.ConnPool.(gorm.TxCommitter)
	if nested || !database.IsOceanBase(db) {
		return session.Transaction(renew)
	}

	// Only this standalone heartbeat owns its rollback. GORM's Transaction
	// returns the statement error even if ROLLBACK itself failed.
	tx := session.Begin()
	if tx.Error != nil {
		return tx.Error
	}
	finished := false
	defer func() {
		if !finished {
			tx.Rollback()
		}
	}()
	err := renew(tx)
	finished = true
	if err == nil {
		return tx.Commit().Error
	}
	if rollbackErr := tx.Rollback().Error; rollbackErr != nil {
		return errors.Join(err, rollbackErr)
	}
	dialect, ok := db.Dialector.(interface{ RequiresTransactionRollback(error) bool })
	if !ok || !dialect.RequiresTransactionRollback(err) {
		return err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	// One fresh lock and clock sample. Never replay a commit or owner work.
	return session.Transaction(renew)
}

// AttemptIsTerminal reports whether the exact claimed attempt has already
// reached a terminal state. Workers use this to distinguish the normal race
// between terminal completion and the final heartbeat from genuine lease loss.
func AttemptIsTerminal(ctx context.Context, tx *gorm.DB, lease Lease) (bool, error) {
	if tx == nil {
		return false, fmt.Errorf("execution lease database is required")
	}
	var count int64
	err := tx.WithContext(ctx).Model(&TaskExecution{}).
		Where("execution_id = ? AND tenant_id = ? AND attempt = ? AND status IN ?", lease.ExecutionID, lease.TenantID, lease.Attempt, []string{
			ExecutionStatusSuccess,
			ExecutionStatusFailed,
			ExecutionStatusTimeout,
			ExecutionStatusCancelled,
		}).
		Count(&count).Error
	return count == 1, err
}

func LeaseFromExecution(item TaskExecution) (Lease, error) {
	if item.LeaseToken == nil || *item.LeaseToken == "" || item.LeaseOwner == nil || *item.LeaseOwner == "" {
		return Lease{}, fmt.Errorf("execution %s has no active lease identity", item.ExecutionID)
	}
	return Lease{ExecutionID: item.ExecutionID, TenantID: item.TenantID, Attempt: item.Attempt, Token: *item.LeaseToken, Owner: *item.LeaseOwner}, nil
}

// FindExpiredForUpdate locks expired bounded attempts inside the caller's
// transaction. The owner decides whether each execution is safe to retry.
func FindExpiredForUpdate(ctx context.Context, tx *gorm.DB, options ExpiredOptions) ([]TaskExecution, error) {
	if tx == nil || options.Module == "" {
		return nil, fmt.Errorf("expired execution database and module are required")
	}
	if err := validateTaskTypeSelector(options.TaskType, options.TaskTypes); err != nil {
		return nil, fmt.Errorf("expired execution: %w", err)
	}
	now, err := DatabaseNow(tx.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	limit := options.Limit
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	query := tx.WithContext(ctx).
		Where("module = ? AND execution_boundary = ? AND status = ? AND lease_expires_at IS NOT NULL AND lease_expires_at <= ?", options.Module, ExecutionBoundaryBounded, ExecutionStatusRunning, now)
	query = applyTaskTypeSelector(query, options.TaskType, options.TaskTypes)
	if options.Source != "" {
		query = query.Where("source = ?", options.Source)
	}
	return lockQueueRows(query, "lease_expires_at", limit)
}

func validateTaskTypeSelector(taskType string, taskTypes []string) error {
	if taskType != "" && len(taskTypes) > 0 {
		return fmt.Errorf("task type and task types cannot both be set")
	}
	if taskType == "" && len(taskTypes) == 0 {
		return fmt.Errorf("task type selector is required")
	}
	for _, candidate := range taskTypes {
		if candidate == "" {
			return fmt.Errorf("task types cannot contain an empty value")
		}
	}
	return nil
}

func applyTaskTypeSelector(query *gorm.DB, taskType string, taskTypes []string) *gorm.DB {
	if taskType != "" {
		return query.Where("task_type = ?", taskType)
	}
	return query.Where("task_type IN ?", taskTypes)
}

func RetryExpired(ctx context.Context, db *gorm.DB, lease Lease, currentStep string) error {
	return withLockedAttempt(ctx, db, lease, true, func(tx *gorm.DB, item TaskExecution, now time.Time) error {
		fields := map[string]interface{}{"status": ExecutionStatusPending, "lease_owner": nil, "lease_token": nil, "lease_expires_at": nil, "started_at": nil, "completed_at": nil, "execution_time_ms": nil, "updated_at": now, "current_step": currentStep}
		if item.Source == ModuleOrchestrator && item.ParentExecutionID != nil {
			fields["execution_authorization_id"] = nil
			fields["authorization_expires_at"] = nil
		}
		return requireOwnedRow(ownedExpiredExecution(tx, lease, now).Updates(fields), lease.ExecutionID, "retry expired attempt")
	})
}

func FailExpired(ctx context.Context, db *gorm.DB, lease Lease, fields map[string]interface{}) error {
	return finishAttempt(ctx, db, lease, ExecutionStatusFailed, fields, true)
}

func CompleteWithLease(ctx context.Context, db *gorm.DB, lease Lease, status string, fields map[string]interface{}) error {
	return finishAttempt(ctx, db, lease, status, fields, false)
}

func finishAttempt(ctx context.Context, db *gorm.DB, lease Lease, status string, input map[string]interface{}, expired bool) error {
	switch status {
	case ExecutionStatusSuccess, ExecutionStatusFailed, ExecutionStatusTimeout, ExecutionStatusCancelled:
	default:
		return fmt.Errorf("execution terminal status %q is invalid", status)
	}
	fields, err := copyExecutionFields(input)
	if err != nil {
		return err
	}
	return withLockedAttempt(ctx, db, lease, expired, func(tx *gorm.DB, item TaskExecution, now time.Time) error {
		if err := applyTerminalFields(item, status, fields, now); err != nil {
			return err
		}
		query := ownedActiveExecution(tx, lease, now)
		if expired {
			query = ownedExpiredExecution(tx, lease, now)
		}
		return requireOwnedRow(query.Updates(fields), lease.ExecutionID, "complete")
	})
}

func applyTerminalFields(item TaskExecution, status string, fields map[string]interface{}, now time.Time) error {
	if err := preservePrivateMetadata(fields, item.Metadata); err != nil {
		return err
	}
	fields["status"], fields["completed_at"], fields["updated_at"] = status, now, now
	fields["lease_owner"], fields["lease_token"], fields["lease_expires_at"] = nil, nil, nil
	fields["execution_time_ms"] = nil
	if item.StartedAt != nil {
		if now.Before(*item.StartedAt) {
			return fmt.Errorf("%w: execution clock precedes attempt start", commonapi.ErrConflict)
		}
		fields["execution_time_ms"] = now.Sub(*item.StartedAt).Milliseconds()
	}
	return nil
}

// UpdateWithLease accepts only progress, diagnostics and owner result fields.
func UpdateWithLease(ctx context.Context, db *gorm.DB, lease Lease, input map[string]interface{}) error {
	fields, err := copyExecutionFields(input)
	if err != nil {
		return err
	}
	return withLockedAttempt(ctx, db, lease, false, func(tx *gorm.DB, item TaskExecution, now time.Time) error {
		return updateLockedAttempt(tx, lease, item, fields, now)
	})
}

func updateLockedAttempt(tx *gorm.DB, lease Lease, item TaskExecution, fields map[string]interface{}, now time.Time) error {
	if err := preservePrivateMetadata(fields, item.Metadata); err != nil {
		return err
	}
	fields["updated_at"] = now
	return requireOwnedRow(WithActiveLease(tx, lease).Updates(fields), lease.ExecutionID, "update")
}

func copyExecutionFields(input map[string]interface{}) (map[string]interface{}, error) {
	fields := make(map[string]interface{}, len(input)+8)
	for key, value := range input {
		switch key {
		case "progress", "current_step", "rows_affected", "records_read", "records_written", "bytes_read", "bytes_written", "error_details", "metadata":
			fields[key] = value
		default:
			return nil, fmt.Errorf("execution update cannot replace %s", key)
		}
	}
	return fields, nil
}

func preservePrivateMetadata(fields map[string]interface{}, prior models.JSONMap) error {
	value, exists := fields["metadata"]
	if !exists {
		return nil
	}
	next := models.JSONMap{}
	if value != nil {
		switch typed := value.(type) {
		case models.JSONMap:
			for k, v := range typed {
				next[k] = v
			}
		case map[string]interface{}:
			for k, v := range typed {
				next[k] = v
			}
		default:
			return fmt.Errorf("execution metadata must be an object")
		}
	}
	if _, exists := next["cleanup_receipt"]; exists {
		return fmt.Errorf("cleanup receipt requires typed completion")
	}
	if _, exists := prior["cleanup_receipt"]; exists {
		return fmt.Errorf("cleanup completion receipt is immutable")
	}
	if origin, exists := next[SchemaChangeScanOriginKey]; exists {
		old, recorded := prior[SchemaChangeScanOriginKey]
		oldBytes, oldErr := json.Marshal(old)
		newBytes, newErr := json.Marshal(origin)
		if !recorded || oldErr != nil || newErr != nil || !bytes.Equal(oldBytes, newBytes) {
			return fmt.Errorf("schema change scan origin requires typed publication")
		}
	} else if origin, exists := prior[SchemaChangeScanOriginKey]; exists {
		next[SchemaChangeScanOriginKey] = origin
	}
	if trace, ok := next[ObservabilityKey]; ok {
		if _, err := traceValue(trace, "latest"); err != nil {
			oldBytes, _ := json.Marshal(prior[ObservabilityKey])
			newBytes, _ := json.Marshal(trace)
			if !bytes.Equal(oldBytes, newBytes) {
				return err
			}
		}
	} else if trace, ok := prior[ObservabilityKey]; ok {
		next[ObservabilityKey] = trace
	}
	fields["metadata"] = next
	return nil
}

// LockActiveLease acquires E before owner rows. Callers must finish with a fenced
// mutation after their domain locks and writes, in the same outer transaction.
func LockActiveLease(ctx context.Context, tx *gorm.DB, lease Lease) (*TaskExecution, error) {
	item, _, err := lockAttempt(ctx, tx, lease, false)
	return item, err
}

func withLockedAttempt(ctx context.Context, db *gorm.DB, lease Lease, expired bool, write func(*gorm.DB, TaskExecution, time.Time) error) error {
	if db == nil {
		return fmt.Errorf("execution lease database is required")
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		item, now, err := lockAttempt(ctx, tx, lease, expired)
		if err != nil {
			return err
		}
		return write(tx.Session(&gorm.Session{}), *item, now)
	})
}

func lockAttempt(ctx context.Context, tx *gorm.DB, lease Lease, expired bool) (*TaskExecution, time.Time, error) {
	if tx == nil || lease.ExecutionID == "" || lease.TenantID <= 0 || lease.Attempt <= 0 || lease.Owner == "" || lease.Token == "" {
		return nil, time.Time{}, fmt.Errorf("execution requires a complete bounded lease")
	}
	query := ownedExecution(tx.WithContext(ctx).Session(&gorm.Session{}), lease)
	query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	var item TaskExecution
	if err := query.First(&item).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			err = fmt.Errorf("%w: execution lease is no longer current", commonapi.ErrConflict)
		}
		return nil, time.Time{}, err
	}
	now, err := DatabaseNow(tx)
	if err != nil {
		return nil, time.Time{}, err
	}
	active := item.LeaseExpiresAt != nil && item.LeaseExpiresAt.After(now)
	if item.LeaseExpiresAt == nil || active == expired {
		return nil, time.Time{}, fmt.Errorf("%w: execution lease validity changed", commonapi.ErrConflict)
	}
	return &item, now, nil
}

func ownedExecution(db *gorm.DB, lease Lease) *gorm.DB {
	return db.Session(&gorm.Session{}).Model(&TaskExecution{}).Where("execution_id = ? AND tenant_id = ? AND execution_boundary = ? AND status = ? AND attempt = ? AND lease_token = ? AND lease_owner = ?", lease.ExecutionID, lease.TenantID, ExecutionBoundaryBounded, ExecutionStatusRunning, lease.Attempt, lease.Token, lease.Owner)
}

func requireOwnedRow(result *gorm.DB, executionID, operation string) error {
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("%w: execution %s lease no longer owns %s", commonapi.ErrConflict, executionID, operation)
	}
	return nil
}
