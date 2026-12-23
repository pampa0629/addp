package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	commonAPI "github.com/addp/common/api"
	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/common/infra/database/databasetest"
	commonModels "github.com/addp/common/models"
	"github.com/addp/transfer/internal/models"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestGetStatisticsUsesSyncExecutionsAndStringSourceTaskID(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	repo := NewTaskRepository(db)

	taskA := createTaskRepositoryTestTask(t, db, 7, "task-a")
	taskB := createTaskRepositoryTestTask(t, db, 7, "task-b")
	createTaskRepositoryTestTask(t, db, 7, "task-c")

	createTaskRepositoryTestExecution(t, db, taskA, commonExecution.TaskTypeSync, commonExecution.ExecutionStatusSuccess, time.Now().Add(-time.Hour))
	createTaskRepositoryTestExecution(t, db, taskA, "transfer", commonExecution.ExecutionStatusFailed, time.Now())
	createTaskRepositoryTestExecution(t, db, taskB, commonExecution.TaskTypeSync, commonExecution.ExecutionStatusRunning, time.Now())

	stats, err := repo.GetStatistics(7)
	if err != nil {
		t.Fatalf("GetStatistics failed: %v", err)
	}

	if stats.NotExecutedTasks != 1 {
		t.Fatalf("NotExecutedTasks = %d, want 1", stats.NotExecutedTasks)
	}
	if stats.LastSuccessTasks != 1 {
		t.Fatalf("LastSuccessTasks = %d, want 1", stats.LastSuccessTasks)
	}
	if stats.LastRunningTasks != 1 {
		t.Fatalf("LastRunningTasks = %d, want 1", stats.LastRunningTasks)
	}
	if stats.LastFailedTasks != 0 {
		t.Fatalf("LastFailedTasks = %d, want 0", stats.LastFailedTasks)
	}
	if stats.TotalExecutions != 2 {
		t.Fatalf("TotalExecutions = %d, want 2", stats.TotalExecutions)
	}
}

func TestClaimDueScheduledTaskAdvancesNextRunAt(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	repo := NewTaskRepository(db)

	dueAt := time.Now().Add(-time.Minute)
	nextRunAt := time.Now().Add(time.Hour)
	task := createTaskRepositoryTestTask(t, db, 7, "scheduled-task")
	if err := repo.UpdateFields(task.ID, map[string]interface{}{
		"schedule":    "0 */5 * * * *",
		"enabled":     true,
		"next_run_at": dueAt,
	}); err != nil {
		t.Fatalf("update task: %v", err)
	}

	ids, err := repo.ListDueSchedules(context.Background(), time.Now(), nil, 100)
	if err != nil {
		t.Fatalf("ListDueSchedules() error = %v", err)
	}
	if len(ids) != 1 || ids[0].ID != task.ID {
		t.Fatalf("due ids = %#v, want [%d]", ids, task.ID)
	}

	task.Schedule = "0 */5 * * * *"
	task.NextRunAt = &dueAt
	task.Enabled = true
	authorizeScheduledRepositoryTask(t, db, &task)
	execution := claimTestExecution(task, "scheduled-claim")
	execution.TriggerType = commonExecution.TriggerTypeScheduled
	claimed, _, err := repo.ClaimDueScheduledExecution(context.Background(), &task, *task.AuthorizationVersion, time.Now(), &nextRunAt, &execution, "")
	if err != nil {
		t.Fatalf("ClaimDueScheduledTask() error = %v", err)
	}
	if claimed == nil || claimed.ID != task.ID {
		t.Fatalf("claimed = %#v, want task %d", claimed, task.ID)
	}

	refreshed, err := repo.GetByID(task.ID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if refreshed.NextRunAt == nil || !refreshed.NextRunAt.After(dueAt) {
		t.Fatalf("next_run_at = %#v, want after %s", refreshed.NextRunAt, dueAt)
	}
}

func TestBoundedExecutionClaimUsesDatabaseLeaseAndRecoveryFailsClosed(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	repo := NewTaskRepository(db)
	task := createTaskRepositoryTestTask(t, db, 7, "bounded-lease")
	execution := claimTestExecution(task, "bounded-lease-execution")
	execution.ExecutionBoundary = commonExecution.ExecutionBoundaryBounded
	if _, _, err := repo.ClaimExecution(context.Background(), task.ID, task.TenantID, &execution, ""); err != nil {
		t.Fatalf("create pending execution: %v", err)
	}

	claimed, lease, err := repo.ClaimNextBoundedExecution(context.Background(), "transfer-bounded-worker-1", time.Minute, &BoundedCursor{}, allowFixtureClaim)
	if err != nil || claimed == nil || lease == nil {
		t.Fatalf("ClaimNextBoundedExecution = %#v %#v, %v", claimed, lease, err)
	}
	if claimed.Status != commonExecution.ExecutionStatusRunning || lease.Token == "" || lease.Attempt != 1 {
		t.Fatalf("claim = %#v lease = %#v", claimed, lease)
	}

	if err := db.Model(&execution).Update("lease_expires_at", time.Now().UTC().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	count, err := repo.FailExpiredBoundedExecutions(context.Background(), 10)
	if err != nil || count != 1 {
		t.Fatalf("FailExpiredBoundedExecutions count=%d error=%v", count, err)
	}
	var stored commonExecution.TaskExecution
	if err := db.First(&stored, execution.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != commonExecution.ExecutionStatusFailed || stored.ErrorDetails["code"] != "transfer.execution.lease_expired_recovery_required" {
		t.Fatalf("recovered execution = %#v", stored)
	}
	var storedTask models.TransferTask
	if err := db.First(&storedTask, task.ID).Error; err != nil {
		t.Fatal(err)
	}
	if storedTask.Status != models.TaskStatusIdle || storedTask.LastExecutionStatus == nil || *storedTask.LastExecutionStatus != commonExecution.ExecutionStatusFailed {
		t.Fatalf("recovered task = %#v", storedTask)
	}
}

func TestTransferRecoverySkipsBusyPreparationWithinSharedBudget(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	repo := NewTaskRepository(db)
	now := time.Now().UTC()
	rows := make([]commonExecution.TaskExecution, 4)
	for i := range rows {
		rows[i] = commonExecution.TaskExecution{
			ExecutionID: uuid.NewString(), TenantID: 7, Module: commonExecution.ModuleTransfer,
			TaskType: commonExecution.TaskTypeSync, Source: commonExecution.ModuleManager,
			Status: commonExecution.ExecutionStatusPending, ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
			ExecutionConfig: commonModels.JSONMap{"filegdb_source": map[string]any{}},
			TriggerType:     commonExecution.TriggerTypeManual, CreatedAt: now.Add(-3 * time.Minute),
		}
	}
	task := createTaskRepositoryTestTask(t, db, 7, "abandoned object import")
	rows[1].Source, rows[1].SourceTaskID = commonExecution.ModuleTransfer, commonExecution.NewSourceTaskIDFromUint(task.ID)
	rows[1].ExecutionConfig = commonModels.JSONMap{"object_source": map[string]any{}}
	if err := db.Model(&task).Updates(map[string]any{"last_execution_id": rows[1].ExecutionID, "last_execution_status": "pending"}).Error; err != nil {
		t.Fatal(err)
	}
	token, worker, expires := uuid.NewString(), "worker", now.Add(-time.Second)
	rows[3].Status, rows[3].StartedAt, rows[3].Attempt = commonExecution.ExecutionStatusRunning, &rows[3].CreatedAt, 1
	rows[3].LeaseToken, rows[3].LeaseOwner, rows[3].LeaseExpiresAt = &token, &worker, &expires
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	databasetest.SimulateOceanBaseLocks(t, db, rows[0].ID)
	if n, err := repo.FailExpiredBoundedExecutions(t.Context(), 2); err != nil || n != 2 {
		t.Fatalf("recovered=%d: %v", n, err)
	}
	if err := db.First(&task, task.ID).Error; err != nil || task.Status != models.TaskStatusIdle ||
		task.LastExecutionStatus == nil || *task.LastExecutionStatus != commonExecution.ExecutionStatusFailed {
		t.Fatalf("object task summary did not follow its failed preparation: %v", err)
	}
	for i, want := range []string{"pending", "failed", "pending", "failed"} {
		var got commonExecution.TaskExecution
		if err := db.First(&got, rows[i].ID).Error; err != nil || got.Status != want || got.Attempt != rows[i].Attempt {
			t.Fatalf("row %d status=%s attempt=%d: %v", i, got.Status, got.Attempt, err)
		}
	}
}

func TestBoundedClaimWaitsForFileGDBSourceAuthorization(t *testing.T) {
	testBoundedClaimWaitsForFileGDBSourceAuthorization(t, newTaskRepositoryTestDB(t))
}

func testBoundedClaimWaitsForFileGDBSourceAuthorization(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx := context.Background()
	exportID, ordinaryID, abandonedID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	ids := []string{exportID, ordinaryID, abandonedID}
	repo := NewTaskRepository(db.Where("execution_id IN ?", ids))
	t.Cleanup(func() {
		if err := db.Where("execution_id IN ?", ids).Delete(&commonExecution.TaskExecution{}).Error; err != nil {
			t.Error(err)
		}
	})
	now := time.Now().UTC()
	principal, membership, version, actor := int64(11), int64(12), int64(3), 11
	target := plugin.TabularItemPath(5, "schema", "business", "roads")
	binding, err := authorizationfacts.NativeCandidateBinding(target)
	if err != nil {
		t.Fatal(err)
	}
	export := commonExecution.TaskExecution{
		ExecutionID: exportID, TenantID: 7, Module: commonExecution.ModuleTransfer,
		TaskType: commonExecution.TaskTypeSync, Source: "manager", Status: commonExecution.ExecutionStatusPending,
		ExecutionBoundary: commonExecution.ExecutionBoundaryBounded, TriggerType: commonExecution.TriggerTypeManual,
		MaxAttempts: 1,
		ExecutionConfig: commonModels.JSONMap{
			"runtime": map[string]any{"boundary": "bounded"}, "load": map[string]any{"mode": "snapshot"},
			"filegdb_source": commonExecution.FileGDBExportSource{EngineVersion: "1", Binding: binding},
			"source":         map[string]any{"locator": "addp://engine/5/path/business/roads?type=table", "data_type": "table", "representation": "native"},
			"target": map[string]any{"parent_locator": "addp-infra://object/manager/tenant_7/export/manager/session?type=prefix", "name": "roads.gdb.zip",
				"data_type": "table", "representation": "encoded", "format": "filegdb"},
		},
		Metadata:    commonModels.JSONMap{models.ExportProtectionMetadataKey: &models.ExportProtectionReceipt{}},
		TriggeredBy: &actor, ActorPrincipalID: &principal, ActorTenantMembershipID: &membership, IssuedAuthorizationVersion: &version,
		CreatedAt: now.Add(-time.Minute),
	}
	ordinary := export
	ordinary.ExecutionID, ordinary.CreatedAt = ordinaryID, now
	ordinary.ExecutionConfig = commonModels.JSONMap{"source": map[string]any{"data_type": "table"}}
	abandoned := export
	abandoned.ExecutionID, abandoned.CreatedAt = abandonedID, now.Add(-3*time.Minute)
	for _, item := range []*commonExecution.TaskExecution{&export, &ordinary, &abandoned} {
		if err := commonExecution.CreatePending(ctx, db, item); err != nil {
			t.Fatal(err)
		}
	}
	claim := func(want string) {
		t.Helper()
		row, lease, err := repo.ClaimNextBoundedExecution(ctx, "transfer-bounded-worker-1", time.Minute, &BoundedCursor{}, allowFixtureClaim)
		if err != nil {
			t.Fatal(err)
		}
		if want == "" {
			if row != nil || lease != nil {
				t.Fatal("worker claimed an incomplete FileGDB authorization")
			}
			return
		}
		if row == nil || lease == nil || row.ExecutionID != want || lease.Attempt != 1 {
			t.Fatalf("claim = %#v, lease = %#v, want %s on first attempt", row, lease, want)
		}
	}
	claim(ordinary.ExecutionID)
	claim("")
	if count, err := repo.FailExpiredBoundedExecutions(ctx, 10); err != nil || count != 1 {
		t.Fatalf("recovered %d executions, want only the abandoned FileGDB preparation: %v", count, err)
	}
	var rejected commonExecution.TaskExecution
	if err := db.First(&rejected, abandoned.ID).Error; err != nil {
		t.Fatal(err)
	}
	if rejected.Status != commonExecution.ExecutionStatusFailed || rejected.Attempt != 0 || rejected.StartedAt != nil ||
		rejected.ErrorDetails["code"] != "transfer.execution.source_authorization_required" {
		t.Fatalf("abandoned FileGDB preparation = %#v", rejected)
	}
	raw, err := json.Marshal(export.ExecutionConfig)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := commonExecution.NewFileGDBExportReadScope(raw)
	if err != nil {
		t.Fatal(err)
	}
	issued := commonClient.IssuedFileGDBExportAuthorization{ID: "17", TenantID: "7", Audience: commonExecution.AudienceTransfer,
		ExecutionID: exportID, ExpiresAt: now.Add(time.Hour).Truncate(time.Microsecond), SourceReadScope: *scope}
	changed := issued
	changed.SourceReadScope.FileGDBSource.EngineVersion = "2"
	if err := repo.BindFileGDBExportAuthorization(ctx, 7, exportID, &changed); !errors.Is(err, commonAPI.ErrForbidden) {
		t.Fatalf("modified source authorization admitted: %v", err)
	}
	claim("")
	for range 2 {
		if err := repo.BindFileGDBExportAuthorization(ctx, 7, exportID, &issued); err != nil {
			t.Fatal(err)
		}
	}
	claim(export.ExecutionID)
}

func TestTargetOverrideExecutionExpiredLeaseFailsClosed(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	repo := NewTaskRepository(db)
	task := createTaskRepositoryTestTask(t, db, 7, "target-override-lease")
	config := targetOverrideTaskRepositoryConfig()
	if err := db.Model(&task).Update("config", config).Error; err != nil {
		t.Fatal(err)
	}
	execution := claimTestExecution(task, "target-override-execution")
	execution.ExecutionBoundary = commonExecution.ExecutionBoundaryBounded
	execution.ExecutionConfig = config
	principalID, membershipID, version := int64(11), int64(12), int64(3)
	execution.ActorPrincipalID = &principalID
	execution.ActorTenantMembershipID = &membershipID
	execution.IssuedAuthorizationVersion = &version
	if _, _, err := repo.ClaimExecution(context.Background(), task.ID, task.TenantID, &execution, ""); err != nil {
		t.Fatalf("create pending execution: %v", err)
	}

	claimed, lease, err := repo.ClaimNextBoundedExecution(context.Background(), "transfer-bounded-worker-1", time.Minute, &BoundedCursor{}, allowFixtureClaim)
	if err != nil || claimed == nil || lease == nil || lease.Attempt != 1 {
		t.Fatalf("first claim execution=%#v lease=%#v error=%v", claimed, lease, err)
	}
	authorizationID := int64(91)
	if err := repo.AttachBoundedExecutionAuthorization(context.Background(), *lease, map[string]interface{}{
		"execution_authorization_id": &authorizationID,
		"actor_principal_id":         &principalID, "actor_tenant_membership_id": &membershipID, "issued_authorization_version": &version,
		"authorization_expires_at": time.Now().UTC().Add(time.Hour),
	}); err != nil {
		t.Fatalf("attach attempt authorization: %v", err)
	}

	if err := db.Model(&execution).Update("lease_expires_at", time.Now().UTC().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	count, err := repo.FailExpiredBoundedExecutions(context.Background(), 10)
	if err != nil || count != 1 {
		t.Fatalf("FailExpiredBoundedExecutions count=%d error=%v", count, err)
	}
	var failed commonExecution.TaskExecution
	if err := db.First(&failed, execution.ID).Error; err != nil {
		t.Fatal(err)
	}
	if failed.Status != commonExecution.ExecutionStatusFailed || failed.Attempt != 1 ||
		failed.ActorPrincipalID == nil || *failed.ActorPrincipalID != principalID {
		t.Fatalf("failed execution = %#v", failed)
	}
	claimedAgain, leaseAgain, err := repo.ClaimNextBoundedExecution(context.Background(), "transfer-bounded-worker-2", time.Minute, &BoundedCursor{}, allowFixtureClaim)
	if err != nil || claimedAgain != nil || leaseAgain != nil {
		t.Fatalf("second claim execution=%#v lease=%#v error=%v", claimedAgain, leaseAgain, err)
	}
}

func TestClaimExecutionAtomicallyRejectsSecondActiveExecution(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	repo := NewTaskRepository(db)
	task := createTaskRepositoryTestTask(t, db, 7, "atomic-claim")
	first := claimTestExecution(task, "claim-first")
	if _, _, err := repo.ClaimExecution(context.Background(), task.ID, task.TenantID, &first, ""); err != nil {
		t.Fatalf("first ClaimExecution failed: %v", err)
	}
	second := claimTestExecution(task, "claim-second")
	if _, _, err := repo.ClaimExecution(context.Background(), task.ID, task.TenantID, &second, ""); err != ErrTaskAlreadyRunning {
		t.Fatalf("second ClaimExecution error = %v, want ErrTaskAlreadyRunning", err)
	}
	var count int64
	if err := db.Model(&commonExecution.TaskExecution{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("execution count = %d, want 1", count)
	}
}

func TestSyncStateCommitUsesStateVersionAndFencingToken(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	taskRepo := NewTaskRepository(db)
	task := createTaskRepositoryTestTask(t, db, 7, "watermark-state")
	execution := claimTestExecution(task, "watermark-claim")
	_, state, err := taskRepo.ClaimExecution(context.Background(), task.ID, task.TenantID, &execution, "addp://engine/1/path/public/orders?type=table")
	if err != nil {
		t.Fatalf("ClaimExecution failed: %v", err)
	}
	if state == nil || state.FencingToken != 1 {
		t.Fatalf("state = %#v, want fencing token 1", state)
	}
	stateRepo := NewSyncStateRepository(db)
	position := models.JSONMap{"type": "watermark", "version": "v1", "cursor": map[string]interface{}{"values": []string{"2026-07-12T00:00:00Z", "10"}}}
	if err := stateRepo.CommitPosition(context.Background(), state.ID, 0, 1, position, execution.ExecutionID); err != nil {
		t.Fatalf("CommitPosition failed: %v", err)
	}
	committedState, err := stateRepo.GetByID(context.Background(), state.ID)
	if err != nil || committedState.PositionCommittedAt == nil {
		t.Fatalf("committed state position time = %#v, error = %v", committedState, err)
	}
	if err := stateRepo.CommitPosition(context.Background(), state.ID, 0, 1, position, execution.ExecutionID); err != ErrSyncStateFenced {
		t.Fatalf("stale CommitPosition error = %v, want ErrSyncStateFenced", err)
	}
}

func TestFinalizeContinuousStopCancelsExecutionAfterLeaseExpiry(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	repo := NewTaskRepository(db)
	task := createTaskRepositoryTestTask(t, db, 7, "expired-stop")
	execution := claimTestExecution(task, "expired-stop-execution")
	execution.ExecutionBoundary = commonExecution.ExecutionBoundaryContinuous
	execution.Attempt = 1
	execution.Status = commonExecution.ExecutionStatusRunning
	if err := db.Create(&execution).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&task).Updates(map[string]interface{}{
		"config": models.JSONMap{"runtime": map[string]interface{}{"boundary": "continuous"}},
		"status": models.TaskStatusRunning, "desired_state": models.TaskDesiredStateStopped,
		"last_execution_id": execution.ExecutionID, "last_execution_status": commonExecution.ExecutionStatusRunning,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.RuntimeLease{
		TaskID: task.ID, ExecutionID: execution.ExecutionID, OwnerInstanceID: "expired-worker",
		LeaseUntil: time.Now().Add(-time.Minute), HeartbeatAt: time.Now().Add(-time.Minute), FencingToken: 1, ClaimedAt: time.Now().Add(-2 * time.Minute),
	}).Error; err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	if err := repo.FinalizeContinuousStop(context.Background(), task.ID, task.TenantID, "stopped", now); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&task, task.ID).Error; err != nil {
		t.Fatal(err)
	}
	if task.Status != models.TaskStatusIdle || task.LastExecutionStatus == nil || *task.LastExecutionStatus != commonExecution.ExecutionStatusCancelled {
		t.Fatalf("finalized task=%#v", task)
	}
	if err := db.Where("execution_id = ?", execution.ExecutionID).First(&execution).Error; err != nil {
		t.Fatal(err)
	}
	if execution.Status != commonExecution.ExecutionStatusCancelled || execution.CompletedAt == nil || execution.Metadata["stop_reason"] != "stopped" {
		t.Fatalf("finalized execution=%#v", execution)
	}
}

func TestInitialMetadataScanClaimIsFencedAndRetryable(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	task := createTaskRepositoryTestTask(t, db, 7, "continuous-meta-scan")
	if err := db.Model(&task).Updates(map[string]interface{}{
		"config": models.JSONMap{
			"runtime": map[string]interface{}{"boundary": "continuous"},
			"load":    map[string]interface{}{"mode": "incremental"},
		},
		"auto_scan_metadata": true,
		"desired_state":      models.TaskDesiredStateRunning,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&task, task.ID).Error; err != nil {
		t.Fatal(err)
	}
	execution := claimTestExecution(task, "continuous-meta-scan-execution")
	execution.Status = commonExecution.ExecutionStatusRunning
	if err := db.Create(&execution).Error; err != nil {
		t.Fatal(err)
	}
	repo := NewRuntimeLeaseRepository(db, testContinuousRecoveryPolicy())
	now := time.Now()
	lease := models.RuntimeLease{
		TaskID: task.ID, ExecutionID: execution.ExecutionID, OwnerInstanceID: "worker-a",
		LeaseUntil: now.Add(time.Minute), HeartbeatAt: now, FencingToken: 1, ClaimedAt: now,
	}
	if err := db.Create(&lease).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&task, task.ID).Error; err != nil {
		t.Fatal(err)
	}
	claim := &RuntimeLeaseClaim{Task: task, Execution: execution, Lease: lease}

	claimed, owned, err := repo.ClaimInitialMetadataScan(context.Background(), *claim, "addp://engine/20/path/public/target?type=table", now, 2*time.Minute)
	if err != nil || !owned || claimed.InitialMetadataScanClaimToken == "" || claimed.InitialMetadataScanAttempt != 1 {
		t.Fatalf("first metadata scan claim=%#v owned=%v error=%v", claimed, owned, err)
	}
	if _, owned, err := repo.ClaimInitialMetadataScan(context.Background(), *claim, "addp://engine/20/path/public/target?type=table", now.Add(time.Second), 2*time.Minute); err != nil || owned {
		t.Fatalf("second active metadata scan claim owned=%v error=%v", owned, err)
	}

	if _, owned, err := repo.CompleteInitialMetadataScan(
		context.Background(), *claim, "stale-token", models.InitialMetadataScanSuccess, "meta-stale", "", now.Add(2*time.Second),
	); err != nil || owned {
		t.Fatalf("stale completion owned=%v error=%v", owned, err)
	}
	failed, owned, err := repo.CompleteInitialMetadataScan(
		context.Background(), *claim, claimed.InitialMetadataScanClaimToken, models.InitialMetadataScanFailed, "", "meta unavailable", now.Add(3*time.Second),
	)
	if err != nil || !owned || failed.InitialMetadataScanStatus != models.InitialMetadataScanFailed {
		t.Fatalf("failed completion=%#v owned=%v error=%v", failed, owned, err)
	}

	retried, owned, err := repo.ClaimInitialMetadataScan(context.Background(), *claim, "addp://engine/20/path/public/target?type=table", now.Add(4*time.Second), 2*time.Minute)
	if err != nil || !owned || retried.InitialMetadataScanAttempt != 2 || retried.InitialMetadataScanClaimToken == claimed.InitialMetadataScanClaimToken {
		t.Fatalf("retry claim=%#v owned=%v error=%v", retried, owned, err)
	}
	succeeded, owned, err := repo.CompleteInitialMetadataScan(
		context.Background(), *claim, retried.InitialMetadataScanClaimToken, models.InitialMetadataScanSuccess, "meta-success", "", now.Add(5*time.Second),
	)
	if err != nil || !owned || succeeded.InitialMetadataScanExecutionID != "meta-success" {
		t.Fatalf("success completion=%#v owned=%v error=%v", succeeded, owned, err)
	}
	if _, owned, err := repo.ClaimInitialMetadataScan(context.Background(), *claim, "addp://engine/20/path/public/target?type=table", now.Add(6*time.Second), 2*time.Minute); err != nil || owned {
		t.Fatalf("completed metadata scan reclaimed owned=%v error=%v", owned, err)
	}
}

func newTaskRepositoryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS transfer").Error; err != nil {
		t.Fatalf("attach transfer schema: %v", err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatalf("ensure SQLite execution store: %v", err)
	}

	statements := []string{
		`CREATE TABLE transfer.transfer_tasks (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			apply_identity TEXT NOT NULL UNIQUE,
			tenant_id INTEGER NOT NULL,
			name TEXT NOT NULL,
			description TEXT,
			task_type TEXT NOT NULL,
			config JSON,
			schedule TEXT,
			batch_size INTEGER,
			enabled BOOLEAN,
			auto_scan_metadata BOOLEAN,
			initial_metadata_scan_status TEXT NOT NULL DEFAULT '',
			initial_metadata_scan_claim_token TEXT NOT NULL DEFAULT '',
			initial_metadata_scan_lease_until DATETIME,
			initial_metadata_scan_attempt INTEGER NOT NULL DEFAULT 0,
			initial_metadata_scan_execution_id TEXT NOT NULL DEFAULT '',
			initial_metadata_scan_error TEXT NOT NULL DEFAULT '',
			cdc_buffer_loss JSON,
			status TEXT,
			desired_state TEXT NOT NULL DEFAULT 'stopped',
			progress REAL,
			authorization_subject_id INTEGER,
 authorization_definition_hash TEXT,
 authorization_principal_id INTEGER,
 authorization_membership_id INTEGER,
 authorization_version INTEGER,
 authorized_at DATETIME,
 created_by INTEGER,
			last_execution_id TEXT,
			last_execution_status TEXT,
			last_run_at DATETIME,
			next_run_at DATETIME,
			created_at DATETIME,
			updated_at DATETIME,
			deleted_at DATETIME
		)`,
		`CREATE TABLE transfer.sync_states (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			task_id INTEGER NOT NULL,
			source_identity TEXT NOT NULL,
			partition TEXT NOT NULL,
			position JSON,
			position_type TEXT NOT NULL,
			position_version TEXT NOT NULL,
			state_version INTEGER NOT NULL DEFAULT 0,
			fencing_token INTEGER NOT NULL DEFAULT 0,
			updated_execution_id TEXT,
			position_committed_at DATETIME,
			created_at DATETIME,
			updated_at DATETIME,
				UNIQUE(task_id, source_identity, partition)
			)`,
		`CREATE TABLE transfer.runtime_leases (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				task_id INTEGER NOT NULL UNIQUE,
				execution_id TEXT NOT NULL UNIQUE,
				owner_instance_id TEXT NOT NULL,
				lease_until DATETIME NOT NULL,
				heartbeat_at DATETIME NOT NULL,
				fencing_token INTEGER NOT NULL,
				claim_proof_hash TEXT,
				claimed_at DATETIME NOT NULL,
				created_at DATETIME,
				updated_at DATETIME
			)`,
		`CREATE TABLE transfer.schema_change_requests (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				task_id INTEGER NOT NULL,
				tenant_id INTEGER NOT NULL,
				status TEXT NOT NULL,
				detected_at DATETIME NOT NULL
			)`,
	}
	for _, stmt := range statements {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create test table: %v", err)
		}
	}
	return db
}

func claimTestExecution(task models.TransferTask, executionID string) commonExecution.TaskExecution {
	boundary := commonExecution.ExecutionBoundaryBounded
	if runtime, ok := task.Config["runtime"].(map[string]interface{}); ok && runtime["boundary"] == commonExecution.ExecutionBoundaryContinuous {
		boundary = commonExecution.ExecutionBoundaryContinuous
	}
	now := time.Now()
	by := 9
	principal, membership, version := int64(9), int64(19), int64(1)
	return commonExecution.TaskExecution{
		TriggeredBy: &by, ActorPrincipalID: &principal, ActorTenantMembershipID: &membership, IssuedAuthorizationVersion: &version,
		TenantID: int(task.TenantID), ExecutionID: executionID, Module: commonExecution.ModuleTransfer,
		TaskType: commonExecution.TaskTypeSync, Source: commonExecution.ModuleTransfer,
		SourceTaskID: commonExecution.NewSourceTaskIDFromUint(task.ID), Status: commonExecution.ExecutionStatusPending,
		TriggerType: commonExecution.TriggerTypeManual, ExecutionBoundary: boundary, CreatedAt: now, UpdatedAt: now,
	}
}

func createTaskRepositoryTestTask(t *testing.T, db *gorm.DB, tenantID uint, name string) models.TransferTask {
	t.Helper()
	task := models.TransferTask{
		TenantID:  tenantID,
		Name:      name,
		TaskType:  commonExecution.TaskTypeSync,
		Config:    models.JSONMap{"runtime": map[string]interface{}{"boundary": "bounded"}, "load": map[string]interface{}{"mode": "snapshot"}},
		BatchSize: 100,
		Status:    models.TaskStatusIdle,
		Progress:  0,
	}
	if err := db.Create(&task).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}
	return task
}

func targetOverrideTaskRepositoryConfig() models.JSONMap {
	return models.JSONMap{
		"runtime": map[string]interface{}{"boundary": "bounded"},
		"load":    map[string]interface{}{"mode": "snapshot"},
		"source": map[string]interface{}{
			"locator": "addp://engine/1/path/outdoor/entries?type=table", "data_type": "table", "representation": "native",
		},
		"target": map[string]interface{}{
			"parent_locator": "addp://engine/2/path/public?type=schema", "name": "default_target",
			"data_type": "table", "representation": "native", "override_policy": "existing_table_append",
			"policy": map[string]interface{}{"apply_mode": "append"},
		},
		"transforms": []interface{}{map[string]interface{}{
			"type": "field_mapping", "version": "v1", "mode": "project",
			"fields": []interface{}{map[string]interface{}{
				"source": "person_id", "target": "person_id", "target_type": "string", "nullable": false,
			}},
		}},
	}
}

func createTaskRepositoryTestExecution(t *testing.T, db *gorm.DB, task models.TransferTask, taskType string, status string, startedAt time.Time) {
	t.Helper()
	taskName := task.Name
	execution := commonExecution.TaskExecution{
		TenantID:       int(task.TenantID),
		ExecutionID:    fmt.Sprintf("%s-%s-%d", task.Name, taskType, startedAt.UnixNano()),
		Module:         commonExecution.ModuleTransfer,
		TaskType:       taskType,
		Source:         commonExecution.ModuleTransfer,
		SourceTaskID:   commonExecution.NewSourceTaskIDFromUint(task.ID),
		SourceTaskName: &taskName,
		Status:         status,
		Progress:       100,
		TriggerType:    commonExecution.TriggerTypeManual,
		StartedAt:      &startedAt,
	}
	if err := db.Create(&execution).Error; err != nil {
		t.Fatalf("create execution: %v", err)
	}
}

func authorizeScheduledRepositoryTask(t *testing.T, db *gorm.DB, task *models.TransferTask) {
	t.Helper()
	id, principal, membership, version := int64(81), int64(9), int64(19), int64(1)
	now := time.Now().UTC().Truncate(time.Microsecond)
	hash, err := task.DefinitionAuthorizationHash()
	if err != nil {
		t.Fatal(err)
	}
	task.AuthorizationSubjectID = &id
	task.AuthorizationDefinitionHash = &hash
	task.AuthorizationPrincipalID = &principal
	task.AuthorizationMembershipID = &membership
	task.AuthorizationVersion = &version
	task.AuthorizedAt = &now
	if err := db.Save(task).Error; err != nil {
		t.Fatal(err)
	}
}

func TestScheduledClaimRejectsMissingChangedOrMismatchedOrigin(t *testing.T) {
	for _, change := range []string{"missing", "definition", "actor", "membership", "version", "manual", "configuration_race"} {
		t.Run(change, func(t *testing.T) {
			db := newTaskRepositoryTestDB(t)
			task := createTaskRepositoryTestTask(t, db, 7, "scheduled")
			due := time.Now().Add(-time.Minute)
			task.Schedule = "0 */5 * * * *"
			task.Enabled = true
			task.NextRunAt = &due
			authorizeScheduledRepositoryTask(t, db, &task)
			execution := claimTestExecution(task, "scheduled-"+change)
			execution.TriggerType = commonExecution.TriggerTypeScheduled
			switch change {
			case "missing":
				db.Model(&task).Update("authorization_subject_id", nil)
			case "definition":
				*task.AuthorizationDefinitionHash = "stale"
			case "actor":
				*execution.ActorPrincipalID = 42
			case "membership":
				*execution.ActorTenantMembershipID = 42
			case "version":
				*execution.IssuedAuthorizationVersion = 42
			case "manual":
				execution.TriggerType = "manual"
			case "configuration_race":
				db.Model(&task).Update("auto_scan_metadata", !task.AutoScanMetadata)
			}
			next := time.Now().Add(time.Hour)
			if _, _, err := NewTaskRepository(db).ClaimDueScheduledExecution(context.Background(), &task, *task.AuthorizationVersion, time.Now(), &next, &execution, ""); err == nil {
				t.Fatal("unauthorized scheduled execution was created")
			}
			var count int64
			db.Model(&commonExecution.TaskExecution{}).Count(&count)
			var stored models.TransferTask
			db.First(&stored, task.ID)
			if count != 0 || !stored.NextRunAt.Equal(due) || stored.LastExecutionID != nil {
				t.Fatal("rejected claim advanced schedule or created execution")
			}
		})
	}
}

func TestTaskPagesBreakTimeTiesByID(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	repo := NewTaskRepository(db)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var ids []uint
	for i, tenant := range []uint{7, 7, 8, 7, 7} {
		task := createTaskRepositoryTestTask(t, db, tenant, fmt.Sprintf("page-%d", i))
		created := now
		if i == 0 {
			created = now.Add(time.Second)
		}
		if err := db.Model(&task).UpdateColumn("created_at", created).Error; err != nil {
			t.Fatal(err)
		}
		ids = append(ids, task.ID)
	}
	want := []uint{ids[0], ids[4], ids[3], ids[1]}
	for page := 1; page <= 3; page++ {
		rows, total, err := repo.List(7, map[string]interface{}{"status": models.TaskStatusIdle}, page, 2)
		if err != nil || total != int64(len(want)) || len(rows) != min(2, len(want)-(page-1)*2) {
			t.Fatalf("page=%d total=%d count=%d err=%v", page, total, len(rows), err)
		}
		for i, row := range rows {
			if row.ID != want[(page-1)*2+i] || row.TenantID != 7 {
				t.Fatalf("page=%d index=%d id=%d want=%v", page, i, row.ID, want)
			}
		}
	}
}

func allowFixtureClaim(context.Context, *commonExecution.TaskExecution) (*time.Time, error) {
	return nil, nil
}

func queueBoundedFixture(t *testing.T, repo *TaskRepository, id string) commonExecution.TaskExecution {
	t.Helper()
	task := createTaskRepositoryTestTask(t, repo.db, 7, id)
	item := claimTestExecution(task, id)
	item.ExecutionConfig = targetOverrideTaskRepositoryConfig()
	if _, _, err := repo.ClaimExecution(t.Context(), task.ID, task.TenantID, &item, ""); err != nil {
		t.Fatal(err)
	}
	return item
}

func TestBoundedClaimLostAfterAdmissionAdvancesCursor(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	repo := NewTaskRepository(db)
	ctx := t.Context()
	first := queueBoundedFixture(t, repo, "race-first")
	second := queueBoundedFixture(t, repo, "race-next")
	var cursor BoundedCursor
	got, lease, err := repo.ClaimNextBoundedExecution(ctx, "slow", time.Minute, &cursor, func(ctx context.Context, item *commonExecution.TaskExecution) (*time.Time, error) {
		other, fence, err := repo.ClaimNextBoundedExecution(ctx, "fast", time.Minute, &BoundedCursor{}, allowFixtureClaim)
		if err != nil || other == nil || fence == nil || item.ID != first.ID || other.ID != first.ID {
			t.Fatalf("competing claim: %v", err)
		}
		return nil, nil
	})
	if !errors.Is(err, ErrBoundedClaimLost) || got != nil || lease != nil || cursor.ID != first.ID {
		t.Fatalf("loss: %v cursor=%+v", err, cursor)
	}
	checked := false
	got, lease, err = repo.ClaimNextBoundedExecution(ctx, "slow", time.Minute, &cursor, func(ctx context.Context, item *commonExecution.TaskExecution) (*time.Time, error) {
		checked = item.ID == second.ID
		return nil, nil
	})
	if err != nil || !checked || got == nil || got.ID != second.ID || lease == nil || cursor.ID != 0 {
		t.Fatalf("next claim: %v checked=%t", err, checked)
	}
}

func TestBoundedClaimChecksBeforeStartingAndSkipsUnavailable(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	repo := NewTaskRepository(db)
	ctx := t.Context()
	assertUnstarted := func(item commonExecution.TaskExecution, status string) {
		t.Helper()
		var row commonExecution.TaskExecution
		if err := db.First(&row, item.ID).Error; err != nil {
			t.Fatal(err)
		}
		var task models.TransferTask
		if err := db.Where("last_execution_id=?", item.ExecutionID).Take(&task).Error; err != nil {
			t.Fatal(err)
		}
		if row.Status != status || row.Attempt != 0 || row.StartedAt != nil || row.LeaseToken != nil || row.LeaseOwner != nil || row.LeaseExpiresAt != nil || task.LastExecutionStatus == nil || *task.LastExecutionStatus != status {
			t.Fatalf("unexpected attempt or summary for %s", item.ExecutionID)
		}
		if status == "failed" && (row.CompletedAt == nil || row.ErrorDetails["code"] != commonClient.TransferClaimDeniedCode || task.Status != models.TaskStatusIdle) {
			t.Fatal("revocation did not close the pending execution")
		}
	}
	first := queueBoundedFixture(t, repo, "temporary")
	second := queueBoundedFixture(t, repo, "denied")
	third := queueBoundedFixture(t, repo, "allowed")
	var cursor BoundedCursor
	offline := errors.New("unavailable")
	check := func(ctx context.Context, item *commonExecution.TaskExecution) (*time.Time, error) {
		assertUnstarted(*item, "pending")
		switch item.ExecutionID {
		case first.ExecutionID:
			return nil, offline
		case second.ExecutionID:
			return nil, ErrBoundedClaimDenied
		}
		until := time.Now().Add(time.Minute)
		return &until, nil
	}
	claim := func(check BoundedAdmission) (*commonExecution.TaskExecution, *commonExecution.Lease, error) {
		return repo.ClaimNextBoundedExecution(ctx, "worker", time.Minute, &cursor, check)
	}
	if got, lease, err := claim(check); !errors.Is(err, offline) || got != nil || lease != nil {
		t.Fatal("offline execution started", err)
	}
	assertUnstarted(first, "pending")
	if got, lease, err := claim(check); err != nil || got != nil || lease != nil {
		t.Fatal("denied execution started", err)
	}
	assertUnstarted(second, "failed")
	if got, lease, err := claim(check); err != nil || got == nil || got.ExecutionID != third.ExecutionID || lease == nil {
		t.Fatal("healthy entry blocked", err)
	}
	if got, lease, err := claim(func(context.Context, *commonExecution.TaskExecution) (*time.Time, error) {
		past := time.Now().Add(-time.Minute)
		return &past, nil
	}); !errors.Is(err, commonAPI.ErrConflict) || got != nil || lease != nil {
		t.Fatal("expired admission started", err)
	}
	assertUnstarted(first, "pending")
	cursor = BoundedCursor{}
	if got, lease, err := claim(func(ctx context.Context, item *commonExecution.TaskExecution) (*time.Time, error) {
		if err := db.Model(&commonExecution.TaskExecution{}).Where("id=?", item.ID).UpdateColumn("actor_principal_id", int64(99)).Error; err != nil {
			t.Fatal(err)
		}
		until := time.Now().Add(time.Minute)
		return &until, nil
	}); !errors.Is(err, commonAPI.ErrConflict) || got != nil || lease != nil {
		t.Fatal("stale admission started", err)
	}
	assertUnstarted(first, "pending")
}
