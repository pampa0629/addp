package scanruntime

import (
	"context"
	"sync"

	"github.com/addp/meta/internal/scanresource"
)

// Only residual single items from an already normalized inventory may overlap.
// Keep the NFS ceiling separate from Git's pinned blob reads.
const nfsDirectoryWorkers = 2
const scanFileItemConcurrency = 4

type fileItemWorkResult[T any] struct {
	index int
	value T
}

func scanFileItems[T any, R any](ctx context.Context, items []T, workers int, scan func(context.Context, T) R) ([]R, error) {
	if len(items) == 0 {
		return nil, nil
	}
	if workers < 1 {
		workers = 1
	}
	if workers > len(items) {
		workers = len(items)
	}
	results := make([]R, len(items))
	// Stop admitting work without interrupting a transaction already in flight.
	dispatch, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	jobs := make(chan fileItemWorkResult[T])
	var group sync.WaitGroup
	group.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer group.Done()
			for job := range jobs {
				if dispatch.Err() != nil {
					return
				}
				if err := scanresource.CheckScanContinuation(ctx); err != nil {
					stop(err)
					return
				}
				results[job.index] = scan(ctx, job.value)
			}
		}()
	}
	for index, item := range items {
		select {
		case jobs <- fileItemWorkResult[T]{index: index, value: item}:
		case <-dispatch.Done():
			break
		}
		if dispatch.Err() != nil {
			break
		}
	}
	close(jobs)
	group.Wait()
	return results, context.Cause(dispatch)
}
