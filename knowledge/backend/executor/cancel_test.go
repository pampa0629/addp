package executor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/addp/common/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func claimPair(t *testing.T) (*gorm.DB, context.Context, *Attempt, string) {
	t.Helper()
	db := postgresDB(t)
	ctx := actor(t.Context(), "31")
	id, _ := seed(t, db, 910)
	config, _, _ := manifest(id, 910)
	doc := config.Entries[0]
	doc.ItemID, doc.StorageRef, doc.RelativePath = 911, "docs/b.txt", "资料/b.txt"
	doc.Fingerprint = models.GenerateItemFingerprint(doc.EngineID, doc.StorageRef)
	config.Entries = append(config.Entries, doc)
	raw, err := json.Marshal(config)
	must(t, err)
	second := fmt.Sprintf("%d:%s", doc.ItemID, doc.SourceDigest)
	entry, err := json.Marshal(map[string]any{"item": doc.ItemID, "relative_path": doc.RelativePath, "source_digest": doc.SourceDigest, "idempotency_key": second})
	must(t, err)
	must(t, db.Exec(`UPDATE knowledge_batch SET plan=jsonb_insert(plan,'{entries,1}',?::jsonb),
		item_states=item_states||jsonb_build_object(?::text,'pending') WHERE batch=?`, string(entry), second, id).Error)
	p, err := Prepare(ctx, db, 7, raw)
	must(t, err)
	must(t, Bind(ctx, db, grant(p), [][]int64{{1}, {1}}))
	a, err := ClaimNext(ctx, db, 7, "worker", time.Minute)
	must(t, err)
	if a == nil {
		t.Fatal("not claimed")
	}
	return db, ctx, a, second
}

func TestCloseCanceledAttempt(t *testing.T) {
	db, ctx, a, second := claimPair(t)
	p := a.Grant.Pending
	id := p.Batch
	if !errors.Is(a.CloseCanceled(ctx, db), sql.ErrNoRows) {
		t.Fatal("no owner cancellation")
	}

	// Same durable states as Python request_cancel + complete_item. A late
	// result alone does not prove reconciliation of all outstanding writes.
	record := func(state, first, last string, unknown bool) {
		t.Helper()
		must(t, db.Exec(`UPDATE knowledge_batch SET state=?,cancel_requested=true,unknown_remote_writes=?,
			item_states=jsonb_build_object(plan->'entries'->0->>'idempotency_key',?::text,?::text,?::text)
			WHERE batch=?`, state, unknown, first, second, last, id).Error)
	}
	record("running", "building", "canceled", true)
	if !errors.Is(a.CloseCanceled(ctx, db), sql.ErrNoRows) {
		t.Fatal("open writer")
	}
	record("running", "succeeded", "canceled", true)
	if !errors.Is(a.CloseCanceled(ctx, db), sql.ErrNoRows) {
		t.Fatal("unreconciled writes")
	}
	record("canceled", "succeeded", "canceled", true)
	if !errors.Is(a.CloseCanceled(ctx, db), sql.ErrNoRows) {
		t.Fatal("ignored unknown marker")
	}
	for _, invalid := range []string{"pending", "building", "invalid"} {
		record("canceled", invalid, "canceled", false)
		if !errors.Is(a.CloseCanceled(ctx, db), ErrScope) {
			t.Fatal("invalid prior outcome", invalid)
		}
	}
	record("canceled", "succeeded", "failed", false)
	if !errors.Is(a.CloseCanceled(ctx, db), ErrScope) {
		t.Fatal("no item canceled")
	}
	record("canceled", "succeeded", "canceled", false)
	stale := *a
	stale.Lease.Token = uuid.NewString()
	if !errors.Is(stale.CloseCanceled(ctx, db), commonapi.ErrConflict) {
		t.Fatal("wrong lease")
	}
	stale = *a
	stale.Grant.AuthorizationID++
	if !errors.Is(stale.CloseCanceled(ctx, db), ErrScope) {
		t.Fatal("wrong authorization")
	}
	must(t, db.Exec("UPDATE library_member SET role='viewer'").Error)
	must(t, a.CloseCanceled(ctx, db))
	if !errors.Is(execution.CompleteWithLease(ctx, db, a.Lease, execution.ExecutionStatusSuccess, nil), commonapi.ErrConflict) ||
		!errors.Is(execution.RenewLease(ctx, db, a.Lease, time.Minute), commonapi.ErrConflict) {
		t.Fatal("late write accepted")
	}
	var job execution.TaskExecution
	must(t, db.Where("execution_id=?", p.ID).First(&job).Error)
	if job.Status != execution.ExecutionStatusCancelled || job.Attempt != 1 || job.CompletedAt == nil ||
		job.LeaseToken != nil || job.LeaseOwner != nil || job.LeaseExpiresAt != nil {
		t.Fatal("execution not closed")
	}
	var prior string
	must(t, db.Raw("SELECT item_states->>(plan->'entries'->0->>'idempotency_key') FROM knowledge_batch WHERE batch=?", id).Row().Scan(&prior))
	if prior != "succeeded" {
		t.Fatal("prior success overwritten")
	}
}
