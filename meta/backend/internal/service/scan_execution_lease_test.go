package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/infra/database/databasetest"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scantask"
	"gorm.io/gorm"
)

func TestScanClaimSkipsBusyPageAndRespectsBasicDependency(t *testing.T) {
	db := openObjectCatalogScanTestDB(t)
	createTaskExecutionTable(t, db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	scan := func(depth string) *commonExecution.TaskExecution {
		return scantask.NewManualExecution(7, 1, 9, 0, "nfs", nil, nil, nil, depth, false, "manager", now)
	}
	basic, deep, independent := scan("basic"), scan("deep"), scan("basic")
	deep.ExecutionConfig["production_basic_execution_id"] = basic.ExecutionID
	// Put deep first and tie all timestamps so pagination must use the ID too.
	rows := []*commonExecution.TaskExecution{deep, basic}
	for range 31 {
		rows = append(rows, scan("basic"))
	}
	if err := db.Create(append(rows, independent)).Error; err != nil {
		t.Fatal(err)
	}
	// SQLite has no row locks. Hide the busy rows only at lock time, never
	// from the initial candidate page or the basic dependency subquery.
	var busyIDs []any
	for _, row := range rows[1:] {
		busyIDs = append(busyIDs, row.ID)
	}
	locks := databasetest.SimulateOceanBaseLocks(t, db, busyIDs...)
	svc := NewScanExecutionService(db, nil, nil, nil)
	claim := func(want *commonExecution.TaskExecution) *commonExecution.Lease {
		t.Helper()
		got, lease, err := svc.ClaimNextBoundedExecution(t.Context(), "meta-worker", now, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if want == nil {
			if got != nil || lease != nil {
				t.Fatal("claimed an ineligible scan")
			}
			return nil
		}
		if got == nil || got.ExecutionID != want.ExecutionID || lease == nil || lease.Attempt != 1 {
			t.Fatalf("expected first attempt for %s, got %+v", want.ExecutionID, lease)
		}
		return lease
	}
	claim(independent)
	claim(nil)
	locks.Busy = locks.Busy[1:]
	lease := claim(basic)
	claim(nil)
	if err := commonExecution.CompleteWithLease(t.Context(), db, *lease, commonExecution.ExecutionStatusSuccess, nil); err != nil {
		t.Fatal(err)
	}
	claim(deep)
}

func TestScanClaimSummaryConflictRollsBackLeaseAndEvent(t *testing.T) {
	db := openObjectCatalogScanTestDB(t)
	createTaskExecutionTable(t, db)
	createScanTaskTable(t, db)
	databasetest.SimulateOceanBaseLocks(t, db)
	now := time.Now().UTC()
	task := &models.ScanTask{TenantID: 7, EngineID: 9, Name: "stale summary", CreatedAt: now, UpdatedAt: now}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	item := scantask.NewTaskManualExecution(task, 1, "s3", now)
	if err := commonExecution.CreatePending(t.Context(), db, item); err != nil {
		t.Fatal(err)
	}
	// The task still exists but its summary does not point at this execution.
	svc := NewScanExecutionService(db, nil, nil, nil)
	got, lease, err := svc.ClaimNextBoundedExecution(t.Context(), "meta-worker", now, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "summary no longer matches") || got != nil || lease != nil {
		t.Fatalf("expected a task summary conflict, got %v", err)
	}
	var stored commonExecution.TaskExecution
	if err := db.First(&stored, item.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != commonExecution.ExecutionStatusPending || stored.Attempt != 0 || stored.LeaseToken != nil || stored.StartedAt != nil {
		t.Fatal("failed claim left running facts")
	}
	var events int64
	if err := db.Model(&commonExecution.Event{}).Where("execution_id = ?", item.ExecutionID).Count(&events).Error; err != nil || events != 0 {
		t.Fatalf("events after rollback = %d, err=%v", events, err)
	}
}

func TestMetaBoundedClaimAndExpiredRecoveryAreLeaseFenced(t *testing.T) {
	db := openObjectCatalogScanTestDB(t)
	createTaskExecutionTable(t, db)
	createScanTaskTable(t, db)
	exerciseExpiredScanRecovery(t, db)
}

func exerciseExpiredScanRecovery(t *testing.T, db *gorm.DB) {
	t.Helper()
	now := time.Now().UTC()
	task := &models.ScanTask{TenantID: 7, EngineID: 9, Name: "lease scan", CreatedAt: now, UpdatedAt: now}
	if err := db.Create(task).Error; err != nil {
		t.Fatalf("create scan task: %v", err)
	}
	execution := scantask.NewTaskExecution(task, 1, "s3", commonExecution.TriggerTypeManual, commonExecution.ModuleMeta, nil, now)
	if err := db.Create(execution).Error; err != nil {
		t.Fatalf("create execution: %v", err)
	}
	if err := db.Model(task).Updates(map[string]interface{}{
		"last_execution_id": execution.ExecutionID, "last_execution_status": commonExecution.ExecutionStatusPending,
	}).Error; err != nil {
		t.Fatalf("initialize task summary: %v", err)
	}

	service := NewScanExecutionService(db, nil, nil, nil)
	claimed, lease, err := service.ClaimNextBoundedExecution(context.Background(), "meta-worker-test", now, time.Minute)
	if err != nil || claimed == nil || lease == nil {
		t.Fatalf("claim = %#v %#v, %v", claimed, lease, err)
	}
	if claimed.Status != commonExecution.ExecutionStatusRunning || claimed.Attempt != 1 || lease.Token == "" {
		t.Fatalf("claimed execution = %#v, lease = %#v", claimed, lease)
	}

	if err := db.Model(&commonExecution.TaskExecution{}).Where("execution_id = ?", execution.ExecutionID).Update("lease_expires_at", time.Now().UTC().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	successor := NewScanExecutionService(db, nil, nil, nil)
	// A conflicting summary must roll back both the failed event and the terminal state.
	if err := db.Model(task).Update("last_execution_status", commonExecution.ExecutionStatusPending).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := successor.FailExpiredBoundedExecutions(t.Context(), now, 100); n != 0 || err == nil || !strings.Contains(err.Error(), "summary no longer matches") {
		t.Fatalf("conflicting recovery = %d, %v", n, err)
	}
	if err := db.Model(task).Update("last_execution_status", commonExecution.ExecutionStatusRunning).Error; err != nil {
		t.Fatal(err)
	}
	recovered, err := successor.FailExpiredBoundedExecutions(t.Context(), now.Add(2*time.Minute), 100)
	if err != nil || recovered != 1 {
		t.Fatalf("expired recovery = %d, %v", recovered, err)
	}
	if n, err := service.FailExpiredBoundedExecutions(t.Context(), now.Add(3*time.Minute), 100); err != nil || n != 0 {
		t.Fatalf("repeat recovery = %d, %v", n, err)
	}
	got, err := service.GetExecution(context.Background(), execution.ExecutionID, 7)
	if err != nil {
		t.Fatalf("get recovered execution: %v", err)
	}
	if got.Status != commonExecution.ExecutionStatusFailed || got.LeaseToken != nil || got.LeaseOwner != nil {
		t.Fatalf("recovered execution = %#v", got)
	}
	var gotTask models.ScanTask
	if err := db.First(&gotTask, task.ID).Error; err != nil {
		t.Fatalf("get task summary: %v", err)
	}
	if gotTask.LastExecutionID == nil || *gotTask.LastExecutionID != execution.ExecutionID || gotTask.LastExecutionStatus == nil || *gotTask.LastExecutionStatus != commonExecution.ExecutionStatusFailed {
		t.Fatalf("task summary = %#v", gotTask)
	}

	service.BindBoundedLease(execution.ExecutionID, *lease)
	defer service.UnbindBoundedLease(*lease)
	err = service.completeBoundedExecution(context.Background(), claimed, commonExecution.ExecutionStatusSuccess, now.Add(3*time.Minute), map[string]interface{}{"progress": 100})
	if !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("late completion error = %v, want conflict", err)
	}
	if got.ErrorDetails["code"] != "meta.execution.lease_expired_recovery_required" || got.Attempt != lease.Attempt {
		t.Fatalf("unexpected recovery reason or attempt: %v, %d", got.ErrorDetails["code"], got.Attempt)
	}
	var events []commonExecution.Event
	if err := db.Where("execution_id = ? AND tenant_id = ? AND attempt = ?", execution.ExecutionID, task.TenantID, lease.Attempt).Order("id").Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Kind != "started" || events[1].Kind != "failed" {
		t.Fatalf("expected one started and one failed event, got %v", events)
	}
}

func TestCreateTaskRunRejectsSecondActiveExecution(t *testing.T) {
	db := openObjectCatalogScanTestDB(t)
	createTaskExecutionTable(t, db)
	createScanTaskTable(t, db)
	now := time.Date(2026, 8, 20, 8, 0, 0, 0, time.UTC)
	task := &models.ScanTask{TenantID: 7, EngineID: 9, Name: "single active scan", CreatedAt: now, UpdatedAt: now}
	if err := db.Create(task).Error; err != nil {
		t.Fatalf("create scan task: %v", err)
	}

	service := NewScanExecutionService(db, nil, leaseTestEngine("s3"), nil)
	first, err := service.CreateTaskManualRun(allowScanManagement(withMetaTestUserOrigin(context.Background(), task.TenantID, 1)), task, 1)
	if err != nil || first == nil {
		t.Fatalf("first execution = %#v, %v", first, err)
	}
	second, err := service.CreateTaskManualRun(allowScanManagement(withMetaTestUserOrigin(context.Background(), task.TenantID, 1)), task, 1)
	if !errors.Is(err, commonapi.ErrConflict) || second != nil {
		t.Fatalf("second execution = %#v, %v; want conflict", second, err)
	}
	var count int64
	if err := db.Model(&commonExecution.TaskExecution{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("execution count = %d, want 1", count)
	}
}

func TestCreateTaskRunInheritsOrchestratorParentActor(t *testing.T) {
	db := openObjectCatalogScanTestDB(t)
	createTaskExecutionTable(t, db)
	createScanTaskTable(t, db)
	now := time.Date(2026, 8, 20, 8, 0, 0, 0, time.UTC)
	task := &models.ScanTask{TenantID: 7, EngineID: 9, Name: "orchestrated scan", CreatedAt: now, UpdatedAt: now}
	if err := db.Create(task).Error; err != nil {
		t.Fatalf("create scan task: %v", err)
	}
	principalID, membershipID, authorizationVersion := int64(41), int64(51), int64(6)
	parent := &commonExecution.TaskExecution{
		TenantID: 7, ExecutionID: "77777777-7777-4777-8777-777777777777",
		Module: commonExecution.ModuleOrchestrator, TaskType: commonExecution.TaskTypeOrchestration,
		Source: commonExecution.ModuleOrchestrator, Status: commonExecution.ExecutionStatusRunning,
		TriggerType: commonExecution.TriggerTypeManual,
		TriggeredBy: func() *int { v := int(principalID); return &v }(), ActorPrincipalID: &principalID, ActorTenantMembershipID: &membershipID,
		IssuedAuthorizationVersion: &authorizationVersion,
	}
	if err := commonExecution.NewTaskExecutionRepository(db).Create(context.Background(), parent); err != nil {
		t.Fatalf("create parent: %v", err)
	}

	execution, err := NewScanExecutionService(db, nil, leaseTestEngine("s3"), nil).CreateTaskRunWithContext(
		context.Background(), task, 0, commonExecution.TriggerTypeManual,
		commonExecution.ModuleOrchestrator, &parent.ExecutionID,
	)
	if err != nil {
		t.Fatalf("create child execution: %v", err)
	}
	if execution.ActorPrincipalID == nil || *execution.ActorPrincipalID != principalID ||
		execution.ActorTenantMembershipID == nil || *execution.ActorTenantMembershipID != membershipID ||
		execution.IssuedAuthorizationVersion == nil || *execution.IssuedAuthorizationVersion != authorizationVersion {
		t.Fatalf("child actor facts were not inherited: %#v", execution)
	}
}

func TestScanCompletionRetainsFinalProgressSnapshot(t *testing.T) {
	for _, status := range []string{commonExecution.ExecutionStatusSuccess, commonExecution.ExecutionStatusFailed} {
		t.Run(status, func(t *testing.T) {
			db := openObjectCatalogScanTestDB(t)
			createTaskExecutionTable(t, db)
			createScanTaskTable(t, db)
			now := time.Now().UTC()
			execution := scantask.NewManualExecution(7, 1, 9, 0, "nfs", nil, []string{"3d"}, nil, "deep", true, "manager", now)
			execution.Metadata = models.JSONMap{"schema_change_source": map[string]interface{}{"execution_id": "blocked", "request_id": float64(61)}}
			if err := db.Create(execution).Error; err != nil {
				t.Fatal(err)
			}
			svc := NewScanExecutionService(db, nil, nil, nil)
			claimed, lease, err := svc.ClaimNextBoundedExecution(context.Background(), "scan-progress-worker", now, time.Minute)
			if err != nil || lease == nil {
				t.Fatalf("claim: %v", err)
			}
			svc.BindBoundedLease(execution.ExecutionID, *lease)
			defer svc.UnbindBoundedLease(*lease)
			reporter := scantask.NewExecProgressReporter(svc, execution.ExecutionID, 7)
			reporter.Report(models.ScanProgress{Phase: "finalizing", FilesDiscovered: 20, FilesTotalKnown: true,
				ItemsPlanned: 2, ItemsTotalKnown: true, ItemsCompleted: 2, ItemsSucceeded: 1, ItemsFailed: 1, LastProgressAt: now})
			response := &models.ScanResponse{ItemsScanned: 1}
			if status == commonExecution.ExecutionStatusSuccess {
				err = svc.completeExecutionWithSuccess(context.Background(), claimed, response, "nfs", now, 100)
			} else {
				err = svc.completeExecutionWithFailure(context.Background(), claimed, response, "nfs", errors.New("invalid source"), now, 100)
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := svc.GetExecution(context.Background(), execution.ExecutionID, 7)
			if err != nil {
				t.Fatal(err)
			}
			if link, ok := got.Metadata["schema_change_source"].(map[string]interface{}); !ok || link["execution_id"] != "blocked" || link["request_id"] != float64(61) {
				t.Fatal("worker overwrote applied approval association")
			}
			p := models.ObserveScanProgress(got.Metadata)
			if p == nil || p.ItemsCompleted != 2 || p.FilesDiscovered != 20 || got.Metadata["items_scanned"] == nil {
				t.Fatalf("completion lost progress or summary: %+v", got.Metadata)
			}
		})
	}
}

func leaseTestEngine(kind string) *EngineService {
	s := NewEngineService(nil, nil)
	tenant := uint(7)
	s.cacheEngine(tenant, &commonmodels.Engine{ID: 9, TenantID: &tenant, Version: 1, EngineType: kind})
	return s
}
func TestPGTaskRejectsOrchestratorBeforeCreatingExecution(t *testing.T) {
	db := openObjectCatalogScanTestDB(t)
	createTaskExecutionTable(t, db)
	createScanTaskTable(t, db)
	task := &models.ScanTask{TenantID: 7, EngineID: 9, Name: "PG orchestration rejection", Scope: models.JSONMap{"type": "engine"}, Parameters: models.JSONMap{"scan_depth": "basic"}}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	parent := "77777777-7777-4777-8777-777777777777"
	s := NewScanExecutionService(db, nil, leaseTestEngine("postgresql"), nil)
	run, err := s.CreateTaskRunWithContext(context.Background(), task, 0, "manual", "orchestrator", &parent)
	if !errors.Is(err, commonapi.ErrForbidden) || run != nil {
		t.Fatal("PG orchestration admitted", err)
	}
	var count int64
	db.Model(&commonExecution.TaskExecution{}).Count(&count)
	if count != 0 {
		t.Fatal("rejected request persisted execution")
	}
}

func TestGitScanHintOnlySuccessfulGitScope(t *testing.T) {
	run := &commonExecution.TaskExecution{TenantID: 7, ExecutionConfig: commonmodels.JSONMap{"engine_id": uint(49), "storage_type": "git", "targets": []string{"private"}}}
	if got := gitScanHint(run, "success"); got != "7/49" {
		t.Fatalf("unexpected hint %q", got)
	}
	for _, status := range []string{"running", "failed", "cancelled", "timeout"} {
		if gitScanHint(run, status) != "" {
			t.Fatal(status)
		}
	}
	run.ExecutionConfig["storage_type"] = "nfs"
	if gitScanHint(run, "success") != "" {
		t.Fatal("non Git")
	}
}
