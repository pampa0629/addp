package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	commonAPI "github.com/addp/common/api"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/common/infra/database/databasetest"
	commonModels "github.com/addp/common/models"
	"github.com/addp/quality/internal/models"
	"github.com/addp/quality/internal/testsupport"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestPlanExecutionLifecycleIsAtomic(t *testing.T) {
	db := newPlanRepositoryTestDB(t)
	repo := NewPlanRepository(db)
	task := createPlanRepositoryTestTask(t, db, 7)
	createdAt := time.Now().UTC()
	exec := newQualityRepositoryTestExecution("quality-atomic-1", 7, createdAt)

	claimed, err := repo.CreateExecution(context.Background(), task.ID, task.TenantID, exec, models.PlanRunRequest{})
	if err != nil {
		t.Fatalf("ClaimExecution: %v", err)
	}
	if claimed.LastExecutionID != exec.ExecutionID || claimed.LastExecutionStatus != commonExecution.ExecutionStatusPending {
		t.Fatalf("claimed task summary = %s/%s, want %s/pending", claimed.LastExecutionID, claimed.LastExecutionStatus, exec.ExecutionID)
	}
	var storedExecution commonExecution.TaskExecution
	if err := db.Where("execution_id = ?", exec.ExecutionID).First(&storedExecution).Error; err != nil {
		t.Fatalf("load pending execution: %v", err)
	}
	if storedExecution.Status != commonExecution.ExecutionStatusPending || storedExecution.StartedAt != nil {
		t.Fatalf("pending execution status=%s started_at=%v", storedExecution.Status, storedExecution.StartedAt)
	}
	if storedExecution.SourceTaskID == nil || *storedExecution.SourceTaskID != fmt.Sprint(task.ID) {
		t.Fatalf("source_task_id = %v, want %d", storedExecution.SourceTaskID, task.ID)
	}

	duplicate := newQualityRepositoryTestExecution("quality-atomic-duplicate", 7, createdAt)
	if _, err := repo.CreateExecution(context.Background(), task.ID, task.TenantID, duplicate, models.PlanRunRequest{}); !errors.Is(err, commonAPI.ErrConflict) {
		t.Fatalf("duplicate ClaimExecution error = %v, want conflict", err)
	}

	if err := repo.AttachPendingAuthorization(context.Background(), task.TenantID, exec.ExecutionID, qualityTestAuthorization(int64(1), time.Now().UTC().Add(time.Hour))); err != nil {
		t.Fatalf("AttachExecutionAuthorization: %v", err)
	}
	runningExecution, _, err := repo.ClaimPendingExecution(context.Background(), "worker-lifecycle", 10*time.Minute)
	if err != nil || runningExecution == nil {
		t.Fatalf("ClaimPendingExecution: %v", err)
	}
	var runningTask models.QualityPlan
	if err := db.First(&runningTask, task.ID).Error; err != nil {
		t.Fatalf("load running task: %v", err)
	}
	if runningTask.LastExecutionStatus != commonExecution.ExecutionStatusRunning || runningTask.LastRunAt == nil || !runningTask.LastRunAt.Equal(*runningExecution.StartedAt) {
		t.Fatalf("running task summary status=%s last_run_at=%v", runningTask.LastExecutionStatus, runningTask.LastRunAt)
	}
	assertQualityEventKinds(t, db, exec.ExecutionID, "started")

	lease, err := commonExecution.LeaseFromExecution(*runningExecution)
	if err != nil {
		t.Fatalf("LeaseFromExecution: %v", err)
	}
	if err := repo.CompleteExecutionWithLease(context.Background(), task.ID, task.TenantID, lease, commonExecution.ExecutionStatusSuccess, map[string]interface{}{

		"progress": 100,
	}); err != nil {
		t.Fatalf("CompleteExecution: %v", err)
	}
	if err := db.Where("execution_id = ?", exec.ExecutionID).First(&storedExecution).Error; err != nil {
		t.Fatalf("reload completed execution: %v", err)
	}
	if storedExecution.Status != commonExecution.ExecutionStatusSuccess || storedExecution.CompletedAt == nil || storedExecution.ExecutionTimeMs == nil {
		t.Fatalf("completed execution = %#v", storedExecution)
	}
	if err := db.First(&runningTask, task.ID).Error; err != nil {
		t.Fatalf("reload completed task: %v", err)
	}
	if runningTask.LastExecutionStatus != commonExecution.ExecutionStatusSuccess {
		t.Fatalf("completed task status = %s, want success", runningTask.LastExecutionStatus)
	}
	assertQualityEventKinds(t, db, exec.ExecutionID, "started", "completed")
}

func TestPlanStartRollsBackWhenOwnerSummaryCannotAdvance(t *testing.T) {
	db := newPlanRepositoryTestDB(t)
	repo := NewPlanRepository(db)
	task := createPlanRepositoryTestTask(t, db, 8)
	createdAt := time.Date(2026, 7, 16, 9, 0, 0, 0, time.UTC)
	exec := newQualityRepositoryTestExecution("quality-start-rollback", 8, createdAt)
	if _, err := repo.CreateExecution(context.Background(), task.ID, task.TenantID, exec, models.PlanRunRequest{}); err != nil {
		t.Fatalf("ClaimExecution: %v", err)
	}
	if err := db.Delete(&models.QualityPlan{}, task.ID).Error; err != nil {
		t.Fatalf("delete owner task: %v", err)
	}

	_, _, err := repo.ClaimPendingExecution(context.Background(), "worker-rollback", time.Minute)
	if err != nil {
		t.Fatalf("ClaimPendingExecution error = %v", err)
	}
	var stored commonExecution.TaskExecution
	if err := db.Where("execution_id = ?", exec.ExecutionID).First(&stored).Error; err != nil {
		t.Fatalf("load execution after rollback: %v", err)
	}
	if stored.Status != commonExecution.ExecutionStatusPending || stored.StartedAt != nil {
		t.Fatalf("execution changed despite owner rollback: status=%s started_at=%v", stored.Status, stored.StartedAt)
	}
}

func TestIdleQualityWorkerPollsOutsideTransactions(t *testing.T) {
	db := newPlanRepositoryTestDB(t)
	repo := NewPlanRepository(db)
	ctx := context.Background()
	queries := 0
	err := db.Callback().Query().Before("gorm:query").Register("test:idle_poll", func(tx *gorm.DB) {
		queries++
		if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); ok {
			t.Error("idle poll queried inside a transaction")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	item, task, err := repo.ClaimPendingExecution(ctx, "idle", time.Minute)
	if err != nil || item != nil || task != nil || queries != 1 {
		t.Errorf("empty claim: execution=%t plan=%t queries=%d err=%v", item != nil, task != nil, queries, err)
	}
	queries = 0
	if err := repo.RecoverExpiredExecutions(ctx); err != nil || queries != 1 {
		t.Errorf("empty recovery: queries=%d err=%v", queries, err)
	}
}

func TestClaimPendingExecutionRequiresAuthorizationAndLeaseOwner(t *testing.T) {
	db := newPlanRepositoryTestDB(t)
	repo := NewPlanRepository(db)
	task := createPlanRepositoryTestTask(t, db, 9)
	createdAt := time.Now().UTC()
	exec := newQualityRepositoryTestExecution("quality-worker-claim", 9, createdAt)
	if _, err := repo.CreateExecution(context.Background(), task.ID, task.TenantID, exec, models.PlanRunRequest{}); err != nil {
		t.Fatalf("ClaimExecution: %v", err)
	}

	claimed, claimedTask, err := repo.ClaimPendingExecution(context.Background(), "worker-a", 10*time.Minute)
	if err != nil {
		t.Fatalf("ClaimPendingExecution without authorization: %v", err)
	}
	if claimed != nil || claimedTask != nil {
		t.Fatalf("unauthorized execution was claimed: execution=%#v task=%#v", claimed, claimedTask)
	}

	if err := repo.AttachPendingAuthorization(context.Background(), task.TenantID, exec.ExecutionID, qualityTestAuthorization(int64(41), time.Now().UTC().Add(time.Hour))); err != nil {
		t.Fatalf("AttachExecutionAuthorization: %v", err)
	}
	if err := repo.AttachPendingAuthorization(context.Background(), task.TenantID, exec.ExecutionID, qualityTestAuthorization(int64(99), time.Now().UTC().Add(time.Hour))); !errors.Is(err, commonAPI.ErrConflict) {
		t.Fatalf("second AttachExecutionAuthorization error = %v, want conflict", err)
	}
	claimed, claimedTask, err = repo.ClaimPendingExecution(context.Background(), "worker-a", 10*time.Minute)
	if err != nil {
		t.Fatalf("ClaimPendingExecution: %v", err)
	}
	if claimed == nil || claimedTask == nil {
		t.Fatal("authorized execution was not claimed")
	}
	if claimed.Status != commonExecution.ExecutionStatusRunning || claimed.Attempt != 1 || claimed.StartedAt == nil || claimed.StartedAt.Before(createdAt) {
		t.Fatalf("claimed execution = %#v", claimed)
	}
	if claimed.LeaseOwner == nil || *claimed.LeaseOwner != "worker-a" || claimed.LeaseExpiresAt == nil || !claimed.LeaseExpiresAt.Equal(claimed.StartedAt.Add(10*time.Minute)) {
		t.Fatalf("claimed lease = owner %v expires %v", claimed.LeaseOwner, claimed.LeaseExpiresAt)
	}
	lease, err := commonExecution.LeaseFromExecution(*claimed)
	if err != nil {
		t.Fatalf("LeaseFromExecution: %v", err)
	}
	wrongLease := lease
	wrongLease.Token = "00000000-0000-0000-0000-000000000000"
	renewedUntil := 20 * time.Minute
	if err := repo.RenewLease(context.Background(), wrongLease, renewedUntil); !errors.Is(err, commonAPI.ErrConflict) {
		t.Fatalf("wrong-owner RenewLease error = %v, want conflict", err)
	}
	if err := repo.RenewLease(context.Background(), lease, renewedUntil); err != nil {
		t.Fatalf("RenewLease: %v", err)
	}

	fields := map[string]interface{}{
		"progress": 100,
	}
	if err := repo.CompleteExecutionWithLease(context.Background(), task.ID, task.TenantID, wrongLease, commonExecution.ExecutionStatusSuccess, fields); !errors.Is(err, commonAPI.ErrConflict) {
		t.Fatalf("wrong-owner completion error = %v, want conflict", err)
	}
	if err := repo.CompleteExecutionWithLease(context.Background(), task.ID, task.TenantID, lease, commonExecution.ExecutionStatusSuccess, fields); err != nil {
		t.Fatalf("CompleteExecutionWithLease: %v", err)
	}
	var stored commonExecution.TaskExecution
	if err := db.Where("execution_id = ?", exec.ExecutionID).First(&stored).Error; err != nil {
		t.Fatalf("load completed execution: %v", err)
	}
	if stored.Status != commonExecution.ExecutionStatusSuccess || stored.ExecutionTimeMs == nil || *stored.ExecutionTimeMs != stored.CompletedAt.Sub(*stored.StartedAt).Milliseconds() || stored.LeaseOwner != nil || stored.LeaseExpiresAt != nil {
		t.Fatalf("completed execution = %#v", stored)
	}
}

func TestRecoverExpiredExecutionRetriesThenFailsAtAttemptLimit(t *testing.T) {
	db := newPlanRepositoryTestDB(t)
	repo := NewPlanRepository(db)
	task := createPlanRepositoryTestTask(t, db, 10)
	createdAt := time.Now().UTC()
	exec := newQualityRepositoryTestExecution("quality-worker-recovery", 10, createdAt)
	exec.MaxAttempts = 2
	if _, err := repo.CreateExecution(context.Background(), task.ID, task.TenantID, exec, models.PlanRunRequest{}); err != nil {
		t.Fatalf("ClaimExecution: %v", err)
	}
	if err := repo.AttachPendingAuthorization(context.Background(), task.TenantID, exec.ExecutionID, qualityTestAuthorization(int64(42), time.Now().UTC().Add(time.Hour))); err != nil {
		t.Fatalf("AttachExecutionAuthorization: %v", err)
	}

	if claimed, _, err := repo.ClaimPendingExecution(context.Background(), "worker-a", time.Minute); err != nil || claimed == nil {
		t.Fatalf("first ClaimPendingExecution = %#v, %v", claimed, err)
	}
	// A restarted process owns a new repository instance and must recover the
	// expired database lease without any in-memory state from worker-a.
	restartedRepo := NewPlanRepository(db)
	if err := db.Model(&commonExecution.TaskExecution{}).Where("execution_id = ?", exec.ExecutionID).Update("lease_expires_at", time.Now().UTC().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	if err := restartedRepo.RecoverExpiredExecutions(context.Background()); err != nil {
		t.Fatalf("first RecoverExpiredExecutions: %v", err)
	}
	var stored commonExecution.TaskExecution
	if err := db.Where("execution_id = ?", exec.ExecutionID).First(&stored).Error; err != nil {
		t.Fatalf("load retried execution: %v", err)
	}
	if stored.Status != commonExecution.ExecutionStatusPending || stored.Attempt != 1 || stored.StartedAt != nil || stored.LeaseToken != nil || stored.LeaseOwner != nil || stored.LeaseExpiresAt != nil || !stored.CreatedAt.Equal(createdAt) {
		t.Fatalf("retried execution = %#v", stored)
	}

	if claimed, _, err := restartedRepo.ClaimPendingExecution(context.Background(), "worker-b", time.Minute); err != nil || claimed == nil || claimed.Attempt != 2 || claimed.StartedAt == nil || claimed.StartedAt.Before(createdAt) {
		t.Fatalf("second ClaimPendingExecution = %#v, %v", claimed, err)
	}
	if err := db.Model(&commonExecution.TaskExecution{}).Where("execution_id = ?", exec.ExecutionID).Update("lease_expires_at", time.Now().UTC().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	if err := restartedRepo.RecoverExpiredExecutions(context.Background()); err != nil {
		t.Fatalf("second RecoverExpiredExecutions: %v", err)
	}
	if err := db.Where("execution_id = ?", exec.ExecutionID).First(&stored).Error; err != nil {
		t.Fatalf("load failed execution: %v", err)
	}
	if stored.Status != commonExecution.ExecutionStatusFailed || stored.CompletedAt == nil || stored.ExecutionTimeMs == nil || *stored.ExecutionTimeMs != stored.CompletedAt.Sub(*stored.StartedAt).Milliseconds() || stored.Attempt != 2 {
		t.Fatalf("failed execution = %#v", stored)
	}
	var storedTask models.QualityPlan
	if err := db.First(&storedTask, task.ID).Error; err != nil {
		t.Fatalf("load failed task: %v", err)
	}
	if storedTask.LastExecutionStatus != commonExecution.ExecutionStatusFailed {
		t.Fatalf("task status = %s, want failed", storedTask.LastExecutionStatus)
	}
	assertQualityEventKinds(t, db, exec.ExecutionID, "started", "started", "failed")
}

func assertQualityEventKinds(t *testing.T, db *gorm.DB, executionID string, want ...string) {
	t.Helper()
	var events []commonExecution.Event
	if err := db.Where("execution_id = ?", executionID).Order("id").Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	if len(events) != len(want) {
		t.Fatalf("event count = %d, want %d", len(events), len(want))
	}
	for i, event := range events {
		if event.Kind != want[i] || event.Module != commonExecution.ModuleQuality || event.TaskType != commonExecution.TaskTypeQualityPlan || event.Attempt < 1 {
			t.Fatalf("event %d has invalid identity, kind or attempt", i)
		}
	}
}

func newPlanRepositoryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.Exec("ATTACH DATABASE ':memory:' AS quality").Error; err != nil {
		t.Fatalf("attach quality schema: %v", err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatalf("ensure SQLite execution store: %v", err)
	}
	if err := db.Exec(`CREATE TABLE quality.plans (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		owner_domain_id INTEGER,
		code TEXT NOT NULL,
		name TEXT NOT NULL,
		description TEXT NOT NULL,
		version INTEGER NOT NULL,
		table_bindings JSON NOT NULL,
		created_by INTEGER NOT NULL,
		updated_by INTEGER NOT NULL,
		created_at DATETIME,
		updated_at DATETIME,
		last_run_at DATETIME,
		last_execution_id TEXT,
		last_execution_status TEXT
	)`).Error; err != nil {
		t.Fatalf("create quality quality plan task test table: %v", err)
	}
	testsupport.EnsureRuleTables(t, db)
	return db
}

func createPlanRepositoryTestTask(t *testing.T, db *gorm.DB, tenantID int64) models.QualityPlan {
	t.Helper()
	task := models.QualityPlan{TenantID: tenantID, Code: "quality_check", Name: "quality-check", Version: 1, CreatedBy: 1, UpdatedBy: 1,
		TableBindings: []byte(`[{"alias":"orders","locator":"addp://engine/12/path/public/orders?type=table"}]`),
		Rules:         []byte(`{"schema_version":"addp.quality.plan-rules/v1","rules":[{"rule_key":"00000000-0000-4000-8000-000000000001","type":"not_null","severity":"error","params":{"table":"orders","column":"id"}}]}`)}
	testsupport.SeedPlanRules(t, db, &task)
	if err := NewPlanRepository(db).Create(context.Background(), &task); err != nil {
		t.Fatal(err)
	}
	return task
}

func newQualityRepositoryTestExecution(executionID string, tenantID int, createdAt time.Time) *commonExecution.TaskExecution {
	actor, by := int64(1), 1
	return &commonExecution.TaskExecution{
		ActorPrincipalID: &actor, ActorTenantMembershipID: &actor, IssuedAuthorizationVersion: &actor, TriggeredBy: &by,
		ExecutionID: executionID, TenantID: tenantID, Module: commonExecution.ModuleQuality,
		TaskType: commonExecution.TaskTypeQualityPlan, Source: commonExecution.ModuleQuality,
		ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
		Status:            commonExecution.ExecutionStatusPending, TriggerType: commonExecution.TriggerTypeManual,
		CreatedAt: createdAt, UpdatedAt: createdAt,
		ExecutionConfig: commonModels.JSONMap{
			"schema_version":   "addp.quality.plan-execution-config/v2",
			"check_timeout_ms": int64((30 * time.Minute).Milliseconds()),
		},
	}
}

func qualityTestAuthorization(id int64, expiresAt time.Time) map[string]interface{} {
	actor := int64(1)
	return map[string]interface{}{"execution_authorization_id": &id, "actor_principal_id": &actor, "actor_tenant_membership_id": &actor, "issued_authorization_version": &actor, "authorization_expires_at": expiresAt}
}

func TestInterruptedAuthorizationExcludesOtherPendingWork(t *testing.T) {
	ctx := context.Background()
	db := newPlanRepositoryTestDB(t)
	repo := NewPlanRepository(db)
	task := createPlanRepositoryTestTask(t, db, 7)
	now := time.Now().UTC()
	old := now.Add(-3 * time.Minute)
	for _, name := range []string{"authorized", "fresh", "child", "retry", "other-trigger", "leased"} {
		item := newQualityRepositoryTestExecution(name, 7, old)
		item.SourceTaskID = commonExecution.NewSourceTaskIDFromInt(int(task.ID))
		switch name {
		case "fresh":
			item.CreatedAt = now
		case "child":
			parent := "parent"
			item.ParentExecutionID = &parent
			item.Source = commonExecution.ModuleOrchestrator
		case "retry":
			item.Attempt = 1
		case "other-trigger":
			item.TriggerType = commonExecution.TriggerTypeScheduled
		case "leased":
			owner := "worker"
			item.LeaseOwner = &owner
		}
		if err := db.Create(item).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.AttachPendingAuthorization(ctx, 7, "authorized", qualityTestAuthorization(42, now.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecoverInterruptedAuthorizations(ctx); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&commonExecution.TaskExecution{}).Where("status = ?", commonExecution.ExecutionStatusPending).Count(&count).Error; err != nil || count != 6 {
		t.Fatalf("pending count %d: %v", count, err)
	}
}

func TestInterruptedAuthorizationSkipsBusyHead(t *testing.T) {
	db := newPlanRepositoryTestDB(t)
	task := createPlanRepositoryTestTask(t, db, 7)
	stamp := time.Now().UTC().Add(-3 * time.Minute)
	var busy []any
	for i := 0; i < 133; i++ {
		item := newQualityRepositoryTestExecution(fmt.Sprintf("pending-%03d", i), 7, stamp)
		item.SourceTaskID = commonExecution.NewSourceTaskIDFromInt(int(task.ID))
		if err := db.Create(item).Error; err != nil {
			t.Fatal(err)
		}
		if i < 32 {
			busy = append(busy, item.ID)
		}
	}
	locks := databasetest.SimulateOceanBaseLocks(t, db, busy...)
	repo := NewPlanRepository(db)
	for pass := 0; pass < 2; pass++ {
		if err := repo.RecoverInterruptedAuthorizations(t.Context()); err != nil {
			t.Fatal(err)
		}
		var rows []commonExecution.TaskExecution
		if err := db.Order("id").Find(&rows).Error; err != nil || len(rows) != 133 {
			t.Fatalf("rows=%d: %v", len(rows), err)
		}
		for i, row := range rows {
			want := commonExecution.ExecutionStatusFailed
			if pass == 0 && (i < 32 || i == 132) {
				want = commonExecution.ExecutionStatusPending
			}
			if row.Status != want {
				t.Fatalf("pass=%d row=%d got=%s want=%s", pass, i, row.Status, want)
			}
		}
		locks.Busy = nil
	}
}
