package service

import (
	"context"
	"sync"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
)

func watchSQLWrite(parent context.Context, id uint, kind string, started time.Time, plan client.DevelopSQLWriteDecision, get func(context.Context) (*client.ExecutionEngineAccess, error), interval time.Duration) (context.Context, func(), error) {
	ctx, cancel := context.WithCancel(parent)
	var mu sync.Mutex
	var timer *time.Timer
	var deadline time.Time
	// Charge transport time to the authorization, even with skewed wall clocks.
	accept := func(start time.Time, w client.DevelopSQLWriteDecision) error {
		mu.Lock()
		defer mu.Unlock()
		next := start.Add(min(30*time.Second, w.ExpiresAt.Sub(w.ObservedAt)))
		now := time.Now()
		if ctx.Err() != nil || !next.After(now) || !deadline.IsZero() && !deadline.After(now) ||
			w.ObservedAt.IsZero() || w.GrantID == "" || w.Digest == "" || w.EngineVersion <= 0 ||
			w.Namespace != plan.Namespace || w.Table != plan.Table || w.Action != plan.Action || w.EngineVersion != plan.EngineVersion || w.GrantID != plan.GrantID || w.Digest != plan.Digest {
			cancel()
			return plugin.ErrBoundedTargetChanged
		}
		deadline = next
		if timer != nil {
			timer.Stop()
		}
		timer = time.AfterFunc(time.Until(next), func() {
			mu.Lock()
			defer mu.Unlock()
			if deadline.Equal(next) {
				cancel()
			}
		})
		return nil
	}
	if err := accept(started, plan); err != nil {
		cancel()
		return parent, nil, err
	}
	var call sync.Mutex
	recheck := func(c context.Context) error {
		call.Lock()
		defer call.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		start := time.Now()
		checked, done := context.WithTimeout(c, interval)
		defer done()
		result, err := get(checked)
		if err != nil {
			cancel()
			return err
		}
		if result == nil || result.Engine != nil || result.DevelopWrite == nil || result.Audience != execution.AudienceDevelop {
			cancel()
			return plugin.ErrBoundedTargetChanged
		}
		return accept(start, *result.DevelopWrite)
	}
	go func() {
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if recheck(ctx) != nil {
					return
				}
			}
		}
	}()
	stop := func() { cancel(); mu.Lock(); defer mu.Unlock(); timer.Stop() }
	term := "schema"
	if kind == "mysql" {
		term = "database"
	}
	guard := &plugin.BoundedWrite{Target: plugin.TabularItemPath(id, term, plan.Namespace, plan.Table), Version: plan.EngineVersion, OriginalDigest: plan.Digest, Mode: plan.Action, Recheck: recheck}
	return plugin.WithBoundedWrite(ctx, guard), stop, nil
}
