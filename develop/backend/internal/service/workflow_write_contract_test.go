package service

import (
	"testing"

	commonExecution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
)

func TestFreezeWorkflowWriteContractFromResolvedAccessPlan(t *testing.T) {
	item := &commonExecution.TaskExecution{
		TenantID: 7,
		TaskType: commonExecution.TaskTypeWorkflow,
		ExecutionConfig: commonModels.JSONMap{
			"content": map[string]interface{}{"workflow_definition": map[string]interface{}{
				"tasks": []interface{}{
					map[string]interface{}{"id": "save_scene", "params": map[string]interface{}{
						"access_plan": map[string]interface{}{"target": map[string]interface{}{
							"name": "scene.glb", "write_mode": "replace", "requested_write_mode": "overwrite",
							"metadata": map[string]interface{}{"parent_locator": "addp://engine/2/path/results?type=directory"},
						}},
					}},
				},
			}},
		},
	}
	if err := freezeWorkflowWriteContract(item); err != nil {
		t.Fatal(err)
	}
	contract, ok := item.ExecutionConfig["write_contract"].(commonModels.JSONMap)
	if !ok {
		t.Fatalf("write_contract = %#v", item.ExecutionConfig["write_contract"])
	}
	outputs := contract["outputs"].([]commonExecution.WriteContractOutput)
	if len(outputs) != 1 || outputs[0].TargetName != "scene.glb" || outputs[0].RequestedWriteMode != commonExecution.UserWriteModeOverwrite {
		t.Fatalf("outputs = %#v", outputs)
	}
	if err := freezeWorkflowWriteContract(item); err != nil {
		t.Fatal(err)
	}
}

func TestFreezeWorkflowWriteContractSkipsReadOnlyWorkflow(t *testing.T) {
	item := &commonExecution.TaskExecution{TenantID: 7, TaskType: commonExecution.TaskTypeWorkflow,
		ExecutionConfig: commonModels.JSONMap{"content": map[string]interface{}{"workflow_definition": map[string]interface{}{
			"tasks": []interface{}{map[string]interface{}{"id": "load", "params": map[string]interface{}{}}},
		}}}}
	if err := freezeWorkflowWriteContract(item); err != nil {
		t.Fatal(err)
	}
	if _, ok := item.ExecutionConfig["write_contract"]; ok {
		t.Fatal("read-only workflow received a write contract")
	}
}
