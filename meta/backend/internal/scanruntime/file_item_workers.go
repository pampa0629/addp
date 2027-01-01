package scanruntime

import (
	"context"
	"sync"
)

// Git content reads are remote I/O. Keep their concurrency bounded so the
// provider and Meta database are not overwhelmed, while native file engines
// retain their existing serial behavior.
const scanFileItemConcurrency = 4

type fileItemWorkResult[T any] struct {
	index int
	value T
}

func scanFileItems[T any, R any](ctx context.Context, items []T, workers int, scan func(context.Context, T) R) []R {
	if len(items) == 0 {
		return nil
	}
	if workers < 1 {
		workers = 1
	}
	if workers > len(items) {
		workers = len(items)
	}
	results := make([]R, len(items))
	jobs := make(chan fileItemWorkResult[T])
	var group sync.WaitGroup
	group.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer group.Done()
			for job := range jobs {
				if ctx.Err() != nil {
					return
				}
				results[job.index] = scan(ctx, job.value)
			}
		}()
	}
	for index, item := range items {
		select {
		case jobs <- fileItemWorkResult[T]{index: index, value: item}:
		case <-ctx.Done():
			break
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(jobs)
	group.Wait()
	return results
}
