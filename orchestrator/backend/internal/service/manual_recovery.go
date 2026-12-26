package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	commonExecution "github.com/addp/common/execution"
	commonI18n "github.com/addp/common/middleware/i18n"
	commonModels "github.com/addp/common/models"
	"github.com/addp/orchestrator/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ManualRecovery describes the newly-created execution and the durable facts
// copied from its predecessor. It deliberately contains no owner-private data.
type ManualRecovery struct {
	Execution       *commonExecution.TaskExecution
	SourceExecution string
	StartStep       string
	ReusedSteps     []string
	Existing        bool
}

var (
	ErrManualRecoveryUnavailable = errors.New("manual recovery is unavailable for this execution")
)

// RecoverManual creates one new pending execution from a failed root
// orchestration. All admission facts, version checks and duplicate prevention
// are performed in one transaction. No child request is sent here.
func (s *ExecutionService) RecoverManual(ctx context.Context, sourceID string, tenantID uint, actor ExecutionActor) (*ManualRecovery, error) {
	if tenantID == 0 || strings.TrimSpace(sourceID) == "" || actor.PrincipalID <= 0 || actor.TenantMembershipID <= 0 || actor.AuthorizationVersion <= 0 {
		return nil, fmt.Errorf("%w: invalid recovery identity", ErrManualRecoveryUnavailable)
	}
	var recovery *ManualRecovery
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing commonExecution.TaskExecution
		if err := tx.Where("tenant_id = ? AND module = ? AND task_type = ? AND retry_of_execution_id = ?", tenantID, commonExecution.ModuleOrchestrator, commonExecution.TaskTypeOrchestration, sourceID).Order("created_at ASC, id ASC").First(&existing).Error; err == nil {
			startStep, reusedSteps := recoverySummary(existing.Metadata)
			recovery = &ManualRecovery{Execution: &existing, SourceExecution: sourceID, Existing: true, StartStep: startStep, ReusedSteps: reusedSteps}
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		var source commonExecution.TaskExecution
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND execution_id = ? AND module = ? AND task_type = ?", tenantID, sourceID, commonExecution.ModuleOrchestrator, commonExecution.TaskTypeOrchestration).First(&source).Error; err != nil {
			return err
		}
		// The first lookup is a fast idempotent path. Recheck after locking the
		// source because two transactions can otherwise pass the empty lookup
		// before either one commits its recovery row.
		if err := tx.Where("tenant_id = ? AND module = ? AND task_type = ? AND retry_of_execution_id = ?", tenantID, commonExecution.ModuleOrchestrator, commonExecution.TaskTypeOrchestration, sourceID).Order("created_at ASC, id ASC").First(&existing).Error; err == nil {
			startStep, reusedSteps := recoverySummary(existing.Metadata)
			recovery = &ManualRecovery{Execution: &existing, SourceExecution: sourceID, Existing: true, StartStep: startStep, ReusedSteps: reusedSteps}
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if source.ParentExecutionID != nil || (source.Status != commonExecution.ExecutionStatusFailed && source.Status != commonExecution.ExecutionStatusTimeout) {
			return fmt.Errorf("%w: source must be a failed root execution", ErrManualRecoveryUnavailable)
		}
		if code, _ := source.ErrorDetails["code"].(string); code == "orchestrator.execution.dispatch_uncertain" || code == "orchestrator.execution.lease_expired" || code == "orchestrator.execution.coordinator_stopped" {
			return fmt.Errorf("%w: source failure has uncertain dispatch or lease state", ErrManualRecoveryUnavailable)
		}
		plan, err := readExecutionPlan(source.ExecutionConfig)
		if err != nil {
			return fmt.Errorf("%w: frozen execution plan is invalid", ErrManualRecoveryUnavailable)
		}
		if err := s.sameCurrentDefinition(tx, source); err != nil {
			return err
		}
		results, err := readStepResults(source.Metadata)
		if err != nil {
			return fmt.Errorf("%w: step state is invalid", ErrManualRecoveryUnavailable)
		}
		failedIndex := -1
		for i, step := range plan.Steps {
			result, ok := results[step.ID]
			if ok && result.Status == "failed" {
				if result.Phase != "terminal" || failedIndex >= 0 {
					return fmt.Errorf("%w: failed step state is not a single terminal boundary", ErrManualRecoveryUnavailable)
				}
				failedIndex = i
			}
			if failedIndex >= 0 && i > failedIndex && ok && result.Status != "" {
				return fmt.Errorf("%w: later step already has execution facts", ErrManualRecoveryUnavailable)
			}
		}
		if failedIndex < 0 {
			return fmt.Errorf("%w: no recoverable failed step", ErrManualRecoveryUnavailable)
		}
		failed := results[plan.Steps[failedIndex].ID]
		if failed.ErrorCode == "orchestrator.execution.step_timeout" {
			return fmt.Errorf("%w: child timeout requires status reconciliation first", ErrManualRecoveryUnavailable)
		}

		reused := make(models.StepResults, failedIndex)
		reusedIDs := make([]string, 0, failedIndex)
		developVerified := 0
		for i := 0; i < failedIndex; i++ {
			step := plan.Steps[i]
			result, ok := results[step.ID]
			if !ok || result.Status != "success" {
				return fmt.Errorf("%w: upstream step %s is not successful", ErrManualRecoveryUnavailable, step.ID)
			}
			childID, ok := result.Result["execution_id"].(string)
			if !ok || strings.TrimSpace(childID) == "" {
				return fmt.Errorf("%w: upstream step %s has no stable child execution", ErrManualRecoveryUnavailable, step.ID)
			}
			var child commonExecution.TaskExecution
			if err := tx.Where("tenant_id = ? AND execution_id = ?", tenantID, childID).First(&child).Error; err != nil || child.Status != commonExecution.ExecutionStatusSuccess {
				return fmt.Errorf("%w: upstream child %s is not a durable success", ErrManualRecoveryUnavailable, childID)
			}
			if step.Provider == commonExecution.ModuleDevelop {
				outputs, ok := child.Metadata["outputs"].(map[string]interface{})
				if !ok || len(outputs) == 0 {
					if typed, typedOK := child.Metadata["outputs"].(commonModels.JSONMap); !typedOK || len(typed) == 0 {
						return fmt.Errorf("%w: Develop output for step %s is not available for reuse", ErrManualRecoveryUnavailable, step.ID)
					}
				}
				developVerified++
			}
			result.Phase = "reused"
			result.Result = cloneMap(result.Result)
			result.Result["reused_from_execution_id"] = source.ExecutionID
			reused[step.ID] = result
			reusedIDs = append(reusedIDs, step.ID)
		}

		config := cloneMap(source.ExecutionConfig)
		delete(config, commonExecution.DisplayLanguageKey)
		delete(config, commonExecution.ObservabilityKey)
		item := &commonExecution.TaskExecution{
			TenantID: source.TenantID, ExecutionID: uuidNew(), Module: commonExecution.ModuleOrchestrator, TaskType: commonExecution.TaskTypeOrchestration,
			Source: source.Source, SourceTaskID: cloneString(source.SourceTaskID), SourceTaskName: cloneString(source.SourceTaskName), Status: commonExecution.ExecutionStatusPending,
			ExecutionBoundary: commonExecution.ExecutionBoundaryBounded, RetryOfExecutionID: cloneStringPtr(source.ExecutionID), TriggerType: source.TriggerType,
			TriggeredBy: intPtr(int(actor.PrincipalID)), ActorPrincipalID: &actor.PrincipalID, ActorTenantMembershipID: &actor.TenantMembershipID, IssuedAuthorizationVersion: &actor.AuthorizationVersion,
			ExecutionConfig: config, Metadata: commonModels.JSONMap{"step_results": mustJSONMap(reused), "recovery_reason": "manual_failed_step", "recovered_from_execution_id": source.ExecutionID, "recovery_attempt": 1, "recovery_start_step": plan.Steps[failedIndex].ID, "recovery_reused_steps": len(reusedIDs), "recovery_develop_outputs_verified": developVerified},
			CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		}
		if err := commonExecution.FreezeDisplayLanguage(item, commonI18n.Language(ctx)); err != nil {
			return err
		}
		if err := commonExecution.CreatePending(ctx, tx, item); err != nil {
			return err
		}
		recovery = &ManualRecovery{Execution: item, SourceExecution: source.ExecutionID, StartStep: plan.Steps[failedIndex].ID, ReusedSteps: reusedIDs}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return recovery, nil
}

func (s *ExecutionService) sameCurrentDefinition(tx *gorm.DB, source commonExecution.TaskExecution) error {
	id, err := commonExecution.ParseSourceTaskIDUint(source.SourceTaskID)
	if err != nil {
		return fmt.Errorf("%w: source task identity is invalid", ErrManualRecoveryUnavailable)
	}
	var current models.Orchestration
	if err := tx.Where("id = ? AND tenant_id = ?", id, source.TenantID).First(&current).Error; err != nil {
		return fmt.Errorf("%w: current orchestration is unavailable", ErrManualRecoveryUnavailable)
	}
	currentConfig, err := freezePlan(current.Steps, current.Production)
	if err != nil || !samePlanConfig(source.ExecutionConfig, currentConfig) {
		return fmt.Errorf("%w: orchestration definition has changed", ErrManualRecoveryUnavailable)
	}
	return nil
}

func samePlanConfig(a, b commonModels.JSONMap) bool {
	a = cloneMap(a)
	b = cloneMap(b)
	delete(a, commonExecution.DisplayLanguageKey)
	delete(a, commonExecution.ObservabilityKey)
	delete(b, commonExecution.DisplayLanguageKey)
	delete(b, commonExecution.ObservabilityKey)
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}

func cloneMap(value commonModels.JSONMap) commonModels.JSONMap {
	data, _ := json.Marshal(value)
	var out commonModels.JSONMap
	_ = json.Unmarshal(data, &out)
	if out == nil {
		out = commonModels.JSONMap{}
	}
	return out
}
func mustJSONMap(value models.StepResults) commonModels.JSONMap {
	data, _ := json.Marshal(value)
	var out commonModels.JSONMap
	_ = json.Unmarshal(data, &out)
	return out
}
func cloneString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
func cloneStringPtr(value string) *string { copy := value; return &copy }
func intPtr(value int) *int               { return &value }
func uuidNew() string                     { return uuid.NewString() }
func recoveryString(metadata commonModels.JSONMap, key string) string {
	value, _ := metadata[key].(string)
	return value
}

func recoverySummary(metadata commonModels.JSONMap) (string, []string) {
	startStep := recoveryString(metadata, "recovery_start_step")
	results, err := readStepResults(metadata)
	if err != nil {
		return startStep, nil
	}
	reused := make([]string, 0, len(results))
	for stepID, result := range results {
		if result.Phase == "reused" {
			reused = append(reused, stepID)
		}
	}
	sort.Strings(reused)
	return startStep, reused
}
