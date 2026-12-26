package service

import (
	"testing"
	"time"

	commonExecution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/orchestrator/internal/models"
)

func TestRecoverManualReusesVerifiedDevelopOutputAndIsIdempotent(t *testing.T) {
	db := newOrchestratorExecutionServiceTestDB(t)
	steps := models.Steps{
		{ID: "query", Name: "Query", Provider: commonExecution.ModuleDevelop, TaskType: commonExecution.TaskTypeQuery, TaskID: 41},
		{ID: "save", Name: "Save", Provider: commonExecution.ModuleDevelop, TaskType: commonExecution.TaskTypeWorkflow, TaskID: 42, DependsOn: []string{"query"}},
	}
	if err := db.Create(&models.Orchestration{ID: 41, TenantID: 7, Name: "Recovery", Steps: steps, EditorLayout: commonModels.JSONMap{}}).Error; err != nil {
		t.Fatal(err)
	}
	s := NewExecutionService(db)
	source, err := s.CreateExecutionWithContext(t.Context(), 41, 7, commonExecution.TriggerTypeManual, commonExecution.ModuleOrchestrator, nil, ExecutionActor{PrincipalID: 9, TenantMembershipID: 19, AuthorizationVersion: 3})
	if err != nil {
		t.Fatal(err)
	}
	childID := "develop-child-recovery-1"
	started := time.Now().UTC().Add(-time.Minute)
	child := &commonExecution.TaskExecution{TenantID: 7, ExecutionID: childID, Module: commonExecution.ModuleDevelop, TaskType: commonExecution.TaskTypeQuery, Source: commonExecution.ModuleOrchestrator, Status: commonExecution.ExecutionStatusSuccess, ExecutionBoundary: commonExecution.ExecutionBoundaryBounded, TriggerType: commonExecution.TriggerTypeManual, Metadata: commonModels.JSONMap{"outputs": commonModels.JSONMap{"row_count": 3}}, CreatedAt: started, UpdatedAt: started}
	if err := db.Create(child).Error; err != nil {
		t.Fatal(err)
	}
	results := models.StepResults{
		"query": {Status: "success", Phase: "terminal", Result: map[string]interface{}{"execution_id": childID}, StartedAt: started, EndedAt: started.Add(time.Second), Duration: 1000},
		"save":  {Status: "failed", Phase: "terminal", ErrorCode: "orchestrator.execution.child_failed", StartedAt: started, EndedAt: started.Add(time.Second), Duration: 1000},
	}
	if err := db.Model(&commonExecution.TaskExecution{}).Where("execution_id = ?", source.ExecutionID).Updates(map[string]interface{}{"status": commonExecution.ExecutionStatusFailed, "error_details": commonModels.JSONMap{"code": "orchestrator.execution.child_failed"}, "metadata": commonModels.JSONMap{"step_results": results}}).Error; err != nil {
		t.Fatal(err)
	}

	recovered, err := s.RecoverManual(t.Context(), source.ExecutionID, 7, ExecutionActor{PrincipalID: 10, TenantMembershipID: 20, AuthorizationVersion: 4})
	if err != nil {
		t.Fatal(err)
	}
	if recovered.Execution.ExecutionID == source.ExecutionID || recovered.Execution.RetryOfExecutionID == nil || *recovered.Execution.RetryOfExecutionID != source.ExecutionID || recovered.StartStep != "save" || len(recovered.ReusedSteps) != 1 || recovered.ReusedSteps[0] != "query" {
		t.Fatalf("unexpected recovery: %+v", recovered)
	}
	if recovered.Execution.Status != commonExecution.ExecutionStatusPending || recovered.Execution.StartedAt != nil || recovered.Execution.CompletedAt != nil {
		t.Fatalf("recovery lifecycle facts = %+v", recovered.Execution)
	}
	second, err := s.RecoverManual(t.Context(), source.ExecutionID, 7, ExecutionActor{PrincipalID: 11, TenantMembershipID: 21, AuthorizationVersion: 5})
	if err != nil {
		t.Fatal(err)
	}
	if second.Execution.ExecutionID != recovered.Execution.ExecutionID {
		t.Fatalf("duplicate recovery created %s, want %s", second.Execution.ExecutionID, recovered.Execution.ExecutionID)
	}
	var count int64
	if err := db.Model(&commonExecution.TaskExecution{}).Where("retry_of_execution_id = ?", source.ExecutionID).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("recovery count=%d err=%v", count, err)
	}
}

func TestRecoverManualRejectsUncertainDispatch(t *testing.T) {
	db := newOrchestratorExecutionServiceTestDB(t)
	steps := models.Steps{{ID: "step", Name: "Step", Provider: "quality", TaskType: "check", TaskID: 1}}
	if err := db.Create(&models.Orchestration{ID: 42, TenantID: 8, Name: "Uncertain", Steps: steps, EditorLayout: commonModels.JSONMap{}}).Error; err != nil {
		t.Fatal(err)
	}
	s := NewExecutionService(db)
	source, err := s.CreateExecutionWithContext(t.Context(), 42, 8, commonExecution.TriggerTypeManual, commonExecution.ModuleOrchestrator, nil, ExecutionActor{PrincipalID: 9, TenantMembershipID: 19, AuthorizationVersion: 3})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&commonExecution.TaskExecution{}).Where("execution_id = ?", source.ExecutionID).Updates(map[string]interface{}{"status": commonExecution.ExecutionStatusFailed, "error_details": commonModels.JSONMap{"code": "orchestrator.execution.dispatch_uncertain"}}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecoverManual(t.Context(), source.ExecutionID, 8, ExecutionActor{PrincipalID: 9, TenantMembershipID: 19, AuthorizationVersion: 3}); err == nil {
		t.Fatal("uncertain dispatch was recoverable")
	}
}
