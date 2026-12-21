package service

import (
	"testing"

	"github.com/addp/develop/backend/internal/models"
)

func TestTableWriteReviewUsesOnlyCompiledProductionTarget(t *testing.T) {
	const parent = "addp://engine/9/path/analytics?type=schema"
	const output = "addp://engine/9/path/analytics/buffers?type=table"
	for _, tc := range []struct{ name, want string }{
		{"append", "authorization"},
		{"overwrite", "authorization"},
		{"replace", "mode"},
		{"fail", "mode"},
		{"missing", "mode"},
		{"alias", "mode"},
		{"unknown", "mode"},
		{"mixed", "multiple"},
		{"differentOperator", "provider"},
		{"mysql", "provider"},
		{"ddl", "effects"},
		{"self", "overlap"},
		{"file", "source"},
		{"missingSource", "source"},
		{"nonTerminal", "terminal"},
		{"drift", "provider"},
		{"nfs", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := models.EnvironmentSlot{ResourceType: "schema", TaskBinding: models.TaskBinding{Node: "save1", Role: "target", Development: models.EnvironmentResource{Locator: parent, Name: "dev"}, Production: models.EnvironmentResource{Locator: parent, Name: "buffers"}}}
			source := models.EnvironmentSlot{ResourceType: "table", TaskBinding: models.TaskBinding{Role: "input", Production: models.EnvironmentResource{Locator: "addp://engine/9/path/analytics/points?type=table"}}}
			view := models.TaskEnvironment{Slots: []models.EnvironmentSlot{source, target}, Engines: []models.WorkflowStorageEngineCandidate{{ID: 9, EngineType: "postgresql"}}}
			params := map[string]any{"target_parent_locator": parent, "target_name": "buffers", "mode": "append"}
			nodes := []any{map[string]any{"id": "save1", "params": params, "depends_on": []string{"load"}}, map[string]any{"id": "load", "depends_on": []string{}}}
			effects := []string{"read", "write"}
			writes := []workflowWriteStep{{node: "save1", runtime: "geopython_workflow", operator: "save"}}
			switch tc.name {
			case "overwrite", "replace", "fail", "unknown":
				params["mode"] = tc.name
			case "missing":
				delete(params, "mode")
			case "alias":
				params["write_mode"] = "replace"
			case "mixed":
				writes = append(writes, workflowWriteStep{node: "save2"})
			case "differentOperator":
				writes[0].operator = "other"
			case "mysql":
				view.Engines[0].EngineType = "mysql"
			case "ddl":
				effects = append(effects, "ddl")
			case "self":
				view.Slots[0].Production.Locator = output
			case "file":
				view.Slots[0].Production.Locator = "addp://engine/9/path/x?type=file"
			case "missingSource":
				view.Slots = view.Slots[1:]
			case "nonTerminal":
				nodes = append(nodes, map[string]any{"id": "later", "depends_on": []string{"save1"}})
			case "drift":
				params["target_name"] = "dev"
			case "nfs":
				view.Slots[1].ResourceType = "directory"
			}
			task := models.DevTask{Content: models.DevTaskContent{"workflow_definition": map[string]any{"tasks": nodes}}}
			got := reviewTableWrite(&task, &view, effects, writes)
			if tc.want == "" {
				if got != nil {
					t.Fatal("file target treated as table")
				}
				return
			}
			if got == nil || got.Blocker != tc.want {
				t.Fatalf("want %s, got %+v", tc.want, got)
			}
			if tc.want == "authorization" && (got.Mode != tc.name || got.Target != output || got.Node != "save1") {
				t.Fatalf("wrong review %+v", got)
			}
		})
	}
}
