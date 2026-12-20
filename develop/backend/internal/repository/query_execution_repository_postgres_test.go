package repository

import (
	"context"
	"os"
	"testing"
	"time"

	commonExecution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestQueryExecutionEventsAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("DEVELOP_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("DEVELOP_POSTGRES_TEST_DSN is not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	database := func(t *testing.T) *gorm.DB {
		tx := db.Begin()
		if tx.Error != nil {
			t.Fatal(tx.Error)
		}
		t.Cleanup(func() {
			if err := tx.Rollback().Error; err != nil {
				t.Errorf("rollback Query event test transaction: %v", err)
			}
		})
		if err := commonExecution.EnsureStore(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Exec("CREATE SCHEMA IF NOT EXISTS develop").Error; err != nil {
			t.Fatal(err)
		}
		if err := tx.AutoMigrate(&models.DevTask{}, &models.FileExecution{}); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	t.Run("upgrade preserves saved definitions without inventing revisions", func(t *testing.T) {
		db := database(t)
		original := createQueryExecutionTestTask(t, db)
		if err := db.Exec("ALTER TABLE develop.dev_tasks DROP COLUMN version, DROP COLUMN production_bindings").Error; err != nil {
			t.Fatal(err)
		}
		if err := db.AutoMigrate(&models.DevTask{}, &models.DevTaskRevision{}, &models.TaskRelease{}); err != nil {
			t.Fatal(err)
		}
		repo := NewDevTaskRepository(db)
		// The upgraded column is appended, while fresh installations use model order.
		// Keep this projection independent of the connection's cached SELECT * plan.
		var stored models.DevTask
		err := db.Select("version", "content").Where("tenant_id = ?", original.TenantID).First(&stored, original.ID).Error
		if err != nil || stored.Version != 1 || stored.Content["query"] != "SELECT 1" {
			t.Fatalf("existing draft: %v %v", stored, err)
		}
		list, err := repo.ListRevisions(t.Context(), original.TenantID, original.ID, 1, 10)
		if err != nil || list.Total != 0 {
			t.Fatalf("unexpected revisions: %v %v", list, err)
		}
	})
	t.Run("immutable task revisions", func(t *testing.T) {
		db := database(t)
		if err := db.AutoMigrate(&models.DevTaskRevision{}, &models.TaskRelease{}); err != nil {
			t.Fatal(err)
		}
		if err := commonExecution.EnsureReleaseStore(db); err != nil {
			t.Fatal(err)
		}
		checkRevisionStorage(t, db)
	})
	t.Run("latest task includes pending and running", func(t *testing.T) { runLatestTaskExecutionCases(t, database(t)) })
	runExecutionEventCases(t, database)
	runQueryTraceCases(t, database)
}

func TestQueryExecutionQueueAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("DEVELOP_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("DEVELOP_POSTGRES_TEST_DSN is not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	if err := commonExecution.EnsureStore(tx); err != nil {
		t.Fatal(err)
	}

	// Verify the deployed GORM schema and persisted limits on PostgreSQL.
	if err := tx.Exec("CREATE SCHEMA IF NOT EXISTS develop").Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.AutoMigrate(&models.ExecutionPolicy{}); err != nil {
		t.Fatal(err)
	}
	policyRepo := NewExecutionPolicyRepository(tx)
	tenant := uint(time.Now().UnixNano()%1_000_000_000 + 100)
	policy := &models.ExecutionPolicy{ScopeType: "tenant", TenantID: &tenant, DefaultQueryTimeout: 30, MaxQueryTimeout: 300, QueryResultLimit: 500, UpdatedBy: 1}
	if err := policyRepo.Save(context.Background(), policy, 0); err != nil {
		t.Fatal(err)
	}
	if policy.QueryConcurrency != 20 || policy.QueryPerEngineConcurrency != 5 {
		t.Fatalf("schema defaults: %#v", policy)
	}
	version := policy.Version
	policy.QueryConcurrency, policy.QueryPerEngineConcurrency = 12, 3
	if err := policyRepo.Save(context.Background(), policy, version); err != nil {
		t.Fatal(err)
	}
	storedPolicy, err := NewExecutionPolicyRepository(tx).Get(context.Background(), "tenant", &tenant)
	if err != nil || storedPolicy.QueryConcurrency != 12 || storedPolicy.QueryPerEngineConcurrency != 3 {
		t.Fatalf("persisted policy: %#v %v", storedPolicy, err)
	}

	createdAt := time.Unix(1, 0).UTC()
	for index, source := range []string{commonExecution.ModuleDevelop, commonExecution.ModuleOrchestrator} {
		execution := &commonExecution.TaskExecution{
			TenantID: int(tenant) + index, ExecutionID: uuid.NewString(),
			Module: commonExecution.ModuleDevelop, TaskType: commonExecution.TaskTypeQuery, Source: source,
			Status: commonExecution.ExecutionStatusPending, ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
			TriggerType: commonExecution.TriggerTypeManual, MaxAttempts: 1,
			CreatedAt: createdAt.Add(time.Duration(index) * time.Second), UpdatedAt: createdAt,
		}
		if err := tx.Create(execution).Error; err != nil {
			t.Fatal(err)
		}
	}
	repository := NewExecutionRepository(tx)
	for _, wantSource := range []string{commonExecution.ModuleDevelop, commonExecution.ModuleOrchestrator} {
		claimed, lease, err := repository.ClaimNext(
			commonExecution.TaskTypeQuery, context.Background(), "postgres-query-supervisor", time.Now().UTC(), time.Minute, nil)
		if err != nil || claimed == nil || lease == nil {
			t.Fatalf("claim = %#v %#v, %v", claimed, lease, err)
		}
		if claimed.Source != wantSource || claimed.Attempt != 1 || claimed.LeaseToken == nil {
			t.Fatalf("claimed execution = %#v", claimed)
		}
		if err := repository.CompleteWithLease(context.Background(), claimed, *lease, commonExecution.ExecutionStatusSuccess, time.Now().UTC(), nil); err != nil {
			t.Fatal(err)
		}
	}

	for index, engineID := range []int{9, 10} {
		execution := &commonExecution.TaskExecution{
			TenantID: int(tenant) + index, ExecutionID: uuid.NewString(),
			Module: commonExecution.ModuleDevelop, TaskType: commonExecution.TaskTypeQuery,
			Source: commonExecution.ModuleDevelop, Status: commonExecution.ExecutionStatusPending,
			ExecutionBoundary: commonExecution.ExecutionBoundaryBounded, TriggerType: commonExecution.TriggerTypeManual,
			ExecutionConfig: commonModels.JSONMap{"engine_id": engineID}, MaxAttempts: 1,
			CreatedAt: createdAt.Add(time.Duration(index+2) * time.Second), UpdatedAt: createdAt,
		}
		if err := tx.Create(execution).Error; err != nil {
			t.Fatal(err)
		}
	}
	claimed, lease, err := repository.ClaimNext(
		commonExecution.TaskTypeQuery, context.Background(), "postgres-query-supervisor", time.Now().UTC(), time.Minute, []uint{9},
	)
	if err != nil || claimed == nil || lease == nil {
		t.Fatalf("claim excluding engine 9 = %#v %#v, %v", claimed, lease, err)
	}
	engineID, ok := claimed.ExecutionConfig.GetInt("engine_id")
	if !ok || engineID != 10 {
		t.Fatalf("claimed engine_id = %d, %t; want 10", engineID, ok)
	}
	if err := repository.CompleteWithLease(context.Background(), claimed, *lease, commonExecution.ExecutionStatusSuccess, time.Now().UTC(), nil); err != nil {
		t.Fatal(err)
	}

	startedAt := time.Unix(3, 0).UTC()
	unleased := &commonExecution.TaskExecution{
		TenantID: int(tenant), ExecutionID: uuid.NewString(),
		Module: commonExecution.ModuleDevelop, TaskType: commonExecution.TaskTypeQuery, Source: commonExecution.ModuleDevelop,
		Status: commonExecution.ExecutionStatusRunning, ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
		TriggerType: commonExecution.TriggerTypeManual, StartedAt: &startedAt,
		CreatedAt: startedAt, UpdatedAt: startedAt,
	}
	if err := tx.Create(unleased).Error; err != nil {
		t.Fatal(err)
	}
	if count, err := repository.RecoverUnleased(context.Background(), time.Now().UTC(), 1); err != nil || count != 1 {
		t.Fatalf("recover unleased = %d, %v", count, err)
	}
	var stored commonExecution.TaskExecution
	if err := tx.Where("execution_id = ?", unleased.ExecutionID).First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != commonExecution.ExecutionStatusFailed || stored.ErrorDetails["code"] != "develop.query.lease_missing" {
		t.Fatalf("recovered execution = %#v", stored)
	}
}
