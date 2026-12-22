package execution

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"
)

// RunClaimLoop polls once per process when idle. claim returns work already
// leased to the supplied slot, or nil with a distinct error when the poll failed. Only free slot
// IDs travel through the channel; the database remains the sole task queue.
func RunClaimLoop(ctx context.Context, workerID string, capacity int, interval time.Duration, canClaim func() bool, claim func(context.Context, string) (func(), error)) {
	var readiness *claimReadiness
	if os.Getenv("ADDP_WORKER_READINESS") == "1" {
		readiness = &claimReadiness{capacity: int32(capacity), staleAfter: max(15*time.Second, 3*interval)}
		reportCtx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); readiness.report(reportCtx, canClaim, claimMarker) }()
		defer func() { stop(); <-done }()
	}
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
				run, err := claim(ctx, id)
				if readiness != nil {
					readiness.observed(time.Now(), err == nil)
				}
				if run != nil {
					if readiness != nil {
						readiness.active.Add(1)
					}
					active.Add(1)
					go func() {
						defer active.Done()
						run()
						if readiness != nil {
							readiness.active.Add(-1)
						}
						free <- id
					}()
					continue
				}
			} else if readiness != nil {
				readiness.observed(time.Now(), false)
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
