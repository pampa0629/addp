package executor

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func expectInterrupted(t *testing.T, db *gorm.DB, state, outcome, generation, code string, open, unknown bool) {
	t.Helper()
	var ok bool
	must(t, db.Raw(`SELECT EXISTS (SELECT FROM knowledge_batch WHERE state=?
		AND item_states->>(plan->'entries'->0->>'idempotency_key')=? AND unknown_remote_writes=?)
		AND EXISTS (SELECT FROM pdf_generation WHERE state=? AND writer_open=? AND parts IS NULL
		AND COALESCE(failure_code,'')=?)`, state, outcome, unknown, generation, open, code).Row().Scan(&ok))
	if !ok {
		t.Fatal("inconsistent interruption", state, outcome, generation, code, open, unknown)
	}
}

func TestInterruptedDocument(t *testing.T) {
	ctx := t.Context()
	db, s, m := publicationFixture(t, time.Minute)
	for _, tc := range []struct{ name, change string }{
		{"changed-plan", "UPDATE knowledge_batch SET plan=jsonb_set(plan,'{entries,0,item}','911')"},
		{"changed-source", "UPDATE pdf_generation SET digest=repeat('e',64)"},
		{"different-generation", "DELETE FROM knowledge_index_delivery; UPDATE pdf_generation SET generation=gen_random_uuid()"},
		{"unexpected-failure", "UPDATE pdf_generation SET state='failed',failure_code='other'"},
		{"lost-progress", "UPDATE knowledge_batch SET item_states='{}'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := db.Begin()
			defer tx.Rollback()
			must(t, tx.Exec(tc.change).Error)
			if s.Interrupt(ctx, tx) == nil {
				t.Fatal("unowned work interrupted")
			}
		})
	}
	bad := s
	bad.attempt.Lease.Token = uuid.NewString()
	if bad.Interrupt(ctx, db) == nil {
		t.Fatal("wrong lease accepted")
	}
	assertUnpublished(t, db)
	t.Run("pre-dispatch", func(t *testing.T) {
		tx := db.Begin()
		defer tx.Rollback()
		must(t, tx.Exec("DELETE FROM knowledge_index_delivery").Error)
		must(t, tx.Exec("DELETE FROM library_member").Error)
		must(t, s.Interrupt(ctx, tx))
		expectInterrupted(t, tx, "failed", "failed", "failed", "publication_failed", false, false)
		if s.Interrupt(ctx, tx) == nil || s.Check(ctx, tx) == nil {
			t.Fatal("released reservation reused")
		}
		must(t, s.attempt.CloseSettled(ctx, tx))
	})
	t.Run("writer-already-rejected", func(t *testing.T) {
		tx := db.Begin()
		defer tx.Rollback()
		must(t, tx.Exec("UPDATE pdf_generation SET state='failed',writer_open=false,failure_code='publication_failed'").Error)
		must(t, s.Interrupt(ctx, tx))
		expectInterrupted(t, tx, "failed", "failed", "failed", "publication_failed", false, false)
	})
	for _, tc := range []struct{ name, change string }{
		{"unconfirmed", "UPDATE knowledge_index_delivery SET task_uid=NULL,enqueued_at=NULL"},
		{"receipt-only", "UPDATE library_member SET role='viewer'"},
		{"cancel", "UPDATE knowledge_batch SET cancel_requested=true,unknown_remote_writes=true"},
		{"writer-already-unknown", "UPDATE pdf_generation SET state='failed',failure_code='index_write_unknown'"},
		{"retired", "UPDATE pdf_generation SET state='retired'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := db.Begin()
			defer tx.Rollback()
			must(t, tx.Exec(tc.change).Error)
			must(t, s.Interrupt(ctx, tx))
			must(t, s.Interrupt(ctx, tx))
			state := "failed"
			if tc.name == "retired" {
				state = "retired"
			}
			expectInterrupted(t, tx, "running", "building", state, "index_write_unknown", true, true)
			if s.commit(ctx, tx, m) == nil || s.attempt.CloseSettled(ctx, tx) == nil || s.attempt.CloseCanceled(ctx, tx) == nil {
				t.Fatal("unresolved write permitted settlement")
			}
			// Simulate only the state recorded by verified index cleanup.
			must(t, tx.Exec("UPDATE pdf_generation SET writer_open=false,failure_code='index_write_reconciled'").Error)
			must(t, s.Interrupt(ctx, tx))
			outcome := "failed"
			if tc.name == "cancel" {
				outcome = "canceled"
			}
			expectInterrupted(t, tx, "running", outcome, state, "index_write_reconciled", false, true)
		})
	}
	must(t, s.commit(ctx, db, m))
	if s.Interrupt(ctx, db) == nil {
		t.Fatal("interrupted committed version")
	}
	must(t, s.attempt.CloseSettled(ctx, db))
}

func TestInterruptLeaseExpiresAtGeneration(t *testing.T) {
	db, s, _ := publicationFixture(t, 3*time.Second)
	var until time.Time
	must(t, db.Raw("SELECT lease_expires_at FROM common.task_executions WHERE execution_id=?", s.attempt.Lease.ExecutionID).Row().Scan(&until))
	tx := db.Begin()
	defer tx.Rollback()
	var pid int
	must(t, tx.Raw("SELECT pg_backend_pid() FROM pdf_generation FOR UPDATE").Row().Scan(&pid))
	done := make(chan error, 1)
	go func() { done <- s.Interrupt(t.Context(), db) }()
	waitForBlock(t, tx, pid, done)
	must(t, tx.Exec("SELECT pg_sleep_until(?)", until).Error)
	must(t, tx.Rollback().Error)
	if <-done == nil {
		t.Fatal("expired lease changed interruption state")
	}
	assertUnpublished(t, db)
}
