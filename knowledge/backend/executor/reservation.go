package executor

import (
	"context"
	"fmt"
	"io"

	"github.com/addp/common/execution"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ReservedDocument stays inside the executor. Do not accept a generation
// supplied by the client, the parser or a lookup of a live document.
type ReservedDocument struct {
	attempt    Attempt
	item       int64
	generation uuid.UUID
}

func (r ReservedDocument) Generation() uuid.UUID { return r.generation }

// ReserveDocument reserves a keyword-only generation without reading any
// document, writing the index or granting authority to publish it.
func (a Attempt) ReserveDocument(ctx context.Context, db *gorm.DB, item int64) (*ReservedDocument, error) {
	p := a.Grant.Pending
	r := ReservedDocument{attempt: a, item: item, generation: reservationID(p, a.Lease.Attempt, item)}
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		config, entry, err := a.lockDocument(ctx, tx, item)
		if err != nil {
			return err
		}
		// The partial unique index arbitrates a simultaneous online link.
		result := tx.Exec(`INSERT INTO pdf_generation
			(tenant,library,engine,item,generation,digest,source_format,state,profile)
			VALUES(?,?,?,?,?,?,?,'building','') ON CONFLICT DO NOTHING`,
			p.Actor.Tenant, p.Library, entry.EngineID, item, r.generation, entry.SourceDigest, entry.Format)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrScope
		}
		// An online writer may have entered failed/retired with an open
		// remote write while the insert waited for the unique index.
		if err := a.checkGeneration(tx, entry, r.generation); err != nil {
			return err
		}
		// Checkpoint the exact generation with the insert. An empty slot
		// distinguishes a crash after item claim but before reservation.
		job, err := execution.LockActiveLease(ctx, executions(tx), a.Lease)
		if err != nil {
			return err
		}
		slots, err := reservations(job, p, config)
		if err != nil {
			return err
		}
		key := r.generation.String()
		if _, exists := slots[key]; exists {
			return ErrScope
		}
		slots[key] = true
		return execution.UpdateWithLease(ctx, executions(tx), a.Lease, map[string]any{"metadata": job.Metadata})
	})
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// Check is a fresh local check. It cannot replace System or Security
// verification or a final lease fence in the publication transaction.
func (r ReservedDocument) Check(ctx context.Context, db *gorm.DB) error {
	_, err := r.attempt.documentScope(ctx, db, r.item, r.generation)
	return err
}

// GuardDocument runs the same private protocol with a fixed generation.
func (r ReservedDocument) GuardDocument(ctx context.Context, db *gorm.DB, requests io.Reader, replies io.Writer) error {
	return r.attempt.guardDocument(ctx, db, r.item, r.generation, requests, replies, nil, 0)
}

func (a Attempt) lockDocument(ctx context.Context, tx *gorm.DB, item int64) (*execution.KnowledgeBatch, *execution.KnowledgeDocument, error) {
	config, err := a.lockRunning(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	p := a.Grant.Pending
	var plan, states []byte
	if err := tx.Raw(`SELECT plan,item_states FROM knowledge_batch WHERE tenant=? AND library=? AND batch=?`,
		p.Actor.Tenant, p.Library, p.Batch).Row().Scan(&plan, &states); err != nil {
		return nil, nil, err
	}
	progress, err := planProgress(p, config, plan, states)
	if err != nil {
		return nil, nil, err
	}
	for i, entry := range config.Entries {
		if entry.ItemID == item && progress[fmt.Sprintf("%d:%s", item, entry.SourceDigest)] == "building" {
			return config, &config.Entries[i], nil
		}
	}
	return nil, nil, ErrScope
}

func (a Attempt) checkGeneration(tx *gorm.DB, entry *execution.KnowledgeDocument, reserved uuid.UUID) error {
	p := a.Grant.Pending
	// Before reservation no writer is allowed. Afterwards only the original
	// building row with its frozen identity may be present.
	var count int
	var matches bool
	err := tx.Raw(`WITH writers AS (
		SELECT generation=? AND state='building' AND writer_open
			AND digest=? AND source_format=? AND git_blob IS NULL AND profile='' AND model_version IS NULL
			AND deployment IS NULL AND parts IS NULL AND failure_code IS NULL AS matched
		FROM pdf_generation WHERE tenant=? AND library=? AND engine=? AND item=?
		AND (writer_open OR state IN ('building','active')) FOR SHARE)
		SELECT count(*), COALESCE(bool_and(matched), false) FROM writers`,
		reserved, entry.SourceDigest, entry.Format, p.Actor.Tenant, p.Library, entry.EngineID, entry.ItemID).Row().Scan(&count, &matches)
	if err != nil {
		return err
	}
	if (reserved == uuid.Nil && count != 0) || (reserved != uuid.Nil && (count != 1 || !matches)) {
		return ErrScope
	}
	// The lease may outlive the authorization. Check both after any wait.
	var n int64
	if err := execution.WithActiveLease(executions(tx), a.Lease).Where("authorization_expires_at > clock_timestamp()").Count(&n).Error; err != nil {
		return err
	}
	if n != 1 {
		return ErrScope
	}
	return nil
}
