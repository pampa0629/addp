package worker

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/transfer/internal/repository"
	"github.com/addp/transfer/internal/service"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func boundedRunnerDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatal(err)
	}

	return db
}

func TestBoundedRunnerPollsOncePerIdleInterval(t *testing.T) {
	db := boundedRunnerDB(t)
	const interval = 20 * time.Millisecond
	runner := &BoundedRunner{
		tasks: repository.NewTaskRepository(db), logger: slog.Default(),
		config: BoundedRunnerConfig{WorkerID: "idle", Concurrency: 10, ClaimInterval: interval, LeaseDuration: time.Minute},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var checks atomic.Int32
	start := time.Now()
	runner.Run(t.Context(), ctx, func() bool {
		if checks.Add(1) == 1 {
			return true
		}
		cancel()
		return false
	})
	if checks.Load() != 2 || time.Since(start) < interval || runner.ActiveCount() != 0 {
		t.Fatalf("idle worker checked registration %d times in %v, active=%d", checks.Load(), time.Since(start), runner.ActiveCount())
	}
}

func TestRetryContendedClaim(t *testing.T) {
	failure := errors.New("unavailable")
	for _, tc := range []struct {
		name             string
		first, second    error
		stop, unregister bool
		calls            int
		work, failed     bool
	}{
		{name: "lost then claimed", first: repository.ErrBoundedClaimLost, calls: 2, work: true},
		{name: "lost twice yields", first: repository.ErrBoundedClaimLost, second: repository.ErrBoundedClaimLost, calls: 2},
		{name: "lost then failed", first: repository.ErrBoundedClaimLost, second: failure, calls: 2, failed: true},
		{name: "empty or rejected", calls: 1},
		{name: "admission failed", first: failure, calls: 1, failed: true},
		{name: "stopping", first: repository.ErrBoundedClaimLost, stop: true, calls: 1, failed: true},
		{name: "registration lost", first: repository.ErrBoundedClaimLost, unregister: true, calls: 1, failed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			poll := retryContendedClaim(func() bool { return !tc.unregister }, func(ctx context.Context, id string) (func(context.Context), error) {
				calls++
				if id != "slot" || calls > 2 {
					t.Fatalf("unexpected claim %s %d", id, calls)
				}
				if calls == 1 {
					if tc.stop {
						cancel()
					}
					return nil, tc.first
				}
				if tc.second != nil {
					return nil, tc.second
				}
				return func(context.Context) {}, nil
			})
			run, err := poll(ctx, "slot")
			if calls != tc.calls || (run != nil) != tc.work || (err != nil) != tc.failed {
				t.Fatalf("calls=%d work=%t err=%v", calls, run != nil, err)
			}
		})
	}
}

// System may have accepted the heartbeat before a parent stops. Even with a
// valid child token the renewal must fail, and its owner must stop immediately.
func TestBoundedHeartbeatStopsOnLostParent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatal(err)
	}
	parent := "11111111-1111-4111-8111-111111111111"
	lease := execution.Lease{ExecutionID: "22222222-2222-4222-8222-222222222222", TenantID: 7, Owner: "worker", Token: "33333333-3333-4333-8333-333333333333", Attempt: 1}
	until := time.Now().UTC().Truncate(time.Microsecond).Add(time.Minute)
	row := execution.TaskExecution{ExecutionID: lease.ExecutionID, TenantID: 7, Module: execution.ModuleTransfer, TaskType: execution.TaskTypeSync,
		Source: execution.ModuleOrchestrator, ParentExecutionID: &parent, TriggerType: execution.TriggerTypeManual, ExecutionBoundary: execution.ExecutionBoundaryBounded,
		Status: execution.ExecutionStatusRunning, Attempt: 1, LeaseOwner: &lease.Owner, LeaseToken: &lease.Token, LeaseExpiresAt: &until}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	r := BoundedRunner{tasks: repository.NewTaskRepository(db), config: BoundedRunnerConfig{HeartbeatInterval: time.Millisecond, LeaseDuration: 2 * time.Minute}}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	deadline := until.Add(-30 * time.Second)
	r.heartbeat(ctx, cancel, lease, func() (*time.Time, bool) { return &deadline, true }, done)
	if err := <-done; !errors.Is(err, errBoundedAdmissionLost) || ctx.Err() != context.Canceled {
		t.Fatalf("heartbeat error=%v context=%v", err, ctx.Err())
	}
	var got execution.TaskExecution
	if err := db.First(&got, row.ID).Error; err != nil || got.LeaseExpiresAt == nil || !got.LeaseExpiresAt.Equal(until) {
		t.Fatal("child lease extended", err)
	}
}

type heldAttemptEngine struct {
	service.TaskExecutionEngine
	started chan context.Context
	release <-chan struct{}
}

func (e *heldAttemptEngine) ExecuteExecution(ctx context.Context, _ uint) error {
	e.started <- ctx
	<-e.release
	return nil
}

// Both slots share an ExecutionService. Knowing the ID of a running execution
// must not let another callback borrow the slot's lease.
func TestBoundedRunnerRequiresCallingAttempt(t *testing.T) {
	db := boundedRunnerDB(t)
	svc := service.NewExecutionService(db, execution.NewTaskExecutionRepository(db))
	hold, release := context.WithCancel(t.Context())
	defer release()
	engine := &heldAttemptEngine{started: make(chan context.Context), release: hold.Done()}
	runner := &BoundedRunner{tasks: repository.NewTaskRepository(db), service: service.NewTaskService(db, engine, nil), executions: svc, logger: slog.Default(),
		config: BoundedRunnerConfig{HeartbeatInterval: time.Minute, LeaseDuration: 2 * time.Minute}}
	done := make(chan struct{}, 2)
	start := func(slot string) (uint, context.Context) {
		t.Helper()
		item := execution.TaskExecution{TenantID: 7, ExecutionID: uuid.NewString(), Module: execution.ModuleTransfer, TaskType: execution.TaskTypeSync,
			Source: execution.ModuleTransfer, TriggerType: execution.TriggerTypeManual, ExecutionBoundary: execution.ExecutionBoundaryBounded, Status: execution.ExecutionStatusPending}
		if err := db.Create(&item).Error; err != nil {
			t.Fatal(err)
		}
		run, lease, err := runner.tasks.ClaimNextBoundedExecution(t.Context(), slot, runner.config.LeaseDuration, &repository.BoundedCursor{},
			func(context.Context, *execution.TaskExecution) (*time.Time, error) { return nil, nil })
		if err != nil || run == nil || lease == nil || run.ID != item.ID {
			t.Fatalf("claim %s: %v", slot, err)
		}
		go func() {
			runner.executeClaimed(t.Context(), run, *lease, false)
			done <- struct{}{}
		}()
		return uint(item.ID), <-engine.started
	}
	a, ctxA := start("a")
	b, ctxB := start("b")
	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{{"other slot", ctxA}, {"missing", t.Context()}} {
		name, ctx := tc.name, tc.ctx
		if svc.ValidateClaim(ctx, b) == nil {
			t.Errorf("%s lease allowed dispatch", name)
		}
		if svc.UpdateMetrics(ctx, b, map[string]any{"records_read": int64(91)}) == nil {
			t.Errorf("%s lease allowed metrics", name)
		}
		if svc.UpdateExecution(ctx, b, map[string]any{"checkpoint_offset": int64(92)}) == nil {
			t.Errorf("%s lease allowed checkpoint", name)
		}
		if svc.FinishIfRunning(ctx, b, nil) == nil {
			t.Errorf("%s lease allowed completion", name)
		}
	}
	for id, ctx := range map[uint]context.Context{a: ctxA, b: ctxB} {
		if err := svc.ValidateClaim(ctx, id); err != nil {
			t.Errorf("own claim: %v", err)
		}
	}
	release()
	<-done
	<-done
	var rows []execution.TaskExecution
	if err := db.Find(&rows).Error; err != nil || len(rows) != 2 {
		t.Fatalf("executions: %v count=%d", err, len(rows))
	}
	for _, row := range rows {
		if row.Status != execution.ExecutionStatusSuccess || row.LeaseToken != nil || row.RecordsRead != nil || row.Metadata["checkpoint_offset"] != nil {
			t.Errorf("unexpected result for %d: status=%s", row.ID, row.Status)
		}
		var events []execution.Event
		if err := db.Where("execution_id = ?", row.ExecutionID).Order("id").Find(&events).Error; err != nil || len(events) != 2 || events[0].Kind != "started" || events[1].Kind != "completed" {
			t.Errorf("expected one start and one completion for %d: %v count=%d", row.ID, err, len(events))
		}
	}
}
