package execution

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestClaimLoopIdleAndRegistration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	const interval = 20 * time.Millisecond
	var attempts []time.Time
	var checks int
	RunClaimLoop(ctx, ctx, "idle", 10, interval, func() bool {
		checks++
		return checks != 2
	}, func(context.Context, string) (func(context.Context), error) {
		attempts = append(attempts, time.Now())
		if len(attempts) == 3 {
			cancel()
		}
		return nil, nil
	})
	if len(attempts) != 3 || checks != 4 || attempts[1].Sub(attempts[0]) < 2*interval || attempts[2].Sub(attempts[1]) < interval {
		t.Fatalf("expected a single poll per interval and one blocked by registration, checks=%d attempts=%v", checks, attempts)
	}
}

func TestClaimLoopFillsAndReusesOnlyFreeSlots(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan string, 4)
	release := make(chan struct{})
	done := make(chan struct{})
	var claims, finished atomic.Int32
	go func() {
		defer close(done)
		RunClaimLoop(ctx, ctx, "scan", 3, time.Hour, func() bool { return true }, func(ctx context.Context, id string) (func(context.Context), error) {
			claims.Add(1)
			return func(ctx context.Context) {
				defer finished.Add(1)
				started <- id
				if id == "scan-2" {
					select {
					case <-release:
						return
					case <-ctx.Done():
						return
					}
				}
				<-ctx.Done()
			}, nil
		})
	}()
	next := func() string {
		t.Helper()
		select {
		case id := <-started:
			return id
		case <-time.After(3 * time.Second):
			t.Fatal("worker did not fill free slot")
			return ""
		}
	}
	want := map[string]bool{"scan-1": true, "scan-2": true, "scan-3": true}
	for range 3 {
		delete(want, next())
	}
	if len(want) > 0 || claims.Load() != 3 {
		t.Fatalf("missing slots %v, claims %d", want, claims.Load())
	}
	release <- struct{}{}
	if got := next(); got != "scan-2" {
		t.Fatalf("reused busy slot %s", got)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown blocked")
	}
	if claims.Load() != 4 || finished.Load() != 4 {
		t.Fatalf("claims=%d finished=%d", claims.Load(), finished.Load())
	}
}

func TestClaimLoopRechecksEligibilityBeforeFilling(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	checks, claims := 0, 0
	var ran atomic.Bool
	RunClaimLoop(ctx, ctx, "quality", 4, time.Hour, func() bool {
		checks++
		if checks == 1 {
			return true
		}
		cancel()
		return false
	}, func(ctx context.Context, id string) (func(context.Context), error) {
		claims++
		return func(ctx context.Context) { <-ctx.Done(); ran.Store(true) }, nil
	})
	if checks != 2 || claims != 1 || !ran.Load() {
		t.Fatalf("checks=%d claims=%d ran=%v", checks, claims, ran.Load())
	}
}

func TestDrainStopsOnFatalAndDeadline(t *testing.T) {
	runtime, fatal := context.WithCancel(t.Context())
	defer fatal()
	claims, stop := context.WithCancel(runtime)
	active, finish := drainContext(runtime, claims, time.Minute)
	defer finish()
	stop()
	if active.Err() != nil {
		t.Fatal("signal cancelled in-flight lease")
	}
	timeout, cancel := drainContext(runtime, claims, 10*time.Millisecond)
	defer cancel()
	select {
	case <-timeout.Done():
	case <-time.After(time.Second):
		t.Fatal("drain did not expire")
	}
	fatal()
	if active.Err() == nil {
		t.Fatal("ignored fatal registration failure")
	}
}

func TestClaimLoopDrainsLeaseCommittedDuringStop(t *testing.T) {
	runtimeCtx, fatal := context.WithTimeout(t.Context(), 3*time.Second)
	defer fatal()
	claims, stop := context.WithCancel(runtimeCtx)
	defer stop()
	var calls int
	var completed atomic.Bool
	RunClaimLoop(runtimeCtx, claims, "drain", 2, time.Hour, func() bool { return true }, func(ctx context.Context, id string) (func(context.Context), error) {
		calls++
		// A commit can succeed just before the caller sees the signal.
		stop()
		if ctx.Err() == nil {
			t.Error("claim retained its eligibility after shutdown")
		}
		return func(active context.Context) {
			if active.Err() != nil {
				t.Error("shutdown interrupted committed work")
			}
			completed.Store(true)
		}, nil
	})
	if calls != 1 || !completed.Load() {
		t.Fatalf("calls=%d completed=%v", calls, completed.Load())
	}
}

func TestClaimLoopStopDuringEligibilityCheck(t *testing.T) {
	claims, stop := context.WithCancel(t.Context())
	defer stop()
	RunClaimLoop(t.Context(), claims, "stop", 1, time.Hour, func() bool {
		stop()
		return true
	}, func(context.Context, string) (func(context.Context), error) {
		t.Fatal("claimed after stop")
		return nil, nil
	})
}
