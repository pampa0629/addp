package execution

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// RunClaimLoop polls once per process when idle. claim returns work already
// leased to the supplied slot, or nil when empty or on error. Only free slot
// IDs travel through the channel; the database remains the sole task queue.
func RunClaimLoop(ctx context.Context, workerID string, capacity int, interval time.Duration, canClaim func() bool, claim func(context.Context, string) func()) {
	free := make(chan string, capacity)
	for slot := 1; slot <= capacity; slot++ {
		free <- fmt.Sprintf("%s-%d", workerID, slot)
	}
	var active sync.WaitGroup
	defer active.Wait()
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-free:
			if ctx.Err() != nil {
				return
			}
			if canClaim != nil && canClaim() {
				if run := claim(ctx, id); run != nil {
					active.Add(1)
					go func() {
						defer active.Done()
						run()
						free <- id
					}()
					continue
				}
			}
			free <- id
			select {
			case <-ctx.Done():
				return
			case <-time.After(interval):
			}
		}
	}
}
