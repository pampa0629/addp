package execution

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/jsonmap"
	"github.com/addp/common/resourcetree"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TransferDispatch is owned by Orchestrator and frozen on the current step.
// The reserved child UUID makes consumption atomic with the unique execution
// insert. No caller-supplied child ID or parent UPDATE privilege is needed.
type TransferDispatch struct {
	ID          string `json:"dispatch_id"`
	ChildID     string `json:"child_id"`
	ParentID    string `json:"parent_id"`
	Attempt     int    `json:"attempt"`
	TenantID    int    `json:"tenant_id"`
	Trigger     string `json:"trigger"`
	StepID      string `json:"step_id"`
	TaskID      string `json:"task_id"`
	InputDigest string `json:"input_digest"`
}

func ValidDispatchID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed != uuid.Nil && parsed.String() == id
}

// Only transfer/sync has this projection. Omission and an explicit locator
// (including one naming the default table) are distinct inputs.
func transferInputsDigest(params map[string]any) (string, error) {
	if len(params) == 0 {
		params = map[string]any{}
	} else {
		target, ok := params["target_locator"].(string)
		if len(params) != 1 || !ok || strings.TrimSpace(target) == "" {
			return "", commonapi.ErrForbidden
		}
		params = map[string]any{"target_locator": strings.TrimSpace(target)}
	}
	return transferDigest(params)
}

func transferDigest(value map[string]any) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	_, digest, err := executionConfigObject(raw)
	return digest, err
}

func NewTransferDispatch(lease Lease, trigger, step string, taskID uint, params map[string]any) (*TransferDispatch, error) {
	digest, err := transferInputsDigest(params)
	if err != nil || !ValidDispatchID(lease.ExecutionID) || lease.Attempt <= 0 || lease.TenantID <= 0 || strings.TrimSpace(step) == "" || taskID == 0 ||
		(trigger != TriggerTypeManual && trigger != TriggerTypeScheduled) {
		return nil, commonapi.ErrForbidden
	}
	return &TransferDispatch{
		ID: uuid.NewString(), ChildID: uuid.NewString(), ParentID: lease.ExecutionID,
		Attempt: lease.Attempt, TenantID: lease.TenantID, Trigger: trigger,
		StepID: step, TaskID: strconv.FormatUint(uint64(taskID), 10), InputDigest: digest,
	}, nil
}

// TransferStepFacts deliberately excludes the plan, lease token and step outputs.
type TransferStepFacts struct {
	ParentAttempt int
	StepID        string
	StepStatus    string
	StepPhase     string
	DispatchJSON  string
	ReceiptID     string
}

// TransferStepColumns uses only fixed paths and the row's current_step as a
// quoted JSON key. Both admission and System use the same locked projection.
func TransferStepColumns(db *gorm.DB) string {
	field := func(path string) string {
		switch db.Dialector.Name() {
		case "postgres":
			return "(parent.metadata->'step_results'->parent.current_step) #>> '{" + strings.ReplaceAll(path, ".", ",") + "}'"
		case "sqlite":
			return "json_extract(parent.metadata, '$.step_results.' || json_quote(parent.current_step) || '." + path + "')"
		default:
			return "JSON_UNQUOTE(JSON_EXTRACT(parent.metadata, CONCAT('$.step_results.',JSON_QUOTE(parent.current_step),'." + path + "')))"
		}
	}
	return "parent.attempt AS parent_attempt, parent.current_step AS step_id, " +
		field("status") + " AS step_status, " + field("phase") + " AS step_phase, " +
		field("transfer_dispatch") + " AS dispatch_json, " + field("result.execution_id") + " AS receipt_id"
}

func (s TransferStepFacts) dispatch(child *TaskExecution) (*TransferDispatch, error) {
	var d TransferDispatch
	if child == nil || s.StepID == "" || s.StepStatus != "running" || json.Unmarshal([]byte(s.DispatchJSON), &d) != nil ||
		child.ParentExecutionID == nil || child.SourceTaskID == nil || d.StepID != s.StepID || d.Attempt != s.ParentAttempt ||
		d.ParentID != *child.ParentExecutionID || d.TenantID != child.TenantID || d.Trigger != child.TriggerType ||
		d.TaskID != *child.SourceTaskID || !ValidDispatchID(d.ID) || !ValidDispatchID(d.ChildID) || child.Metadata["dispatch_id"] != d.ID {
		return nil, commonapi.ErrForbidden
	}
	var inputs map[string]any
	if v, exists := child.Metadata["execution_inputs"]; exists {
		var ok bool
		inputs, ok = v.(map[string]any)
		if !ok || !matchesTransferTarget(inputs, child.ExecutionConfig) {
			return nil, commonapi.ErrForbidden
		}
	}
	digest, err := transferInputsDigest(inputs)
	if err != nil || digest != d.InputDigest {
		return nil, commonapi.ErrForbidden
	}
	return &d, nil
}

// The input and configuration digests can each be valid for different tables.
// Match the explicit selection before both actor inheritance and lease checks.
// Without an override the locked task definition supplies the default target.
func matchesTransferTarget(inputs, config map[string]any) bool {
	uri, ok := inputs["target_locator"].(string)
	if !ok {
		return false
	}
	loc, err := resourcetree.ParseURI(strings.TrimSpace(uri))
	if err != nil || loc.Type != resourcetree.TypeTable || loc.EngineID == 0 || len(loc.Path) < 2 || strings.TrimSpace(loc.LastSegment()) == "" {
		return false
	}
	target := jsonmap.Section(config, "target")
	if locator, exists := target["locator"]; exists && locator != "" {
		return false
	}
	mode, _ := jsonmap.Value(target, "policy", "apply_mode").(string)
	return target["parent_locator"] == loc.ParentPath().ToURI() && target["name"] == loc.LastSegment() &&
		target["data_type"] == "table" && target["representation"] == "native" &&
		target["override_policy"] == "existing_table_append" && strings.ToLower(strings.TrimSpace(mode)) == "append"
}

// CheckTransferChild also permits the interval between the committed insert
// and receipt of the HTTP response. Waiting requires the actual receipt.
func (s TransferStepFacts) CheckTransferChild(child *TaskExecution) bool {
	d, err := s.dispatch(child)
	if err != nil || d.ChildID != child.ExecutionID ||
		!(s.StepPhase == "dispatching" && s.ReceiptID == "" || s.StepPhase == "waiting" && s.ReceiptID == child.ExecutionID) {
		return false
	}
	digest, err := transferDigest(child.ExecutionConfig)
	return err == nil && child.Metadata["dispatch_config_digest"] == digest
}

func bindTransferDispatch(tx *gorm.DB, child *TaskExecution) error {
	var step TransferStepFacts
	err := tx.Table("common.task_executions AS parent").Select(TransferStepColumns(tx)).
		Where("parent.execution_id = ? AND parent.tenant_id = ?", *child.ParentExecutionID, child.TenantID).
		Clauses(clause.Locking{Strength: "SHARE"}).Take(&step).Error
	if err != nil {
		return err
	}
	d, err := step.dispatch(child)
	if err != nil || step.StepPhase != "dispatching" || step.ReceiptID != "" || child.ExecutionBoundary != ExecutionBoundaryBounded {
		return commonapi.ErrForbidden
	}
	// The Transfer task row is already locked. Check a delayed replay even
	// after it returned to idle. The unique key is the final concurrency fence.
	existing := tx.Select("execution_id").Where("execution_id = ? AND tenant_id = ? AND module = ?", d.ChildID, child.TenantID, ModuleTransfer).Limit(1).Find(&TaskExecution{})
	if existing.Error != nil {
		return existing.Error
	}
	if existing.RowsAffected != 0 {
		return commonapi.ErrForbidden
	}
	digest, err := transferDigest(child.ExecutionConfig)
	if err != nil {
		return err
	}
	child.ExecutionID = d.ChildID
	child.Metadata["dispatch_config_digest"] = digest
	return nil
}

// The caller holds the child attempt lock. Lock only the matching parent
// and project the same step evidence as System, never its token or plan.
func lockTransferRenewalParent(tx *gorm.DB, child *TaskExecution) (time.Time, error) {
	if child.ParentExecutionID == nil || (child.TriggerType != TriggerTypeManual && child.TriggerType != TriggerTypeScheduled) {
		return time.Time{}, commonapi.ErrConflict
	}
	var parent struct {
		TransferStepFacts
		LeaseExpiresAt time.Time
	}
	err := tx.Table("common.task_executions AS parent").
		Select("parent.lease_expires_at, "+TransferStepColumns(tx)).
		Where("parent.execution_id=? AND parent.tenant_id=? AND parent.trigger_type=?", *child.ParentExecutionID, child.TenantID, child.TriggerType).
		Where("parent.module=? AND parent.task_type=? AND parent.execution_boundary=? AND parent.status=?", ModuleOrchestrator, TaskTypeOrchestration, ExecutionBoundaryBounded, ExecutionStatusRunning).
		Where("parent.actor_principal_id=? AND parent.actor_tenant_membership_id=? AND parent.issued_authorization_version=?", child.ActorPrincipalID, child.ActorTenantMembershipID, child.IssuedAuthorizationVersion).
		Where("parent.attempt>0 AND parent.lease_owner<>'' AND parent.lease_token IS NOT NULL AND parent.lease_expires_at IS NOT NULL").
		Clauses(clause.Locking{Strength: "SHARE"}).Take(&parent).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && !parent.CheckTransferChild(child) {
		return time.Time{}, commonapi.ErrConflict
	}
	return parent.LeaseExpiresAt, err
}
