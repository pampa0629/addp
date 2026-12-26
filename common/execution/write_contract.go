package execution

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/addp/common/models"
)

// WriteContractSchema identifies the frozen output intent kept in the existing
// execution JSON fields. It intentionally does not add a database column.
const WriteContractSchema = "addp.execution.write-contract/v1"

const (
	UserWriteModeCreate    = "create"
	UserWriteModeOverwrite = "overwrite"

	PhysicalWriteModeCreate  = "create"
	PhysicalWriteModeReplace = "replace"

	WriteCommitNotStarted = "not_started"
	WriteCommitStarted    = "started"
	WriteCommitCommitted  = "committed"
	WriteCommitUnknown    = "unknown"
	WriteCommitFailed     = "failed"

	WriteReconciliationNone       = "none"
	WriteReconciliationRequired   = "required"
	WriteReconciliationInProgress = "in_progress"
	WriteReconciliationResolved   = "resolved"
)

// WriteContractOutput is the user-visible target intent frozen when an
// execution is created. Provider details belong in WriteReceipt.
type WriteContractOutput struct {
	OutputID            string `json:"output_id"`
	TargetParentLocator string `json:"target_parent_locator"`
	TargetName          string `json:"target_name"`
	RequestedWriteMode  string `json:"requested_write_mode"`
	TargetIdentityHash  string `json:"target_identity_hash"`
}

type WriteReceipt struct {
	ProviderOperationID string `json:"provider_operation_id,omitempty"`
	PhysicalCommitMode  string `json:"physical_commit_mode,omitempty"`
	CommitState         string `json:"commit_state"`
	ReconciliationStage string `json:"reconciliation_stage"`
}

// BuildWriteContract validates and returns a JSON-safe frozen contract.
func BuildWriteContract(tenantID int, outputs []WriteContractOutput) (models.JSONMap, error) {
	if tenantID <= 0 {
		return nil, errors.New("write contract tenant_id must be positive")
	}
	if len(outputs) == 0 {
		return nil, errors.New("write contract requires at least one output")
	}
	seen := make(map[string]struct{}, len(outputs))
	for i := range outputs {
		output := &outputs[i]
		output.OutputID = strings.TrimSpace(output.OutputID)
		output.TargetParentLocator = strings.TrimSpace(output.TargetParentLocator)
		output.TargetName = strings.TrimSpace(output.TargetName)
		output.RequestedWriteMode = strings.ToLower(strings.TrimSpace(output.RequestedWriteMode))
		if output.OutputID == "" || output.TargetParentLocator == "" || output.TargetName == "" {
			return nil, fmt.Errorf("write contract output %d has incomplete target identity", i)
		}
		if _, exists := seen[output.OutputID]; exists {
			return nil, fmt.Errorf("write contract output %q is duplicated", output.OutputID)
		}
		seen[output.OutputID] = struct{}{}
		if output.RequestedWriteMode != UserWriteModeCreate && output.RequestedWriteMode != UserWriteModeOverwrite {
			return nil, fmt.Errorf("write contract output %q has invalid requested_write_mode", output.OutputID)
		}
		output.TargetIdentityHash = targetIdentityHash(tenantID, *output)
	}
	return models.JSONMap{
		"schema":    WriteContractSchema,
		"tenant_id": tenantID,
		"outputs":   outputs,
	}, nil
}

func targetIdentityHash(tenantID int, output WriteContractOutput) string {
	canonical, _ := json.Marshal(struct {
		TenantID            int    `json:"tenant_id"`
		OutputID            string `json:"output_id"`
		TargetParentLocator string `json:"target_parent_locator"`
		TargetName          string `json:"target_name"`
		RequestedWriteMode  string `json:"requested_write_mode"`
	}{tenantID, output.OutputID, output.TargetParentLocator, output.TargetName, output.RequestedWriteMode})
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

// FreezeWriteContract adds the contract to an execution without touching
// unrelated metadata. Callers should invoke it before dispatching a provider.
func FreezeWriteContract(item *TaskExecution, contract models.JSONMap) error {
	if item == nil {
		return errors.New("execution is required")
	}
	if err := ValidateWriteContract(contract, item.TenantID); err != nil {
		return err
	}
	if item.ExecutionConfig == nil {
		item.ExecutionConfig = models.JSONMap{}
	}
	if existing, ok := item.ExecutionConfig["write_contract"]; ok {
		if !jsonEqual(existing, contract) {
			return errors.New("write contract is already frozen")
		}
		return nil
	}
	item.ExecutionConfig["write_contract"] = contract.Clone()
	return nil
}

// ValidateRetryWriteContract ensures a retry cannot silently retarget an
// output or change create/overwrite intent.
func ValidateRetryWriteContract(original, retry *TaskExecution) error {
	if original == nil || retry == nil {
		return errors.New("original and retry executions are required")
	}
	left, ok := original.ExecutionConfig["write_contract"]
	if !ok {
		return errors.New("original execution has no frozen write contract")
	}
	right, ok := retry.ExecutionConfig["write_contract"]
	if !ok || !jsonEqual(left, right) {
		return errors.New("retry must preserve the frozen write contract")
	}
	return nil
}

// RecordWriteReceipt keeps provider commit facts separate from the execution
// status. An unknown provider response requires reconciliation before replay.
func RecordWriteReceipt(item *TaskExecution, outputID string, receipt WriteReceipt) error {
	if item == nil || strings.TrimSpace(outputID) == "" {
		return errors.New("execution and output_id are required")
	}
	receipt.CommitState = strings.ToLower(strings.TrimSpace(receipt.CommitState))
	receipt.ReconciliationStage = strings.ToLower(strings.TrimSpace(receipt.ReconciliationStage))
	if receipt.ReconciliationStage == "" {
		receipt.ReconciliationStage = WriteReconciliationNone
	}
	if !validCommitState(receipt.CommitState) || !validReconciliationStage(receipt.ReconciliationStage) {
		return errors.New("invalid write receipt state")
	}
	if receipt.CommitState == WriteCommitUnknown && receipt.ReconciliationStage == WriteReconciliationNone {
		receipt.ReconciliationStage = WriteReconciliationRequired
	}
	if item.Metadata == nil {
		item.Metadata = models.JSONMap{}
	}
	receipts, _ := item.Metadata["write_receipts"].(models.JSONMap)
	if receipts == nil {
		receipts = models.JSONMap{}
	}
	receipts[outputID] = receipt
	item.Metadata["write_receipts"] = receipts
	return nil
}

func ValidateWriteContract(contract models.JSONMap, tenantID int) error {
	if contract == nil || contract["schema"] != WriteContractSchema || tenantID <= 0 {
		return errors.New("invalid write contract")
	}
	if value, ok := contract["tenant_id"].(int); !ok || value != tenantID {
		if value, ok := contract["tenant_id"].(float64); !ok || int(value) != tenantID {
			return errors.New("write contract tenant_id does not match execution")
		}
	}
	raw, err := json.Marshal(contract["outputs"])
	if err != nil {
		return errors.New("write contract outputs are invalid")
	}
	var outputs []WriteContractOutput
	if err := json.Unmarshal(raw, &outputs); err != nil {
		return errors.New("write contract outputs are invalid")
	}
	canonical, err := BuildWriteContract(tenantID, outputs)
	if err != nil {
		return err
	}
	if !jsonEqual(canonical["outputs"], outputs) {
		return errors.New("write contract output identity is invalid")
	}
	return nil
}

func validCommitState(value string) bool {
	switch value {
	case WriteCommitNotStarted, WriteCommitStarted, WriteCommitCommitted, WriteCommitUnknown, WriteCommitFailed:
		return true
	default:
		return false
	}
}

func validReconciliationStage(value string) bool {
	switch value {
	case WriteReconciliationNone, WriteReconciliationRequired, WriteReconciliationInProgress, WriteReconciliationResolved:
		return true
	default:
		return false
	}
}

func jsonEqual(left, right any) bool {
	a, errA := json.Marshal(left)
	b, errB := json.Marshal(right)
	return errA == nil && errB == nil && string(a) == string(b)
}
