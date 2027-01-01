package executor

import (
	"database/sql"
	"errors"
	"os/exec"
	"testing"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/google/uuid"
)

func TestCloseSettled(t *testing.T) {
	for _, tc := range []struct{ first, last, batch, status string }{
		{"succeeded", "skipped", "succeeded", execution.ExecutionStatusSuccess},
		{"skipped", "skipped", "succeeded", execution.ExecutionStatusSuccess},
		{"failed", "succeeded", "partial_failed", execution.ExecutionStatusFailed},
		{"failed", "failed", "failed", execution.ExecutionStatusFailed},
	} {
		t.Run(tc.first+"-"+tc.last, func(t *testing.T) {
			db, ctx, a, _ := claimPair(t)
			var schema string
			must(t, db.Raw("SELECT current_schema()").Row().Scan(&schema))
			p := a.Grant.Pending
			// Use real owner transitions, not a Go reconstruction of the aggregate.
			cmd := exec.CommandContext(ctx, "venv/bin/python", "-m", "tests.batch_document_probe",
				schema, p.Batch, "settle", tc.first, tc.last)
			cmd.Dir = ".."
			must(t, cmd.Run())
			must(t, a.CloseSettled(ctx, db))
			var job execution.TaskExecution
			must(t, db.Where("execution_id=?", p.ID).First(&job).Error)
			if job.Status != tc.status || job.CompletedAt == nil || job.LeaseToken != nil ||
				job.LeaseExpiresAt != nil || job.LeaseOwner != nil || job.Attempt != 1 {
				t.Fatal("incorrect execution result")
			}
			var state, first, last string
			must(t, db.Raw(`SELECT state, item_states->>(plan->'entries'->0->>'idempotency_key'),
				item_states->>(plan->'entries'->1->>'idempotency_key') FROM knowledge_batch WHERE batch=?`,
				p.Batch).Row().Scan(&state, &first, &last))
			if state != tc.batch || first != tc.first || last != tc.last {
				t.Fatal("owner results not preserved")
			}
			if !errors.Is(a.CloseSettled(ctx, db), commonapi.ErrConflict) {
				t.Fatal("closed lease reused")
			}
		})
	}
}

func TestRejectUnsettled(t *testing.T) {
	db, ctx, a, second := claimPair(t)
	p := a.Grant.Pending
	for _, tc := range []struct {
		state, first, last string
		unknown            bool
	}{
		{"running", "succeeded", "building", false},
		{"canceled", "succeeded", "canceled", false},
		{"succeeded", "succeeded", "succeeded", true},
		{"succeeded", "failed", "skipped", false},
		{"succeeded", "succeeded", "pending", false},
		{"succeeded", "succeeded", "building", false},
		{"succeeded", "succeeded", "canceled", false},
		{"succeeded", "succeeded", "invalid", false},
		{"failed", "failed", "skipped", false},
		{"partial_failed", "failed", "failed", false},
		{"partial_failed", "skipped", "skipped", false},
	} {
		must(t, db.Exec(`UPDATE knowledge_batch SET state=?,unknown_remote_writes=?,
			item_states=jsonb_build_object(plan->'entries'->0->>'idempotency_key',?::text,?::text,?::text)
			WHERE batch=?`, tc.state, tc.unknown, tc.first, second, tc.last, p.Batch).Error)
		want := ErrScope
		if tc.unknown || tc.state == "running" || tc.state == "canceled" {
			want = sql.ErrNoRows
		}
		if err := a.CloseSettled(ctx, db); !errors.Is(err, want) {
			t.Fatalf("unexpected result for %+v: %v", tc, err)
		}
	}
	// A cancel request while the final item was in flight cannot erase the
	// settled outcome when no item was canceled.
	must(t, db.Exec(`UPDATE knowledge_batch SET state='succeeded',cancel_requested=true,
		item_states=jsonb_build_object(plan->'entries'->0->>'idempotency_key','succeeded','wrong','skipped')
		WHERE batch=?`, p.Batch).Error)
	if !errors.Is(a.CloseSettled(ctx, db), ErrScope) {
		t.Fatal("substituted key with same item count")
	}
	must(t, db.Exec(`UPDATE knowledge_batch SET item_states=(item_states-'wrong')||jsonb_build_object(?::text,'skipped')
		WHERE batch=?`, second, p.Batch).Error)
	stale := *a
	stale.Lease.Token = uuid.NewString()
	if !errors.Is(stale.CloseSettled(ctx, db), commonapi.ErrConflict) {
		t.Fatal("wrong lease")
	}
	stale = *a
	stale.Grant.AuthorizationID++
	if !errors.Is(stale.CloseSettled(ctx, db), ErrScope) {
		t.Fatal("wrong authorization")
	}
	must(t, a.CloseSettled(ctx, db))
}
