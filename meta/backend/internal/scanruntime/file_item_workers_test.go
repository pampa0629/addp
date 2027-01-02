package scanruntime

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/meta/internal/scanresource"
)

func TestScanFileItemsPreservesOrderAndBoundsConcurrency(t *testing.T) {
	items := make([]int, 12)
	for i := range items {
		items[i] = i
	}

	var active, maximum int32
	results, err := scanFileItems(context.Background(), items, 4, func(_ context.Context, item int) int {
		current := atomic.AddInt32(&active, 1)
		for {
			previous := atomic.LoadInt32(&maximum)
			if current <= previous || atomic.CompareAndSwapInt32(&maximum, previous, current) {
				break
			}
		}
		time.Sleep(time.Millisecond)
		atomic.AddInt32(&active, -1)
		return item * 2
	})

	if err != nil {
		t.Fatal(err)
	}
	if maximum > 4 {
		t.Fatalf("maximum concurrency = %d, want <= 4", maximum)
	}
	if len(results) != len(items) {
		t.Fatalf("result count = %d, want %d", len(results), len(items))
	}
	for i, result := range results {
		if result != items[i]*2 {
			t.Fatalf("result[%d] = %d, want %d", i, result, items[i]*2)
		}
	}
}

// The first two workers have crossed admission before cancellation. Both
// results must survive, even if the next checkpoint stops the dispatcher.
func TestStopFileWorkersDrainsOnlyAdmittedItems(t *testing.T) {
	var admitted atomic.Int32
	start := make(chan struct{})
	ctx := scanresource.WithScanCheckpoint(t.Context(), func(context.Context) error {
		if admitted.Load() >= 2 {
			return scanresource.ErrScanCancellationRequested
		}
		return nil
	})
	results, err := scanFileItems(ctx, []int{1, 2, 3, 4, 5}, 2, func(ctx context.Context, n int) int {
		if admitted.Add(1) == 2 {
			close(start)
		}
		select {
		case <-start:
		case <-time.After(3 * time.Second):
			t.Error("second worker did not start")
		}
		if ctx.Err() != nil {
			t.Error("interrupted an admitted transaction")
		}
		return n
	})
	if !errors.Is(err, scanresource.ErrScanCancellationRequested) || admitted.Load() != 2 || !slices.Equal(results, []int{1, 2, 0, 0, 0}) {
		t.Fatalf("results %v, err %v", results, err)
	}
}
