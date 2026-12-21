package service

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/transfer/internal/executor"
	"github.com/addp/transfer/internal/planner"
)

type executionStopKey struct{}

// WithBoundedStop lets a definitive denial stop the owner's renewal loop even
// while a provider is unwinding an interrupted call. Finalization has its own context.
func WithBoundedStop(ctx context.Context, stop context.CancelFunc) context.Context {
	return context.WithValue(ctx, executionStopKey{}, stop)
}

func (s *ExecutionEngineService) authorizeBoundedTarget(ctx context.Context, run *execution.TaskExecution, spec planner.TableExportTaskSpec) (context.Context, func(), error) {
	if spec.Target.Representation != "native" {
		return ctx, func() {}, nil
	}
	ref, err := spec.Target.EngineRef()
	if err != nil || s.systemRuntime == nil || run == nil || run.TenantID <= 0 {
		return ctx, nil, errors.New("bounded target requires a System descriptor")
	}
	runtime := s.systemRuntime.WithTenantID(uint(run.TenantID))
	descriptor, err := runtime.GetEngineRuntimeDescriptor(ctx, ref.ID)
	if err != nil {
		return ctx, nil, fmt.Errorf("resolve bounded target: %w", err)
	}
	if descriptor.ID != ref.ID || descriptor.EngineType == "" {
		return ctx, nil, plugin.ErrBoundedTargetChanged
	}
	var term string
	switch descriptor.EngineType {
	case "postgresql":
		term = "schema"
	case "mysql":
		term = "database"
	default:
		return ctx, func() {}, nil
	}
	parent, err := spec.Target.ParentResourceLocator()
	lease, ok := execution.LeaseFromContext(ctx)
	if err != nil || !ok || lease.ExecutionID != run.ExecutionID || lease.TenantID != run.TenantID || lease.Attempt != run.Attempt || descriptor.Version <= 0 {
		return ctx, nil, errors.New("missing current bounded target lease or version")
	}
	req := client.TransferTableWriteRequest{ExecutionID: lease.ExecutionID, Attempt: lease.Attempt, LeaseToken: lease.Token, EngineVersion: descriptor.Version,
		Target: plugin.TabularItemPath(ref.ID, term, strings.TrimSpace(parent.LastSegment()), strings.TrimSpace(spec.Target.Name))}
	return watchTransferWrites(ctx, req, runtime.CheckTransferTableWrite, 10*time.Second)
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
	refresh := func(call context.Context) error {
		checking.Lock()
		defer checking.Unlock()
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		start := time.Now()
		bounded, done := context.WithTimeout(call, interval)
		defer done()
		result, err := check(bounded, req)
		mu.Lock()
		defer mu.Unlock()
		if stopped || ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if err != nil {
			return deny(fmt.Errorf("bounded write authorization: %w", err))
		}
		ttl := min(30*time.Second, result.ExpiresAt.Sub(result.ObservedAt))
		next := start.Add(ttl)
		now := time.Now()
		if result.ObservedAt.IsZero() || !next.After(now) || !deadline.IsZero() && !deadline.After(now) || len(result.Plan.Grants) == 0 || result.ObservationTag == "" || req.Original != nil && result.ObservationTag != req.ObservationTag || req.Original != nil && !reflect.DeepEqual(*req.Original, result.Plan) {
			return deny(errors.New("bounded write authorization expired or changed"))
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
		return nil
	}
	if err := refresh(ctx); err != nil {
		stop()
		return parent, nil, err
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
