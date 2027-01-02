package executiontest

import (
	"crypto/sha256"
	"fmt"

	"github.com/addp/common/execution"
	"github.com/addp/common/models"
	"gorm.io/gorm"
)

// TransferStep models the durable StepResult projection for an admitted sync step.
func TransferStep(d *execution.TransferDispatch, phase, receipt string) models.JSONMap {
	step := map[string]any{"status": "running", "phase": phase, "transfer_dispatch": d}
	if receipt != "" {
		step["result"] = map[string]string{"execution_id": receipt}
	}
	return models.JSONMap{"step_results": map[string]any{d.StepID: step}}
}

// BindTransferFixture adds matching dispatch facts to the IAM lease fixtures.
// These rows deliberately contain no real engine or connection settings.
func BindTransferFixture(db *gorm.DB, parentID, childID string, tenantID int) (*execution.TransferDispatch, error) {
	dispatch, err := execution.NewTransferDispatch(execution.Lease{TenantID: tenantID, ExecutionID: parentID, Attempt: 1}, "manual", "load.A", 42, nil)
	if err != nil {
		return nil, err
	}
	dispatch.ChildID = childID
	if err := db.Table("common.task_executions").Where("execution_id=?", parentID).Updates(map[string]any{"current_step": dispatch.StepID, "metadata": TransferStep(dispatch, "dispatching", "")}).Error; err != nil {
		return nil, err
	}
	config := `{"fixture":true}`
	err = db.Table("common.task_executions").Where("execution_id=?", childID).Updates(map[string]any{"source_task_id": "42", "execution_config": config, "metadata": models.JSONMap{"dispatch_id": dispatch.ID, "dispatch_config_digest": fmt.Sprintf("%x", sha256.Sum256([]byte(config)))}}).Error
	return dispatch, err
}
