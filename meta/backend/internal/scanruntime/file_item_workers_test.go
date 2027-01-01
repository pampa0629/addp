package scanruntime

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestScanFileItemsPreservesOrderAndBoundsConcurrency(t *testing.T) {
	items := make([]int, 12)
	for i := range items {
		items[i] = i
	}

	var active, maximum int32
	results := scanFileItems(context.Background(), items, 4, func(_ context.Context, item int) int {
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
