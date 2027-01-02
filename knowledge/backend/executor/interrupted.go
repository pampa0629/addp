package executor

import (
	"context"
	"fmt"

	"github.com/addp/common/execution"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Interrupt is called by the parent after it has closed the private pipes
// and reaped the child. It never takes over another attempt or publishes.
// Losing editor rights must not prevent the original worker from fencing
// its own failed write. An expired lease needs separate recovery.
func (r ReservedDocument) Interrupt(ctx context.Context, db *gorm.DB) error {
	a := r.attempt
	p := a.Grant.Pending
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, config, err := a.lockAttempt(ctx, tx)
		if err != nil {
			return err
		}
		var plan, states []byte
		var canceled, unknown bool
		if err := tx.Raw(`SELECT plan,item_states,cancel_requested,unknown_remote_writes FROM knowledge_batch
			WHERE tenant=? AND library=? AND batch=? AND state='running' FOR UPDATE`,
			p.Actor.Tenant, p.Library, p.Batch).Row().Scan(&plan, &states, &canceled, &unknown); err != nil {
			return err
		}
		progress, err := planProgress(p, config, plan, states)
		if err != nil {
			return err
		}
		for _, entry := range config.Entries {
			if entry.ItemID != r.item {
				continue
			}
			key := fmt.Sprintf("%d:%s", entry.ItemID, entry.SourceDigest)
			if progress[key] != "building" {
				return ErrScope
			}
			unresolved, err := fenceInterrupted(tx, p, entry, r.generation)
			if err != nil {
				return err
			}
			// A cancellation is only final for a confirmed item. Preserve
			// the existing batch barrier until all writes are reconciled.
			switch {
			case unresolved:
				if unknown {
					return execution.UpdateWithLease(ctx, executions(tx), a.Lease, nil)
				}
				unknown = true
			case canceled:
				progress[key] = "canceled"
			default:
				progress[key] = "failed"
			}
			state, err := batchOutcome(progress, canceled, unknown)
			if err != nil {
				return err
			}
			change := tx.Exec(`UPDATE knowledge_batch SET state=?,unknown_remote_writes=?,
				item_states=item_states||jsonb_build_object(?::text,?::text),updated_at=clock_timestamp()
				WHERE tenant=? AND library=? AND batch=?`,
				state, unknown, key, progress[key], p.Actor.Tenant, p.Library, p.Batch)
			if change.Error != nil {
				return change.Error
			}
			if change.RowsAffected != 1 {
				return ErrScope
			}
			return execution.UpdateWithLease(ctx, executions(tx), a.Lease, nil)
		}
		return ErrScope
	})
}

// A write registration, even without a task UID, can outlive the child.
// Only Delivery.reject or verified cleanup can prove a registered write closed.
func fenceInterrupted(tx *gorm.DB, p Pending, entry execution.KnowledgeDocument, generation uuid.UUID) (bool, error) {
	var state, code string
	var open bool
	if err := tx.Raw(`SELECT state,writer_open,COALESCE(failure_code,'') FROM pdf_generation
		WHERE generation=? AND tenant=? AND library=? AND engine=? AND item=? AND digest=?
		AND source_format=? AND git_blob IS NULL AND profile='' AND model_version IS NULL
		AND deployment IS NULL AND parts IS NULL FOR UPDATE`,
		generation, p.Actor.Tenant, p.Library, entry.EngineID, entry.ItemID, entry.SourceDigest, entry.Format).
		Row().Scan(&state, &open, &code); err != nil {
		return false, err
	}
	if state != "building" && state != "failed" && state != "retired" {
		return false, ErrScope
	}
	if !open {
		if state == "building" || (code != "publication_failed" && code != "index_write_reconciled") {
			return false, ErrScope
		}
		return false, nil
	}
	if code == "index_write_unknown" && state != "building" {
		return true, nil
	}
	if state == "failed" || code != "" {
		return false, ErrScope
	}
	var registered bool
	if err := tx.Raw(`SELECT EXISTS (SELECT FROM knowledge_index_delivery
		WHERE generation=? AND operation='write')`, generation).Row().Scan(&registered); err != nil {
		return false, err
	}
	code = "publication_failed"
	if registered {
		code = "index_write_unknown"
	}
	change := tx.Exec(`UPDATE pdf_generation SET state=CASE WHEN state='building' THEN 'failed' ELSE state END,
		writer_open=?,failure_code=? WHERE generation=?`, registered, code, generation)
	if change.Error != nil {
		return false, change.Error
	}
	if change.RowsAffected != 1 {
		return false, ErrScope
	}
	return registered, nil
}
