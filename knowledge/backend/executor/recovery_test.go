package executor

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/addp/common/execution"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func expireJob(t *testing.T, db *gorm.DB, a Attempt) {
	t.Helper()
	change := db.Exec("UPDATE common.task_executions SET lease_expires_at=clock_timestamp() WHERE execution_id=?", a.Lease.ExecutionID)
	must(t, change.Error)
	if change.RowsAffected != 1 {
		t.Fatal("missing fixture")
	}
}

func expectExpired(t *testing.T, db *gorm.DB, a Attempt) {
	t.Helper()
	var job execution.TaskExecution
	must(t, db.Where("execution_id=?", a.Lease.ExecutionID).First(&job).Error)
	if job.Status != execution.ExecutionStatusFailed || job.ErrorDetails["code"] != expiredCode ||
		job.Attempt != 1 || job.CompletedAt == nil || job.LeaseToken != nil || job.LeaseOwner != nil ||
		job.LeaseExpiresAt != nil || job.ExecutionTimeMs == nil || job.StartedAt == nil {
		t.Fatal("expiry not closed as a single failed attempt")
	}
	if err := execution.UpdateWithLease(t.Context(), db, a.Lease, nil); err == nil {
		t.Fatal("expired worker updated the recovered execution")
	}
}

func TestExpiredRecovery(t *testing.T) {
	ctx := t.Context()
	db, s, m := publicationFixture(t, time.Minute)
	a := s.attempt
	id := a.Lease.ExecutionID
	if got, err := RecoverNextExpired(ctx, db, 7); err != nil || got != "" {
		t.Fatal("live job recovered")
	}
	expireJob(t, db, a)
	if got, err := RecoverNextExpired(ctx, db, 8); err != nil || got != "" {
		t.Fatal("wrong tenant recovered")
	}
	for _, tc := range []struct{ name, query string }{
		{"lost checkpoint", "UPDATE common.task_executions SET metadata='{}' WHERE execution_id=?"},
		{"missing slot", "UPDATE common.task_executions SET metadata=jsonb_build_object('knowledge_reservations','{}'::jsonb) WHERE execution_id=?"},
		{"foreign slot", "UPDATE common.task_executions SET metadata=jsonb_build_object('knowledge_reservations',jsonb_build_object(gen_random_uuid()::text,true)) WHERE execution_id=?"},
		{"changed generation", "UPDATE pdf_generation SET digest=repeat('c',64)"},
		{"changed plan", "UPDATE knowledge_batch SET plan=jsonb_set(plan,'{entries,0,relative_path}',to_jsonb('unplanned.txt'::text))"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := db.Begin()
			defer tx.Rollback()
			if strings.Contains(tc.query, "?") {
				must(t, tx.Exec(tc.query, id).Error)
			} else {
				must(t, tx.Exec(tc.query).Error)
			}
			if got, err := RecoverNextExpired(ctx, tx, 7); err == nil || got != "" {
				t.Fatal("inconsistent evidence recovered")
			}
			assertUnpublished(t, tx)
		})
	}
	// A receipt does not establish a terminal task. Revocation cannot
	// strand recovery and must not grant a new read.
	must(t, db.Exec("DELETE FROM library_member").Error)
	must(t, db.Exec("UPDATE knowledge_index_delivery SET task_uid=NULL,enqueued_at=NULL").Error)
	must(t, db.Exec("UPDATE knowledge_batch SET cancel_requested=true,unknown_remote_writes=true").Error)
	var wg sync.WaitGroup
	got := make([]string, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], errs[i] = RecoverNextExpired(ctx, db, 7)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		must(t, err)
	}
	if got[0]+got[1] != id {
		t.Fatal("expected one recovery")
	}
	expectExpired(t, db, a)
	expectInterrupted(t, db, "running", "building", "failed", "index_write_unknown", true, true)
	if s.commit(ctx, db, m) == nil || s.Interrupt(ctx, db) == nil || s.Check(ctx, db) == nil {
		t.Fatal("late operation accepted")
	}
	if !errors.Is(ReconcileExpired(ctx, db, 7, id, nil), ErrScope) || ReconcileExpired(ctx, db, 8, id, nil) == nil {
		t.Fatal("cleared unresolved task")
	}
	calls := 0
	unconfirmed := func(_ context.Context, target CleanupTarget) error {
		calls++
		if target != (CleanupTarget{7, 1, 4, 910, s.Generation()}) {
			t.Fatal("wrong cleanup scope")
		}
		return nil // Child exit alone does not establish cleanup.
	}
	tx := db.Begin()
	defer tx.Rollback()
	if !errors.Is(ReconcileExpired(ctx, tx, 7, id, unconfirmed), ErrScope) || calls != 0 {
		t.Fatal("external cleanup allowed inside transaction")
	}
	must(t, tx.Rollback().Error)
	if !errors.Is(ReconcileExpired(ctx, db, 7, id, unconfirmed), ErrScope) || calls != 1 {
		t.Fatal("accepted callback without durable evidence")
	}
	expectInterrupted(t, db, "running", "building", "failed", "index_write_unknown", true, true)
	must(t, db.Exec("UPDATE pdf_generation SET writer_open=false,failure_code='index_write_reconciled'").Error)
	must(t, ReconcileExpired(ctx, db, 7, id, nil))
	must(t, ReconcileExpired(ctx, db, 7, id, unconfirmed))
	if calls != 1 {
		t.Fatal("completed cleanup replayed")
	}
	expectInterrupted(t, db, "canceled", "canceled", "failed", "index_write_reconciled", false, false)
}

func TestExpireBeforeAndAfterPublication(t *testing.T) {
	ctx := t.Context()
	db, s, m := publicationFixture(t, time.Minute)
	t.Run("prior to dispatch", func(t *testing.T) {
		tx := db.Begin()
		defer tx.Rollback()
		must(t, tx.Exec("DELETE FROM knowledge_index_delivery").Error)
		expireJob(t, tx, s.attempt)
		got, err := RecoverNextExpired(ctx, tx, 7)
		must(t, err)
		if got != s.attempt.Lease.ExecutionID {
			t.Fatal("no recovery")
		}
		expectInterrupted(t, tx, "failed", "failed", "failed", "publication_failed", false, false)
		expectExpired(t, tx, s.attempt)
	})
	must(t, s.commit(ctx, db, m))
	expireJob(t, db, s.attempt)
	_, err := RecoverNextExpired(ctx, db, 7)
	must(t, err)
	expectExpired(t, db, s.attempt)
	var intact bool
	must(t, db.Raw(`SELECT EXISTS (SELECT FROM knowledge_batch WHERE state='succeeded')
		AND EXISTS (SELECT FROM pdf_generation JOIN knowledge_generation_protection USING(generation)
			WHERE generation=? AND state='active' AND NOT writer_open AND parts IS NOT NULL)`, s.Generation()).Row().Scan(&intact))
	if !intact {
		t.Fatal("committed result lost during expiry")
	}
}

func TestExpireBeforeDispatch(t *testing.T) {
	db, ctx, a, _ := claimPair(t)
	expireJob(t, db, *a)
	id, err := RecoverNextExpired(ctx, db, 7)
	must(t, err)
	if id != a.Lease.ExecutionID {
		t.Fatal("missing expired job")
	}
	var failed bool
	must(t, db.Raw(`SELECT state='failed' AND NOT unknown_remote_writes
		AND (SELECT count(*) FROM jsonb_each_text(item_states) WHERE value='failed')=2
		AND NOT EXISTS (SELECT FROM pdf_generation) FROM knowledge_batch`).Row().Scan(&failed))
	if !failed {
		t.Fatal("pending items left behind or new version created")
	}
	if got, err := RecoverNextExpired(ctx, db, 7); err != nil || got != "" {
		t.Fatal("expired execution recovered twice")
	}
	expectExpired(t, db, *a)
}

func TestExpireBeforeReservation(t *testing.T) {
	db, ctx, a, second := claimPair(t)
	online := uuid.New()
	must(t, db.Exec(`UPDATE knowledge_batch SET item_states=jsonb_build_object(
		plan->'entries'->0->>'idempotency_key','building',?::text,'succeeded')`, second).Error)
	must(t, db.Exec(`INSERT INTO pdf_generation(tenant,library,engine,item,generation,digest,state,profile)
		VALUES(7,1,4,910,?,repeat('a',64),'building','')`, online).Error)
	expireJob(t, db, *a)
	_, err := RecoverNextExpired(ctx, db, 7)
	must(t, err)
	expectExpired(t, db, *a)
	expectInterrupted(t, db, "partial_failed", "failed", "building", "", true, false)
}

func reservedPair(t *testing.T) (*gorm.DB, context.Context, *Attempt, *ReservedDocument, *ReservedDocument) {
	t.Helper()
	db, ctx, a, second := claimPair(t)
	migration, err := os.ReadFile("../migrations/000008_index_delivery.sql")
	must(t, err)
	must(t, db.Exec(string(migration)).Error)
	must(t, db.Exec(`UPDATE knowledge_batch SET item_states=jsonb_build_object(
		plan->'entries'->0->>'idempotency_key','building',?::text,'building')`, second).Error)
	first, err := a.ReserveDocument(ctx, db, 910)
	must(t, err)
	last, err := a.ReserveDocument(ctx, db, 911)
	must(t, err)
	return db, ctx, a, first, last
}

func TestResumeInterruptedCleanup(t *testing.T) {
	db, ctx, a, first, last := reservedPair(t)
	must(t, db.Exec(`INSERT INTO knowledge_index_delivery(generation,operation,endpoint_hash)
		SELECT generation,'write',repeat('a',64) FROM pdf_generation`).Error)
	expireJob(t, db, *a)
	id, err := RecoverNextExpired(ctx, db, 7)
	must(t, err)

	var calls []uuid.UUID
	clean := func(ctx context.Context, target CleanupTarget) error {
		calls = append(calls, target.Generation)
		if len(calls) == 2 {
			return context.Canceled
		}
		// Emulate only the durable result of confirmed external cleanup.
		return db.WithContext(ctx).Exec(`UPDATE pdf_generation SET writer_open=false,
			failure_code='index_write_reconciled' WHERE generation=?`, target.Generation).Error
	}
	if !errors.Is(ReconcileExpired(ctx, db, 7, id, clean), context.Canceled) {
		t.Fatal("interruption lost")
	}
	expectInterrupted(t, db, "running", "building", "failed", "index_write_unknown", true, true)
	must(t, ReconcileExpired(ctx, db, 7, id, clean))
	if len(calls) != 3 || calls[0] != first.Generation() || calls[1] != last.Generation() || calls[2] != last.Generation() {
		t.Fatal("cleanup did not resume at remaining version")
	}
	expectInterrupted(t, db, "failed", "failed", "failed", "index_write_reconciled", false, false)
}

func TestExpiredRollback(t *testing.T) {
	db, ctx, a, first, last := reservedPair(t)
	must(t, db.Exec("UPDATE pdf_generation SET source_format='markdown' WHERE generation=?", last.Generation()).Error)
	expireJob(t, db, *a)
	if got, err := RecoverNextExpired(ctx, db, 7); err == nil || got != "" {
		t.Fatal("accepted substituted second item")
	}
	var intact bool
	must(t, db.Raw("SELECT writer_open AND state='building' FROM pdf_generation WHERE generation=?", first.Generation()).Row().Scan(&intact))
	if !intact {
		t.Fatal("first version escaped rollback")
	}
	must(t, db.Exec("UPDATE pdf_generation SET source_format='text' WHERE generation=?", last.Generation()).Error)
	_, err := RecoverNextExpired(ctx, db, 7)
	must(t, err)
	expectExpired(t, db, *a)
}
