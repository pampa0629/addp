package execution

import (
	"errors"
	"fmt"
	"strings"

	commonapi "github.com/addp/common/api"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// InheritOrchestratorActor verifies an Orchestrator parent execution and copies
// its durable User authorization facts into a child execution. Callers must run
// this inside the same transaction that creates the child execution.
func InheritOrchestratorActor(tx *gorm.DB, execution *TaskExecution) error {
	if tx == nil || execution == nil || execution.TenantID <= 0 {
		return fmt.Errorf("orchestrator child execution context is required")
	}
	parentExecutionID := ""
	if execution.ParentExecutionID != nil {
		parentExecutionID = *execution.ParentExecutionID
	}
	parentExecutionID, err := NormalizeOrchestratorChildContext(execution.Source, parentExecutionID)
	if err != nil {
		return err
	}

	// Filter on parent lease facts without copying the token, plan or metadata.
	fields := []string{"tenant_id", "task_type", "triggered_by", "actor_principal_id", "actor_tenant_membership_id", "issued_authorization_version"}
	query := tx.Clauses(clause.Locking{Strength: "SHARE"}).
		Where("tenant_id = ? AND execution_id = ? AND module = ? AND status = ?",
			execution.TenantID, parentExecutionID, ModuleOrchestrator, ExecutionStatusRunning)
	transfer := execution.Module == ModuleTransfer && execution.TaskType == TaskTypeSync
	if transfer {
		if execution.TriggerType != TriggerTypeManual && execution.TriggerType != TriggerTypeScheduled {
			return commonapi.ErrForbidden
		}
		fields = append(fields, "lease_expires_at")
		query = query.Where("trigger_type = ? AND execution_boundary = ? AND attempt > 0 AND lease_owner <> '' AND lease_token IS NOT NULL",
			execution.TriggerType, ExecutionBoundaryBounded)
	}
	var parent TaskExecution
	if err := query.Select(fields).Take(&parent).Error; err != nil {
		if transfer && errors.Is(err, gorm.ErrRecordNotFound) {
			return commonapi.ErrForbidden
		}
		return fmt.Errorf("orchestration parent execution is unavailable: %w", err)
	}
	if transfer {
		if err := bindTransferDispatch(tx, execution); err != nil {
			return err
		}
		// A blocking lock can outlast the lease. Sample time after acquiring it.
		now, err := DatabaseNow(tx)
		if err != nil {
			return err
		}
		if parent.LeaseExpiresAt == nil || !parent.LeaseExpiresAt.After(now) {
			return commonapi.ErrForbidden
		}
	}
	if parent.TaskType != TaskTypeOrchestration {
		return fmt.Errorf("orchestration parent has an invalid task type")
	}
	if err := CopyActorOrigin(execution, &parent); err != nil {
		return err
	}
	execution.ParentExecutionID = &parentExecutionID
	return nil
}

// NormalizeOrchestratorChildContext validates the provenance fields accepted by
// every TaskProvider execution endpoint.
func NormalizeOrchestratorChildContext(source, parentExecutionID string) (string, error) {
	if strings.TrimSpace(source) != ModuleOrchestrator || strings.TrimSpace(parentExecutionID) == "" {
		return "", fmt.Errorf("orchestrator source and parent_execution_id are required")
	}
	parsedParentExecutionID, err := uuid.Parse(strings.TrimSpace(parentExecutionID))
	if err != nil {
		return "", fmt.Errorf("orchestrator parent execution id is invalid: %w", err)
	}
	return parsedParentExecutionID.String(), nil
}
