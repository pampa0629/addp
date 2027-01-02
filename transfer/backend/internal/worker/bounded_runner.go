package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	commonapi "github.com/addp/common/api"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/transfer/internal/repository"
	"github.com/addp/transfer/internal/service"
)

type BoundedRunnerConfig struct {
	WorkerID          string
	Concurrency       int
	LeaseDuration     time.Duration
	HeartbeatInterval time.Duration
	ClaimInterval     time.Duration
}

type BoundedRunner struct {
	tasks      *repository.TaskRepository
	service    *service.TaskService
	executions *service.ExecutionService
	config     BoundedRunnerConfig
	logger     *slog.Logger
	active     atomic.Int64
	cursor     repository.BoundedCursor // owned by the single claim loop
}

func (r *BoundedRunner) ActiveCount() int { return int(r.active.Load()) }

func NewBoundedRunner(tasks *repository.TaskRepository, taskService *service.TaskService, executions *service.ExecutionService, config BoundedRunnerConfig, logger *slog.Logger) (*BoundedRunner, error) {
	if tasks == nil || taskService == nil || executions == nil {
		return nil, fmt.Errorf("transfer bounded runner dependencies are required")
	}
	if config.WorkerID == "" || config.Concurrency <= 0 || config.LeaseDuration <= 0 || config.HeartbeatInterval <= 0 || config.ClaimInterval <= 0 {
		return nil, fmt.Errorf("transfer bounded runner config is invalid")
	}
	if config.HeartbeatInterval >= config.LeaseDuration {
		return nil, fmt.Errorf("transfer bounded heartbeat interval must be shorter than the lease duration")
	}
	return &BoundedRunner{tasks: tasks, service: taskService, executions: executions, config: config, logger: logger}, nil
}

func (r *BoundedRunner) Run(runtimeCtx, ctx context.Context, canClaim func() bool) {
	var workers sync.WaitGroup
	workers.Add(1)
	go func() {
		defer workers.Done()
		r.recoveryLoop(ctx)
	}()
	commonExecution.RunClaimLoop(runtimeCtx, ctx, r.config.WorkerID, r.config.Concurrency, r.config.ClaimInterval, canClaim, retryContendedClaim(canClaim, r.claimNext))
	workers.Wait()
}

type boundedClaim func(context.Context, string) (func(context.Context), error)

// A lost race is not an empty queue. Recheck registration and try the next
// candidate once, then yield to the normal idle delay even under contention.
func retryContendedClaim(canClaim func() bool, claim boundedClaim) boundedClaim {
	return func(ctx context.Context, workerID string) (func(context.Context), error) {
		run, err := claim(ctx, workerID)
		if !errors.Is(err, repository.ErrBoundedClaimLost) {
			return run, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !canClaim() {
			return nil, errors.New("transfer worker no longer registered")
		}
		run, err = claim(ctx, workerID)
		if errors.Is(err, repository.ErrBoundedClaimLost) {
			return nil, nil
		}
		return run, err
	}
}

func (r *BoundedRunner) claimNext(ctx context.Context, workerID string) (func(context.Context), error) {
	var preflight bool
	execution, lease, err := r.tasks.ClaimNextBoundedExecution(ctx, workerID, r.config.LeaseDuration, &r.cursor, func(ctx context.Context, item *commonExecution.TaskExecution) (*time.Time, error) {
		until, err := r.service.CheckBoundedClaim(ctx, item)
		preflight = until != nil
		return until, err
	})
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, repository.ErrBoundedClaimLost) {
			r.logger.Error("claim bounded execution failed", "worker_id", workerID, "error", err)
		}
		return nil, err
	}
	if execution == nil || lease == nil {
		return nil, nil
	}
	return func(active context.Context) {
		r.executeClaimed(active, execution, *lease, preflight)
	}, nil
}

func (r *BoundedRunner) executeClaimed(ctx context.Context, run *commonExecution.TaskExecution, lease commonExecution.Lease, preflight bool) {
	executionID := uint(run.ID)
	r.active.Add(1)
	defer r.active.Add(-1)

	execCtx, cancel := context.WithCancel(commonExecution.ContextWithLease(ctx, lease))
	r.executions.BindBoundedLease(executionID, lease)
	defer r.executions.UnbindBoundedLease(executionID)
	heartbeatDone := make(chan error, 1)
	execCtx, canRenew := service.WithBoundedRenewal(execCtx, run, preflight)
	go r.heartbeat(execCtx, cancel, lease, canRenew, heartbeatDone)
	execErr := r.service.ExecuteExecution(service.WithBoundedStop(execCtx, cancel), executionID)
	cancel()
	heartbeatErr := <-heartbeatDone
	if errors.Is(heartbeatErr, errBoundedAdmissionLost) {
		// The parent or admission can expire while this child still owns
		// its lease. FinishIfRunning locks and checks the exact attempt again.
		execErr = heartbeatErr
	} else if heartbeatErr != nil {
		r.logger.Error("bounded execution lease lost", "execution_id", lease.ExecutionID, "error", heartbeatErr)
		return
	}
	finishCtx := commonExecution.ContextWithLease(ctx, lease)
	if err := r.executions.FinishIfRunning(finishCtx, executionID, execErr); err != nil {
		r.logger.Error("bounded execution finalization failed", "execution_id", lease.ExecutionID, "error", err)
	}
}

var errBoundedAdmissionLost = errors.New("bounded transfer renewal no longer authorized or current")

func (r *BoundedRunner) heartbeat(ctx context.Context, cancel context.CancelFunc, lease commonExecution.Lease, canRenew func() (*time.Time, bool), done chan<- error) {
	ticker := time.NewTicker(r.config.HeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			done <- nil
			return
		case <-ticker.C:
			var until *time.Time
			if canRenew != nil {
				var ok bool
				if until, ok = canRenew(); !ok {
					continue
				}
			}
			if err := r.tasks.RenewBoundedExecutionLease(ctx, lease, r.config.LeaseDuration, until); err != nil {
				if ctx.Err() != nil {
					done <- nil
					return
				}
				terminal, stateErr := r.tasks.BoundedExecutionAttemptIsTerminal(ctx, lease)
				if stateErr == nil && terminal {
					done <- nil
					return
				}
				if stateErr == nil && until != nil && errors.Is(err, commonapi.ErrConflict) {
					err = errBoundedAdmissionLost
				}
				if stateErr != nil {
					err = fmt.Errorf("renew lease: %w; inspect attempt state: %v", err, stateErr)
				}
				cancel()
				done <- err
				return
			}
		}
	}
}

func (r *BoundedRunner) recoveryLoop(ctx context.Context) {
	ticker := time.NewTicker(r.config.ClaimInterval)
	defer ticker.Stop()
	for {
		if count, err := r.tasks.FailExpiredBoundedExecutions(ctx, 100); err != nil {
			if ctx.Err() == nil {
				r.logger.Error("bounded execution recovery failed", "error", err)
			}
		} else if count > 0 {
			r.logger.Warn("expired bounded executions require explicit retry", "count", count)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
