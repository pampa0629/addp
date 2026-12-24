package execution

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"time"
	"unicode"
	"unicode/utf8"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const EventRetention = 30 * 24 * time.Hour
const MaxDailyAttemptEvents = 1000

// Event contains only closed diagnostic facts. Identity comes from the locked execution.
type Event struct {
	ID          int64          `json:"id" gorm:"primaryKey;autoIncrement"`
	ExecutionID string         `json:"execution_id" gorm:"not null"`
	TenantID    int            `json:"-" gorm:"not null"`
	Module      string         `json:"-" gorm:"not null"`
	TaskType    string         `json:"-" gorm:"not null"`
	Attempt     int            `json:"attempt" gorm:"not null"`
	OccurredAt  time.Time      `json:"occurred_at" gorm:"not null"`
	Kind        string         `json:"kind" gorm:"not null"`
	StepID      string         `json:"step_id,omitempty"`
	Counters    models.JSONMap `json:"counters" gorm:"type:jsonb;not null"`
}

func (Event) TableName() string { return "common.execution_events" }

// EventInput deliberately has no arbitrary message, payload, time or tenant fields.
type EventInput struct {
	Kind     string
	StepID   string
	Counters map[string]int64
}

// SafeEventStepID projects an existing identity without imposing new rules on owner tasks.
// Unsafe or oversized identities are omitted from events; the progress fact still records.
func SafeEventStepID(value string) string {
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > 128 || SafeDiagnosticText(value) != value {
		return ""
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return ""
		}
	}
	return value
}

var eventCounterKeys = map[string]bool{
	"progress": true, "batch_index": true, "batch_records": true,
	"records_read": true, "records_written": true, "bytes_read": true, "bytes_written": true,
	"items_scanned": true, "catalog_nodes_scanned": true, "fields_scanned": true,
}

func validateEvent(input EventInput) error {
	switch input.Kind {
	case "started", "progress", "completed", "failed", "cancelled", "timeout":
	default:
		return fmt.Errorf("invalid execution event kind")
	}
	if input.StepID != "" && SafeEventStepID(input.StepID) != input.StepID {
		return fmt.Errorf("invalid execution event step identity")
	}
	for key, value := range input.Counters {
		if !eventCounterKeys[key] || value < 0 {
			return fmt.Errorf("invalid execution event counter")
		}
	}
	return nil
}

// UpdateWithEvent commits diagnostic evidence with the corresponding progress update.
func UpdateWithEvent(ctx context.Context, db *gorm.DB, lease Lease, fields map[string]interface{}, input EventInput) error {
	return updateWithEvent(ctx, db, lease, fields, input, nil)
}

// ProgressPatch binds a metadata merge to the owner's scoped execution row.
type ProgressPatch struct {
	ID       int64
	Module   string
	Metadata models.JSONMap
	Fields   map[string]any
	Counters map[string]int64
}

// MergeProgressWithEvent merges top-level metadata under the same lock used
// for event admission. A concurrent receipt must not be replaced by a stale copy.
func MergeProgressWithEvent(ctx context.Context, db *gorm.DB, lease Lease, patch ProgressPatch) error {
	if patch.ID <= 0 || patch.Module == "" {
		return fmt.Errorf("progress requires an execution ID and module")
	}
	if _, exists := patch.Fields["metadata"]; exists {
		return fmt.Errorf("progress metadata must be supplied as a patch")
	}
	return updateWithEvent(ctx, db, lease, patch.Fields, EventInput{Kind: "progress", Counters: patch.Counters}, &patch)
}

func updateWithEvent(ctx context.Context, db *gorm.DB, lease Lease, fields map[string]any, input EventInput, patch *ProgressPatch) error {
	if err := validateEvent(input); err != nil {
		return err
	}
	if err := validateEventLease(db, lease); err != nil {
		return err
	}
	updates, err := copyExecutionFields(fields)
	if err != nil {
		return err
	}
	// Only a root transaction can publish the hint. A savepoint may still
	// roll back with its caller. Unknown connection wrappers take the full path.
	var state *leaseContext
	pool, root := db.Statement.ConnPool.(*sql.DB)
	if patch != nil && root && ctx != nil {
		if bound, ok := ctx.Value(leaseContextKey{}).(*leaseContext); ok && bound.lease == lease {
			state = bound
		}
	}
	var saturated *exhaustedBudget
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx
		if patch != nil {
			query = ApplyReadScopes(ctx, tx.Where("id = ? AND module = ?", patch.ID, patch.Module)).
				Select("id", "execution_id", "tenant_id", "module", "task_type", "attempt", "lease_expires_at", "metadata")
		}
		item, now, err := lockAttempt(ctx, query, lease, false)
		if err != nil {
			return err
		}
		if patch != nil {
			next := make(models.JSONMap, len(item.Metadata)+len(patch.Metadata))
			maps.Copy(next, item.Metadata)
			maps.Copy(next, patch.Metadata)
			updates["metadata"] = next
		}
		day := now.UTC().Truncate(24 * time.Hour)
		if state == nil || !state.exhausted.Load().matches(pool, day) {
			full, err := writeLockedEvent(tx, *item, input, now, day)
			if err != nil {
				return err
			}
			if full && state != nil {
				saturated = &exhaustedBudget{pool: pool, day: day}
			}
		}
		// The final UPDATE checks the live lease even when the event budget is exhausted.
		return updateLockedAttempt(tx, lease, *item, updates, now)
	})
	if err == nil && saturated != nil {
		state.exhausted.Store(saturated)
	}
	return err
}

type exhaustedBudget struct {
	pool *sql.DB
	day  time.Time
}

func (b *exhaustedBudget) matches(pool *sql.DB, day time.Time) bool {
	return b != nil && b.pool == pool && b.day.Equal(day)
}

func CompleteWithEvent(ctx context.Context, db *gorm.DB, lease Lease, status string, fields map[string]interface{}) error {
	kind := status
	if status == ExecutionStatusSuccess {
		kind = "completed"
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := AppendBoundedEvent(ctx, tx, lease, EventInput{Kind: kind}); err != nil {
			return err
		}
		return CompleteWithLease(ctx, tx, lease, status, fields)
	})
}

// FailExpiredWithEvent records recovery evidence without granting the expired
// worker permission to append. The expired row lock fences renewal and recovery.
func FailExpiredWithEvent(ctx context.Context, db *gorm.DB, lease Lease, fields map[string]interface{}) error {
	return withLockedAttempt(ctx, db, lease, true, func(tx *gorm.DB, item TaskExecution, now time.Time) error {
		if err := appendLockedEvent(tx, item, EventInput{Kind: "failed"}, now); err != nil {
			return err
		}
		return FailExpired(ctx, tx, lease, fields)
	})
}

func validateEventLease(db *gorm.DB, lease Lease) error {
	if db == nil || lease.TenantID <= 0 || lease.Attempt <= 0 || lease.Owner == "" || lease.Token == "" {
		return fmt.Errorf("execution event requires a valid bounded lease")
	}
	return nil
}

// AppendBoundedEvent serializes admission against completion, recovery and other writers.
// A stale owner cannot append, even when its old token is still known.
func AppendBoundedEvent(ctx context.Context, db *gorm.DB, lease Lease, input EventInput) error {
	if err := validateEvent(input); err != nil {
		return err
	}
	if err := validateEventLease(db, lease); err != nil {
		return err
	}
	return withLockedAttempt(ctx, db, lease, false, func(tx *gorm.DB, item TaskExecution, now time.Time) error {
		if err := appendLockedEvent(tx, item, input, now); err != nil {
			return err
		}
		checkedAt, err := DatabaseNow(tx)
		if err != nil {
			return err
		}
		var count int64
		if err := ownedActiveExecution(tx, lease, checkedAt).Count(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return fmt.Errorf("%w: lease expired during event persistence", commonapi.ErrConflict)
		}
		return nil
	})
}

// AppendContinuousEvent shares event storage with runtimes whose fencing belongs to an owner.
// The owner must hold its task, execution and runtime ownership locks in an outer
// transaction. authorize checks those locked facts against the fresh write clock;
// associated state/progress changes must use that same transaction. Common never
// reads an owner's private lease tables or accepts a writer without admission.
func AppendContinuousEvent(ctx context.Context, db *gorm.DB, executionID string, input EventInput, authorize func(TaskExecution, time.Time) error) error {
	if err := validateEvent(input); err != nil {
		return err
	}
	if db == nil || executionID == "" || authorize == nil {
		return fmt.Errorf("continuous event requires a database, execution and owner admission")
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var item TaskExecution
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("execution_id = ? AND execution_boundary = ?", executionID, ExecutionBoundaryContinuous).First(&item).Error; err != nil {
			return err
		}
		if item.TenantID <= 0 || item.Module == "" || item.TaskType == "" ||
			item.Status != ExecutionStatusRunning || item.Attempt <= 0 {
			return fmt.Errorf("continuous event requires an active execution identity")
		}
		now, err := DatabaseNow(tx)
		if err != nil {
			return err
		}
		if err := authorize(cloneAdmissionExecution(item), now); err != nil {
			return err
		}
		if err := appendLockedEvent(tx, item, input, now); err != nil {
			return err
		}
		checkedAt, err := DatabaseNow(tx)
		if err != nil {
			return err
		}
		return authorize(cloneAdmissionExecution(item), checkedAt)
	})
}

// The caller holds the execution row lock and has checked runtime ownership.
// Admission, daily budget and closed storage are shared by both execution boundaries.
func appendLockedEvent(tx *gorm.DB, item TaskExecution, input EventInput, now time.Time) error {
	_, err := writeLockedEvent(tx, item, input, now, now.UTC().Truncate(24*time.Hour))
	return err
}

// writeLockedEvent reports whether this attempt's UTC day has reached its cap.
func writeLockedEvent(tx *gorm.DB, item TaskExecution, input EventInput, now, dayStart time.Time) (bool, error) {
	if input.StepID != "" {
		steps, _ := asDiagnosticObject(item.Metadata["step_results"])
		if _, found := steps[input.StepID]; !found {
			return false, fmt.Errorf("execution event step is not recorded")
		}
	}
	var count int64
	if err := tx.Model(&Event{}).Where("execution_id = ? AND attempt = ? AND occurred_at >= ? AND occurred_at < ?", item.ExecutionID, item.Attempt, dayStart, dayStart.Add(24*time.Hour)).Count(&count).Error; err != nil {
		return false, err
	}
	if count >= MaxDailyAttemptEvents {
		return true, nil
	}
	event := Event{ExecutionID: item.ExecutionID, TenantID: item.TenantID, Module: item.Module, TaskType: item.TaskType, Attempt: item.Attempt, OccurredAt: now, Kind: input.Kind, StepID: input.StepID, Counters: models.JSONMap{}}
	for key, value := range input.Counters {
		event.Counters[key] = value
	}
	if count == MaxDailyAttemptEvents-1 {
		event.Kind = "truncated"
		event.StepID = ""
		event.Counters = models.JSONMap{}
	}
	return event.Kind == "truncated", tx.Create(&event).Error
}

type EventPage struct {
	Items         []Event   `json:"items"`
	NextCursor    int64     `json:"next_cursor"`
	HasMore       bool      `json:"has_more"`
	RetainedAfter time.Time `json:"retained_after"`
}

// ListEvents first authorizes the execution using the same scope as details/counts.
func (r *TaskExecutionRepository) ListEvents(ctx context.Context, executionID string, tenantID int, after int64, limit int) (*EventPage, error) {
	if tenantID <= 0 || after < 0 || limit < 1 || limit > 100 {
		return nil, fmt.Errorf("invalid execution event query")
	}
	if _, err := r.GetByExecutionID(ctx, executionID, tenantID); err != nil {
		return nil, err
	}
	page := &EventPage{Items: []Event{}, RetainedAfter: time.Now().UTC().Add(-EventRetention)}
	// The actor predicates belong to task_executions only. Keep the current
	// transaction and context while starting a clean event query.
	err := r.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Where("execution_id = ? AND tenant_id = ? AND id > ? AND occurred_at >= ?", executionID, tenantID, after, page.RetainedAfter).Order("id ASC").Limit(limit + 1).Find(&page.Items).Error
	if err != nil {
		return nil, err
	}
	page.HasMore = len(page.Items) > limit
	if page.HasMore {
		page.Items = page.Items[:limit]
	}
	if len(page.Items) > 0 {
		page.NextCursor = page.Items[len(page.Items)-1].ID
	}
	return page, nil
}

type EventPruneResult struct {
	Deleted       int64     `json:"deleted"`
	ExpiredBefore time.Time `json:"expired_before"`
}

// PruneEvents is shared-storage maintenance; it never deletes task executions or audit.
// A failed transaction returns no committed deletion result.
func PruneEvents(ctx context.Context, db *gorm.DB, now time.Time, limit int) (*EventPruneResult, error) {
	if db == nil || now.IsZero() || limit < 1 || limit > 1000 {
		return nil, fmt.Errorf("invalid execution event maintenance request")
	}
	result := &EventPruneResult{ExpiredBefore: now.UTC().Add(-EventRetention)}
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Model(&Event{}).Select("id").Where("occurred_at < ?", result.ExpiredBefore)
		ids, err := database.LockQueueRows[int64](query, database.QueueOrder[int64, time.Time]{Key: "id", Position: "occurred_at"}, limit)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		deleted := tx.Where("id IN ? AND occurred_at < ?", ids, result.ExpiredBefore).Delete(&Event{})
		result.Deleted = deleted.RowsAffected
		return deleted.Error
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
