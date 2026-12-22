package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/httptrace"
	"github.com/addp/common/inference"
	commonModels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
	"gorm.io/gorm"
)

// ExecutionRepository owns the single durable queue for bounded Develop tasks.
// Owner state and closed events commit with the same fenced transaction.
type ExecutionRepository struct {
	db             *gorm.DB
	queryAdmission QueryAdmission
	cursorMu       sync.Mutex
	afterID        int64
	afterTime      time.Time
}

var executionTaskTypes = []string{commonExecution.TaskTypeQuery, commonExecution.TaskTypeWorkflow, commonExecution.TaskTypeScript}

func (r *ExecutionRepository) scoped() *gorm.DB {
	return r.db.Where("module = ? AND task_type IN ?", commonExecution.ModuleDevelop, executionTaskTypes)
}

// RecoverUnleased closes running Develop executions that predate or violate the
// lease protocol. A valid claim always writes the full lease identity in the
// same transaction as pending -> running.
func (r *ExecutionRepository) RecoverUnleased(ctx context.Context, now time.Time, limit int) (int, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	count := 0
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		items, err := commonExecution.FindUnleasedForUpdate(tx, commonExecution.ModuleDevelop, executionTaskTypes, limit)
		if err != nil {
			return err
		}
		for index := range items {
			item := &items[index]
			fields := map[string]interface{}{"progress": 100, "current_step": nil, "error_details": commonModels.JSONMap{"code": "develop." + item.TaskType + ".lease_missing", "message": "Develop execution has no valid lease; remote effects are not replayed"}}
			if err := commonExecution.FailUnleased(ctx, tx, item.ExecutionID, item.TenantID, item.Module, item.TaskType, fields); err != nil {
				return err
			}
			if err := updateDevTaskExecutionSummary(tx, item, commonExecution.ExecutionStatusFailed, now); err != nil {
				return err
			}
			count++
		}
		return nil
	})
	return count, err
}

func NewExecutionRepository(db *gorm.DB) *ExecutionRepository {
	return &ExecutionRepository{db: db}
}

// HasPending is only an idle hint. A positive result grants no lease or
// admission. ClaimNext still checks each candidate in its original transaction.
func (r *ExecutionRepository) HasPending(ctx context.Context) (bool, error) {
	var found int
	result := r.scoped().WithContext(ctx).Model(&commonExecution.TaskExecution{}).
		Where("execution_boundary = ? AND status = ?", commonExecution.ExecutionBoundaryBounded, commonExecution.ExecutionStatusPending).
		Select("1").Limit(1).Find(&found)
	return found == 1, result.Error
}

func (r *ExecutionRepository) ClaimNext(
	taskType string,
	ctx context.Context,
	workerID string,
	now time.Time,
	leaseDuration time.Duration,
	excludedEngineIDs []uint,
) (*commonExecution.TaskExecution, *commonExecution.Lease, error) {
	if !validExecutionTaskType(taskType) {
		return nil, nil, fmt.Errorf("unsupported Develop execution task type")
	}
	var execution *commonExecution.TaskExecution
	var lease *commonExecution.Lease
	var candidate *commonExecution.TaskExecution
	var deadline *time.Time
	var rejected bool
	if taskType == commonExecution.TaskTypeQuery {
		var err error
		candidate, deadline, rejected, err = r.nextQuery(ctx, excludedEngineIDs)
		if err != nil || candidate == nil {
			return nil, nil, err
		}
	}
	var stage *httptrace.ExecutionStage
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if taskType != commonExecution.TaskTypeQuery && len(excludedEngineIDs) != 0 {
			return fmt.Errorf("engine concurrency filter is query-only")
		}
		claimDB, filterErr := excludeQueryEngines(tx, excludedEngineIDs)
		if filterErr != nil {
			return filterErr
		}
		if taskType == commonExecution.TaskTypeWorkflow {
			// A registered file purpose cannot escape through the generic queue
			// before its original EA/scope admission. Other workflows, including
			// parent-derived execution paths, retain their existing claim rules.
			clock := fileAdmissionClock(tx)
			claimDB = claimDB.Where(`NOT EXISTS (
				SELECT 1 FROM develop.file_executions AS private_file
				WHERE private_file.execution_id = task_executions.execution_id AND private_file.tenant_id = task_executions.tenant_id
			) OR (
				execution_authorization_id IS NOT NULL AND authorization_expires_at > ` + clock + ` AND EXISTS (
					SELECT 1 FROM develop.file_executions AS private_file
					WHERE private_file.execution_id = task_executions.execution_id AND private_file.tenant_id = task_executions.tenant_id
					AND private_file.admission_state = 'ready' AND private_file.admission_expires_at > ` + clock + `
				)
			)`)
		}
		var err error
		options := commonExecution.ClaimOptions{
			Module: commonExecution.ModuleDevelop, TaskType: taskType,
			WorkerID: workerID, LeaseDuration: leaseDuration,
		}
		if candidate != nil {
			execution, lease, err = claimAdmittedQuery(ctx, tx, options, candidate, deadline, rejected)
		} else {
			execution, lease, err = commonExecution.ClaimNext(ctx, claimDB, options)
		}
		if err != nil || execution == nil {
			return err
		}
		stageCtx, started := queryExecutionStage(ctx, execution, httptrace.PhaseClaim)
		stage = started
		if stage.Reference() != nil {
			metadata := queryStageMetadata(execution.Metadata, stage)
			if err := commonExecution.UpdateWithLease(stageCtx, tx, *lease, map[string]interface{}{"metadata": metadata}); err != nil {
				return err
			}
			execution.Metadata = metadata
		}
		if err := commonExecution.AppendBoundedEvent(ctx, tx, *lease, commonExecution.EventInput{Kind: "started"}); err != nil {
			return err
		}
		return updateDevTaskExecutionSummary(tx, execution, commonExecution.ExecutionStatusRunning, now)
	})
	if execution != nil {
		endQueryExecutionStage(stage, execution.ExecutionID, commonExecution.ExecutionStatusSuccess, err)
	}
	return execution, lease, err
}

func excludeQueryEngines(tx *gorm.DB, engineIDs []uint) (*gorm.DB, error) {
	if len(engineIDs) == 0 {
		return tx, nil
	}
	switch tx.Dialector.Name() {
	case "postgres":
		return tx.Where(`COALESCE(
			CASE
				WHEN jsonb_typeof(execution_config -> 'engine_id') = 'number'
				THEN (execution_config ->> 'engine_id')::numeric
			END,
			-1
		) NOT IN ?`, engineIDs), nil
	case "mysql":
		return tx.Where(`COALESCE(CASE WHEN JSON_TYPE(JSON_EXTRACT(execution_config,'$.engine_id')) IN ('INTEGER','UNSIGNED INTEGER','DOUBLE','DECIMAL')
            THEN CAST(JSON_UNQUOTE(JSON_EXTRACT(execution_config,'$.engine_id')) AS DECIMAL(65,16)) END,-1) NOT IN ?`, engineIDs), nil
	case "sqlite":
		return tx.Where(`COALESCE(
			CASE
				WHEN json_type(execution_config, '$.engine_id') IN ('integer', 'real')
				THEN CAST(json_extract(execution_config, '$.engine_id') AS INTEGER)
			END,
			-1
		) NOT IN ?`, engineIDs), nil
	default:
		return nil, fmt.Errorf("Develop query engine concurrency is unsupported for %s", tx.Dialector.Name())
	}
}

func (r *ExecutionRepository) FailClaimed(
	ctx context.Context,
	execution *commonExecution.TaskExecution,
	lease commonExecution.Lease,
	code string,
	message string,
	completedAt time.Time,
) error {
	fields := map[string]interface{}{
		"progress":     100,
		"current_step": nil,
		"error_details": commonModels.JSONMap{
			"code": code, "message": message,
		},
	}
	return r.CompleteWithLease(ctx, execution, lease, commonExecution.ExecutionStatusFailed, completedAt, fields)
}

func (r *ExecutionRepository) Renew(ctx context.Context, lease commonExecution.Lease, duration time.Duration) error {
	var item commonExecution.TaskExecution
	if err := r.scoped().WithContext(ctx).Where("execution_id=? AND tenant_id=? AND attempt=? AND lease_token=? AND lease_owner=? AND status='running'", lease.ExecutionID, lease.TenantID, lease.Attempt, lease.Token, lease.Owner).Take(&item).Error; err != nil {
		return err
	}
	deadline, err := r.admit(ctx, &item)
	if err != nil {
		return err
	}
	return commonExecution.RenewLeaseBefore(ctx, r.scoped(), lease, duration, deadline)
}

func (r *ExecutionRepository) AttemptIsTerminal(ctx context.Context, lease commonExecution.Lease) (bool, error) {
	return commonExecution.AttemptIsTerminal(ctx, r.scoped(), lease)
}

func (r *ExecutionRepository) AttachAuthorizationWithLease(ctx context.Context, lease commonExecution.Lease, authorizationID int64, expiresAt time.Time) error {
	return commonExecution.AttachAuthorizationWithLease(ctx, r.scoped(), lease, authorizationID, expiresAt)
}

func (r *ExecutionRepository) UpdateProgressWithLease(ctx context.Context, lease commonExecution.Lease, progress int, currentStep string) error {
	if progress < 0 || progress > 100 {
		return fmt.Errorf("Develop execution progress must be between 0 and 100")
	}
	return commonExecution.UpdateWithEvent(ctx, r.scoped(), lease,
		map[string]interface{}{"progress": progress, "current_step": currentStep},
		commonExecution.EventInput{Kind: "progress", Counters: map[string]int64{"progress": int64(progress)}})
}

func (r *ExecutionRepository) CompleteWithLease(
	ctx context.Context,
	execution *commonExecution.TaskExecution,
	lease commonExecution.Lease,
	status string,
	completedAt time.Time,
	fields map[string]interface{},
) error {
	if execution == nil || execution.ExecutionID != lease.ExecutionID || execution.TenantID != lease.TenantID ||
		execution.Module != commonExecution.ModuleDevelop || !validExecutionTaskType(execution.TaskType) {
		return fmt.Errorf("Develop execution completion must match its execution lease")
	}
	var stage *httptrace.ExecutionStage
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := commonExecution.LockActiveLease(ctx, tx, lease); err != nil {
			return err
		}
		stageCtx := ctx
		if execution.TaskType == commonExecution.TaskTypeQuery {
			current, err := ownedQueryExecution(ctx, tx, lease)
			if err != nil {
				return err
			}
			stageCtx, stage = queryExecutionStage(ctx, current, httptrace.PhaseTerminal)
			fields, err = queryCompletionFields(current.Metadata, fields, stage)
			if err != nil {
				return err
			}
		}
		if err := updateDevTaskExecutionSummary(tx, execution, status, completedAt); err != nil {
			return err
		}
		return commonExecution.CompleteWithEvent(stageCtx, tx.Where("module = ? AND task_type = ?", commonExecution.ModuleDevelop, execution.TaskType), lease, status, fields)
	})
	endQueryExecutionStage(stage, execution.ExecutionID, status, err)
	return err
}

// RecoverExpired fails closed. Relation-result queries may already have
// partially written their runtime target and must be rerun by Orchestrator with
// a fresh target instead of replaying the same execution.
func (r *ExecutionRepository) RecoverExpired(ctx context.Context, now time.Time, limit int) (int, error) {
	count := 0
	var stages []struct {
		stage       *httptrace.ExecutionStage
		executionID string
	}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		items, err := commonExecution.FindExpiredForUpdate(ctx, tx, commonExecution.ExpiredOptions{
			Module: commonExecution.ModuleDevelop, TaskTypes: executionTaskTypes, Limit: limit,
		})
		if err != nil {
			return err
		}
		for i := range items {
			item := items[i]
			lease, err := commonExecution.LeaseFromExecution(item)
			if err != nil {
				return err
			}
			fields := map[string]interface{}{
				"error_details": commonModels.JSONMap{
					"code":    "develop." + item.TaskType + ".lease_expired",
					"message": "Develop execution lease expired; remote effects are not replayed automatically",
				},
			}
			stageCtx, stage := queryExecutionStage(ctx, &item, httptrace.PhaseTerminal)
			stages = append(stages, struct {
				stage       *httptrace.ExecutionStage
				executionID string
			}{stage, item.ExecutionID})
			if stage.Reference() != nil {
				fields["metadata"] = queryStageMetadata(item.Metadata, stage)
			}
			if err := commonExecution.FailExpiredWithEvent(stageCtx, tx, lease, fields); err != nil {
				return err
			}
			if err := updateDevTaskExecutionSummary(tx, &item, commonExecution.ExecutionStatusFailed, now); err != nil {
				return err
			}
			count++
		}
		return nil
	})
	for _, checkpoint := range stages {
		endQueryExecutionStage(checkpoint.stage, checkpoint.executionID, commonExecution.ExecutionStatusFailed, err)
	}
	return count, err
}

func updateDevTaskExecutionSummary(tx *gorm.DB, execution *commonExecution.TaskExecution, status string, at time.Time) error {
	if execution == nil || execution.SourceTaskID == nil {
		return nil
	}
	taskID, err := commonExecution.ParseSourceTaskIDUint(execution.SourceTaskID)
	if err != nil {
		return err
	}
	updates := map[string]interface{}{
		"last_execution_id":     execution.ExecutionID,
		"last_execution_status": status,
		"last_run_at":           at.UTC(),
	}
	query := tx.Model(&models.DevTask{}).Where("id = ? AND tenant_id = ?", taskID, execution.TenantID)
	if status != commonExecution.ExecutionStatusRunning {
		query = query.Where("last_execution_id = ?", execution.ExecutionID)
	}
	result := query.Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("Develop task %d execution summary no longer matches %s", taskID, execution.ExecutionID)
	}
	return nil
}

func validExecutionTaskType(value string) bool {
	return value == commonExecution.TaskTypeQuery || value == commonExecution.TaskTypeWorkflow || value == commonExecution.TaskTypeScript
}

// Merge owner-only facts under the same lease lock so a receipt cannot erase a live binding.
func (r *ExecutionRepository) updateWorkflowMetadata(ctx context.Context, lease commonExecution.Lease, change func(*gorm.DB, *commonExecution.TaskExecution) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		item, err := commonExecution.LockActiveLease(ctx, tx, lease)
		if err != nil {
			return err
		}
		if item.Module != commonExecution.ModuleDevelop || item.TaskType != commonExecution.TaskTypeWorkflow {
			return fmt.Errorf("expected Develop workflow lease")
		}
		if item.Metadata == nil {
			item.Metadata = commonModels.JSONMap{}
		}
		if err := change(tx, item); err != nil {
			return err
		}
		update := commonExecution.WithActiveLease(tx, lease).Updates(map[string]any{"metadata": item.Metadata})
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected != 1 {
			return fmt.Errorf("workflow lease changed")
		}
		return nil
	})
}

// RecordWorkflowReceipt records the remote identity without emitting a progress event.
func (r *ExecutionRepository) RecordWorkflowReceipt(ctx context.Context, lease commonExecution.Lease, runtimeID string) error {
	if runtimeID == "" {
		return fmt.Errorf("workflow runtime receipt is empty")
	}
	return r.updateWorkflowMetadata(ctx, lease, func(_ *gorm.DB, item *commonExecution.TaskExecution) error {
		item.Metadata["runtime_execution_id"] = runtimeID
		return nil
	})
}

const semanticKey = "semantic_execution"
const semanticParentKey = "semantic_parent"

// Only a manual Develop root or its explicitly bound Orchestrator counterpart may run.
func ValidSemanticSource(item *commonExecution.TaskExecution) bool {
	if item == nil || item.TriggerType != commonExecution.TriggerTypeManual {
		return false
	}
	claim, bound := item.Metadata[semanticParentKey].(string)
	return item.Source == commonExecution.ModuleDevelop && item.ParentExecutionID == nil && item.Metadata[semanticParentKey] == nil ||
		item.Source == commonExecution.ModuleOrchestrator && item.ParentExecutionID != nil && bound && claim != ""
}

// Pin the parent's claim at submission, before the child can wait in the queue.
// Reuse the Develop parent identity without persisting the lease token.
func BindSemanticParent(item, parent *commonExecution.TaskExecution) error {
	claim, err := semanticParentClaim(item, parent, time.Now())
	if err != nil {
		return err
	}
	if item.Metadata == nil {
		item.Metadata = commonModels.JSONMap{}
	}
	item.Metadata[semanticParentKey] = claim
	return nil
}

func semanticParentClaim(item, parent *commonExecution.TaskExecution, now time.Time) (string, error) {
	if item.Source != commonExecution.ModuleOrchestrator || item.TriggerType != commonExecution.TriggerTypeManual ||
		item.ParentExecutionID == nil || *item.ParentExecutionID != parent.ExecutionID ||
		parent.TenantID != item.TenantID || parent.Module != commonExecution.ModuleOrchestrator ||
		parent.TaskType != commonExecution.TaskTypeOrchestration || parent.TriggerType != item.TriggerType ||
		parent.Status != commonExecution.ExecutionStatusRunning || parent.ExecutionBoundary != commonExecution.ExecutionBoundaryBounded ||
		parent.LeaseExpiresAt == nil || !parent.LeaseExpiresAt.After(now) ||
		item.ActorPrincipalID == nil || parent.ActorPrincipalID == nil || *item.ActorPrincipalID != *parent.ActorPrincipalID ||
		item.ActorTenantMembershipID == nil || parent.ActorTenantMembershipID == nil || *item.ActorTenantMembershipID != *parent.ActorTenantMembershipID ||
		item.IssuedAuthorizationVersion == nil || parent.IssuedAuthorizationVersion == nil || *item.IssuedAuthorizationVersion != *parent.IssuedAuthorizationVersion {
		return "", fmt.Errorf("invalid semantic workflow parent")
	}
	lease, err := commonExecution.LeaseFromExecution(*parent)
	if err != nil {
		return "", err
	}
	claim, err := commonExecution.NewDevelopFileParent(lease.ExecutionID, lease.Attempt, lease.Token)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(claim)
	return string(raw), err
}

func (r *ExecutionRepository) SemanticParentActive(ctx context.Context, item *commonExecution.TaskExecution) bool {
	return validSemanticParent(ctx, r.db, item)
}

func validSemanticParent(ctx context.Context, db *gorm.DB, item *commonExecution.TaskExecution) bool {
	if !ValidSemanticSource(item) {
		return false
	}
	if item.ParentExecutionID == nil {
		return true
	}
	var parent commonExecution.TaskExecution
	if db.WithContext(ctx).Select("execution_id, tenant_id, module, task_type, trigger_type, status, execution_boundary, attempt, lease_token, lease_owner, lease_expires_at, actor_principal_id, actor_tenant_membership_id, issued_authorization_version").
		Where("tenant_id = ? AND execution_id = ?", item.TenantID, *item.ParentExecutionID).Take(&parent).Error != nil {
		return false
	}
	now, err := commonExecution.DatabaseNow(db.WithContext(ctx))
	if err != nil {
		return false
	}
	claim, err := semanticParentClaim(item, &parent, now)
	return err == nil && item.Metadata[semanticParentKey] == claim
}

func (r *ExecutionRepository) FreezeSemantic(ctx context.Context, lease commonExecution.Lease, bound inference.SemanticExecution) error {
	return r.updateWorkflowMetadata(ctx, lease, func(tx *gorm.DB, item *commonExecution.TaskExecution) error {
		if !bound.Valid() || int(bound.TenantID) != item.TenantID || bound.ExecutionID != item.ExecutionID ||
			bound.Attempt != item.Attempt || item.ExecutionAuthorizationID == nil || *item.ExecutionAuthorizationID != bound.AuthorizationID ||
			!validSemanticParent(ctx, tx, item) {
			return fmt.Errorf("invalid semantic workflow attempt")
		}
		if prior, exists := item.Metadata[semanticKey]; exists {
			var old inference.SemanticExecution
			raw, ok := prior.(string)
			if !ok || json.Unmarshal([]byte(raw), &old) != nil || !old.Valid() || old.Attempt >= item.Attempt {
				return fmt.Errorf("semantic workflow attempt already bound")
			}
		}
		data, err := json.Marshal(bound)
		if err != nil {
			return err
		}
		item.Metadata[semanticKey] = string(data)
		return nil
	})
}

func (r *ExecutionRepository) SemanticAttempt(ctx context.Context, tenant uint, id string) (*commonExecution.TaskExecution, inference.SemanticExecution, error) {
	var bound inference.SemanticExecution
	if tenant == 0 {
		return nil, bound, fmt.Errorf("missing tenant")
	}
	item, err := commonExecution.NewTaskExecutionRepository(r.db).GetByExecutionID(ctx, id, int(tenant))
	if err != nil {
		return nil, bound, err
	}
	raw, _ := item.Metadata[semanticKey].(string)
	if json.Unmarshal([]byte(raw), &bound) != nil || !bound.Valid() || !r.SemanticParentActive(ctx, item) {
		return nil, bound, fmt.Errorf("missing semantic workflow binding")
	}
	return item, bound, nil
}
