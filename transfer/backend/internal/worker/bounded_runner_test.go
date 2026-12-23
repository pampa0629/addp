package worker

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/execution/executiontest"
	"github.com/addp/transfer/internal/repository"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestBoundedRunnerPollsOncePerIdleInterval(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatal(err)
	}

	const interval = 20 * time.Millisecond
	runner := &BoundedRunner{
		tasks: repository.NewTaskRepository(db), logger: slog.Default(),
		config: BoundedRunnerConfig{WorkerID: "idle", Concurrency: 10, ClaimInterval: interval, LeaseDuration: time.Minute},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var checks atomic.Int32
	start := time.Now()
	runner.Run(t.Context(), ctx, func() bool {
		if checks.Add(1) == 1 {
			return true
		}
		cancel()
		return false
	})
	if checks.Load() != 2 || time.Since(start) < interval || runner.ActiveCount() != 0 {
		t.Fatalf("idle worker checked registration %d times in %v, active=%d", checks.Load(), time.Since(start), runner.ActiveCount())
	}
}
