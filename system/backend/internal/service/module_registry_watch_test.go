package service

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"gorm.io/gorm"
)

func watchRegistry(t *testing.T) (*ModuleRegistryService, *gorm.DB, *atomic.Int32) {
	t.Helper()
	db := newServiceTestDB(t)
	if err := db.AutoMigrate(&models.ModuleDefinition{}, &models.ModuleRuntimeInstance{}, &models.ModuleRegistryState{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.ModuleRegistryState{ID: 1, Revision: 1}).Error; err != nil {
		t.Fatal(err)
	}
	reads := new(atomic.Int32)
	if err := db.Callback().Query().After("gorm:query").Register("test:count_registry_revision", func(tx *gorm.DB) {
		if tx.Statement.Table == "module_registry_state" {
			reads.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	return NewModuleRegistryService(repository.NewModuleRegistryRepository(db)), db, reads
}

func TestRoutingWatchNoWaitReadsOnlySnapshot(t *testing.T) {
	svc, _, reads := watchRegistry(t)
	snapshot, err := svc.WatchRoutingSnapshot(t.Context(), 0, 0)
	if err != nil || snapshot.Revision != 1 || reads.Load() != 1 {
		t.Fatalf("snapshot=%+v err=%v revision queries=%d, want 1", snapshot, err, reads.Load())
	}
}

func TestRoutingWatchSharesPeriodicReads(t *testing.T) {
	svc, _, reads := watchRegistry(t)
	const n = 4
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, n)
	for range n {
		go func() {
			snap, err := svc.WatchRoutingSnapshot(ctx, 1, 1100*time.Millisecond)
			if err == nil && (snap.Revision != 1 || len(snap.Endpoints) != 0) {
				t.Errorf("unexpected snapshot: %+v", snap)
			}
			done <- err
		}()
	}
	for range n {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	t.Logf("%d watchers, 1.1s: %d queries (%d periodic)", n, reads.Load(), reads.Load()-2*n)
	if got := reads.Load(); got > 2*n+5 {
		t.Fatalf("unshared revision reads: %d", got)
	}
}

func TestRoutingWatchCancellationAndWithdrawal(t *testing.T) {
	svc, db, _ := watchRegistry(t)
	publishForTest(t, svc, "manager")
	if err := svc.Register(&models.ModuleRegistrationRequest{
		ModuleName: "manager", InstanceID: "manager-a", Role: models.ModuleRuntimeRoleBackend,
		ModuleURL: "http://manager-a:8081", ProcessStartedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	first, err := svc.WatchRoutingSnapshot(t.Context(), 0, 0)
	if err != nil || len(first.Endpoints) != 1 {
		t.Fatalf("initial snapshot=%+v err=%v", first, err)
	}

	// Use a separate registry service to withdraw the endpoint. No process-local
	// notification from the writer can satisfy these readers.
	other := NewModuleRegistryService(repository.NewModuleRegistryRepository(db))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	start := func(ctx context.Context) <-chan error {
		done := make(chan error, 1)
		go func() {
			snapshot, err := svc.WatchRoutingSnapshot(ctx, first.Revision, 30*time.Second)
			if err == nil && (snapshot.Revision <= first.Revision || len(snapshot.Endpoints) != 0) {
				err = fmt.Errorf("withdrawal missing from %+v", snapshot)
			}
			done <- err
		}()
		return done
	}
	waitFor := func(n int) {
		t.Helper()
		for {
			svc.watch.mu.Lock()
			got := len(svc.watch.waiters)
			svc.watch.mu.Unlock()
			if got == n {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("registered %d watchers, want %d", got, n)
			case <-time.After(time.Millisecond):
			}
		}
	}
	short, stop := context.WithCancel(ctx)
	defer stop()
	leaving := start(short)
	waitFor(1)
	a, b := start(ctx), start(ctx)
	waitFor(3)
	stop()
	if err := <-leaving; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled watch: %v", err)
	}
	if err := other.Deregister("manager", "manager-a"); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []<-chan error{a, b} {
		if err := <-ch; err != nil {
			t.Error(err)
		}
	}
	waitFor(0)
}

func TestRoutingWatchStopsLastReadAndIsolatesNextGroup(t *testing.T) {
	var w routingWatch
	started := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	old := w.subscribe(1, func(ctx context.Context) (int64, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		<-release
		return 0, ctx.Err()
	})
	defer w.unsubscribe(old)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("missing periodic query")
	}
	w.unsubscribe(old)
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("last listener did not cancel query")
	}
	failure := errors.New("database unavailable")
	read := func(context.Context) (int64, error) { return 0, failure }
	a, b := w.subscribe(1, read), w.subscribe(1, read)
	defer w.unsubscribe(a)
	defer w.unsubscribe(b)
	close(release)
	for _, ch := range []chan error{a, b} {
		select {
		case err := <-ch:
			if !errors.Is(err, failure) {
				t.Fatalf("new group received %v", err)
			}
		case <-ctx.Done():
			t.Fatal("missing query error")
		}
	}
}
