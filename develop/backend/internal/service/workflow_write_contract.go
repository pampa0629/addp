package service

import (
	"fmt"
	"strings"

	commonExecution "github.com/addp/common/execution"
)

// freezeWorkflowWriteContract derives the already-resolved output access plans
// from the execution snapshot. It runs before any Develop or private-file
// enqueue, so retries and child dispatches carry the same immutable target
// identity. It deliberately does not grant overwrite permission.
func freezeWorkflowWriteContract(item *commonExecution.TaskExecution) error {
	if item == nil || item.TaskType != commonExecution.TaskTypeWorkflow {
		return nil
	}
	content, ok := mapValue(item.ExecutionConfig["content"])
	if !ok {
		return nil
	}
	definition, ok := mapValue(content["workflow_definition"])
	if !ok {
		return nil
	}
	tasks, ok := workflowTasksFromInterface(definition["tasks"])
	if !ok {
		return nil
	}
	outputs := make([]commonExecution.WriteContractOutput, 0)
	for _, task := range tasks {
		taskID := strings.TrimSpace(stringParam(task, "id"))
		params, _ := mapValue(task["params"])
		plan, _ := mapValue(params["access_plan"])
		target, _ := mapValue(plan["target"])
		if taskID == "" || len(target) == 0 {
			continue
		}
		metadata, _ := mapValue(target["metadata"])
		parent := strings.TrimSpace(stringValue(metadata["parent_locator"]))
		name := strings.TrimSpace(stringValue(target["name"]))
		requested := strings.ToLower(strings.TrimSpace(stringValue(target["requested_write_mode"])))
		if requested == "" {
			if strings.EqualFold(stringValue(target["write_mode"]), commonExecution.PhysicalWriteModeReplace) {
				requested = commonExecution.UserWriteModeOverwrite
			} else {
				requested = commonExecution.UserWriteModeCreate
			}
		}
		if parent == "" || name == "" {
			return fmt.Errorf("workflow output %q has incomplete target identity", taskID)
		}
		outputs = append(outputs, commonExecution.WriteContractOutput{
			OutputID: taskID, TargetParentLocator: parent, TargetName: name, RequestedWriteMode: requested,
		})
	}
	if len(outputs) == 0 {
		return nil
	}
	contract, err := commonExecution.BuildWriteContract(item.TenantID, outputs)
	if err != nil {
		return err
	}
	return commonExecution.FreezeWriteContract(item, contract)
}

func stringValue(value interface{}) string {
	if text, ok := value.(string); ok {
		return text
	}
	return ""
}
