package execution_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/execution"
)

func TestClaimLoopIdleAndRegistration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	const interval = 20 * time.Millisecond
	var attempts []time.Time
	var checks int
	execution.RunClaimLoop(ctx, "idle", 10, interval, func() bool {
		checks++
		return checks != 2
	}, func(context.Context, string) (func(), error) {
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
		execution.RunClaimLoop(ctx, "scan", 3, time.Hour, func() bool { return true }, func(ctx context.Context, id string) (func(), error) {
			claims.Add(1)
			return func() {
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
	execution.RunClaimLoop(ctx, "quality", 4, time.Hour, func() bool {
		checks++
		if checks == 1 {
			return true
		}
		cancel()
		return false
	}, func(ctx context.Context, id string) (func(), error) {
		claims++
		return func() { <-ctx.Done(); ran.Store(true) }, nil
	})
	if checks != 2 || claims != 1 || !ran.Load() {
		t.Fatalf("checks=%d claims=%d ran=%v", checks, claims, ran.Load())
	}
}
