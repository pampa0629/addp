package execution_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/addp/common/infra/database/databasetest"
	driver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestExecutionTransactionRecovery(t *testing.T) {
	db := newLeaseTestDB(t)
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	checkExecutionRecovery(t, db, db)
}

func TestOceanBaseTransactionRecovery(t *testing.T) {
	if os.Getenv("ADDP_TEST_OCEANBASE_TX") != "1" {
		t.Skip("requires disposable OceanBase cluster")
	}
	first, second := execution.OpenOceanBaseTestPair(t)
	checkExecutionRecovery(t, first, second)
	t.Run("lock_wait", func(t *testing.T) { checkLockContention(t, first, second, false) })
	t.Run("deadlock", func(t *testing.T) { checkLockContention(t, first, second, true) })
}

func pendingExecution(t *testing.T, db *gorm.DB) execution.TaskExecution {
	t.Helper()
	row := execution.TaskExecution{
		TenantID: 1, ExecutionID: uuid.NewString(), Module: "quality", TaskType: uuid.NewString(),
		Status: execution.ExecutionStatusPending, TriggerType: execution.TriggerTypeManual, Source: "manual",
		ExecutionBoundary: execution.ExecutionBoundaryBounded, CreatedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, table := range []any{&execution.Event{}, &execution.TaskExecution{}} {
			if err := db.Where("execution_id = ?", row.ExecutionID).Delete(table).Error; err != nil {
				t.Error(err)
			}
		}
	})
	return row
}

func checkExecutionRecovery(t *testing.T, writer, reader *gorm.DB) {
	t.Helper()
	for _, name := range []string{"rollback_after_event", "rollback_after_update", "lost_before_commit", "lost_after_commit"} {
		t.Run(name, func(t *testing.T) {
			row := pendingExecution(t, writer)
			ctx := t.Context()
			_, lease, err := execution.ClaimNext(ctx, writer, execution.ClaimOptions{Module: row.Module, TaskType: row.TaskType, WorkerID: "recovery", LeaseDuration: time.Minute})
			if err != nil || lease == nil || lease.ExecutionID != row.ExecutionID {
				t.Fatalf("claim: %v", err)
			}
			complete := func(db *gorm.DB) error {
				return execution.CompleteWithEvent(ctx, db, *lease, execution.ExecutionStatusSuccess, map[string]any{"progress": 100})
			}
			check := func(db *gorm.DB, completed bool) {
				t.Helper()
				var current execution.TaskExecution
				var events []execution.Event
				if err := db.Where("execution_id=? AND tenant_id=? AND attempt=?", lease.ExecutionID, lease.TenantID, lease.Attempt).Take(&current).Error; err != nil {
					t.Fatal(err)
				}
				if err := db.Where("execution_id=?", lease.ExecutionID).Find(&events).Error; err != nil {
					t.Fatal(err)
				}
				if completed {
					if current.Status != "success" || current.Progress != 100 || current.LeaseToken != nil || current.LeaseOwner != nil || current.LeaseExpiresAt != nil || len(events) != 1 || events[0].Attempt != lease.Attempt || events[0].TenantID != lease.TenantID || events[0].Kind != "completed" {
						t.Fatalf("expected one committed completion, status=%q progress=%v events=%d", current.Status, current.Progress, len(events))
					}
				} else if got, err := execution.LeaseFromExecution(current); err != nil || got != *lease || current.Status != "running" || current.Progress != 0 || len(events) != 0 {
					t.Fatalf("partial state escaped: status=%q progress=%v events=%d", current.Status, current.Progress, len(events))
				}
			}
			switch name {
			case "rollback_after_event", "rollback_after_update":
				// Model an owner rejecting its write after a successful inner operation.
				abort := errors.New("owner rejected write")
				err = writer.Transaction(func(tx *gorm.DB) error {
					if name == "rollback_after_event" {
						if err := execution.AppendBoundedEvent(ctx, tx, *lease, execution.EventInput{Kind: "progress"}); err != nil {
							return err
						}
						var count int64
						if err := tx.Model(&execution.Event{}).Where("execution_id=?", lease.ExecutionID).Count(&count).Error; err != nil {
							return err
						}
						if count != 1 {
							t.Fatal("event not inserted before rollback")
						}
					} else {
						if err := complete(tx); err != nil {
							return err
						}
						check(tx, true)
					}
					if writer != reader {
						check(reader, false)
					}
					return abort
				})
				if !errors.Is(err, abort) {
					t.Fatalf("rollback cause: %v", err)
				}
			default:
				session := databasetest.LoseCommitReply(t, writer, 1, name == "lost_after_commit")
				if err := complete(session); !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Fatalf("lost commit response: %v", err)
				}
			}
			// Never infer the outcome from EOF. Observe the exact execution and event.
			done, err := execution.AttemptIsTerminal(ctx, reader, *lease)
			if err != nil || done != (name == "lost_after_commit") {
				t.Fatalf("terminal=%v: %v", done, err)
			}
			check(reader, done)
			if !done {
				if err := complete(reader); err != nil {
					t.Fatal(err)
				}
			}
			if err := complete(writer); !errors.Is(err, commonapi.ErrConflict) {
				t.Fatalf("obsolete lease replay: %v", err)
			}
			check(reader, true)
			t.Logf("execution=%s attempt=%d committed_before_recovery=%t final_completed_events=1", lease.ExecutionID, lease.Attempt, done)
		})
	}
}

// Inject a statement error after the event insert, not at BEGIN or COMMIT.
func TestExecutionStatementFailure(t *testing.T) {
	for _, code := range []uint16{1205, 1213} {
		t.Run(map[uint16]string{1205: "timeout", 1213: "deadlock"}[code], func(t *testing.T) {
			db := newLeaseTestDB(t)
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { pool.Close() })
			row := pendingExecution(t, db)
			_, lease, err := execution.ClaimNext(t.Context(), db, execution.ClaimOptions{Module: row.Module, TaskType: row.TaskType, WorkerID: "owner", LeaseDuration: time.Minute})
			if err != nil || lease == nil {
				t.Fatalf("claim: %v", err)
			}
			failure := &driver.MySQLError{Number: code}
			calls := 0
			if err := db.Callback().Update().Before("gorm:update").Register("test:after_event", func(q *gorm.DB) {
				var count int64
				if err := q.Session(&gorm.Session{NewDB: true}).Model(&execution.Event{}).Where("execution_id=?", row.ExecutionID).Count(&count).Error; err != nil || count != 1 {
					t.Fatalf("event not present at injection: %d %v", count, err)
				}
				calls++
				q.AddError(failure)
			}); err != nil {
				t.Fatal(err)
			}
			err = execution.CompleteWithEvent(t.Context(), db, *lease, execution.ExecutionStatusSuccess, nil)
			if !errors.Is(err, failure) || calls != 1 {
				t.Fatalf("statement error=%v attempts=%d", err, calls)
			}
			var count int64
			if err := db.Model(&execution.Event{}).Where("execution_id=?", row.ExecutionID).Count(&count).Error; err != nil || count != 0 {
				t.Fatalf("partial events=%d err=%v", count, err)
			}
			var item execution.TaskExecution
			if err := db.Where("execution_id=?", row.ExecutionID).Take(&item).Error; err != nil {
				t.Fatal(err)
			}
			if got, err := execution.LeaseFromExecution(item); err != nil || got != *lease || item.Status != "running" {
				t.Fatalf("original attempt lost: %v", err)
			}
		})
	}
}

// Each connection first updates its own row. A one-way wait must roll
// back the earlier write; a cycle must leave exactly one committed writer.
func checkLockContention(t *testing.T, first, second *gorm.DB, cycle bool) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	// The two extra rows are private to each writer. A survivor overwriting
	// both contended rows cannot hide a partial commit by the victim.
	rows := [4]execution.TaskExecution{pendingExecution(t, first), pendingExecution(t, second), pendingExecution(t, first), pendingExecution(t, second)}
	write := func(tx *gorm.DB, index, owner int) error {
		result := tx.Model(&execution.TaskExecution{}).Where("execution_id=?", rows[index].ExecutionID).Update("progress", 10+owner)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("missing execution during row contention")
		}
		return nil
	}
	ready := make(chan struct{}, 2)
	results := make(chan lockResult, 2)
	start := make(chan struct{})
	release := make(chan struct{})
	contend := func(db *gorm.DB, side int) {
		var crossErr error
		err := db.WithContext(ctx).Connection(func(conn *gorm.DB) error {
			// The gate uses dedicated disposable runtime sessions, never global settings.
			timeout := "20000000"
			if !cycle {
				timeout = "1000000"
			}
			if err := conn.Exec("SET SESSION ob_trx_timeout=60000000, ob_query_timeout=30000000, ob_trx_lock_timeout=" + timeout).Error; err != nil {
				return err
			}
			return conn.Transaction(func(tx *gorm.DB) error {
				if err := write(tx, side+2, side); err != nil {
					return err
				}
				if err := write(tx, side, side); err != nil {
					return err
				}
				ready <- struct{}{}
				select {
				case <-start:
				case <-ctx.Done():
					return ctx.Err()
				}
				if !cycle && side == 0 {
					select {
					case <-release:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				crossErr = write(tx, 1-side, side)
				return crossErr
			})
		})
		results <- lockResult{side, crossErr, err}
	}
	go contend(first, 0)
	go contend(second, 1)
	for i := 0; i < 2; i++ {
		select {
		case <-ready:
		case result := <-results:
			cancel()
			<-results
			t.Fatalf("cannot lock first row on node %d: %v", result.side, result.err)
		}
	}
	started := time.Now()
	close(start)
	a := <-results
	waited := time.Since(started)
	close(release)
	b := <-results
	want, err := committedProgress(a, b, cycle, waited)
	if err != nil {
		t.Fatalf("invalid contention result: %v (first node=%d error=%v after %s, second node=%d error=%v)", err, a.side, a.err, waited, b.side, b.err)
	}
	for i, row := range rows {
		var got execution.TaskExecution
		if err := first.Where("execution_id=?", row.ExecutionID).Take(&got).Error; err != nil {
			t.Fatal(err)
		}
		if got.Progress != want[i] {
			t.Fatalf("row %d progress=%v want=%v", i, got.Progress, want[i])
		}
	}
	t.Logf("first_node=%d first_result=%v first_exit=%s second_node=%d second_result=%v committed_progress=%v", a.side, a.err, waited, b.side, b.err, want)
}

type lockResult struct {
	side     int
	crossErr error
	err      error
}

// The non-cyclic waiter must fail before the holder is released. In a cycle
// either node may lose, and the two connections can deliver results in any order.
func committedProgress(a, b lockResult, cycle bool, elapsed time.Duration) ([4]int, error) {
	var want [4]int
	if !cycle && (a.side != 1 || elapsed < 500*time.Millisecond) {
		return want, errors.New("waiter did not block")
	}
	if a.err == nil {
		a, b = b, a
	}
	code := uint16(1205)
	if cycle {
		code = 1213
	}
	var e *driver.MySQLError
	if b.err != nil || b.crossErr != nil || (!cycle && b.side != 0) || !errors.As(a.crossErr, &e) || e.Number != code || !errors.Is(a.err, e) {
		return want, fmt.Errorf("expected one rollback on the conflicting UPDATE (%d) and one commit", code)
	}
	if !cycle {
		return [4]int{10, 0, 10, 0}, nil
	}
	winner := 10 + b.side
	want[0], want[1], want[2+b.side] = winner, winner, winner
	return want, nil
}

func TestLockRecoveryEvidence(t *testing.T) {
	timeout := &driver.MySQLError{Number: 1205}
	deadlock := &driver.MySQLError{Number: 1213}
	holder := lockResult{side: 0}
	blocked := lockResult{1, timeout, timeout}
	victim := lockResult{1, deadlock, deadlock}
	for _, tc := range []struct {
		name  string
		a, b  lockResult
		cycle bool
		delay time.Duration
		want  [4]int // zero means invalid evidence
	}{
		{"timeout", blocked, holder, false, time.Second, [4]int{10, 0, 10, 0}},
		{"victim returns last", holder, victim, true, 0, [4]int{10, 10, 10, 0}},
		{"other victim", lockResult{0, deadlock, deadlock}, lockResult{side: 1}, true, 0, [4]int{11, 11, 0, 11}},
		{"wrong error", blocked, holder, true, time.Second, [4]int{}},
		{"early timeout", blocked, holder, false, time.Millisecond, [4]int{}},
		{"holder exited first", holder, blocked, false, time.Second, [4]int{}},
		{"commit failed", lockResult{1, nil, deadlock}, holder, true, 0, [4]int{}},
		{"lost connection", lockResult{1, deadlock, io.ErrUnexpectedEOF}, holder, true, 0, [4]int{}},
		{"both failed", victim, lockResult{0, deadlock, deadlock}, true, 0, [4]int{}},
		{"both committed", holder, lockResult{side: 1}, true, 0, [4]int{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := committedProgress(tc.a, tc.b, tc.cycle, tc.delay)
			if (err != nil) != (tc.want == [4]int{}) || got != tc.want {
				t.Fatalf("progress=%v error=%v want=%v", got, err, tc.want)
			}
		})
	}
}
