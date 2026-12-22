package repository

import (
	"errors"
	"io"
	"testing"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/common/infra/database/databasetest"
	"github.com/addp/transfer/internal/models"
)

// Unlike a read-only plan, bounded Transfer may already have written to its
// target. An ambiguous recovery commit must never make it claimable again.
func TestTransferRecoveryNeverReplaysBoundedWrite(t *testing.T) {
	ctx := t.Context()
	db := newTaskRepositoryTestDB(t)
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	repo := NewTaskRepository(db)
	task := createTaskRepositoryTestTask(t, db, 7, "response-loss")
	item := claimTestExecution(task, "transfer-response-loss")
	item.ExecutionBoundary = execution.ExecutionBoundaryBounded
	if _, _, err := repo.ClaimExecution(ctx, task.ID, task.TenantID, &item, ""); err != nil {
		t.Fatal(err)
	}
	claimed, lease, err := repo.ClaimNextBoundedExecution(ctx, "first", time.Minute, &BoundedCursor{}, allowFixtureClaim)
	if err != nil || claimed == nil || lease == nil || lease.ExecutionID != item.ExecutionID {
		t.Fatalf("claim: %v", err)
	}
	if err := db.Model(&item).Update("lease_expires_at", time.Now().UTC().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	for _, durable := range []bool{false, true} {
		faulty := NewTaskRepository(databasetest.LoseCommitReply(t, db, 1, durable))
		if count, err := faulty.FailExpiredBoundedExecutions(ctx, 10); !errors.Is(err, io.ErrUnexpectedEOF) || count != 0 {
			t.Fatalf("unconfirmed recovery count=%d: %v", count, err)
		}
		var row execution.TaskExecution
		var owner models.TransferTask
		if err := db.First(&row, item.ID).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.First(&owner, task.ID).Error; err != nil {
			t.Fatal(err)
		}
		if row.Attempt != 1 || row.ExecutionID != item.ExecutionID || owner.LastExecutionStatus == nil || *owner.LastExecutionStatus != row.Status {
			t.Fatal("execution and task summary disagree")
		}
		var failures int64
		if err := db.Model(&execution.Event{}).Where("execution_id=? AND attempt=? AND kind=?", item.ExecutionID, lease.Attempt, "failed").Count(&failures).Error; err != nil {
			t.Fatal(err)
		}
		if (durable && failures != 1) || (!durable && failures != 0) {
			t.Fatalf("durable=%t, failed events=%d", durable, failures)
		}
		if durable {
			if row.Status != "failed" || row.ErrorDetails["code"] != "transfer.execution.lease_expired_recovery_required" || owner.Status != models.TaskStatusIdle || row.LeaseToken != nil {
				t.Fatal("unsafe attempt must close for manual review")
			}
		} else if row.Status != "running" || owner.Status != models.TaskStatusRunning || row.LeaseToken == nil || *row.LeaseToken != lease.Token {
			t.Fatal("failed recovery changed the expired attempt")
		}
		if next, fence, err := repo.ClaimNextBoundedExecution(ctx, "second", time.Minute, &BoundedCursor{}, allowFixtureClaim); err != nil || next != nil || fence != nil {
			t.Fatalf("ambiguous write was offered again: %v", err)
		}
	}
	if count, err := repo.FailExpiredBoundedExecutions(ctx, 10); err != nil || count != 0 {
		t.Fatalf("duplicate recovery count=%d err=%v", count, err)
	}
}
