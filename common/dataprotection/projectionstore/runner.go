package projectionstore

import (
	"context"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/addp/common/dataprotection"
)

const changeBatchSize = 200

type ChangeSource interface {
	ListProtectionProjectionChangesForTenant(context.Context, uint, string, int) (*dataprotection.ProjectionChangesResponse, error)
	AcknowledgeProtectionProjectionCursorForTenant(context.Context, uint, string) error
}

type TenantRegistry interface {
	ListRuntimeTenantIDs(context.Context) ([]uint, error)
}

// AcknowledgementBarrier runs after projection rows and the owner checkpoint
// are durably committed, but before the owner acknowledges the cursor to
// Security. Owners with long-lived reads use it to quiesce or isolate work
// that started under an older projection before claiming the change is fully
// installed.
type AcknowledgementBarrier interface {
	ReadyToAcknowledge(context.Context, int64, string) error
}

type Runner struct {
	store    *Store
	source   ChangeSource
	registry TenantRegistry
	barrier  AcknowledgementBarrier
	interval time.Duration
	wake     chan struct{}
	mu       sync.Mutex
	tenants  map[int64]struct{}
	pending  map[int64]chan struct{}
}

func NewRunner(store *Store, source ChangeSource, registry TenantRegistry, interval time.Duration, barrier AcknowledgementBarrier) *Runner {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	return &Runner{
		store: store, source: source, registry: registry, barrier: barrier, interval: interval,
		wake: make(chan struct{}, 1), tenants: make(map[int64]struct{}), pending: make(map[int64]chan struct{}),
	}
}

func (r *Runner) Start(ctx context.Context) {
	if r == nil || r.store == nil || r.source == nil {
		return
	}
	go r.run(ctx)
}

// WaitForTenant joins one background sync. Completion only signals that the
// caller can recheck its durable checkpoint, including after a sync failure.
func (r *Runner) WaitForTenant(ctx context.Context, tenantID int64) error {
	if r == nil || tenantID <= 0 {
		return ErrNotInitialized
	}
	r.mu.Lock()
	done := r.pending[tenantID]
	if done == nil {
		done = make(chan struct{})
		r.pending[tenantID] = done
		r.tenants[tenantID] = struct{}{}
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
	r.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		return nil
	}
}

func (r *Runner) run(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	r.sync(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.sync(ctx)
		case <-r.wake:
			// A first read must not schedule discovery or refresh unrelated tenants.
			r.mu.Lock()
			ids := make([]int64, 0, len(r.pending))
			for id := range r.pending {
				ids = append(ids, id)
			}
			r.mu.Unlock()
			r.syncTenants(ctx, ids)
		}
	}
}

func (r *Runner) sync(ctx context.Context) {
	if r.registry != nil {
		if tenantIDs, err := r.registry.ListRuntimeTenantIDs(ctx); err != nil {
			if ctx.Err() == nil {
				log.Printf("Protection projection tenant discovery delayed: %v", err)
			}
		} else {
			r.mu.Lock()
			for _, tenantID := range tenantIDs {
				if int64(tenantID) > 0 {
					r.tenants[int64(tenantID)] = struct{}{}
				}
			}
			r.mu.Unlock()
		}
	}
	r.syncTenants(ctx, r.tenantIDs())
}

func (r *Runner) syncTenants(ctx context.Context, ids []int64) {
	for _, tenantID := range ids {
		if err := r.syncTenant(ctx, tenantID); err != nil && ctx.Err() == nil {
			log.Printf("Protection projection sync delayed for tenant %d: %v", tenantID, err)
		}
		r.mu.Lock()
		if done := r.pending[tenantID]; done != nil {
			delete(r.pending, tenantID)
			close(done)
		}
		r.mu.Unlock()
	}
}

func (r *Runner) syncTenant(ctx context.Context, tenantID int64) error {
	for {
		cursor, err := r.store.CurrentCursor(ctx, tenantID)
		if err != nil {
			return err
		}
		batch, err := r.source.ListProtectionProjectionChangesForTenant(ctx, uint(tenantID), cursor, changeBatchSize)
		if err != nil {
			return err
		}
		if err := r.store.ApplyBatch(ctx, tenantID, cursor, batch, time.Now().UTC()); err != nil {
			return err
		}
		initialized, err := r.store.Initialized(ctx, tenantID)
		if err != nil {
			return err
		}
		// Initial/replay pages may precede Security's existing monotonic ack.
		// Only the final complete replay can be acknowledged.
		if !initialized {
			continue
		}
		cursorToAcknowledge := batch.NextCursor
		if cursorToAcknowledge == "" {
			cursorToAcknowledge = cursor
		}
		if cursorToAcknowledge != "" {
			if r.barrier != nil {
				if err := r.barrier.ReadyToAcknowledge(ctx, tenantID, cursorToAcknowledge); err != nil {
					return err
				}
			}
			if err := r.source.AcknowledgeProtectionProjectionCursorForTenant(ctx, uint(tenantID), cursorToAcknowledge); err != nil {
				return err
			}
		}
		if !batch.HasMore {
			return nil
		}
	}
}

func (r *Runner) tenantIDs() []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make([]int64, 0, len(r.tenants))
	for tenantID := range r.tenants {
		result = append(result, tenantID)
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result
}
