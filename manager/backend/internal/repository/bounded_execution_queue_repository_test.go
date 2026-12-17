package repository

import (
	"context"
	"strconv"
	"testing"
	"time"

	commonExecution "github.com/addp/common/execution"
	"github.com/addp/manager/internal/models"
)

func TestManagerBoundedTaskTypesHaveSingleOwnershipDefinition(t *testing.T) {
	taskTypes := ManagerBoundedTaskTypes()
	if len(taskTypes) != len(managerExecutionOwnerships) {
		t.Fatalf("Manager bounded task type count = %d, ownership count = %d", len(taskTypes), len(managerExecutionOwnerships))
	}
	seen := make(map[string]struct{}, len(taskTypes))
	for _, taskType := range taskTypes {
		if _, duplicate := seen[taskType]; duplicate {
			t.Fatalf("duplicate Manager bounded task type %q", taskType)
		}
		seen[taskType] = struct{}{}
		if _, ok := managerExecutionOwnerships[taskType]; !ok {
			t.Fatalf("Manager bounded task type %q has no ownership definition", taskType)
		}
	}
}

func TestManagerBoundedQueueClaimsAdHocEmbeddingWithoutTaskOwner(t *testing.T) {
	db := newTileCacheExecutionRepositoryTestDB(t)
	queue := NewBoundedExecutionQueueRepository(db)
	now := time.Now().UTC()
	execution := &commonExecution.TaskExecution{
		TenantID: 7, ExecutionID: "manager-ad-hoc-embedding", Module: commonExecution.ModuleManager,
		TaskType: commonExecution.TaskTypeEmbedding, Source: commonExecution.ModuleManager,
		ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
		Status:            commonExecution.ExecutionStatusPending,
		TriggerType:       commonExecution.TriggerTypeManual,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if err := db.Create(execution).Error; err != nil {
		t.Fatalf("create ad-hoc embedding execution: %v", err)
	}
	claimed, lease, err := queue.ClaimNext(context.Background(), []string{commonExecution.TaskTypeEmbedding}, "manager-repository-test", now, time.Minute)
	if err != nil || claimed == nil || lease == nil {
		t.Fatalf("claim ad-hoc embedding = %#v/%#v, error = %v", claimed, lease, err)
	}
	if claimed.ExecutionID != execution.ExecutionID || claimed.Status != commonExecution.ExecutionStatusRunning {
		t.Fatalf("claimed ad-hoc embedding = %#v", claimed)
	}
}

func TestManagerBoundedFailureConvergesAfterOwnerTaskWasDeleted(t *testing.T) {
	db := newTileCacheExecutionRepositoryTestDB(t)
	taskRepo := NewTileCacheRepository(db)
	queue := NewBoundedExecutionQueueRepository(db)
	task := createTileCacheExecutionRepositoryTestTask(t, db, 7)
	now := time.Now().UTC()
	execution := newTileCacheRepositoryTestExecution("manager-owner-deleted", int(task.TenantID), now)
	if _, err := taskRepo.ClaimExecution(context.Background(), task.ID, task.TenantID, execution, false); err != nil {
		t.Fatalf("enqueue execution: %v", err)
	}
	claimed, lease, err := queue.ClaimNext(
		context.Background(), []string{commonExecution.TaskTypeVectorTileCacheGeneration},
		"manager-repository-test", now, time.Minute,
	)
	if err != nil || claimed == nil || lease == nil {
		t.Fatalf("claim execution = %#v/%#v, error = %v", claimed, lease, err)
	}
	if err := db.Unscoped().Delete(&models.TileCacheTask{}, task.ID).Error; err != nil {
		t.Fatalf("delete owner task: %v", err)
	}
	if err := queue.FailClaimed(context.Background(), claimed, *lease, "manager.execution.dispatch_failed", "task deleted", now.Add(time.Second)); err != nil {
		t.Fatalf("fail claimed execution after owner deletion: %v", err)
	}
	var stored commonExecution.TaskExecution
	if err := db.Where("execution_id = ?", execution.ExecutionID).First(&stored).Error; err != nil {
		t.Fatalf("load failed execution: %v", err)
	}
	if stored.Status != commonExecution.ExecutionStatusFailed || stored.ErrorDetails["code"] != "manager.execution.dispatch_failed" {
		t.Fatalf("failed execution = %#v", stored)
	}
}

func TestManagerBoundedPendingExecutionFailsWhenOwnerTaskWasDeleted(t *testing.T) {
	db := newTileCacheExecutionRepositoryTestDB(t)
	taskRepo := NewTileCacheRepository(db)
	queue := NewBoundedExecutionQueueRepository(db)
	task := createTileCacheExecutionRepositoryTestTask(t, db, 7)
	now := time.Now().UTC()
	execution := newTileCacheRepositoryTestExecution("manager-pending-owner-deleted", int(task.TenantID), now)
	if _, err := taskRepo.ClaimExecution(context.Background(), task.ID, task.TenantID, execution, false); err != nil {
		t.Fatalf("enqueue execution: %v", err)
	}
	if err := db.Unscoped().Delete(&models.TileCacheTask{}, task.ID).Error; err != nil {
		t.Fatalf("delete owner task: %v", err)
	}
	claimed, lease, err := queue.ClaimNext(
		context.Background(), []string{commonExecution.TaskTypeVectorTileCacheGeneration},
		"manager-repository-test", now, time.Minute,
	)
	if err != nil || claimed != nil || lease != nil {
		t.Fatalf("claim orphaned execution = %#v/%#v, error = %v", claimed, lease, err)
	}
	var stored commonExecution.TaskExecution
	if err := db.Where("execution_id = ?", execution.ExecutionID).First(&stored).Error; err != nil {
		t.Fatalf("load failed execution: %v", err)
	}
	if stored.Status != commonExecution.ExecutionStatusFailed || stored.ErrorDetails["code"] != managerOwnerUnavailableCode {
		t.Fatalf("failed orphaned execution = %#v", stored)
	}
}

func TestManagerClaimPreservesLargeGeneratedTaskID(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("requires 64-bit task IDs")
	}
	db := newTileCacheExecutionRepositoryTestDB(t)
	low := createTileCacheExecutionRepositoryTestTask(t, db, 7)
	// The next generated ID shares the low 32 bits of the first task
	// and cannot round-trip through float64.
	const high = int64(1 << 53)
	if err := db.Exec("UPDATE manager.sqlite_sequence SET seq=? WHERE name='task_definitions'", high).Error; err != nil {
		t.Fatal(err)
	}
	task := createTileCacheExecutionRepositoryTestTask(t, db, 7)
	if int64(task.ID) != high+1 || low.ID != 1 {
		t.Fatalf("unexpected generated IDs %d and %d", low.ID, task.ID)
	}
	now := time.Now().UTC()
	item := newTileCacheRepositoryTestExecution("manager-wide-owner", 7, now)
	if _, err := NewTileCacheRepository(db).ClaimExecution(t.Context(), task.ID, task.TenantID, item, false); err != nil {
		t.Fatal(err)
	}
	claimed, lease, err := NewBoundedExecutionQueueRepository(db).ClaimNext(t.Context(), []string{commonExecution.TaskTypeVectorTileCacheGeneration}, "wide-owner", now, time.Minute)
	if err != nil || claimed == nil || lease == nil || lease.ExecutionID != item.ExecutionID || claimed.SourceTaskID == nil || *claimed.SourceTaskID != strconv.FormatUint(uint64(task.ID), 10) {
		t.Fatalf("large task %d not claimed by exact identity: %v", task.ID, err)
	}
	var owner, other models.TileCacheTask
	if err := db.First(&owner, task.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&other, low.ID).Error; err != nil {
		t.Fatal(err)
	}
	if owner.LastExecutionID == nil || *owner.LastExecutionID != item.ExecutionID || owner.LastExecutionStatus == nil || *owner.LastExecutionStatus != commonExecution.ExecutionStatusRunning || other.LastExecutionID != nil || other.LastExecutionStatus != nil {
		t.Fatal("claim changed the wrong task summary")
	}
}
