package schema

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// CheckExecutionResources runs on a gate-owned pool. Only the test restricts it
// to one slot so a leaked cursor or transaction blocks the very next operation.
func CheckExecutionResources(t *testing.T, db *gorm.DB, boundary func()) {
	t.Helper()
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	previous := pool.Stats().MaxOpenConnections
	pool.SetMaxOpenConns(1)
	defer pool.SetMaxOpenConns(previous)
	opts := execution.ClaimOptions{
		Module: execution.ModuleMeta, TaskType: uuid.NewString(), Source: execution.ModuleMeta,
		WorkerID: "pool-worker", LeaseDuration: time.Minute,
	}
	const rounds = 8
	var last execution.Lease
	for phase := 0; phase < 2; phase++ {
		if phase == 1 {
			if boundary != nil {
				boundary()
			}
			// Check the committed result before testing a stale worker replay.
			checkFinishedAttempt(t, db, last)
		}
		base := pool.Stats()
		var session uint64
		for round := 0; round < rounds; round++ {
			last = runExecutionRound(t, db, pool, opts, round == 0)
			checkFinishedAttempt(t, db, last)
			if db.Dialector.Name() == "mysql" {
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				var id uint64
				var autocommit int
				err := pool.QueryRowContext(ctx, "SELECT CONNECTION_ID(), @@SESSION.autocommit").Scan(&id, &autocommit)
				cancel()
				if err != nil || id == 0 || autocommit != 1 || (round > 0 && id != session) {
					t.Fatalf("session changed within phase %d: previous=%d current=%d autocommit=%d err=%v", phase, session, id, autocommit, err)
				}
				session = id
			}
			stats := pool.Stats()
			if stats.InUse != 0 || stats.OpenConnections != 1 || stats.Idle != 1 || stats.WaitCount != base.WaitCount+1 {
				t.Fatalf("phase %d round %d: unexpected pool use: before=%+v after=%+v", phase, round, base, stats)
			}
		}
		t.Logf("phase=%d rounds=%d session=%d last_execution=%s pool=%+v", phase, rounds, session, last.ExecutionID, pool.Stats())
	}
}

func runExecutionRound(t *testing.T, db *gorm.DB, pool *sql.DB, opts execution.ClaimOptions, exhaust bool) execution.Lease {
	t.Helper()
	repo := execution.NewTaskExecutionRepository(db)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	item := execution.TaskExecution{
		TenantID: 7, ExecutionID: uuid.NewString(), Module: opts.Module, TaskType: opts.TaskType, Source: opts.Source,
		TriggerType: execution.TriggerTypeManual, Status: execution.ExecutionStatusPending, ExecutionBoundary: execution.ExecutionBoundaryBounded,
	}
	if err := execution.CreatePending(ctx, db, &item); err != nil {
		t.Fatal(err)
	}
	if exhaust {
		checkExhaustedPool(t, ctx, pool, db, opts, item.ExecutionID)
	}
	claimed, lease, err := execution.ClaimNext(ctx, db, opts)
	if err != nil || lease == nil || claimed == nil || claimed.LeaseExpiresAt == nil || lease.ExecutionID != item.ExecutionID || lease.Attempt != 1 {
		t.Fatalf("expected first claim of %s: %v", item.ExecutionID, err)
	}
	if err := execution.AppendBoundedEvent(ctx, db, *lease, execution.EventInput{Kind: "started"}); err != nil {
		t.Fatal(err)
	}
	if err := execution.RenewLease(ctx, db, *lease, 2*time.Minute); err != nil {
		t.Fatal(err)
	}
	renewed, err := repo.GetByExecutionID(ctx, item.ExecutionID, item.TenantID)
	if err != nil || renewed.LeaseExpiresAt == nil || !renewed.LeaseExpiresAt.After(*claimed.LeaseExpiresAt) {
		t.Fatalf("renewal did not extend deadline: %v", err)
	}
	rollback := errors.New("rollback completed attempt")
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := execution.CompleteWithEvent(ctx, tx, *lease, execution.ExecutionStatusSuccess, nil); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("expected owner rollback: %v", err)
	}
	if err := execution.CompleteWithEvent(ctx, db, *lease, execution.ExecutionStatusSuccess, nil); err != nil {
		t.Fatal(err)
	}
	return *lease
}

// An unread result owns the only slot. A deadline without an observed wait
// could be a query timeout or a pre-cancelled context.
func checkExhaustedPool(t *testing.T, ctx context.Context, pool *sql.DB, db *gorm.DB, opts execution.ClaimOptions, id string) {
	t.Helper()
	stmt, err := pool.PrepareContext(ctx, `SELECT status FROM common.task_executions WHERE execution_id=?
 UNION ALL SELECT status FROM common.task_executions WHERE execution_id=?`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stmt.Close(); err != nil {
			t.Error(err)
		}
		if pool.Stats().InUse != 0 {
			t.Error("slot not returned after early close")
		}
	}()
	rows, err := stmt.QueryContext(ctx, id, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Error(err)
		}
	}()
	var status string
	if !rows.Next() {
		t.Fatalf("missing pending row: %v", rows.Err())
	}
	if err := rows.Scan(&status); err != nil || status != execution.ExecutionStatusPending {
		t.Fatalf("pending status=%q: %v", status, err)
	}
	before := pool.Stats()
	wait, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	item, lease, err := execution.ClaimNext(wait, db, opts)
	stop()
	after := pool.Stats()
	if !errors.Is(err, context.DeadlineExceeded) || item != nil || lease != nil || after.InUse != 1 || after.WaitCount != before.WaitCount+1 {
		t.Fatalf("expected pool wait deadline: before=%+v after=%+v err=%v", before, after, err)
	}
}

func checkFinishedAttempt(t *testing.T, db *gorm.DB, lease execution.Lease) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	repo := execution.NewTaskExecutionRepository(db)
	item, err := repo.GetByExecutionID(ctx, lease.ExecutionID, lease.TenantID)
	if err != nil || item.Status != execution.ExecutionStatusSuccess || item.Attempt != 1 ||
		item.LeaseOwner != nil || item.LeaseToken != nil || item.LeaseExpiresAt != nil {
		t.Fatalf("expected terminal execution %s without lease: %v", lease.ExecutionID, err)
	}
	if err := execution.CompleteWithEvent(ctx, db, lease, execution.ExecutionStatusSuccess, nil); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("stale completion not fenced: %v", err)
	}
	page, err := repo.ListEvents(ctx, lease.ExecutionID, lease.TenantID, 0, 2)
	if err != nil || len(page.Items) != 2 || page.HasMore ||
		page.Items[0].Kind != "started" || page.Items[1].Kind != "completed" ||
		page.Items[0].Attempt != 1 || page.Items[1].Attempt != 1 {
		t.Fatalf("expected one started and one completed for %s: %+v err=%v", lease.ExecutionID, page, err)
	}
}
