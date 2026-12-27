package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	common "github.com/addp/common/models"
	"github.com/addp/common/taskprovider"
	"github.com/addp/develop/backend/internal/models"
)

func environmentTestEngines() []common.EngineRuntimeDescriptor {
	caps := common.JSONString(`{"schema_version":"engine.capabilities/v1","engine_type":"postgresql","engine_family":"tabular","compute":{"query":{"supported":true,"languages":["sql"]}},"storage":{"catalog_model":{"path_version":"catalog.path/v1","root_term":"server","levels":[{"term":"schema","kinds":["namespace"],"role":"branch"},{"term":"table","kinds":["table"],"role":"leaf"}]}}}`)
	engines := []common.EngineRuntimeDescriptor{}
	for _, id := range []uint{7, 8, 9} {
		engines = append(engines, common.EngineRuntimeDescriptor{ID: id, EngineType: "postgresql", LifecycleState: common.EngineLifecycleActive, ConnectionStatus: common.EngineConnectionOnline, Capabilities: &caps})
	}
	engines[2].ConnectionStatus = "offline"
	return engines
}

func TestTaskEnvironmentWorkflowIdentity(t *testing.T) {
	def := workflowExecutionContractFixture()
	contract, err := buildWorkflowExecutionContract(def, workflowExecutionOperatorsFixture(), false)
	if err != nil {
		t.Fatal(err)
	}
	task := &models.DevTask{DevType: "workflow", Version: 1, Content: models.DevTaskContent{"workflow_definition": def}, ExecutionConfig: models.DevTaskContent{"engine_id": 77}}
	engines := environmentTestEngines()
	view, _, err := resolveTaskEnvironment(task, &contract, engines, nil)
	if err != nil || len(view.Slots) != 2 || !view.Slots[1].SharedWrite || view.RuntimeID != 77 || view.Incomplete {
		t.Fatalf("workflow view %#v %v", view, err)
	}
	target := view.Slots[1].TaskBinding
	target.Production = models.EnvironmentResource{Locator: "addp://engine/8/path/reports?type=schema", Name: "road_buffer"}
	req := &models.TaskEnvironmentRequest{Version: 1, Bindings: []models.TaskBinding{target}}
	view, bindings, err := resolveTaskEnvironment(task, &contract, engines, req)
	if err != nil || len(bindings) != 1 || view.Slots[1].SharedWrite || view.Slots[0].Development != view.Slots[0].Production || !reflect.DeepEqual(def, workflowExecutionContractFixture()) {
		t.Fatalf("mixed %#v %v", view, err)
	}
	task.ProductionBindings = bindings
	for _, value := range []models.EnvironmentResource{
		{Locator: "addp://engine/8/path/reports?type=table", Name: "roads"},
		{Locator: "addp://engine/8/path/reports?type=schema", Name: "../roads"},
		{Locator: "addp://engine/9/path/reports?type=schema", Name: "roads"},
		{Locator: "addp://engine/8/path/reports?type=schema&other=x", Name: "roads"},
	} {
		req.Bindings[0].Production = value
		if _, _, err := resolveTaskEnvironment(task, &contract, engines, req); !errors.Is(err, ErrEnvironmentBinding) {
			t.Fatal("invalid override accepted", value)
		}
	}
	req.Bindings = []models.TaskBinding{target, target}
	if _, _, err := resolveTaskEnvironment(task, &contract, engines, req); !errors.Is(err, ErrEnvironmentBinding) {
		t.Fatal("duplicate override accepted")
	}
	req.Bindings = []models.TaskBinding{target}
	tasks, _ := workflowTasksFromInterface(def["tasks"])
	tasks[2]["params"].(map[string]any)["target_name"] = "different"
	next, err := buildWorkflowExecutionContract(def, workflowExecutionOperatorsFixture(), false)
	if err != nil {
		t.Fatal(err)
	}
	view, _, err = resolveTaskEnvironment(task, &next, engines, nil)
	if err != nil || len(view.Stale) != 1 || !view.Incomplete || view.Slots[1].Production.Name != "different" {
		t.Fatalf("lost stale mapping %#v %v", view, err)
	}
	if _, _, err := resolveTaskEnvironment(task, &next, engines, req); !errors.Is(err, ErrEnvironmentBinding) {
		t.Fatal("stale override reused")
	}
}

func TestTaskEnvironmentRelationAndResult(t *testing.T) {
	task := &models.DevTask{DevType: "query", Version: 1, ExecutionConfig: models.DevTaskContent{"engine_id": 7}, Content: models.DevTaskContent{
		"query_type": "sql", "query": "SELECT * FROM roads", "query_parameters": []any{map[string]any{"name": "roads", "type": "relation", "default": map[string]any{"locator": "addp://engine/7/path/public/roads?type=table"}}}}}
	contract, err := BuildQueryExecutionContract(task.Content)
	if err != nil {
		t.Fatal(err)
	}
	engines := environmentTestEngines()
	view, _, err := resolveTaskEnvironment(task, contract, engines, nil)
	if err != nil || len(view.Slots) != 3 || !view.Incomplete || !reflect.DeepEqual(view.QueryEngineIDs, []uint{7, 8, 9}) {
		t.Fatalf("query slots %#v %v", view, err)
	}
	req := &models.TaskEnvironmentRequest{Version: 1}
	for _, slot := range view.Slots {
		binding := slot.TaskBinding
		switch slot.Role {
		case "engine":
			binding.Production = models.EnvironmentResource{EngineID: 8}
		case "input":
			binding.Production = models.EnvironmentResource{Locator: "addp://engine/8/path/geo/production_roads?type=table"}
		case "result":
			binding.Production = models.EnvironmentResource{Locator: "addp://engine/8/path/geo/report?type=table"}
		default:
			t.Fatal(slot.Role)
		}
		req.Bindings = append(req.Bindings, binding)
	}
	if _, _, err = resolveTaskEnvironment(task, contract, engines, req); !errors.Is(err, ErrEnvironmentBinding) {
		t.Fatal("relation input/result override must remain an orchestration runtime input")
	}
	// A query engine can still be split between environments. Clearing the
	// relation slots is the only valid Develop-side configuration for this
	// contract, and it must not mutate the SQL text.
	req.Bindings = []models.TaskBinding{}
	view, bindings, err := resolveTaskEnvironment(task, contract, engines, req)
	if err != nil || !view.Incomplete || len(bindings) != 0 || task.Content["query"] != "SELECT * FROM roads" {
		t.Fatal("relation slots must stay shared", view, bindings, err)
	}
}

func TestTaskEnvironmentRasterFiles(t *testing.T) {
	operators := publicWorkflowOperators(testWorkflowRuntimeEngine("geopython_workflow"), []common.OperatorDescriptor{
		{ID: "raster_load", Name: "raster_load", Parameters: []common.ParameterDescriptor{{Name: "access_plan", Type: "object"}}},
		{ID: "raster_save", Name: "raster_save", Parameters: []common.ParameterDescriptor{{Name: "input_raster", Type: "raster", ParamType: "input"}, {Name: "access_plan", Type: "object"}}},
	})
	def := map[string]any{"tasks": []any{
		map[string]any{"id": "load", "operator": "raster_load", "depends_on": []any{}, "params": map[string]any{"locator": "addp://engine/1/path/test/dem.tif?type=file&item_id=8"}},
		map[string]any{"id": "save", "operator": "raster_save", "depends_on": []any{"load"}, "params": map[string]any{"input_raster": map[string]any{"$ref": "load"}, "target_parent_locator": "addp://engine/1/path/test?type=directory", "target_name": "result.tif", "write_mode": "create"}},
	}}
	contract, err := buildWorkflowExecutionContract(def, operators, false)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(plugin.NewFileCapabilities("nfs"))
	if err != nil {
		t.Fatal(err)
	}
	caps := common.JSONString(raw)
	engines := []common.EngineRuntimeDescriptor{}
	for _, id := range []uint{1, 2} {
		engines = append(engines, common.EngineRuntimeDescriptor{ID: id, EngineType: "nfs", LifecycleState: "active", ConnectionStatus: "online", Capabilities: &caps})
	}
	task := &models.DevTask{DevType: "workflow", Version: 1, Content: models.DevTaskContent{"workflow_definition": def}, ExecutionConfig: models.DevTaskContent{"engine_id": 77}}
	view, _, err := resolveTaskEnvironment(task, &contract, engines, nil)
	if err != nil || len(view.Slots) != 2 || !view.Slots[1].SharedWrite || view.Incomplete {
		t.Fatalf("%#v %v", view, err)
	}
	req := &models.TaskEnvironmentRequest{Version: 1, Bindings: []models.TaskBinding{view.Slots[0].TaskBinding, view.Slots[1].TaskBinding}}
	req.Bindings[0].Production.Locator = "addp://engine/2/path/input/dem.tif?type=file"
	req.Bindings[1].Production.Locator = "addp://engine/2/path/output?type=directory"
	view, overrides, err := resolveTaskEnvironment(task, &contract, engines, req)
	if err != nil || len(overrides) != 2 || view.RuntimeID != 77 || view.Slots[1].SharedWrite || view.Slots[1].Production.Name != "result.tif" {
		t.Fatalf("%#v %v", view, err)
	}
	req.Bindings[0].Production.Locator = "addp://engine/2/path/input/../dem.tif?type=file"
	if _, _, err = resolveTaskEnvironment(task, &contract, engines, req); !errors.Is(err, ErrEnvironmentBinding) {
		t.Fatal("invalid file path accepted")
	}
}

func TestTaskReleaseWorkflowBinding(t *testing.T) {
	def := workflowExecutionContractFixture()
	operators := workflowExecutionOperatorsFixture()
	contract, err := buildWorkflowExecutionContract(def, operators, false)
	if err != nil {
		t.Fatal(err)
	}
	task := &models.DevTask{DevType: "workflow", Content: models.DevTaskContent{"workflow_definition": def}, ExecutionConfig: models.DevTaskContent{"engine_id": 77}}
	engines := environmentTestEngines()
	view, _, err := resolveTaskEnvironment(task, &contract, engines, nil)
	if err != nil {
		t.Fatal(err)
	}
	source, target := view.Slots[0].TaskBinding, view.Slots[1].TaskBinding
	source.Production = models.EnvironmentResource{Locator: "addp://engine/8/path/reference/roads?type=table"}
	target.Production = models.EnvironmentResource{Locator: "addp://engine/8/path/reports?type=schema", Name: "roads_live"}
	task.ProductionBindings = []models.TaskBinding{source, target}
	view, bindings, err := resolveTaskEnvironment(task, &contract, engines, nil)
	if err != nil || view.Incomplete {
		t.Fatal(err, view)
	}
	params, err := productionParameters(task, view, bindings, &contract)
	if err != nil {
		t.Fatal(err)
	}
	if err := taskprovider.ValidateExecutionParameters(contract.InputSchema, params, taskprovider.ParameterValidationOptions{}); err != nil {
		t.Fatal(err)
	}
	resolved, err := cloneWorkflowDefinition(def)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyWorkflowExecutionOverrides(resolved, params, operators); err != nil {
		t.Fatal(err)
	}
	nodes, _ := workflowTasksFromInterface(resolved["tasks"])
	input, _ := mapValue(nodes[0]["params"])
	output, _ := mapValue(nodes[2]["params"])
	if input["locator"] != source.Production.Locator || input["geom_column"] != "geom" || output["target_parent_locator"] != target.Production.Locator || output["target_name"] != "roads_live" || output["mode"] != "replace" || !reflect.DeepEqual(def, workflowExecutionContractFixture()) {
		t.Fatalf("changed workflow semantics %v", nodes)
	}
}

func TestTaskReleaseChecksCurrentItemsWithoutListingDestination(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Query().Get("engine_id") != "8" {
			t.Error("unexpected request")
		}
		switch r.URL.Path {
		case "/api/v1/meta/items/by-catalog-path":
			if r.URL.Query().Get("catalog_path") != "reference.roads" {
				t.Error("incorrect source")
			}
			fmt.Fprint(w, `{"id":11,"tenant_id":7,"engine_id":8,"full_name":"reference.roads","item_type":"table"}`)
		case "/api/v1/meta/nodes/by-catalog-path":
			if r.URL.Query().Get("catalog_path") != "reports" {
				t.Error("unexpected target lookup")
			}
			fmt.Fprint(w, `{"id":12,"tenant_id":7,"engine_id":8,"full_name":"reports","node_type":"schema"}`)
		default:
			t.Errorf("unexpected metadata lookup %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	e := &DevExecutor{metaClient: client.NewMetaClient(server.URL, staticServiceTokenSource("service"))}
	slots := []models.EnvironmentSlot{
		{TaskBinding: models.TaskBinding{Role: "input", Production: models.EnvironmentResource{Locator: "addp://engine/8/path/reference/roads?type=table&item_id=18"}}},
		{TaskBinding: models.TaskBinding{Role: "target", Production: models.EnvironmentResource{Locator: "addp://engine/8/path/reports?type=schema", Name: "new_table"}}},
	}
	ids, err := e.releaseResourceIdentities(t.Context(), 7, slots)
	if err != nil || !reflect.DeepEqual(ids, []uint{11, 12}) {
		t.Fatal(ids, err)
	}
	if _, err := e.releaseResourceIdentities(t.Context(), 9, slots); !errors.Is(err, ErrReleasePlan) {
		t.Fatal("cross-tenant source accepted", err)
	}
	if _, err := e.releaseResourceIdentities(t.Context(), 9, slots[1:]); !errors.Is(err, ErrReleasePlan) {
		t.Fatal("cross-tenant target accepted", err)
	}
	task := &models.DevTask{DevType: "query", Content: models.DevTaskContent{"query_type": "sql", "query": "DROP TABLE reports.data"}}
	if _, _, err := e.productionEffects(t.Context(), task, nil); !errors.Is(err, ErrReleasePlan) {
		t.Fatal("destructive SQL accepted", err)
	}
}
