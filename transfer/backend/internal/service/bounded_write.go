package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/transfer/internal/executor"
	"github.com/addp/transfer/internal/planner"
	"github.com/addp/transfer/internal/repository"
)

type executionStopKey struct{}

// WithBoundedStop lets a definitive denial stop the owner's renewal loop even
// while a provider is unwinding an interrupted call. Finalization has its own context.
func WithBoundedStop(ctx context.Context, stop context.CancelFunc) context.Context {
	return context.WithValue(ctx, executionStopKey{}, stop)
}

// The poller must not extend a guarded lease while the initial check is
// outstanding. Reuse the live attempt's serialized check and original grants.
type boundedRenewal struct {
	mu        sync.Mutex
	preflight bool
	check     func(context.Context) (*time.Time, error)
}
type renewalKey struct{}

// A child cannot use standalone preflight. Wait for its real attempt to bind
// a write plan before permitting a heartbeat. Other paths keep their own protocol.
func WithBoundedRenewal(ctx context.Context, run *execution.TaskExecution, preflight bool) (context.Context, func() (*time.Time, bool)) {
	if !preflight {
		if run.Module != execution.ModuleTransfer || run.TaskType != execution.TaskTypeSync || run.Source != execution.ModuleOrchestrator || run.ParentExecutionID == nil || isReplayExecutionConfig(run.ExecutionConfig) {
			return ctx, nil
		}
		spec, err := planner.ParseTableExportTaskSpec(run.ExecutionConfig, 1)
		if err != nil || spec.Source.Representation != "native" || spec.Target.Representation != "native" || len(spec.Source.ProtectionChoices) != 0 {
			return ctx, nil
		}
	}
	gate := &boundedRenewal{preflight: preflight}
	return context.WithValue(ctx, renewalKey{}, gate), func() (*time.Time, bool) {
		gate.mu.Lock()
		check := gate.check
		gate.mu.Unlock()
		if check == nil {
			return nil, false
		}
		until, err := check(ctx)
		return until, err == nil && ctx.Err() == nil
	}
}

func (s *TaskService) CheckBoundedClaim(ctx context.Context, run *execution.TaskExecution) (*time.Time, error) {
	if s == nil || s.executionEngine == nil {
		return nil, errors.New("bounded execution engine is required")
	}
	return s.executionEngine.CheckBoundedClaim(ctx, run)
}

// Only standalone table transfers use the pending check. Parent executions,
// replay and protected exports retain their own authorization protocols.
func (s *ExecutionEngineService) CheckBoundedClaim(ctx context.Context, run *execution.TaskExecution) (*time.Time, error) {
	if run.Source != execution.ModuleTransfer || run.SourceTaskID == nil || run.ParentExecutionID != nil || isReplayExecutionConfig(run.ExecutionConfig) {
		return nil, nil
	}
	source, _ := run.ExecutionConfig["source"].(map[string]any)
	target, _ := run.ExecutionConfig["target"].(map[string]any)
	if source["representation"] != "native" || target["representation"] != "native" {
		return nil, nil
	}
	spec, err := planner.ParseTableExportTaskSpec(run.ExecutionConfig, 1)
	if err != nil {
		return nil, err
	}
	if len(spec.Source.ProtectionChoices) > 0 {
		return nil, nil
	}
	bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, check, err := s.boundedWriteRequest(bounded, run, spec)
	if err != nil || check == nil {
		return nil, err
	}
	req.Preflight = true
	result, err := check(bounded, req)
	if err != nil {
		var api *client.TenantAPIError
		if errors.As(err, &api) && api.StatusCode == http.StatusForbidden && api.ErrorCode == client.TransferClaimDeniedCode {
			return nil, repository.ErrBoundedClaimDenied
		}
		return nil, err
	}
	if result.ObservedAt.IsZero() || !result.ExpiresAt.After(result.ObservedAt) || result.ExpiresAt.Sub(result.ObservedAt) > 30*time.Second || result.ObservationTag != "" || !reflect.DeepEqual(result.Plan, client.TransferWritePlan{}) {
		return nil, errors.New("invalid bounded admission window")
	}
	return &result.ExpiresAt, nil
}

func (s *ExecutionEngineService) boundedWriteRequest(ctx context.Context, run *execution.TaskExecution, spec planner.TableExportTaskSpec) (client.TransferTableWriteRequest, writeCheck, error) {
	var req client.TransferTableWriteRequest
	if spec.Target.Representation != "native" {
		return req, nil, nil
	}
	ref, err := spec.Target.EngineRef()
	if err != nil || s.systemRuntime == nil || run == nil || run.TenantID <= 0 {
		return req, nil, errors.New("bounded target requires a System descriptor")
	}
	runtime := s.systemRuntime.WithTenantID(uint(run.TenantID))
	descriptor, err := runtime.GetEngineRuntimeDescriptor(ctx, ref.ID)
	if err != nil {
		return req, nil, fmt.Errorf("resolve bounded target: %w", err)
	}
	if descriptor.ID != ref.ID || descriptor.EngineType == "" {
		return req, nil, plugin.ErrBoundedTargetChanged
	}
	var term string
	switch descriptor.EngineType {
	case "postgresql":
		term = "schema"
	case "mysql":
		term = "database"
	default:
		return req, nil, nil
	}
	parent, err := spec.Target.ParentResourceLocator()
	if err != nil || descriptor.Version <= 0 {
		return req, nil, plugin.ErrBoundedTargetChanged
	}
	req = client.TransferTableWriteRequest{ExecutionID: run.ExecutionID, EngineVersion: descriptor.Version,
		Target: plugin.TabularItemPath(ref.ID, term, strings.TrimSpace(parent.LastSegment()), strings.TrimSpace(spec.Target.Name))}
	return req, runtime.CheckTransferTableWrite, nil
}

func (s *ExecutionEngineService) authorizeBoundedTarget(ctx context.Context, run *execution.TaskExecution, spec planner.TableExportTaskSpec) (context.Context, func(), error) {
	req, check, err := s.boundedWriteRequest(ctx, run, spec)
	if err != nil {
		return ctx, nil, err
	}
	if check == nil {
		if gate, ok := ctx.Value(renewalKey{}).(*boundedRenewal); ok {
			if gate.preflight {
				return ctx, nil, plugin.ErrBoundedTargetChanged
			}
			// The descriptor resolved a non-PG/MySQL child; it has no table admission window.
			gate.mu.Lock()
			gate.check = func(context.Context) (*time.Time, error) { return nil, nil }
			gate.mu.Unlock()
		}
		return ctx, func() {}, nil
	}
	lease, ok := execution.LeaseFromContext(ctx)
	if !ok || lease.ExecutionID != run.ExecutionID || lease.TenantID != run.TenantID || lease.Attempt != run.Attempt {
		return ctx, nil, errors.New("missing current bounded target lease")
	}
	req.Attempt, req.LeaseToken = lease.Attempt, lease.Token
	return watchTransferWrites(ctx, req, check, 10*time.Second)
}

type writeCheck func(context.Context, client.TransferTableWriteRequest) (client.TransferWriteDecision, error)

func watchTransferWrites(parent context.Context, req client.TransferTableWriteRequest, check writeCheck, interval time.Duration) (context.Context, func(), error) {
	ctx, cancel := context.WithCancelCause(parent)
	var mu sync.Mutex
	var deadline time.Time
	var timer *time.Timer
	var stopped bool
	stop := func() {
		mu.Lock()
		defer mu.Unlock()
		stopped = true
		if timer != nil {
			timer.Stop()
		}
		cancel(context.Canceled)
	}
	deny := func(err error) error {
		cancel(err)
		if owner, ok := parent.Value(executionStopKey{}).(context.CancelFunc); ok {
			owner()
		}
		return err
	}
	var checking sync.Mutex
	renew := func(call context.Context) (*time.Time, error) {
		checking.Lock()
		defer checking.Unlock()
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		start := time.Now()
		bounded, done := context.WithTimeout(call, interval)
		defer done()
		result, err := check(bounded, req)
		mu.Lock()
		defer mu.Unlock()
		if stopped || ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		if err != nil {
			return nil, deny(fmt.Errorf("bounded write authorization: %w", err))
		}
		ttl := min(30*time.Second, result.ExpiresAt.Sub(result.ObservedAt))
		next := start.Add(ttl)
		now := time.Now()
		if result.ObservedAt.IsZero() || !next.After(now) || !deadline.IsZero() && !deadline.After(now) || len(result.Plan.Grants) == 0 || result.ObservationTag == "" || req.Original != nil && result.ObservationTag != req.ObservationTag || req.Original != nil && !reflect.DeepEqual(*req.Original, result.Plan) {
			return nil, deny(errors.New("bounded write authorization expired or changed"))
		}
		if req.Original == nil {
			req.Original = &result.Plan
			req.ObservationTag = result.ObservationTag
		}
		deadline = next
		if timer != nil {
			timer.Stop()
		}
		timer = time.AfterFunc(time.Until(next), func() {
			mu.Lock()
			defer mu.Unlock()
			if !stopped && deadline.Equal(next) && ctx.Err() == nil {
				deny(errors.New("bounded write authorization expired"))
			}
		})
		return &result.ExpiresAt, nil
	}
	refresh := func(call context.Context) error { _, err := renew(call); return err }
	if err := refresh(ctx); err != nil {
		stop()
		return parent, nil, err
	}
	if gate, ok := parent.Value(renewalKey{}).(*boundedRenewal); ok {
		gate.mu.Lock()
		gate.check = renew
		gate.mu.Unlock()
	}
	w := &plugin.BoundedWrite{Target: req.Target, Version: req.EngineVersion, Mode: req.Original.Mode, OriginalDigest: req.Original.OriginalDigest, Recheck: refresh}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if refresh(ctx) != nil {
					return
				}
			}
		}
	}()
	return plugin.WithBoundedWrite(ctx, w), stop, nil
}

func matchWritePlan(ctx context.Context, kind string, target executor.TableTargetPlan, upsert bool) error {
	w := plugin.CurrentBoundedWrite(ctx)
	if w == nil {
		if target.Kind == executor.TableEndpointNative && (kind == "postgresql" || kind == "mysql") {
			return plugin.ErrBoundedTargetChanged
		}
		return nil
	}
	if !w.Match(target.Path, target.EngineVersion) || target.Kind != executor.TableEndpointNative || (kind != "postgresql" && kind != "mysql") || (w.Mode == "upsert") != upsert || (w.Mode == "replace") != target.DeleteBeforeWrite || (w.Mode == "existing") != target.ManagedExisting {
		return plugin.ErrBoundedTargetChanged
	}
	// Reject unsupported methods before a replacement can drop the old table.
	if !upsert {
		switch strings.ToLower(strings.TrimSpace(target.TableWrite.Method)) {
		case "", "copy", "insert":
		case "postgres_copy":
			if kind != "postgresql" {
				return plugin.ErrBoundedTargetChanged
			}
		case "mysql_insert":
			if kind != "mysql" {
				return plugin.ErrBoundedTargetChanged
			}
		default:
			return plugin.ErrBoundedTargetChanged
		}
	}
	return plugin.CheckBoundedWrite(ctx)
}
