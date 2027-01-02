package executor

import (
	"context"
	"time"

	"github.com/addp/common/execution"
	"gorm.io/gorm"
)

type Attempt struct {
	Grant Grant
	Lease execution.Lease
}

// ClaimNext starts an execution, not an individual document. No worker may
// use its lease for a document until the owner's per-item checks pass.
func ClaimNext(ctx context.Context, db *gorm.DB, tenant int, worker string, ttl time.Duration) (*Attempt, error) {
	return Runner{Worker: worker, LeaseDuration: ttl}.claimNext(ctx, db, tenant)
}

func (r Runner) claimNext(ctx context.Context, db *gorm.DB, tenant int) (*Attempt, error) {
	if tenant <= 0 || r.Worker == "" || r.LeaseDuration < time.Microsecond {
		return nil, ErrScope
	}
	var result *Attempt
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Skip ineligible batches, including documents linked online after binding.
		// lockReady checks again after acquiring the owner locks.
		eligible := executions(tx).Where(`tenant_id=? AND source=? AND attempt=0 AND max_attempts=1
            AND execution_authorization_id>0 AND authorization_expires_at>clock_timestamp()
            AND EXISTS (SELECT 1 FROM knowledge_batch b JOIN library l ON (l.tenant,l.id)=(b.tenant,b.library)
                WHERE b.tenant=task_executions.tenant_id AND b.batch::text=task_executions.source_task_id
                AND b.state='planned' AND NOT b.cancel_requested AND NOT b.unknown_remote_writes
                AND NOT EXISTS (SELECT 1 FROM pdf_generation g
                    JOIN jsonb_to_recordset(task_executions.execution_config->'entries') d(engine_id bigint,item_id bigint)
                      ON (g.engine,g.item)=(d.engine_id,d.item_id)
                    WHERE g.tenant=b.tenant AND g.library=b.library AND g.state IN ('building','active'))
                AND (l.owner_membership=task_executions.actor_tenant_membership_id OR EXISTS (
                    SELECT 1 FROM library_member m WHERE m.tenant=b.tenant AND m.library=b.library
                    AND m.membership=task_executions.actor_tenant_membership_id AND m.role='editor')))`, tenant, module)
		if r.ExecutionID != "" {
			// Scope the lock itself. A canceled, previously claimed or locked
			// target must never cause another pending execution to be claimed.
			eligible = eligible.Where("execution_id=?", r.ExecutionID)
		}
		if r.textOnly {
			// Leave the entire batch for a PDF-capable deployment, including
			// when only a later document needs the reader.
			eligible = eligible.Where(`NOT (execution_config->'entries' @> '[{"format":"pdf"}]'::jsonb)`)
		}
		id, err := execution.LockNextPending(ctx, eligible, module, execution.TaskTypeKnowledgeBatchIndex)
		if err != nil || id == nil {
			return err
		}
		job, err := lockedPending(tx, *id)
		if err != nil {
			return err
		}
		p, config, err := describe(job)
		if err != nil {
			return err
		}
		if err := lockReady(tx, p, config); err != nil {
			return err
		}
		change := tx.Exec(`UPDATE knowledge_batch SET state='running',updated_at=clock_timestamp()
                WHERE tenant=? AND library=? AND batch=? AND state='planned'`, tenant, p.Library, p.Batch)
		if change.Error != nil {
			return change.Error
		}
		if change.RowsAffected != 1 {
			return ErrScope
		}
		_, lease, err := execution.ClaimPending(ctx, executions(tx), *id, execution.ClaimOptions{
			Module: module, Source: module, TaskType: execution.TaskTypeKnowledgeBatchIndex,
			WorkerID: r.Worker, LeaseDuration: r.LeaseDuration, RequireAuthorization: true,
		}, job.AuthorizationExpiresAt)
		if err != nil {
			return err
		}
		result = &Attempt{Grant: Grant{p, *job.ExecutionAuthorizationID, job.AuthorizationExpiresAt.UTC()}, Lease: *lease}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// lockAttempt checks the identity even when acting only to close a lease.
// A cancellation does not grant permission to read, renew or publish.
func (a Attempt) lockAttempt(ctx context.Context, tx *gorm.DB) (*execution.TaskExecution, *execution.KnowledgeBatch, error) {
	if a.Lease.Attempt != 1 {
		return nil, nil, ErrScope
	}
	job, err := execution.LockActiveLease(ctx, executions(tx), a.Lease)
	if err != nil {
		return nil, nil, err
	}
	p, config, err := describe(job)
	if err != nil || p != a.Grant.Pending || job.ExecutionAuthorizationID == nil ||
		*job.ExecutionAuthorizationID != a.Grant.AuthorizationID || job.AuthorizationExpiresAt == nil ||
		!job.AuthorizationExpiresAt.Equal(a.Grant.ExpiresAt) {
		return nil, nil, ErrScope
	}
	return job, config, nil
}

// Lock the execution before the batch, then sample database time after all waits.
func (a Attempt) lockRunning(ctx context.Context, tx *gorm.DB) (*execution.KnowledgeBatch, error) {
	job, config, err := a.lockAttempt(ctx, tx)
	if err != nil {
		return nil, err
	}
	p := a.Grant.Pending
	var ok bool
	if err := tx.Raw(`SELECT true FROM knowledge_batch WHERE tenant=? AND library=? AND batch=?
		AND state='running' AND NOT cancel_requested AND NOT unknown_remote_writes FOR UPDATE`,
		p.Actor.Tenant, p.Library, p.Batch).Row().Scan(&ok); err != nil {
		return nil, err
	}
	if err := lockEditor(tx, p); err != nil {
		return nil, err
	}
	now, err := execution.DatabaseNow(tx)
	if err != nil {
		return nil, err
	}
	if !now.Before(a.Grant.ExpiresAt) || !now.Before(*job.LeaseExpiresAt) {
		return nil, ErrScope
	}
	return config, nil
}

// Renew brackets external System and protection revalidation with local
// checks. No SQL lock is held during an external call.
func (a Attempt) Renew(ctx context.Context, db *gorm.DB, ttl time.Duration, verify func(context.Context, Attempt) error) error {
	if verify == nil || ttl < time.Microsecond {
		return ErrScope
	}
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, err := a.lockRunning(ctx, tx)
		return err
	}); err != nil {
		return err
	}
	if err := verify(ctx, a); err != nil {
		return err
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := a.lockRunning(ctx, tx); err != nil {
			return err
		}
		return execution.RenewLeaseBefore(ctx, executions(tx), a.Lease, ttl, &a.Grant.ExpiresAt)
	})
}

// CloseUnstarted reconciles the existing Knowledge cancellation marker. It
// cannot clear a running lease, infer cancellation from a missing row, or
// declare that an in-flight remote effect has stopped.
func CloseUnstarted(ctx context.Context, db *gorm.DB, p Pending) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		job, err := lockedPending(tx, p.identity())
		if err != nil {
			return err
		}
		saved, config, err := describe(job)
		if err != nil || saved != p {
			return ErrScope
		}
		if err := lockCanceled(tx, p, config); err != nil {
			return err
		}
		return execution.CancelUnstarted(ctx, executions(tx), p.identity())
	})
}

// CloseCanceled only reconciles an already settled owner cancellation. The
// owner has verified remote effects. Revocation must not keep a lease alive.
func (a Attempt) CloseCanceled(ctx context.Context, db *gorm.DB) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, config, err := a.lockAttempt(ctx, tx)
		if err != nil {
			return err
		}
		if err := lockCanceled(tx, a.Grant.Pending, config, "succeeded", "skipped", "failed"); err != nil {
			return err
		}
		return execution.CompleteWithLease(ctx, executions(tx), a.Lease, execution.ExecutionStatusCancelled, nil)
	})
}

func lockCanceled(tx *gorm.DB, p Pending, config *execution.KnowledgeBatch, prior ...string) error {
	var plan, states []byte
	if err := tx.Raw(`SELECT plan,item_states FROM knowledge_batch WHERE tenant=? AND library=? AND batch=?
		AND state='canceled' AND cancel_requested AND NOT unknown_remote_writes FOR UPDATE`,
		p.Actor.Tenant, p.Library, p.Batch).Row().Scan(&plan, &states); err != nil {
		return err
	}
	return matchPlan(p, config, plan, states, "canceled", prior...)
}

// CloseSettled records the owner's already committed outcomes. It cannot
// authorize a publication or clear an outstanding write. A cancel request
// that stopped no items does not replace the owner's actual final state.
func (a Attempt) CloseSettled(ctx context.Context, db *gorm.DB) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, config, err := a.lockAttempt(ctx, tx)
		if err != nil {
			return err
		}
		p := a.Grant.Pending
		var state string
		var plan, states []byte
		if err := tx.Raw(`SELECT state, plan, item_states FROM knowledge_batch
			WHERE tenant=? AND library=? AND batch=? AND NOT unknown_remote_writes
			AND state IN ('succeeded','failed','partial_failed') FOR UPDATE`,
			p.Actor.Tenant, p.Library, p.Batch).Row().Scan(&state, &plan, &states); err != nil {
			return err
		}
		progress, err := planProgress(p, config, plan, states)
		if err != nil {
			return err
		}
		expected, err := batchOutcome(progress, false, false)
		if err != nil || expected != state {
			return ErrScope
		}
		// Common has no partial outcome. Keep per-item facts in Knowledge.
		status := execution.ExecutionStatusFailed
		if state == "succeeded" {
			status = execution.ExecutionStatusSuccess
		}
		return execution.CompleteWithLease(ctx, executions(tx), a.Lease, status, nil)
	})
}

type batchProgress struct {
	items             map[string]string
	state             string
	canceled, unknown bool
}

// Dispatch and recovery must agree on the frozen plan and durable state.
// Both take the execution lock before locking this batch.
func lockBatchProgress(tx *gorm.DB, p Pending, config *execution.KnowledgeBatch) (batchProgress, error) {
	var b batchProgress
	var plan, states []byte
	if err := tx.Raw(`SELECT plan,item_states,state,cancel_requested,unknown_remote_writes FROM knowledge_batch
		WHERE tenant=? AND library=? AND batch=? FOR UPDATE`, p.Actor.Tenant, p.Library, p.Batch).
		Row().Scan(&plan, &states, &b.state, &b.canceled, &b.unknown); err != nil {
		return batchProgress{}, err
	}
	items, err := planProgress(p, config, plan, states)
	if err != nil {
		return batchProgress{}, err
	}
	expected, err := batchOutcome(items, b.canceled, b.unknown)
	if err != nil || expected != b.state {
		return batchProgress{}, ErrScope
	}
	b.items = items
	return b, nil
}

// batchOutcome checks the same durable projection as Python aggregate_batch_state
// when the executor validates a publication, stops a child or closes a lease.
func batchOutcome(progress map[string]string, canceled, unknown bool) (string, error) {
	var stopped, failed, successful bool
	for _, value := range progress {
		switch value {
		case "pending", "building":
			unknown = true
		case "failed":
			failed = true
		case "succeeded", "skipped":
			successful = true
		case "canceled":
			if !canceled {
				return "", ErrScope
			}
			stopped = true
		default:
			return "", ErrScope
		}
	}
	switch {
	case len(progress) == 0:
		return "", ErrScope
	case unknown:
		return "running", nil
	case stopped:
		return "canceled", nil
	case failed && successful:
		return "partial_failed", nil
	case failed:
		return "failed", nil
	default:
		return "succeeded", nil
	}
}
