package executor

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/addp/common/execution"
	"github.com/addp/common/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const reservationKey = "knowledge_reservations"
const expiredCode = "knowledge_batch_lease_expired"

// A stable UUIDv5 identifies one write, never a lease or a permission.
// A checkpoint cannot point recovery at a concurrent online generation.
func reservationID(p Pending, attempt int, item int64) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("addp.knowledge:%d:%s:%d:%s:%d",
		p.Actor.Tenant, p.ID, attempt, p.Digest, item)))
}

func reservations(job *execution.TaskExecution, p Pending, config *execution.KnowledgeBatch) (map[string]any, error) {
	slots, ok := job.Metadata[reservationKey].(map[string]any)
	if !ok || slots == nil {
		return nil, ErrScope
	}
	checked := 0
	for _, entry := range config.Entries {
		if set, exists := slots[reservationID(p, job.Attempt, entry.ItemID).String()]; exists {
			if set != true {
				return nil, ErrScope
			}
			checked++
		}
	}
	if checked != len(slots) {
		return nil, ErrScope
	}
	return slots, nil
}

// RecoverNextExpired closes at most one expired Knowledge attempt for a
// tenant. It never renews, requeues, reads the source or submits index writes.
// The execution outcome records lease loss even if publication committed
// before the crash. The library's committed outcomes remain authoritative.
func RecoverNextExpired(ctx context.Context, db *gorm.DB, tenant int) (string, error) {
	if tenant <= 0 {
		return "", ErrScope
	}
	var id string
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		scope := executions(tx).Where(`tenant_id=? AND EXISTS (SELECT FROM knowledge_batch b
			WHERE b.tenant=task_executions.tenant_id AND b.batch::text=task_executions.source_task_id)`, tenant)
		jobs, err := execution.FindExpiredForUpdate(ctx, scope, execution.ExpiredOptions{
			Module: module, Source: module, TaskType: execution.TaskTypeKnowledgeBatchIndex, Limit: 1,
		})
		if err != nil || len(jobs) == 0 {
			return err
		}
		job := &jobs[0]
		lease, err := execution.LeaseFromExecution(*job)
		if err != nil {
			return err
		}
		if err := recoverBatch(tx, tenant, job, nil); err != nil {
			return err
		}
		id = job.ExecutionID
		return execution.FailExpired(ctx, executions(tx), lease, map[string]any{"error_details": models.JSONMap{"code": expiredCode}})
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// CleanupTarget contains only the identity needed to check an index write.
// The parent passes this value to the private child, never a source or a lease.
type CleanupTarget struct {
	Tenant     int       `json:"tenant_id"`
	Library    int64     `json:"library_id"`
	Engine     uint      `json:"engine_id"`
	Item       int64     `json:"item_id"`
	Generation uuid.UUID `json:"generation"`
}

// ReconcileExpired selects exact versions under lock, releases all locks
// before external cleanup, then verifies the persisted outcome. Without a
// cleanup function it can only settle previously confirmed writes.
func ReconcileExpired(ctx context.Context, db *gorm.DB, tenant int, id string, clean func(context.Context, CleanupTarget) error) error {
	if tenant <= 0 || id == "" {
		return ErrScope
	}
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); nested && clean != nil {
		return ErrScope
	}
	targets, err := reconcileExpired(ctx, db, tenant, id)
	if err != nil || len(targets) == 0 {
		return err
	}
	if clean == nil {
		return ErrScope
	}
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := clean(ctx, target); err != nil {
			return err
		}
	}
	remaining, err := reconcileExpired(ctx, db, tenant, id)
	if err != nil {
		return err
	}
	if len(remaining) != 0 {
		return ErrScope
	}
	return nil
}

func reconcileExpired(ctx context.Context, db *gorm.DB, tenant int, id string) ([]CleanupTarget, error) {
	var targets []CleanupTarget
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var job execution.TaskExecution
		if err := executions(tx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id=? AND execution_id=? AND module=? AND source=? AND task_type=? AND status=?",
				tenant, id, module, module, execution.TaskTypeKnowledgeBatchIndex, execution.ExecutionStatusFailed).
			First(&job).Error; err != nil {
			return err
		}
		if job.ErrorDetails["code"] != expiredCode || job.CompletedAt == nil || job.LeaseToken != nil {
			return ErrScope
		}
		return recoverBatch(tx, tenant, &job, &targets)
	})
	if err != nil {
		return nil, err
	}
	return targets, nil
}

func recoverBatch(tx *gorm.DB, tenant int, job *execution.TaskExecution, targets *[]CleanupTarget) error {
	reconcile := targets != nil
	p, config, err := describe(job)
	if err != nil || job.TenantID != tenant || job.Attempt != 1 || job.ExecutionAuthorizationID == nil ||
		*job.ExecutionAuthorizationID <= 0 || job.AuthorizationExpiresAt == nil {
		return ErrScope
	}
	slots, err := reservations(job, p, config)
	if err != nil {
		return err
	}
	var plan, states []byte
	var state string
	var canceled, unknown bool
	if err := tx.Raw(`SELECT plan,item_states,state,cancel_requested,unknown_remote_writes FROM knowledge_batch
		WHERE tenant=? AND library=? AND batch=? FOR UPDATE`, tenant, p.Library, p.Batch).
		Row().Scan(&plan, &states, &state, &canceled, &unknown); err != nil {
		return err
	}
	progress, err := planProgress(p, config, plan, states)
	if err != nil {
		return err
	}
	expected, err := batchOutcome(progress, canceled, unknown)
	if err != nil || expected != state {
		return ErrScope
	}
	if state != "running" {
		return nil
	}
	if reconcile && !unknown {
		return ErrScope
	}
	// Locks follow the frozen plan order. No generation is looked up by
	// source alone. A missing checkpoint is not a reason to adopt a writer.
	unresolved := false
	for _, entry := range config.Entries {
		key := fmt.Sprintf("%d:%s", entry.ItemID, entry.SourceDigest)
		generation := reservationID(p, job.Attempt, entry.ItemID)
		_, reserved := slots[generation.String()]
		switch progress[key] {
		case "succeeded":
			continue
		case "skipped", "pending":
			if reserved {
				return ErrScope
			}
			if progress[key] == "skipped" {
				continue
			}
		case "building", "failed", "canceled":
			if !reserved {
				// A missing slot is valid only before reservation. Never
				// silently drop a generation if metadata was overwritten.
				var exists bool
				if err := tx.Raw("SELECT EXISTS (SELECT FROM pdf_generation WHERE generation=?)", generation).Row().Scan(&exists); err != nil {
					return err
				}
				if exists {
					return ErrScope
				}
			} else {
				open, err := fenceInterrupted(tx, p, entry, generation)
				if err != nil {
					return err
				}
				if open {
					if reconcile {
						*targets = append(*targets, CleanupTarget{tenant, p.Library, entry.EngineID, entry.ItemID, generation})
					}
					unresolved = true
					continue
				}
			}
			if progress[key] != "building" {
				continue
			}
		default:
			return ErrScope
		}
		if canceled {
			progress[key] = "canceled"
		} else {
			progress[key] = "failed"
		}
	}
	if reconcile && unresolved {
		// Keep the barrier and original progress until every version is confirmed.
		return nil
	}
	// Initial expiry never clears a pre-existing unknown-write barrier.
	unknown = unresolved || (unknown && !reconcile)
	next, err := batchOutcome(progress, canceled, unknown)
	if err != nil {
		return err
	}
	body, err := json.Marshal(progress)
	if err != nil {
		return err
	}
	change := tx.Exec(`UPDATE knowledge_batch SET state=?,item_states=?::jsonb,unknown_remote_writes=?,
		updated_at=clock_timestamp() WHERE tenant=? AND library=? AND batch=? AND state='running'`,
		next, string(body), unknown, tenant, p.Library, p.Batch)
	if change.Error != nil {
		return change.Error
	}
	if change.RowsAffected != 1 {
		return ErrScope
	}
	return nil
}
