package execution

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/addp/common/models"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestExecutionAuthorizationFactsMigrationAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("ADDP_TEST_EXECUTION_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("ADDP_TEST_EXECUTION_POSTGRES_DSN is not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open PostgreSQL: %v", err)
	}
	if err := db.Exec("DROP SCHEMA IF EXISTS common CASCADE").Error; err != nil {
		t.Fatalf("reset common schema: %v", err)
	}
	t.Cleanup(func() { _ = db.Exec("DROP SCHEMA IF EXISTS common CASCADE").Error })

	if err := EnsureStore(db); err != nil {
		t.Fatalf("EnsureStore: %v", err)
	}
	now := time.Now().UTC()
	plain := &TaskExecution{
		TenantID: 7, ExecutionID: "00000000-0000-0000-0000-000000000001",
		Module: ModuleDevelop, TaskType: TaskTypeWorkflow, Source: ModuleDevelop,
		Status: ExecutionStatusPending, TriggerType: TriggerTypeManual, CreatedAt: now, UpdatedAt: now,
	}
	if err := NewTaskExecutionRepository(db).Create(context.Background(), plain); err != nil {
		t.Fatalf("create execution without authorization: %v", err)
	}
	eventTriggered := &TaskExecution{
		TenantID: 7, ExecutionID: "00000000-0000-0000-0000-000000000005",
		Module: ModuleSecurity, TaskType: TaskTypeSensitiveDataDiscovery, Source: ModuleSecurity,
		Status: ExecutionStatusPending, TriggerType: TriggerTypeEvent, CreatedAt: now, UpdatedAt: now,
	}
	if err := NewTaskExecutionRepository(db).Create(context.Background(), eventTriggered); err != nil {
		t.Fatalf("create event-triggered execution: %v", err)
	}

	principalID := int64(11)
	partial := &TaskExecution{
		TenantID: 7, ExecutionID: "00000000-0000-0000-0000-000000000002",
		Module: ModuleDevelop, TaskType: TaskTypeQuery, Source: ModuleDevelop,
		Status: ExecutionStatusPending, TriggerType: TriggerTypeManual,
		ActorPrincipalID: &principalID, CreatedAt: now, UpdatedAt: now,
	}
	if err := NewTaskExecutionRepository(db).Create(context.Background(), partial); err == nil {
		t.Fatal("partial execution authorization tuple was accepted")
	}

	membershipID, version := int64(13), int64(17)
	lineageOnly := &TaskExecution{
		TenantID: 7, ExecutionID: "00000000-0000-0000-0000-000000000004",
		Module: ModuleDevelop, TaskType: TaskTypeQuery, Source: ModuleOrchestrator,
		Status: ExecutionStatusPending, TriggerType: TriggerTypeManual,
		ActorPrincipalID: &principalID, ActorTenantMembershipID: &membershipID,
		IssuedAuthorizationVersion: &version, CreatedAt: now, UpdatedAt: now,
	}
	if err := NewTaskExecutionRepository(db).Create(context.Background(), lineageOnly); err != nil {
		t.Fatalf("create execution with authorization lineage: %v", err)
	}

	authorizationID := int64(19)
	expiresAt := now.Add(5 * time.Minute)
	authorized := &TaskExecution{
		TenantID: 7, ExecutionID: "00000000-0000-0000-0000-000000000003",
		Module: ModuleDevelop, TaskType: TaskTypeQuery, Source: ModuleDevelop,
		Status: ExecutionStatusPending, TriggerType: TriggerTypeManual,
		ActorPrincipalID: &principalID, ActorTenantMembershipID: &membershipID,
		IssuedAuthorizationVersion: &version, ExecutionAuthorizationID: &authorizationID,
		AuthorizationExpiresAt: &expiresAt,
		CreatedAt:              now, UpdatedAt: now,
	}
	if err := NewTaskExecutionRepository(db).Create(context.Background(), authorized); err != nil {
		t.Fatalf("create authorized execution: %v", err)
	}

	t.Run("restricted owner projection", func(t *testing.T) {
		if err := EnsureStore(db); err != nil {
			t.Fatal(err)
		}
		if err := ForOwner(db, ModuleDevelop).Error; err == nil {
			t.Fatal("unregistered owner fell back to the global table")
		}
		scope := ForOwner(db, AudienceKnowledge)
		var count int64
		if err := scope.Model(&TaskExecution{}).Count(&count).Error; err != nil || count != 0 {
			t.Fatal("foreign execution visible", count, err)
		}
		batch := "10000000-0000-4000-8000-000000000001"
		actor := int(principalID)
		item := TaskExecution{TenantID: 7, ExecutionID: "10000000-0000-4000-8000-000000000002",
			Module: AudienceKnowledge, Source: AudienceKnowledge, TaskType: TaskTypeKnowledgeBatchIndex,
			TriggerType: TriggerTypeManual, ExecutionBoundary: ExecutionBoundaryBounded, MaxAttempts: 1,
			Status: ExecutionStatusPending, SourceTaskID: &batch, TriggeredBy: &actor,
			ActorPrincipalID: &principalID, ActorTenantMembershipID: &membershipID, IssuedAuthorizationVersion: &version,
			ExecutionConfig: models.JSONMap{"batch_id": batch}, Metadata: models.JSONMap{"knowledge_reservations": map[string]bool{}}}
		if err := CreateOwnerPending(t.Context(), db, AudienceKnowledge, &item); err != nil {
			t.Fatal(err)
		}
		if err := scope.Model(&TaskExecution{}).Where("task_executions.execution_id=?", item.ExecutionID).Count(&count).Error; err != nil || count != 1 {
			t.Fatal("missing owner execution", count, err)
		}
		if err := scope.Model(&TaskExecution{}).Where("execution_id=?", item.ExecutionID).Update("module", ModuleDevelop).Error; err == nil {
			t.Fatal("owner escaped check option")
		}
		if err := scope.Model(&TaskExecution{}).Where("execution_id=?", item.ExecutionID).Update("source", ModuleDevelop).Error; err == nil {
			t.Fatal("source escaped check option")
		}
		item.ExecutionAuthorizationID = &authorizationID
		item.ID = 0
		item.ExecutionID = "10000000-0000-4000-8000-000000000003"
		if err := CreateOwnerPending(t.Context(), db, AudienceKnowledge, &item); err == nil {
			t.Fatal("accepted pre-bound authorization")
		}
	})
}
