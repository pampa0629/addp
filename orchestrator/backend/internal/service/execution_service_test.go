package service

import (
	"context"
	"errors"
	"testing"
	"time"

	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestExecutionLifecycleUsesRealStartAndTerminalTimes(t *testing.T) {
	db := newOrchestratorExecutionServiceTestDB(t)
	if err := db.Exec(`INSERT INTO orchestrator.orchestrations
		(id, tenant_id, name, steps, enabled, schedule, created_at, updated_at)
		VALUES (11, 7, 'daily orchestration', CAST('[{"id":"s1","name":"Step","provider":"meta","task_type":"scan","task_id":1}]' AS BLOB), false, '', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`).Error; err != nil {
		t.Fatalf("insert orchestration: %v", err)
	}
	service := NewExecutionService(db)
	actor := ExecutionActor{PrincipalID: 9, TenantMembershipID: 19, AuthorizationVersion: 3}
	if _, err := service.CreateExecutionWithContext(context.Background(), 11, 8, commonExecution.TriggerTypeManual, commonExecution.ModuleOrchestrator, nil, actor); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("cross-tenant CreateExecution error = %v, want record not found", err)
	}
	if _, err := service.CreateExecutionWithContext(context.Background(), 11, 0, commonExecution.TriggerTypeManual, commonExecution.ModuleOrchestrator, nil, actor); err == nil {
		t.Fatal("tenant-less CreateExecution error is nil")
	}
	execution, err := service.CreateExecutionWithContext(
		context.Background(), 11, 7, commonExecution.TriggerTypeManual,
		commonExecution.ModuleOrchestrator, nil, actor,
	)
	if err != nil {
		t.Fatalf("CreateExecutionWithContext: %v", err)
	}
	if execution.Status != commonExecution.ExecutionStatusPending || execution.StartedAt != nil {
		t.Fatalf("created execution status=%s started_at=%v, want pending nil", execution.Status, execution.StartedAt)
	}
	if execution.SourceTaskID == nil || *execution.SourceTaskID != "11" || execution.SourceTaskName == nil || *execution.SourceTaskName == "" {
		t.Fatalf("persistent task identity = id:%v name:%v", execution.SourceTaskID, execution.SourceTaskName)
	}
	if execution.ParentExecutionID != nil {
		t.Fatalf("parent_execution_id = %v, want nil", execution.ParentExecutionID)
	}
	if _, err := service.GetExecution(context.Background(), uint(execution.ID), 0); err == nil {
		t.Fatal("tenant-less GetExecution error is nil")
	}
	if _, err := service.GetExecutionByExecutionID(context.Background(), execution.ExecutionID, 0); err == nil {
		t.Fatal("tenant-less GetExecutionByExecutionID error is nil")
	}
	if _, err := service.GetExecution(context.Background(), uint(execution.ID), 8); err == nil {
		t.Fatal("cross-tenant GetExecution error is nil")
	}
	if _, err := service.GetExecutionByExecutionID(context.Background(), execution.ExecutionID, 8); err == nil {
		t.Fatal("cross-tenant GetExecutionByExecutionID error is nil")
	}

	_, lease, err := service.ClaimNext(context.Background(), "test-owner", time.Minute)
	if err != nil || lease == nil {
		t.Fatalf("claim=%v err=%v", lease, err)
	}
	started, err := service.GetExecution(context.Background(), uint(execution.ID), 7)
	if err != nil {
		t.Fatalf("load running execution: %v", err)
	}
	if started.Status != commonExecution.ExecutionStatusRunning || started.StartedAt == nil {
		t.Fatalf("running execution status=%s started_at=%v", started.Status, started.StartedAt)
	}

	if err := service.FinishExecution(context.Background(), *lease, commonExecution.ExecutionStatusFailed, "orchestrator.execution.child_failed"); err != nil {
		t.Fatalf("FinishExecution: %v", err)
	}
	finished, err := service.GetExecution(context.Background(), uint(execution.ID), 7)
	if err != nil {
		t.Fatalf("load finished execution: %v", err)
	}
	if finished.CompletedAt == nil || finished.ExecutionTimeMs == nil || *finished.ExecutionTimeMs < 0 {
		t.Fatalf("terminal times completed_at=%v execution_time_ms=%v", finished.CompletedAt, finished.ExecutionTimeMs)
	}
	if finished.ErrorDetails["message"] != executionFailureMessage("orchestrator.execution.child_failed") {
		t.Fatalf("error_details = %#v", finished.ErrorDetails)
	}
}

func TestCreateExecutionWithContextInheritsActorFromRunningOrchestratorParent(t *testing.T) {
	db := newOrchestratorExecutionServiceTestDB(t)
	if err := db.Exec(`INSERT INTO orchestrator.orchestrations
		(id, tenant_id, name, steps, enabled, schedule, created_at, updated_at)
		VALUES (11, 7, 'parent orchestration', CAST('[{"id":"s1","name":"Step","provider":"meta","task_type":"scan","task_id":1}]' AS BLOB), false, '', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
		       (12, 7, 'child orchestration', CAST('[{"id":"s1","name":"Step","provider":"meta","task_type":"scan","task_id":1}]' AS BLOB), false, '', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`).Error; err != nil {
		t.Fatalf("insert orchestrations: %v", err)
	}
	principalID := int64(41)
	membershipID := int64(51)
	authorizationVersion := int64(6)
	parent := &commonExecution.TaskExecution{
		TenantID: 7, ExecutionID: "11111111-1111-4111-8111-111111111111",
		Module: commonExecution.ModuleOrchestrator, TaskType: commonExecution.TaskTypeOrchestration,
		Source: commonExecution.ModuleOrchestrator, Status: commonExecution.ExecutionStatusRunning,
		TriggerType: commonExecution.TriggerTypeManual,
		TriggeredBy: func() *int { v := int(principalID); return &v }(), ActorPrincipalID: &principalID, ActorTenantMembershipID: &membershipID,
		IssuedAuthorizationVersion: &authorizationVersion,
	}
	if err := commonExecution.FreezeDisplayLanguage(parent, "en"); err != nil {
		t.Fatal(err)
	}
	if err := commonExecution.NewTaskExecutionRepository(db).Create(context.Background(), parent); err != nil {
		t.Fatalf("create parent execution: %v", err)
	}

	executionService := NewExecutionService(db)
	child, err := executionService.CreateExecutionWithContext(
		context.Background(), 12, 7, commonExecution.TriggerTypeManual,
		commonExecution.ModuleOrchestrator, &parent.ExecutionID, ExecutionActor{},
	)
	if err != nil {
		t.Fatalf("CreateExecutionWithContext from parent: %v", err)
	}
	if child.ActorPrincipalID == nil || *child.ActorPrincipalID != principalID ||
		child.ActorTenantMembershipID == nil || *child.ActorTenantMembershipID != membershipID ||
		child.IssuedAuthorizationVersion == nil || *child.IssuedAuthorizationVersion != authorizationVersion {
		t.Fatalf("child actor facts = principal:%v membership:%v version:%v",
			child.ActorPrincipalID, child.ActorTenantMembershipID, child.IssuedAuthorizationVersion)
	}
}

func newOrchestratorExecutionServiceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:orchestrator_execution_contract?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS orchestrator").Error; err != nil {
		t.Fatalf("attach orchestrator schema: %v", err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatalf("ensure SQLite execution store: %v", err)
	}
	connection, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	connection.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = connection.Close() })
	statements := []string{
		`CREATE TABLE orchestrator.orchestrations (
 version INTEGER DEFAULT 1, base_revision INTEGER DEFAULT 0, release_number INTEGER DEFAULT 0, online BOOLEAN DEFAULT false, draft_enabled BOOLEAN DEFAULT false, draft_schedule TEXT, business_period TEXT, business_timezone TEXT,
			id INTEGER PRIMARY KEY, tenant_id INTEGER NOT NULL, name TEXT NOT NULL, description TEXT,
			steps JSON NOT NULL, editor_layout JSON NOT NULL DEFAULT '{}', enabled BOOLEAN, schedule TEXT, last_run_at DATETIME, next_run_at DATETIME,
			last_execution_id TEXT, last_execution_status TEXT, created_by INTEGER,
 authorization_ref TEXT, authorization_subject_id INTEGER, authorization_definition_hash TEXT, authorization_principal_id INTEGER, authorization_membership_id INTEGER, authorization_version INTEGER, authorized_at DATETIME,
			created_at DATETIME, updated_at DATETIME, deleted_at DATETIME
		)`,
	}
	for _, statement := range statements {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("create test table: %v", err)
		}
	}
	return db
}
