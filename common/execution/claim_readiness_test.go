package execution

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestClaimReadinessRequiresFreshPollUnlessFull(t *testing.T) {
	r := claimReadiness{capacity: 2, staleAfter: 15 * time.Second}
	now := time.Now()
	if r.ready(now) {
		t.Fatal("registration alone must not signal a poll")
	}
	r.observed(now, true)
	if !r.ready(now) {
		t.Fatal("empty successful poll was rejected")
	}
	later := now.Add(15 * time.Second)
	r.active.Store(1)
	if r.ready(later) {
		t.Fatal("stalled poll with free slot")
	}
	r.active.Store(2)
	if !r.ready(later) {
		t.Fatal("healthy saturation treated as stalled")
	}
	r.observed(later, false)
	if r.ready(later) {
		t.Fatal("failed poll or lost registration not withdrawn")
	}
}

func TestClaimMarkerLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ready")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var registered atomic.Bool
	r := claimReadiness{capacity: 1, staleAfter: time.Minute}
	registered.Store(true)
	r.observed(time.Now(), true)
	done := make(chan struct{})
	go func() { defer close(done); r.report(ctx, registered.Load, path) }()
	wait := func(want bool) {
		t.Helper()
		for start := time.Now(); time.Since(start) < 4*time.Second; time.Sleep(10 * time.Millisecond) {
			_, e := os.Stat(path)
			if (want && e == nil) || (!want && os.IsNotExist(e)) {
				return
			}
		}
		t.Fatalf("marker present want %t", want)
	}
	wait(true)
	registered.Store(false)
	wait(false)
	registered.Store(true)
	if r.ready(time.Now()) {
		t.Fatal("reused poll after registration loss")
	}
	r.observed(time.Now(), true)
	wait(true)
	cancel()
	<-done
	wait(false)
}
