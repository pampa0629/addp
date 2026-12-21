package continuous

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/client"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/repository"
)

func TestSupervisorDoesNotClaimUntilRegistrationGateRecovers(t *testing.T) {
	store := &fakeLeaseStore{
		claim: &repository.RuntimeLeaseClaim{
			Task:      models.TransferTask{ID: 46, DesiredState: models.TaskDesiredStateRunning},
			Execution: commonExecution.TaskExecution{ExecutionID: "exec-46", Status: commonExecution.ExecutionStatusRunning},
			Lease:     models.RuntimeLease{TaskID: 46, OwnerInstanceID: "worker-a", FencingToken: 11},
		},
		claimCalled: make(chan struct{}, 1),
		finished:    make(chan finishCall, 1),
	}
	var registered atomic.Bool
	supervisor, err := NewSupervisor(store, SessionRunnerFunc(func(context.Context, repository.RuntimeLeaseClaim) error {
		return nil
	}), Config{
		OwnerInstanceID: "worker-a", Capacity: 1, LeaseDuration: time.Second,
		HeartbeatInterval: 100 * time.Millisecond, ClaimInterval: 5 * time.Millisecond,
	}, nil)
	if err != nil {
		t.Fatalf("NewSupervisor() error = %v", err)
	}
	supervisor.SetClaimGate(registered.Load)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = supervisor.Run(ctx) }()
	select {
	case <-store.claimCalled:
		t.Fatal("supervisor claimed work while registration was unavailable")
	case <-time.After(30 * time.Millisecond):
	}
	registered.Store(true)
	select {
	case <-store.claimCalled:
	case <-time.After(time.Second):
		t.Fatal("supervisor did not resume claims after registration recovered")
	}
}

func TestSupervisorRechecksRegistrationBetweenClaims(t *testing.T) {
	registered := true
	claims := 0
	store := &fakeLeaseStore{
		claim:    &repository.RuntimeLeaseClaim{Task: models.TransferTask{ID: 46}},
		finished: make(chan finishCall, 1),
		onClaim: func() {
			claims++
			registered = false
		},
	}
	started := make(chan context.Context, 1)
	runner := SessionRunnerFunc(func(ctx context.Context, _ repository.RuntimeLeaseClaim) error {
		started <- ctx
		<-ctx.Done()
		return ctx.Err()
	})
	supervisor, err := NewSupervisor(store, runner, Config{
		OwnerInstanceID: "worker-a", Capacity: 2, LeaseDuration: time.Hour,
		HeartbeatInterval: time.Minute, ClaimInterval: time.Second,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	supervisor.SetClaimGate(func() bool { return registered })
	ctx, cancel := context.WithCancel(t.Context())
	defer func() {
		cancel()
		supervisor.wg.Wait()
	}()

	if err := supervisor.claimAvailable(ctx); err != nil {
		t.Fatal(err)
	}
	if claims != 1 {
		t.Fatalf("ClaimNext called %d times, want only the claim issued before registration closed", claims)
	}
	select {
	case session := <-started:
		if session.Err() != nil {
			t.Fatalf("already claimed session was cancelled: %v", session.Err())
		}
	case <-time.After(time.Second):
		t.Fatal("already claimed session did not start")
	}
}

func TestSupervisorCancelsSessionWhenDesiredStateStopsRenewal(t *testing.T) {
	store := &fakeLeaseStore{
		claim: &repository.RuntimeLeaseClaim{
			Task:      models.TransferTask{ID: 42, DesiredState: models.TaskDesiredStateRunning},
			Execution: commonExecution.TaskExecution{ExecutionID: "exec-42", Status: commonExecution.ExecutionStatusRunning},
			Lease:     models.RuntimeLease{TaskID: 42, OwnerInstanceID: "worker-a", FencingToken: 7},
		},
		finished: make(chan finishCall, 1),
	}
	runnerCancelled := make(chan struct{})
	runner := SessionRunnerFunc(func(ctx context.Context, _ repository.RuntimeLeaseClaim) error {
		<-ctx.Done()
		close(runnerCancelled)
		return ctx.Err()
	})
	supervisor, err := NewSupervisor(store, runner, Config{
		OwnerInstanceID: "worker-a", Capacity: 1, LeaseDuration: 100 * time.Millisecond,
		HeartbeatInterval: 10 * time.Millisecond, ClaimInterval: 5 * time.Millisecond,
	}, nil)
	if err != nil {
		t.Fatalf("NewSupervisor() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = supervisor.Run(ctx) }()
	select {
	case finished := <-store.finished:
		if finished.status != commonExecution.ExecutionStatusCancelled || finished.reason != string(models.TaskDesiredStatePaused) {
			t.Fatalf("finish = %#v", finished)
		}
	case <-time.After(time.Second):
		t.Fatal("supervisor did not finish cancelled session")
	}
	select {
	case <-runnerCancelled:
	case <-time.After(time.Second):
		t.Fatal("session runner was not cancelled")
	}
}

func TestSupervisorClassifiesRunnerFencingAfterPauseAsCancelled(t *testing.T) {
	store := &fakeLeaseStore{
		claim: &repository.RuntimeLeaseClaim{
			Task:      models.TransferTask{ID: 43, DesiredState: models.TaskDesiredStateRunning},
			Execution: commonExecution.TaskExecution{ExecutionID: "exec-43", Status: commonExecution.ExecutionStatusRunning},
			Lease:     models.RuntimeLease{TaskID: 43, OwnerInstanceID: "worker-a", FencingToken: 8},
		},
		finished: make(chan finishCall, 1),
	}
	runner := SessionRunnerFunc(func(context.Context, repository.RuntimeLeaseClaim) error {
		return repository.ErrRuntimeLeaseLost
	})
	supervisor, err := NewSupervisor(store, runner, Config{
		OwnerInstanceID: "worker-a", Capacity: 1, LeaseDuration: 100 * time.Millisecond,
		HeartbeatInterval: 10 * time.Millisecond, ClaimInterval: 5 * time.Millisecond,
	}, nil)
	if err != nil {
		t.Fatalf("NewSupervisor() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = supervisor.Run(ctx) }()
	select {
	case finished := <-store.finished:
		if finished.status != commonExecution.ExecutionStatusCancelled || finished.reason != string(models.TaskDesiredStatePaused) {
			t.Fatalf("finish = %#v, want paused cancellation", finished)
		}
	case <-time.After(time.Second):
		t.Fatal("supervisor did not classify fenced paused session")
	}
}

func TestSupervisorStopsDeniedTopicBeforeRecovery(t *testing.T) {
	store := &fakeLeaseStore{desiredState: models.TaskDesiredStateRunning, finished: make(chan finishCall, 1)}
	s := Supervisor{repo: store}
	s.finishSession(repository.RuntimeLeaseClaim{Task: models.TransferTask{ID: 42}}, client.ErrTopicReadDenied)
	got := <-store.finished
	if got.status != commonExecution.ExecutionStatusFailed || got.reason != "transfer_topic_read_denied" || got.code != got.reason {
		t.Fatalf("finish %+v", got)
	}
}

func TestSupervisorMarksSchemaChangeBlocked(t *testing.T) {
	store := &fakeLeaseStore{
		claim: &repository.RuntimeLeaseClaim{
			Task:      models.TransferTask{ID: 44, DesiredState: models.TaskDesiredStateRunning},
			Execution: commonExecution.TaskExecution{ExecutionID: "exec-44", Status: commonExecution.ExecutionStatusRunning},
			Lease:     models.RuntimeLease{TaskID: 44, OwnerInstanceID: "worker-a", FencingToken: 9},
		},
		desiredState: models.TaskDesiredStateRunning,
		finished:     make(chan finishCall, 1),
	}
	runner := SessionRunnerFunc(func(context.Context, repository.RuntimeLeaseClaim) error {
		return &SchemaChangeError{Scope: "Debezium after", UnexpectedFields: []string{"extra"}}
	})
	supervisor, err := NewSupervisor(store, runner, Config{
		OwnerInstanceID: "worker-a", Capacity: 1, LeaseDuration: 100 * time.Millisecond,
		HeartbeatInterval: 10 * time.Millisecond, ClaimInterval: 5 * time.Millisecond,
	}, nil)
	if err != nil {
		t.Fatalf("NewSupervisor() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = supervisor.Run(ctx) }()
	select {
	case finished := <-store.finished:
		if finished.status != commonExecution.ExecutionStatusFailed || finished.reason != "schema_change_blocked" || finished.code != "schema_change_blocked" {
			t.Fatalf("finish = %#v, want schema_change_blocked failure", finished)
		}
	case <-time.After(time.Second):
		t.Fatal("supervisor did not finish schema-blocked session")
	}
}

func TestSupervisorPreservesRecordFailureCodeWithoutRawCause(t *testing.T) {
	for _, code := range []string{"invalid_json_object", "multiple_json_values", "unknown_source_field", "missing_source_key", "missing_required_field", "incompatible_field_type", "null_target_key"} {
		t.Run(code, func(t *testing.T) {
			store := &fakeLeaseStore{
				claim:        &repository.RuntimeLeaseClaim{Task: models.TransferTask{ID: 47}},
				desiredState: models.TaskDesiredStateRunning,
				finished:     make(chan finishCall, 1),
			}
			runner := SessionRunnerFunc(func(context.Context, repository.RuntimeLeaseClaim) error {
				return fmt.Errorf("business-value-sentinel-wrapper: %w", newRecordDataError(code, recordErrorCategoryDecode, "record validation failed", errors.New("business-value-sentinel-cause")))
			})
			supervisor, err := NewSupervisor(store, runner, Config{
				OwnerInstanceID: "worker-a", Capacity: 1, LeaseDuration: time.Second,
				HeartbeatInterval: 100 * time.Millisecond, ClaimInterval: 5 * time.Millisecond,
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan struct{})
			go func() { defer close(done); _ = supervisor.Run(ctx) }()
			select {
			case finished := <-store.finished:
				if finished.status != commonExecution.ExecutionStatusFailed || finished.code != code || finished.message != "record validation failed" || strings.Contains(finished.message, "business-value-sentinel") {
					t.Fatalf("finish = %#v", finished)
				}
			case <-time.After(time.Second):
				t.Fatal("supervisor did not preserve the typed record failure")
			}
			cancel()
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("supervisor did not stop")
			}
		})
	}
}

func TestSupervisorMarksActiveSessionCancelledOnWorkerShutdown(t *testing.T) {
	store := &fakeLeaseStore{
		claim: &repository.RuntimeLeaseClaim{
			Task:      models.TransferTask{ID: 45, DesiredState: models.TaskDesiredStateRunning},
			Execution: commonExecution.TaskExecution{ExecutionID: "exec-45", Status: commonExecution.ExecutionStatusRunning},
			Lease:     models.RuntimeLease{TaskID: 45, OwnerInstanceID: "worker-a", FencingToken: 10},
		},
		desiredState: models.TaskDesiredStateRunning,
		finished:     make(chan finishCall, 1),
	}
	runnerStarted := make(chan struct{})
	runner := SessionRunnerFunc(func(ctx context.Context, _ repository.RuntimeLeaseClaim) error {
		close(runnerStarted)
		<-ctx.Done()
		return ctx.Err()
	})
	supervisor, err := NewSupervisor(store, runner, Config{
		OwnerInstanceID: "worker-a", Capacity: 1, LeaseDuration: time.Second,
		HeartbeatInterval: 100 * time.Millisecond, ClaimInterval: 5 * time.Millisecond,
	}, nil)
	if err != nil {
		t.Fatalf("NewSupervisor() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- supervisor.Run(ctx) }()
	select {
	case <-runnerStarted:
		cancel()
	case <-time.After(time.Second):
		t.Fatal("continuous session did not start")
	}
	select {
	case finished := <-store.finished:
		if finished.status != commonExecution.ExecutionStatusCancelled || finished.reason != "worker_shutdown" {
			t.Fatalf("finish = %#v, want worker_shutdown cancellation", finished)
		}
	case <-time.After(time.Second):
		t.Fatal("worker shutdown did not finish active session")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("supervisor did not stop after worker shutdown")
	}
}

type finishCall struct {
	status  string
	reason  string
	code    string
	message string
}

type fakeLeaseStore struct {
	acknowledged chan struct{}
	mu           sync.Mutex
	claim        *repository.RuntimeLeaseClaim
	desiredState models.TaskDesiredState
	finished     chan finishCall
	claimCalled  chan struct{}
	onClaim      func()
}

func (f *fakeLeaseStore) ClaimNext(context.Context, string, time.Duration) (*repository.RuntimeLeaseClaim, error) {
	if f.onClaim != nil {
		f.onClaim()
	}
	if f.claimCalled != nil {
		select {
		case f.claimCalled <- struct{}{}:
		default:
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	claim := f.claim
	if claim != nil && claim.Lease.LeaseUntil.IsZero() {
		claim.Lease.LeaseUntil = time.Now().Add(time.Minute)
	}
	f.claim = nil
	return claim, nil
}

func (f *fakeLeaseStore) Renew(context.Context, uint, string, uint64, time.Duration) error {
	return repository.ErrRuntimeLeaseLost
}

func (f *fakeLeaseStore) FinishBufferLoss(_ context.Context, _ repository.RuntimeLeaseClaim, loss models.CDCBufferLoss) error {
	f.finished <- finishCall{status: commonExecution.ExecutionStatusFailed, reason: models.CDCBufferPositionLost}
	return nil
}

func (f *fakeLeaseStore) Finish(_ context.Context, _ repository.RuntimeLeaseClaim, status, reason, code, message string) error {
	f.finished <- finishCall{status: status, reason: reason, code: code, message: message}
	return nil
}

func (f *fakeLeaseStore) DesiredState(context.Context, uint) (models.TaskDesiredState, error) {
	if f.desiredState == "" {
		return models.TaskDesiredStatePaused, nil
	}
	return f.desiredState, nil
}

func (f *fakeLeaseStore) AcknowledgeStopped(context.Context, repository.RuntimeLeaseClaim) error {
	if f.acknowledged != nil {
		f.acknowledged <- struct{}{}
	}
	return nil
}

func TestSupervisorStopProofWaitsForRunnerReturn(t *testing.T) {
	store := &fakeLeaseStore{claim: &repository.RuntimeLeaseClaim{Task: models.TransferTask{ID: 45, DesiredState: models.TaskDesiredStateRunning}, Execution: commonExecution.TaskExecution{ExecutionID: "exec-45", Status: commonExecution.ExecutionStatusRunning}, Lease: models.RuntimeLease{TaskID: 45, OwnerInstanceID: "worker-a", FencingToken: 10}}, desiredState: models.TaskDesiredStateRunning, finished: make(chan finishCall, 1), acknowledged: make(chan struct{}, 1)}
	started, cancelSeen, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	runner := SessionRunnerFunc(func(ctx context.Context, _ repository.RuntimeLeaseClaim) error {
		close(started)
		<-ctx.Done()
		close(cancelSeen)
		<-release
		return ctx.Err()
	})
	supervisor, err := NewSupervisor(store, runner, Config{OwnerInstanceID: "worker-a", Capacity: 1, LeaseDuration: time.Second, HeartbeatInterval: 100 * time.Millisecond, ClaimInterval: 5 * time.Millisecond}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- supervisor.Run(ctx) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("runner not started")
	}
	cancel()
	select {
	case <-cancelSeen:
	case <-time.After(time.Second):
		t.Fatal("runner cancellation missing")
	}
	select {
	case <-store.acknowledged:
		t.Fatal("cancellation fabricated a stopped proof")
	default:
	}
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("supervisor did not finish")
	}
	select {
	case <-store.acknowledged:
	default:
		t.Fatal("actual runner return has no stopped proof")
	}
}

type liveWorkerStore struct {
	*fakeLeaseStore
	renewals int
	latest   time.Time
}

func (s *liveWorkerStore) Renew(ctx context.Context, id uint, owner string, token uint64, duration time.Duration) error {
	s.renewals++
	if until, ok := ctx.Deadline(); !ok || (!s.latest.IsZero() && until.After(s.latest)) {
		return repository.ErrRuntimeLeaseLost
	}
	if id != 7 || owner != "live" || token != 3 || duration <= 0 || duration > 30*time.Second {
		return repository.ErrRuntimeLeaseLost
	}
	return nil
}

func TestLiveCDCWorkerAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name     string
		want     error
		renewals int
	}{
		{"disabled before connection", errWorkerDenied, 0},
		{"disabled after renewal", errWorkerDenied, 1},
		{"unavailable", errWorkerExpired, 0},
		{"stalled", errWorkerExpired, 0},
		{"earlier token expiry", errWorkerExpired, -1},
		{"transient outage then denial", errWorkerDenied, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claim := repository.RuntimeLeaseClaim{Task: models.TransferTask{ID: 7, TenantID: 2, Config: postgresqlCDCRunnerConfig()}, Lease: models.RuntimeLease{OwnerInstanceID: "live", FencingToken: 3, LeaseUntil: time.Now().Add(time.Minute)}}
			store := &liveWorkerStore{fakeLeaseStore: &fakeLeaseStore{}}
			var checks, started int
			start := time.Now()
			if tc.name == "earlier token expiry" {
				store.latest = start.Add(150 * time.Millisecond)
			}
			s := Supervisor{repo: store, cfg: Config{LeaseDuration: 500 * time.Millisecond, HeartbeatInterval: 50 * time.Millisecond,
				CheckCDCWorker: func(ctx context.Context, tenant uint) (time.Time, error) {
					checks++
					if tenant != 2 {
						t.Fatal("wrong tenant")
					}
					if tc.name == "disabled before connection" {
						return time.Time{}, nil
					}
					if tc.name == "earlier token expiry" {
						return store.latest, nil
					}
					if checks == 1 {
						return start.Add(time.Hour), nil
					}
					switch tc.name {
					case "unavailable":
						return time.Time{}, errors.New("system unavailable")
					case "stalled":
						<-ctx.Done()
						return time.Now().Add(time.Hour), nil
					case "disabled after renewal":
						if checks == 2 {
							return start.Add(time.Hour), nil
						}
					case "transient outage then denial":
						if checks == 2 {
							return time.Time{}, errors.New("timeout")
						}
						if checks == 3 {
							return start.Add(time.Hour), nil
						}
					}
					return time.Time{}, nil
				}},
				runner: SessionRunnerFunc(func(ctx context.Context, _ repository.RuntimeLeaseClaim) error {
					started++
					<-ctx.Done()
					return ctx.Err()
				})}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			got := s.runClaim(ctx, claim)
			if got != tc.want || (tc.renewals >= 0 && store.renewals != tc.renewals) || (started == 0) != (tc.name == "disabled before connection") {
				t.Fatalf("got %v with %d renewals and %d starts", got, store.renewals, started)
			}
			if tc.name == "earlier token expiry" && time.Since(start) >= 500*time.Millisecond {
				t.Fatal("earlier deadline ignored")
			}
		})
	}
}

type stalledRenewalStore struct {
	*fakeLeaseStore
	attempts int
}

func (s *stalledRenewalStore) Renew(ctx context.Context, _ uint, _ string, _ uint64, _ time.Duration) error {
	s.attempts++
	<-ctx.Done()
	return nil // Late success must not start a new window.
}

func TestSupervisorKeepsLastConfirmedLeaseWhileRenewalStalls(t *testing.T) {
	claim := continuousRunnerClaim()
	claim.Lease.LeaseUntil = time.Now().Add(time.Minute)
	store := &stalledRenewalStore{fakeLeaseStore: &fakeLeaseStore{}}
	started := 0
	s := Supervisor{repo: store, cfg: Config{LeaseDuration: time.Second, HeartbeatInterval: 20 * time.Millisecond},
		runner: SessionRunnerFunc(func(ctx context.Context, _ repository.RuntimeLeaseClaim) error {
			started++
			<-ctx.Done()
			return ctx.Err()
		})}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	claim.LocalDeadline = time.Now().Add(-time.Second)
	if err := s.runClaim(ctx, claim); !errors.Is(err, repository.ErrRuntimeLeaseLost) || started != 0 {
		t.Fatalf("late claim started=%d err=%v", started, err)
	}
	claim.LocalDeadline = time.Now().Add(300 * time.Millisecond)
	err := s.runClaim(ctx, claim)
	if !errors.Is(err, repository.ErrRuntimeLeaseLost) || started != 1 || store.attempts != 1 || time.Now().Before(claim.LocalDeadline) {
		t.Fatalf("started=%d renewals=%d cause=%v", started, store.attempts, err)
	}
}
