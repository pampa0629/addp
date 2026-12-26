package repository

import (
	"context"
	"testing"
	"time"

	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/common/infra/database/databasetest"
	commonModels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestExecutionRepositoryClaimsDevelopAndOrchestratorQueries(t *testing.T) {
	db := newQueryExecutionTestDB(t)
	now := time.Now().UTC()
	task := createQueryExecutionTestTask(t, db)
	for index, source := range []string{commonExecution.ModuleDevelop, commonExecution.ModuleOrchestrator} {
		executionID := uuid.NewString()
		execution := commonExecution.TaskExecution{
			TenantID: 7, ExecutionID: executionID, Module: commonExecution.ModuleDevelop,
			TaskType: commonExecution.TaskTypeQuery, Source: source,
			SourceTaskID: commonExecution.NewSourceTaskIDFromUint(task.ID), Status: commonExecution.ExecutionStatusPending,
			ExecutionBoundary: commonExecution.ExecutionBoundaryBounded, TriggerType: commonExecution.TriggerTypeManual,
			ExecutionConfig: commonModels.JSONMap{}, MaxAttempts: 3,
			CreatedAt: now.Add(time.Duration(index) * time.Second), UpdatedAt: now,
		}
		if err := db.Create(&execution).Error; err != nil {
			t.Fatalf("create query execution: %v", err)
		}
	}
	repo := NewExecutionRepository(db)
	for _, wantSource := range []string{commonExecution.ModuleDevelop, commonExecution.ModuleOrchestrator} {
		claimed, lease, err := repo.ClaimNext(
			commonExecution.TaskTypeQuery, context.Background(), "query-supervisor", now, time.Minute, nil)
		if err != nil || claimed == nil || lease == nil {
			t.Fatalf("ClaimNext = %#v %#v, %v", claimed, lease, err)
		}
		if claimed.Source != wantSource || claimed.Attempt != 1 {
			t.Fatalf("claimed execution = %#v, want source %s", claimed, wantSource)
		}
		if err := repo.CompleteWithLease(context.Background(), claimed, *lease, commonExecution.ExecutionStatusSuccess, now, nil); err != nil {
			t.Fatalf("complete claimed execution: %v", err)
		}
	}
}

func TestExecutionRepositorySkipsSaturatedEngineWithoutBlockingOthers(t *testing.T) {
	db := newQueryExecutionTestDB(t)
	now := time.Now().UTC()
	for index, engineID := range []int{9, 9, 10} {
		execution := commonExecution.TaskExecution{
			TenantID: 7, ExecutionID: uuid.NewString(), Module: commonExecution.ModuleDevelop,
			TaskType: commonExecution.TaskTypeQuery, Source: commonExecution.ModuleDevelop,
			Status: commonExecution.ExecutionStatusPending, ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
			TriggerType:     commonExecution.TriggerTypeManual,
			ExecutionConfig: commonModels.JSONMap{"engine_id": engineID},
			CreatedAt:       now.Add(time.Duration(index) * time.Second), UpdatedAt: now,
		}
		if err := db.Create(&execution).Error; err != nil {
			t.Fatal(err)
		}
	}

	claimed, lease, err := NewExecutionRepository(db).ClaimNext(
		commonExecution.TaskTypeQuery, context.Background(), "query-supervisor", now, time.Minute, []uint{9},
	)
	if err != nil || claimed == nil || lease == nil {
		t.Fatalf("ClaimNext = %#v %#v, %v", claimed, lease, err)
	}
	engineID, ok := claimed.ExecutionConfig.GetInt("engine_id")
	if !ok || engineID != 10 {
		t.Fatalf("claimed engine_id = %d, %t; want 10", engineID, ok)
	}
	var pendingOnSaturatedEngine int64
	if err := db.Model(&commonExecution.TaskExecution{}).
		Where("status = ?", commonExecution.ExecutionStatusPending).
		Count(&pendingOnSaturatedEngine).Error; err != nil {
		t.Fatal(err)
	}
	if pendingOnSaturatedEngine != 2 {
		t.Fatalf("pending executions = %d, want 2", pendingOnSaturatedEngine)
	}
}

func TestExecutionRepositoryFailsAllExpiredQueries(t *testing.T) {
	for name, relationResult := range map[string]bool{"ordinary": false, "relation_result": true} {
		t.Run(name, func(t *testing.T) {
			db := newQueryExecutionTestDB(t)
			now := time.Now().UTC()
			task := createQueryExecutionTestTask(t, db)
			executionID := uuid.NewString()
			leaseToken := uuid.NewString()
			leaseOwner := "query-supervisor-1"
			expiresAt := now.Add(-time.Minute)
			authorizationExpiresAt := now.Add(time.Hour)
			authorizationID := int64(81)
			principalID, membershipID, version := int64(11), int64(12), int64(2)
			config := commonModels.JSONMap{"content": commonModels.JSONMap{"query_type": "sql", "query": "SELECT 1"}}
			if relationResult {
				config["content"] = commonModels.JSONMap{
					"query_type": "sql", "query": "SELECT * FROM source",
					"query_parameters": []interface{}{map[string]interface{}{"name": "source", "type": "relation"}},
				}
				config["runtime_inputs"] = commonModels.JSONMap{
					"source":         commonModels.JSONMap{"locator": "addp://engine/9/path/public/source?type=table"},
					"target_locator": "addp://engine/9/path/public/result?type=table",
				}
			}
			execution := commonExecution.TaskExecution{
				TenantID: 7, ExecutionID: executionID, Module: commonExecution.ModuleDevelop,
				TaskType: commonExecution.TaskTypeQuery, Source: commonExecution.ModuleOrchestrator,
				SourceTaskID: commonExecution.NewSourceTaskIDFromUint(task.ID), Status: commonExecution.ExecutionStatusRunning,
				ExecutionBoundary: commonExecution.ExecutionBoundaryBounded, TriggerType: commonExecution.TriggerTypeManual,
				ExecutionConfig: config, Attempt: 1, MaxAttempts: 3,
				LeaseToken: &leaseToken, LeaseOwner: &leaseOwner, LeaseExpiresAt: &expiresAt,
				ActorPrincipalID: &principalID, ActorTenantMembershipID: &membershipID,
				IssuedAuthorizationVersion: &version, ExecutionAuthorizationID: &authorizationID,
				AuthorizationExpiresAt: &authorizationExpiresAt, StartedAt: &expiresAt,
				CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Minute),
			}
			if err := db.Create(&execution).Error; err != nil {
				t.Fatalf("create expired query execution: %v", err)
			}
			if err := db.Model(&models.DevTask{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
				"last_execution_id": executionID, "last_execution_status": commonExecution.ExecutionStatusRunning,
			}).Error; err != nil {
				t.Fatalf("set task execution summary: %v", err)
			}
			count, err := NewExecutionRepository(db).RecoverExpired(context.Background(), now, 10)
			if err != nil || count != 1 {
				t.Fatalf("RecoverExpired = %d, %v", count, err)
			}
			var recovered commonExecution.TaskExecution
			if err := db.Where("execution_id = ?", executionID).First(&recovered).Error; err != nil {
				t.Fatalf("load recovered execution: %v", err)
			}
			if recovered.Status != commonExecution.ExecutionStatusFailed || recovered.CompletedAt == nil || recovered.LeaseToken != nil {
				t.Fatalf("expired query was not failed closed = %#v", recovered)
			}
		})
	}
}

func TestExecutionRepositoryFailsUnleasedRunningQuery(t *testing.T) {
	db := newQueryExecutionTestDB(t)
	now := time.Now().UTC()
	startedAt := now.Add(-time.Minute)
	execution := commonExecution.TaskExecution{
		TenantID: 7, ExecutionID: uuid.NewString(), Module: commonExecution.ModuleDevelop,
		TaskType: commonExecution.TaskTypeQuery, Source: commonExecution.ModuleDevelop,
		Status: commonExecution.ExecutionStatusRunning, ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
		TriggerType: commonExecution.TriggerTypeManual, StartedAt: &startedAt,
		CreatedAt: startedAt, UpdatedAt: startedAt,
	}
	if err := db.Create(&execution).Error; err != nil {
		t.Fatal(err)
	}
	count, err := NewExecutionRepository(db).RecoverUnleased(context.Background(), now, 10)
	if err != nil || count != 1 {
		t.Fatalf("RecoverUnleased = %d, %v", count, err)
	}
	var stored commonExecution.TaskExecution
	if err := db.Where("execution_id = ?", execution.ExecutionID).First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != commonExecution.ExecutionStatusFailed || stored.ErrorDetails["code"] != "develop.query.lease_missing" {
		t.Fatalf("recovered execution = %#v", stored)
	}
	assertExecutionEvents(t, db, commonExecution.TaskTypeQuery, execution.ExecutionID)
}

func TestDevelopRecoverySkipsBusyQueryAndPreservesLease(t *testing.T) {
	db := newQueryExecutionTestDB(t)
	now := time.Now().UTC()
	started := now.Add(-time.Minute)
	token, worker, expires := uuid.NewString(), "worker", now.Add(time.Minute)
	rows := make([]commonExecution.TaskExecution, 4)
	for i := range rows {
		rows[i] = commonExecution.TaskExecution{
			TenantID: 7, ExecutionID: uuid.NewString(), Module: commonExecution.ModuleDevelop,
			TaskType: commonExecution.TaskTypeQuery, Source: commonExecution.ModuleDevelop,
			Status: commonExecution.ExecutionStatusRunning, ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
			TriggerType: commonExecution.TriggerTypeManual, StartedAt: &started, CreatedAt: started,
		}
	}
	rows[1].Attempt, rows[1].LeaseToken, rows[1].LeaseOwner, rows[1].LeaseExpiresAt = 1, &token, &worker, &expires
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	databasetest.SimulateOceanBaseLocks(t, db, rows[0].ID)
	if n, err := NewExecutionRepository(db).RecoverUnleased(t.Context(), now, 1); err != nil || n != 1 {
		t.Fatalf("recovered=%d: %v", n, err)
	}
	for i, want := range []string{"running", "running", "failed", "running"} {
		var got commonExecution.TaskExecution
		if err := db.First(&got, rows[i].ID).Error; err != nil || got.Status != want {
			t.Fatalf("row %d status=%s: %v", i, got.Status, err)
		}
		assertExecutionEvents(t, db, got.TaskType, got.ExecutionID)
	}
}

func newQueryExecutionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open SQLite: %v", err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS common").Error; err != nil {
		t.Fatalf("attach common schema: %v", err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS develop").Error; err != nil {
		t.Fatalf("attach develop schema: %v", err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatalf("ensure execution store: %v", err)
	}
	if err := db.Exec(`CREATE TABLE develop.dev_tasks (
            version INTEGER NOT NULL DEFAULT 1, production_bindings TEXT,
		id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, name TEXT NOT NULL,
		display_name TEXT, dev_type TEXT NOT NULL, content JSON NOT NULL, execution_config JSON, editor_layout JSON,
		timeout INTEGER, status TEXT, last_execution_id TEXT, last_execution_status TEXT,
		last_run_at DATETIME, description TEXT, tags TEXT, created_by INTEGER, updated_by INTEGER,
		created_at DATETIME, updated_at DATETIME, deleted_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create dev_tasks: %v", err)
	}
	if err := db.AutoMigrate(&models.FileExecution{}); err != nil {
		t.Fatalf("create private file executions: %v", err)
	}
	return db
}

func createQueryExecutionTestTask(t *testing.T, db *gorm.DB) *models.DevTask {
	t.Helper()
	task := &models.DevTask{
		TenantID: 7, Name: "query task", DevType: commonExecution.TaskTypeQuery,
		Content:         models.DevTaskContent{"query_type": "sql", "query": "SELECT 1"},
		ExecutionConfig: models.DevTaskContent{"engine_id": 9}, Status: "active", Timeout: 60,
	}
	if err := db.Create(task).Error; err != nil {
		t.Fatalf("create query task: %v", err)
	}
	return task
}

func TestLatestTaskExecutionSummaries(t *testing.T) {
	runLatestTaskExecutionCases(t, newQueryExecutionTestDB(t))
}

func TestLatestTaskExecutionSummariesStayWithinCurrentActor(t *testing.T) {
	db := newQueryExecutionTestDB(t)
	task := createQueryExecutionTestTask(t, db)
	sourceID := commonExecution.NewSourceTaskIDFromUint(task.ID)
	now := time.Now().UTC().Truncate(time.Microsecond)
	triggeredA, triggeredB := 9, 10
	principalA, principalB := int64(9), int64(10)
	membership := int64(1)
	version := int64(1)
	runs := []commonExecution.TaskExecution{
		{TenantID: 7, ExecutionID: "actor-a-old", Module: commonExecution.ModuleDevelop, TaskType: commonExecution.TaskTypeQuery, Source: commonExecution.ModuleDevelop, SourceTaskID: sourceID, Status: commonExecution.ExecutionStatusSuccess, TriggerType: commonExecution.TriggerTypeManual, TriggeredBy: &triggeredA, ActorPrincipalID: &principalA, ActorTenantMembershipID: &membership, IssuedAuthorizationVersion: &version, CreatedAt: now.Add(-time.Minute), UpdatedAt: now},
		{TenantID: 7, ExecutionID: "actor-b-new", Module: commonExecution.ModuleDevelop, TaskType: commonExecution.TaskTypeQuery, Source: commonExecution.ModuleDevelop, SourceTaskID: sourceID, Status: commonExecution.ExecutionStatusSuccess, TriggerType: commonExecution.TriggerTypeManual, TriggeredBy: &triggeredB, ActorPrincipalID: &principalB, ActorTenantMembershipID: &membership, IssuedAuthorizationVersion: &version, CreatedAt: now, UpdatedAt: now},
		{TenantID: 7, ExecutionID: "actor-a-latest", Module: commonExecution.ModuleDevelop, TaskType: commonExecution.TaskTypeQuery, Source: commonExecution.ModuleDevelop, SourceTaskID: sourceID, Status: commonExecution.ExecutionStatusSuccess, TriggerType: commonExecution.TriggerTypeManual, TriggeredBy: &triggeredA, ActorPrincipalID: &principalA, ActorTenantMembershipID: &membership, IssuedAuthorizationVersion: &version, CreatedAt: now.Add(time.Second), UpdatedAt: now},
	}
	for i := range runs {
		if err := db.Create(&runs[i]).Error; err != nil {
			t.Fatal(err)
		}
	}

	items := []models.DevTask{{ID: task.ID, TenantID: task.TenantID, DevType: task.DevType}}
	repo := NewDevTaskRepository(db)
	if err := repo.PopulateLatestExecutionsForActor(items, 7, principalA, membership, version, commonExecution.TaskTypeQuery); err != nil {
		t.Fatal(err)
	}
	if items[0].LastExecutionID == nil || *items[0].LastExecutionID != "actor-a-latest" {
		t.Fatalf("actor A latest execution = %#v, want actor-a-latest", items[0])
	}
	if err := repo.PopulateLatestExecutionsForActor(items, 7, principalB, membership, version, commonExecution.TaskTypeQuery); err != nil {
		t.Fatal(err)
	}
	if items[0].LastExecutionID == nil || *items[0].LastExecutionID != "actor-b-new" {
		t.Fatalf("actor B latest execution = %#v, want actor-b-new", items[0])
	}
}

func runLatestTaskExecutionCases(t *testing.T, db *gorm.DB) {
	t.Helper()
	tenant := int(time.Now().UnixNano()%100000000 + 50000)
	now := time.Now().UTC().Truncate(time.Microsecond)
	sourceID := "301"
	stale := "stale-cache"
	items := []models.DevTask{{ID: 301, TenantID: uint(tenant), DevType: "query", LastExecutionID: &stale, LastExecutionStatus: "success", LastRunAt: &now}, {ID: 302, TenantID: uint(tenant), DevType: "workflow", LastExecutionID: &stale}}
	var older commonExecution.TaskExecution
	for i, tc := range []struct {
		tenant               int
		module, task, status string
		at                   time.Time
	}{
		{tenant, "develop", "query", "success", now.Add(-time.Hour)},
		{tenant, "develop", "query", "running", now.Add(-time.Minute)},
		{tenant, "develop", "query", "pending", now},
		{tenant + 1, "develop", "query", "success", now.Add(time.Hour)},
		{tenant, "transfer", "query", "success", now.Add(time.Hour)},
		{tenant, "develop", "script", "success", now.Add(time.Hour)},
	} {
		row := commonExecution.TaskExecution{TenantID: tc.tenant, ExecutionID: uuid.NewString(), Module: tc.module, TaskType: tc.task, Source: "develop", SourceTaskID: &sourceID, Status: tc.status, TriggerType: commonExecution.TriggerTypeManual, CreatedAt: tc.at, UpdatedAt: now}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			older = row
		}
	}
	repo := NewDevTaskRepository(db)
	if err := repo.PopulateLatestExecutions(items, uint(tenant)); err != nil {
		t.Fatal(err)
	}
	if items[0].LastExecutionID == nil || items[0].LastExecutionStatus != "pending" || !items[0].LastRunAt.Equal(now) {
		t.Fatalf("latest queued execution: %#v", items[0])
	}
	queued := *items[0].LastExecutionID
	if items[1].LastExecutionID != nil || items[1].LastRunAt != nil || items[1].LastExecutionStatus != "" {
		t.Fatal("stale cache substituted for absent execution")
	}
	// Finishing an older execution cannot reorder admission history.
	if err := db.Model(&older).Updates(map[string]interface{}{"status": "success", "completed_at": now.Add(time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.PopulateLatestExecutions(items, uint(tenant)); err != nil {
		t.Fatal(err)
	}
	if *items[0].LastExecutionID != queued {
		t.Fatal("old completion replaced queued execution")
	}
	newest := commonExecution.TaskExecution{TenantID: tenant, ExecutionID: uuid.NewString(), Module: "develop", TaskType: "query", Source: "orchestrator", SourceTaskID: &sourceID, Status: "running", TriggerType: commonExecution.TriggerTypeManual, CreatedAt: now, UpdatedAt: now}
	if err := db.Create(&newest).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.PopulateLatestExecutions(items, uint(tenant)); err != nil {
		t.Fatal(err)
	}
	if *items[0].LastExecutionID != newest.ExecutionID || items[0].LastExecutionStatus != "running" {
		t.Fatal("same-time id ordering or running execution lost")
	}
	if err := db.Where("tenant_id IN ?", []int{tenant, tenant + 1}).Delete(&commonExecution.TaskExecution{}).Error; err != nil {
		t.Fatal(err)
	}
}
