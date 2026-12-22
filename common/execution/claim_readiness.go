package execution

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
)

// Only the K3s bounded-worker profile consumes this local signal. The marker
// belongs to the container's writable layer, never to a persistent volume.
const claimMarker = "/tmp/addp-worker-claim-ready"

type claimReadiness struct {
	last       atomic.Pointer[time.Time]
	active     atomic.Int32
	capacity   int32
	staleAfter time.Duration
}

func (r *claimReadiness) observed(now time.Time, ok bool) {
	if !ok {
		r.last.Store(nil)
		return
	}
	r.last.Store(&now)
}

func (r *claimReadiness) ready(now time.Time) bool {
	last := r.last.Load()
	// Full workers do not poll until a slot returns. Saturation is healthy.
	return last != nil && (r.active.Load() == r.capacity || now.Sub(*last) < r.staleAfter)
}

func (r *claimReadiness) report(ctx context.Context, canClaim func() bool, path string) {
	defer os.Remove(path)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var refreshed time.Time
	for {
		now := time.Now()
		if ctx.Err() != nil {
			return
		}
		if canClaim == nil || !canClaim() {
			r.observed(now, false)
		}
		if !r.ready(now) {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				log.Printf("remove worker readiness: %v", err)
			}
			refreshed = time.Time{}
		} else if refreshed.IsZero() || now.Sub(refreshed) >= 5*time.Second {
			if err := refreshMarker(path); err != nil {
				log.Printf("publish worker readiness: %v", err)
			} else {
				refreshed = now
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func refreshMarker(path string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".worker-ready-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
