package execution

import (
	"encoding/json"
	"errors"
	"testing"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/models"
	"github.com/google/uuid"
)

func TestTransferDispatchBindsExplicitTable(t *testing.T) {
	parent := uuid.NewString()
	inputs := map[string]any{"target_locator": "  addp://engine/9/path/public/staging%2F1?type=table "}
	d, err := NewTransferDispatch(Lease{TenantID: 7, ExecutionID: parent, Attempt: 1}, TriggerTypeManual, "load", 42, inputs)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	step := TransferStepFacts{ParentAttempt: 1, StepID: "load", StepStatus: "running", StepPhase: "dispatching", DispatchJSON: string(raw)}
	for _, tc := range []struct {
		name, field string
		value       any
	}{
		{"matching escaped name", "", nil},
		{"engine", "parent_locator", "addp://engine/8/path/public?type=schema"},
		{"schema", "parent_locator", "addp://engine/9/path/archive?type=schema"},
		{"table", "name", "staging/2"},
		{"second locator", "locator", "addp://engine/9/path/public/other?type=table"},
		{"data type", "data_type", "object"},
		{"representation", "representation", "file"},
		{"override policy", "override_policy", nil},
		{"write mode", "policy", map[string]any{"apply_mode": "replace"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := models.JSONMap{
				"parent_locator": "addp://engine/9/path/public?type=schema", "name": "staging/1",
				"data_type": "table", "representation": "native", "override_policy": "existing_table_append",
				"policy": map[string]any{"apply_mode": " APPEND "},
			}
			if tc.field != "" {
				target[tc.field] = tc.value
			}
			child := TaskExecution{TenantID: 7, ExecutionID: d.ChildID, ParentExecutionID: &parent, SourceTaskID: &d.TaskID,
				TriggerType: TriggerTypeManual, ExecutionConfig: models.JSONMap{"target": target},
				Metadata: models.JSONMap{"dispatch_id": d.ID, "execution_inputs": inputs}}
			// Even a matching digest for the changed configuration must not
			// authorize a different table from the one selected by the step.
			digest, err := transferDigest(child.ExecutionConfig)
			if err != nil {
				t.Fatal(err)
			}
			child.Metadata["dispatch_config_digest"] = digest
			allowed := tc.field == ""
			_, err = step.dispatch(&child)
			if allowed && err != nil || !allowed && !errors.Is(err, commonapi.ErrForbidden) {
				t.Fatalf("dispatch: %v", err)
			}
			if step.CheckTransferChild(&child) != allowed {
				t.Fatal("unexpected authorization during dispatch")
			}
			waiting := step
			waiting.StepPhase, waiting.ReceiptID = "waiting", d.ChildID
			if waiting.CheckTransferChild(&child) != allowed {
				t.Fatal("unexpected authorization after receipt")
			}
		})
	}
}
