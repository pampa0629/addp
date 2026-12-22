package worker

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	commonExecution "github.com/addp/common/execution"
	"github.com/addp/meta/internal/service"
)

type BoundedRunnerConfig struct {
	WorkerID          string
	Concurrency       int
	LeaseDuration     time.Duration
	HeartbeatInterval time.Duration
	ClaimInterval     time.Duration
}

type BoundedRunner struct {
	executions *service.ScanExecutionService
	config     BoundedRunnerConfig
	logger     *slog.Logger
	active     atomic.Int64
}

func (r *BoundedRunner) ActiveCount() int { return int(r.active.Load()) }

func NewBoundedRunner(executions *service.ScanExecutionService, config BoundedRunnerConfig, logger *slog.Logger) (*BoundedRunner, error) {
	if executions == nil || logger == nil {
		return nil, fmt.Errorf("meta bounded runner dependencies are required")
	}
	if config.WorkerID == "" || config.Concurrency <= 0 || config.LeaseDuration <= 0 || config.HeartbeatInterval <= 0 || config.ClaimInterval <= 0 {
		return nil, fmt.Errorf("meta bounded runner config is invalid")
	}
	if config.HeartbeatInterval >= config.LeaseDuration {
		return nil, fmt.Errorf("meta bounded heartbeat interval must be shorter than the lease duration")
	}
	return &BoundedRunner{executions: executions, config: config, logger: logger}, nil
}

// SIGTERM closes claims and readiness first. Keep heartbeats and registration
// alive during drain, but never extend a fatal runtime or a lost lease.
func (r *BoundedRunner) Run(runtimeCtx, claimCtx context.Context, canClaim func() bool) {
	active, cancel := drainContext(runtimeCtx, claimCtx, 20*time.Second)
	defer cancel()
	var workers sync.WaitGroup
	workers.Add(1)
	go func() {
		defer workers.Done()
		r.recoveryLoop(claimCtx)
	}()
	commonExecution.RunClaimLoop(claimCtx, r.config.WorkerID, r.config.Concurrency, r.config.ClaimInterval, canClaim, func(ctx context.Context, id string) (func(), error) {
		return r.claimNext(ctx, active, id)
	})
	workers.Wait()
}

func drainContext(runtimeCtx, claimCtx context.Context, grace time.Duration) (context.Context, context.CancelFunc) {
	active, cancel := context.WithCancel(runtimeCtx)
	go func() {
		select {
		case <-active.Done():
			return
		case <-claimCtx.Done():
		}
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case <-timer.C:
			cancel()
		case <-active.Done():
		}
	}()
	return active, cancel
}

func (r *BoundedRunner) claimNext(ctx, active context.Context, workerID string) (func(), error) {
	execution, lease, err := r.executions.ClaimNextBoundedExecution(ctx, workerID, time.Now().UTC(), r.config.LeaseDuration)
	if err != nil {
		if ctx.Err() == nil {
			r.logger.Error("claim meta bounded execution failed", "worker_id", workerID, "error", err)
		}
		return nil, err
	}
	if execution == nil || lease == nil {
		return nil, nil
	}
	return func() {
		r.executeClaimed(active, execution.ExecutionID, *lease)
	}, nil
}

func (r *BoundedRunner) executeClaimed(ctx context.Context, executionID string, lease commonExecution.Lease) {
	r.active.Add(1)
	defer r.active.Add(-1)

	execCtx, cancel := context.WithCancel(commonExecution.ContextWithLease(ctx, lease))
	r.executions.BindBoundedLease(executionID, lease)
	heartbeatDone := make(chan error, 1)
	go r.heartbeat(execCtx, cancel, lease, heartbeatDone)
	execErr := r.executions.ExecuteScanRun(execCtx, executionID)
	cancel()
	heartbeatErr := <-heartbeatDone
	r.executions.UnbindBoundedLease(lease)
	if heartbeatErr != nil {
		r.logger.Error("meta bounded execution lease lost", "execution_id", executionID, "error", heartbeatErr)
		return
	}
	if execErr != nil {
		r.logger.Warn("meta bounded execution finished with error", "execution_id", executionID, "error", execErr)
	}
}

func (r *BoundedRunner) heartbeat(ctx context.Context, cancel context.CancelFunc, lease commonExecution.Lease, done chan<- error) {
	ticker := time.NewTicker(r.config.HeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			done <- nil
			return
		case <-ticker.C:
			if err := r.executions.RenewBoundedExecutionLease(ctx, lease, r.config.LeaseDuration); err != nil {
				if ctx.Err() != nil {
					done <- nil
					return
				}
				terminal, stateErr := r.executions.BoundedExecutionAttemptIsTerminal(ctx, lease)
				if stateErr == nil && terminal {
					done <- nil
					return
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
		if count, err := r.executions.FailExpiredBoundedExecutions(ctx, time.Now().UTC(), 100); err != nil {
			if ctx.Err() == nil {
				r.logger.Error("meta bounded execution recovery failed", "error", err)
			}
		} else if count > 0 {
			r.logger.Warn("expired meta executions processed", "count", count)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
