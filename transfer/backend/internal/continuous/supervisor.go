package continuous

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/addp/common/client"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/planner"
	"github.com/addp/transfer/internal/repository"
)

type SessionRunner interface {
	Run(ctx context.Context, claim repository.RuntimeLeaseClaim) error
}

type SessionRunnerFunc func(context.Context, repository.RuntimeLeaseClaim) error

func (f SessionRunnerFunc) Run(ctx context.Context, claim repository.RuntimeLeaseClaim) error {
	return f(ctx, claim)
}

type LeaseStore interface {
	ClaimNext(ctx context.Context, owner string, duration time.Duration) (*repository.RuntimeLeaseClaim, error)
	Renew(ctx context.Context, taskID uint, owner string, token uint64, duration time.Duration) error
	FinishBufferLoss(context.Context, repository.RuntimeLeaseClaim, models.CDCBufferLoss) error
	Finish(ctx context.Context, claim repository.RuntimeLeaseClaim, status, stopReason, errorCode, errorMessage string) error
	AcknowledgeStopped(ctx context.Context, claim repository.RuntimeLeaseClaim) error
	DesiredState(ctx context.Context, taskID uint) (models.TaskDesiredState, error)
}

type Config struct {
	CheckCDCWorker    func(context.Context, uint) (time.Time, error)
	OwnerInstanceID   string
	Capacity          int
	LeaseDuration     time.Duration
	HeartbeatInterval time.Duration
	ClaimInterval     time.Duration
}

func (c Config) Validate() error {
	if c.OwnerInstanceID == "" {
		return fmt.Errorf("continuous worker owner instance id is required")
	}
	if c.Capacity <= 0 {
		return fmt.Errorf("continuous worker capacity must be greater than zero")
	}
	if c.LeaseDuration <= 0 || c.HeartbeatInterval <= 0 || c.ClaimInterval <= 0 {
		return fmt.Errorf("continuous worker durations must be greater than zero")
	}
	if c.HeartbeatInterval >= c.LeaseDuration/2 {
		return fmt.Errorf("continuous heartbeat interval must be less than half the lease duration")
	}
	return nil
}

type Supervisor struct {
	repo   LeaseStore
	runner SessionRunner
	cfg    Config
	logger *slog.Logger

	mu       sync.Mutex
	active   map[uint]context.CancelFunc
	canClaim func() bool
	wg       sync.WaitGroup
}

func (s *Supervisor) SetClaimGate(canClaim func() bool) {
	s.canClaim = canClaim
}

func NewSupervisor(repo LeaseStore, runner SessionRunner, cfg Config, logger *slog.Logger) (*Supervisor, error) {
	if repo == nil || runner == nil {
		return nil, fmt.Errorf("continuous supervisor repository and runner are required")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Supervisor{repo: repo, runner: runner, cfg: cfg, logger: logger, active: map[uint]context.CancelFunc{}}, nil
}

func (s *Supervisor) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.cfg.ClaimInterval)
	defer ticker.Stop()
	for {
		if err := s.claimAvailable(ctx); err != nil && !errors.Is(err, context.Canceled) {
			s.logger.Error("continuous claim failed", "error", err)
		}
		select {
		case <-ctx.Done():
			s.stopAll()
			s.wg.Wait()
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (s *Supervisor) claimAvailable(ctx context.Context) error {
	for s.activeCount() < s.cfg.Capacity {
		if s.canClaim != nil && !s.canClaim() {
			return nil
		}
		claim, err := s.repo.ClaimNext(ctx, s.cfg.OwnerInstanceID, s.cfg.LeaseDuration)
		if err != nil {
			return err
		}
		if claim == nil {
			return nil
		}
		sessionCtx, cancel := context.WithCancel(ctx)
		s.mu.Lock()
		if _, exists := s.active[claim.Task.ID]; exists {
			s.mu.Unlock()
			cancel()
			ackCtx, stopAck := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			ackErr := s.repo.AcknowledgeStopped(ackCtx, *claim)
			stopAck()
			if ackErr != nil {
				return ackErr
			}
			return fmt.Errorf("task %d already active in this supervisor", claim.Task.ID)
		}
		s.active[claim.Task.ID] = cancel
		s.mu.Unlock()
		s.wg.Add(1)
		go s.runSession(sessionCtx, *claim)
	}
	return nil
}

var (
	errTargetConnection  = errors.New("cdc_target_connection_unavailable")
	ErrTargetChanged     = errors.New("cdc_target_changed")
	ErrTargetUnverified  = errors.New("CDC target verification unavailable")
	errWorkerDenied      = errors.New("cdc_worker_authorization_denied")
	errWorkerExpired     = errors.New("cdc_worker_authorization_expired")
	errWorkerUnavailable = errors.New("cdc_worker_authorization_unavailable")
)

// runClaim owns one authorization window. The independent timer also interrupts
// an in-flight write when a heartbeat is waiting on System or the lease store.
func (s *Supervisor) runClaim(ctx context.Context, claim repository.RuntimeLeaseClaim) error {
	cdc := planner.IsDatabaseCDCTaskConfig(claim.Task.Config)
	interval := s.cfg.HeartbeatInterval
	if cdc {
		interval = min(interval, 10*time.Second)
	}
	runnerCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	expired := repository.ErrRuntimeLeaseLost
	if cdc {
		expired = errWorkerExpired
	}
	deadline := claim.Lease.LeaseUntil
	if !claim.LocalDeadline.IsZero() && claim.LocalDeadline.Before(deadline) {
		deadline = claim.LocalDeadline
	}
	if !time.Now().Before(deadline) {
		return expired
	}
	// Keep the last confirmed deadline armed throughout authorization and renewal.
	var cutoff *time.Timer
	defer func() {
		if cutoff != nil {
			cutoff.Stop()
		}
	}()
	heartbeat := func(initial bool) error {
		started := time.Now()
		next := started.Add(s.cfg.LeaseDuration)
		if cdc {
			if s.cfg.CheckCDCWorker == nil {
				return errWorkerUnavailable
			}
			checkCtx, stop := context.WithTimeout(runnerCtx, interval)
			expires, err := s.cfg.CheckCDCWorker(checkCtx, claim.Task.TenantID)
			timedOut := checkCtx.Err() != nil
			stop()
			if err == nil && expires.IsZero() {
				return errWorkerDenied
			}
			if err != nil || timedOut {
				if initial {
					return errWorkerUnavailable
				}
				// No positive decision: neither deadline nor DB lease moves.
				return nil
			}
			next = started.Add(min(s.cfg.LeaseDuration, 30*time.Second, expires.Sub(started)))
		}
		if !time.Now().Before(deadline) || !time.Now().Before(next) {
			return expired
		}
		if initial {
			next = started.Add(min(next.Sub(started), deadline.Sub(started)))
		} else {
			renewCtx, release := context.WithDeadline(runnerCtx, next)
			err := s.repo.Renew(renewCtx, claim.Task.ID, claim.Lease.OwnerInstanceID, claim.Lease.FencingToken, time.Until(next))
			release()
			if err != nil {
				return err
			}
			if !cutoff.Stop() || !time.Now().Before(deadline) || !time.Now().Before(next) {
				return expired
			}
		}
		deadline = next
		cutoff = time.AfterFunc(time.Until(deadline), func() { cancel(expired) })
		return nil
	}
	if err := heartbeat(true); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	done := make(chan error, 1)
	go func(first time.Time) {
		if !time.Now().Before(first) {
			done <- expired
			return
		}
		done <- s.runner.Run(runnerCtx, claim)
	}(deadline)
	for {
		select {
		case err := <-done:
			if cause := context.Cause(runnerCtx); cause != nil {
				return cause
			}
			return err
		case <-runnerCtx.Done():
			<-done
			return context.Cause(runnerCtx)
		case <-ticker.C:
			if err := heartbeat(false); err != nil {
				cancel(err)
				<-done
				return context.Cause(runnerCtx)
			}
		}
	}
}

func (s *Supervisor) runSession(ctx context.Context, claim repository.RuntimeLeaseClaim) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.active, claim.Task.ID)
		s.mu.Unlock()
	}()

	s.finishSession(claim, s.runClaim(ctx, claim))
}

func (s *Supervisor) finishSession(claim repository.RuntimeLeaseClaim, err error) {
	// The terminal transaction arbitrates a concurrent Pause or Stop for a
	// proven gap. Do not turn it into an ordinary recoverable failure.
	var loss *bufferLossError
	status := commonExecution.ExecutionStatusFailed
	stopReason, errorCode, errorMessage := "", "", ""
	if err == nil {
		errorMessage = "continuous session ended unexpectedly"
	} else if errors.Is(err, context.Canceled) {
		status, stopReason = commonExecution.ExecutionStatusCancelled, "worker_shutdown"
	} else if !errors.As(err, &loss) {
		if reason, cancelled := s.desiredStateCancellationReason(claim.Task.ID); cancelled {
			status, stopReason = commonExecution.ExecutionStatusCancelled, reason
		} else {
			errorMessage = err.Error()
			if err == errWorkerDenied || err == errWorkerExpired || err == errWorkerUnavailable {
				errorCode = err.Error()
			}
			switch {
			case errors.Is(err, client.ErrTopicReadDenied):
				stopReason, errorCode, errorMessage = client.ErrTopicReadDenied.Error(), client.ErrTopicReadDenied.Error(), client.ErrTopicReadDenied.Error()
			case errors.Is(err, client.ErrTopicReadUnavailable):
				errorCode, errorMessage = client.ErrTopicReadUnavailable.Error(), client.ErrTopicReadUnavailable.Error()
			case errors.Is(err, errTargetConnection):
				errorCode, errorMessage = errTargetConnection.Error(), errTargetConnection.Error()
			case errors.Is(err, ErrTargetChanged):
				errorCode, errorMessage = ErrTargetChanged.Error(), ErrTargetChanged.Error()
			case errors.Is(err, ErrTargetUnverified):
				errorCode = "cdc_target_unverified"
			}
			var schemaErr *SchemaChangeError
			if errors.As(err, &schemaErr) {
				stopReason = "schema_change_blocked"
				errorCode = "schema_change_blocked"
			}
			var recordErr *RecordDataError
			if errors.As(err, &recordErr) {
				errorCode, errorMessage = recordErr.Code, recordErr.Message
			}
		}
	}
	// runClaim waits for the runner to close its readers before acknowledging stop.
	// This evidence remains valid after lease loss; it never changes business state.
	ackCtx, cancelAck := context.WithTimeout(context.Background(), 5*time.Second)
	if err := s.repo.AcknowledgeStopped(ackCtx, claim); err != nil {
		s.logger.Error("continuous runtime stop acknowledgement failed", "task_id", claim.Task.ID, "error_code", "runtime_stop_acknowledgement_failed")
	}
	cancelAck()
	if loss != nil {
		err = s.repo.FinishBufferLoss(context.Background(), claim, loss.loss)
	} else {
		err = s.repo.Finish(context.Background(), claim, status, stopReason, errorCode, errorMessage)
	}
	if err != nil && !errors.Is(err, repository.ErrRuntimeLeaseLost) {
		s.logger.Error("continuous session finish failed", "task_id", claim.Task.ID, "error", err)
	}
}

func (s *Supervisor) desiredStateCancellationReason(taskID uint) (string, bool) {
	state, err := s.repo.DesiredState(context.Background(), taskID)
	if err != nil || state == models.TaskDesiredStateRunning {
		return "", false
	}
	return string(state), true
}

func (s *Supervisor) activeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.active)
}

func (s *Supervisor) ActiveCount() int { return s.activeCount() }

func (s *Supervisor) stopAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, cancel := range s.active {
		cancel()
	}
}
