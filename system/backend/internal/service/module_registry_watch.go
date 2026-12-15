package service

import (
	"context"
	"sync"
	"time"
)

// Only the periodic revision check is shared. Each request checks the current
// revision on arrival and reads its own consistent snapshot before returning.
type routingWatch struct {
	mu      sync.Mutex
	waiters map[chan error]int64
	cancel  context.CancelFunc
}

func (w *routingWatch) subscribe(revision int64, read func(context.Context) (int64, error)) chan error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.waiters) == 0 {
		w.waiters = make(map[chan error]int64)
		// The first caller can leave while other Gateways are still waiting.
		ctx, cancel := context.WithCancel(context.Background())
		w.cancel = cancel
		go w.poll(ctx, read)
	}
	changed := make(chan error, 1)
	w.waiters[changed] = revision
	return changed
}

func (w *routingWatch) unsubscribe(changed chan error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, waiting := w.waiters[changed]; !waiting {
		return
	}
	delete(w.waiters, changed)
	if len(w.waiters) == 0 {
		w.cancel()
		w.waiters = nil
	}
}

func (w *routingWatch) poll(ctx context.Context, read func(context.Context) (int64, error)) {
	ticker := time.NewTicker(moduleRegistryWatchPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		revision, err := read(ctx)
		w.mu.Lock()
		// A cancelled read may finish after a new group has started.
		if ctx.Err() != nil {
			w.mu.Unlock()
			return
		}
		for changed, after := range w.waiters {
			if err != nil || revision != after {
				changed <- err
				delete(w.waiters, changed)
			}
		}
		if len(w.waiters) == 0 {
			w.cancel()
			w.waiters = nil
			w.mu.Unlock()
			return
		}
		w.mu.Unlock()
	}
}
