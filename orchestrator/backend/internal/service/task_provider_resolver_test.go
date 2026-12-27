package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	commonClient "github.com/addp/common/client"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/taskprovider"
	"github.com/addp/orchestrator/internal/models"
)

func TestValidateStepParametersUsesDefaultsWithoutMutatingOverrides(t *testing.T) {
	contract := &taskprovider.ExecutionContract{
		InputSchema: map[string]interface{}{
			"type": "object", "additionalProperties": false,
			"properties": map[string]interface{}{"version": map[string]interface{}{"type": "integer", "minimum": 1}},
			"required":   []interface{}{"version"},
		},
		InputDefaults: map[string]interface{}{"version": 3},
	}
	for _, allowTemplates := range []bool{true, false} {
		for _, tc := range []struct {
			name       string
			parameters map[string]interface{}
			wantError  bool
		}{
			{"owner default", nil, false},
			{"explicit version", map[string]interface{}{"version": 4}, false},
			{"explicit zero", map[string]interface{}{"version": 0}, true},
			{"explicit null", map[string]interface{}{"version": nil}, true},
			{"wrong type", map[string]interface{}{"version": "3"}, true},
			{"unknown field", map[string]interface{}{"other": 3}, true},
			{"upstream reference", map[string]interface{}{"version": "{{source.outputs.version}}"}, !allowTemplates},
		} {
			t.Run(fmt.Sprintf("%s/templates=%t", tc.name, allowTemplates), func(t *testing.T) {
				before := fmt.Sprintf("%#v", tc.parameters)
				err := validateStepParametersByExecutionContract(models.Step{Parameters: tc.parameters}, contract, allowTemplates)
				if (err != nil) != tc.wantError {
					t.Fatalf("error = %v, want error %t", err, tc.wantError)
				}
				if fmt.Sprintf("%#v", tc.parameters) != before || contract.InputDefaults["version"] != 3 {
					t.Fatal("validation mutated inputs")
				}
			})
		}
	}
	contract.InputDefaults = nil
	if err := validateStepParametersByExecutionContract(models.Step{}, contract, true); err == nil {
		t.Fatal("missing required input without a default must fail")
	}
}

func TestValidateStepParametersDoesNotRepairExplicitObjectWithDefaults(t *testing.T) {
	contract := &taskprovider.ExecutionContract{
		InputSchema: map[string]interface{}{
			"type": "object", "additionalProperties": false,
			"properties": map[string]interface{}{"resource": map[string]interface{}{
				"type": "object", "properties": map[string]interface{}{"locator": map[string]interface{}{"type": "string"}},
				"required": []interface{}{"locator"}, "additionalProperties": false,
			}},
			"required": []interface{}{"resource"},
		},
		InputDefaults: map[string]interface{}{"resource": map[string]interface{}{"locator": "saved-table"}},
	}
	if err := validateStepParametersByExecutionContract(models.Step{}, contract, false); err != nil {
		t.Fatal(err)
	}
	step := models.Step{Parameters: map[string]interface{}{"resource": map[string]interface{}{}}}
	if err := validateStepParametersByExecutionContract(step, contract, false); err == nil {
		t.Fatal("explicit incomplete resource must fail")
	}
}

func TestValidateStepTaskReferencesUsesConcreteTaskExecutionContract(t *testing.T) {
	registry := taskProviderResolverForTest(t, map[uint]string{
		1: executionContractJSON(`{"type":"object","properties":{"limit":{"type":"integer"}},"additionalProperties":false}`),
	})
	err := registry.ValidateStepTaskReferences(context.Background(), 7, models.Steps{{
		ID: "query", Name: "Query", Provider: "develop", TaskType: "workflow", TaskID: 1,
		Parameters: map[string]interface{}{"limit": 100},
	}})
	if err != nil {
		t.Fatalf("ValidateStepTaskReferences() error = %v", err)
	}
}

func TestValidateStepTaskReferencesAcceptsRequiredOwnerDefault(t *testing.T) {
	registry := taskProviderResolverForTest(t, map[uint]string{
		1: `{"input_schema":{"type":"object","properties":{"version":{"type":"integer","minimum":1}},"required":["version"],"additionalProperties":false},"input_defaults":{"version":3},"input_ui_schema":{},"output_schema":{"type":"object","additionalProperties":false}}`,
	})
	steps := models.Steps{{ID: "model", Name: "Model", Provider: "develop", TaskType: "workflow", TaskID: 1}}
	if err := registry.ValidateStepTaskReferences(context.Background(), 7, steps); err != nil {
		t.Fatalf("owner default must satisfy required input: %v", err)
	}
	if steps[0].Parameters != nil {
		t.Fatal("validation must not freeze current owner defaults into the orchestration")
	}
}

func TestGetProviderRejectsOfflineDeclarationWithStableError(t *testing.T) {
	registry := &TaskProviderResolver{
		loadProvider: func(context.Context, string) (*commonModels.TaskProvider, error) {
			return &commonModels.TaskProvider{ModuleName: "develop", Enabled: true, Available: false}, nil
		},
	}

	_, err := registry.GetProvider(context.Background(), "develop")
	if !errors.Is(err, ErrTaskProviderUnavailable) {
		t.Fatalf("GetProvider() error = %v, want ErrTaskProviderUnavailable", err)
	}
}

func TestValidateStepTaskReferencesRejectsParameterOutsideConcreteContract(t *testing.T) {
	registry := taskProviderResolverForTest(t, map[uint]string{
		1: executionContractJSON(`{"type":"object","additionalProperties":false}`),
	})
	err := registry.ValidateStepTaskReferences(context.Background(), 7, models.Steps{{
		ID: "query", Name: "Query", Provider: "develop", TaskType: "workflow", TaskID: 1,
		Parameters: map[string]interface{}{"force": true},
	}})
	if err == nil || !strings.Contains(err.Error(), "parameters.force is not allowed") {
		t.Fatalf("error = %v, want force rejection", err)
	}
	var stepErr *StepTaskValidationError
	if !errors.As(err, &stepErr) || stepErr.Code != StepTaskParametersInvalid || stepErr.StepIndex != 0 {
		t.Fatalf("step error = %#v", stepErr)
	}
}

func TestValidateStepTaskReferencesSeparatesContractsForSameTaskType(t *testing.T) {
	registry := taskProviderResolverForTest(t, map[uint]string{
		1: executionContractJSON(`{"type":"object","properties":{"limit":{"type":"integer"}},"additionalProperties":false}`),
		2: executionContractJSON(`{"type":"object","properties":{"distance":{"type":"number"}},"additionalProperties":false}`),
	})
	err := registry.ValidateStepTaskReferences(context.Background(), 7, models.Steps{
		{ID: "first", Name: "First", Provider: "develop", TaskType: "workflow", TaskID: 1, Parameters: map[string]interface{}{"limit": 10}},
		{ID: "second", Name: "Second", Provider: "develop", TaskType: "workflow", TaskID: 2, Parameters: map[string]interface{}{"limit": 10}},
	})
	if err == nil || !strings.Contains(err.Error(), "steps[1]") || !strings.Contains(err.Error(), "parameters.limit") {
		t.Fatalf("error = %v, want task 2 contract rejection", err)
	}
}

func TestValidateStepTaskReferencesAcceptsOnlyDeclaredTypeCompatibleOutputs(t *testing.T) {
	registry := taskProviderResolverForTest(t, map[uint]string{
		1: `{
			"input_schema":{"type":"object","additionalProperties":false},
			"input_defaults":{},"input_ui_schema":{},
			"output_schema":{"type":"object","properties":{"save_3":{"type":"object","properties":{"resource":{"type":"object","properties":{"locator":{"type":"string"}},"additionalProperties":false}},"additionalProperties":false}},"additionalProperties":false}
		}`,
		2: executionContractJSON(`{"type":"object","properties":{"load_1":{"type":"object","properties":{"source_resource":{"type":"object","properties":{"locator":{"type":"string"}},"additionalProperties":false}},"additionalProperties":false}},"additionalProperties":false}`),
	})
	steps := models.Steps{
		{ID: "produce", Name: "Produce", Provider: "develop", TaskType: "workflow", TaskID: 1},
		{ID: "consume", Name: "Consume", Provider: "develop", TaskType: "workflow", TaskID: 2, DependsOn: []string{"produce"}, Parameters: map[string]interface{}{
			"load_1": map[string]interface{}{
				"source_resource": map[string]interface{}{"locator": "{{produce.outputs.save_3.resource.locator}}"},
			},
		}},
	}
	if err := registry.ValidateStepTaskReferences(context.Background(), 7, steps); err != nil {
		t.Fatalf("declared output binding error = %v", err)
	}

	steps[1].Parameters["load_1"].(map[string]interface{})["source_resource"].(map[string]interface{})["locator"] = "{{produce.metadata.result.produced_targets.0.locator}}"
	err := registry.ValidateStepTaskReferences(context.Background(), 7, steps)
	if err == nil || !strings.Contains(err.Error(), "declared output") {
		t.Fatalf("arbitrary output path error = %v", err)
	}
}

func TestValidateStepTaskReferencesFreezesWriteTargetNameAndMode(t *testing.T) {
	registry := taskProviderResolverForTest(t, map[uint]string{
		2: `{
			"input_schema":{"type":"object","additionalProperties":false},"input_defaults":{},"input_ui_schema":{},
			"output_schema":{"type":"object","properties":{"locator":{"type":"string"}},"additionalProperties":false}
		}`,
		1: `{
			"input_schema":{"type":"object","properties":{"target":{"type":"object","properties":{"parent_locator":{"type":"string"},"name":{"type":"string"},"write_mode":{"type":"string","enum":["create","overwrite"]}},"additionalProperties":false}},"additionalProperties":false},
			"input_defaults":{},"input_ui_schema":{},"output_schema":{"type":"object","additionalProperties":false}
		}`,
	})
	base := models.Step{ID: "write", Name: "Write", Provider: "develop", TaskType: "workflow", TaskID: 1, DependsOn: []string{"source"},
		Parameters: map[string]interface{}{"target": map[string]interface{}{"parent_locator": "{{source.outputs.locator}}", "name": "scene.glb", "write_mode": "create"}}}
	source := models.Step{ID: "source", Name: "Source", Provider: "develop", TaskType: "workflow", TaskID: 2}
	if err := registry.ValidateStepTaskReferences(context.Background(), 7, models.Steps{source, base}); err != nil {
		t.Fatalf("valid target binding rejected: %v", err)
	}
	for _, mutate := range []func(map[string]interface{}){
		func(target map[string]interface{}) { target["name"] = "{{source.outputs.name}}" },
		func(target map[string]interface{}) { target["write_mode"] = "{{source.outputs.mode}}" },
		func(target map[string]interface{}) { target["write_mode"] = "replace" },
	} {
		step := base
		target := map[string]interface{}{"parent_locator": "{{source.outputs.locator}}", "name": "scene.glb", "write_mode": "create"}
		mutate(target)
		step.Parameters = map[string]interface{}{"target": target}
		err := registry.ValidateStepTaskReferences(context.Background(), 7, models.Steps{source, step})
		if err == nil || !strings.Contains(err.Error(), "target") {
			t.Fatalf("invalid target binding accepted: %v", err)
		}
	}
}

func TestValidateStepTaskReferencesAcceptsModel3DVehicleAndSceneChain(t *testing.T) {
	// Model the resource ports of saved Develop tasks. Outputs use the actual
	// node ID, which is independent of the orchestration step ID.
	const locator = `{"type":"string","format":"resource-locator"}`
	const input = `{"type":"object","properties":{"locator":` + locator + `},"required":["locator"],"additionalProperties":false}`
	const source = `"source_resource":` + input
	const pair = source + `,"layer_resource":` + input
	contract := func(node, ports string) string {
		return fmt.Sprintf(`{
			"input_schema":{"type":"object","additionalProperties":false,"properties":{
				"%[1]s":{"type":"object","additionalProperties":false,"properties":{%[2]s}}
			}},
			"input_defaults":{},"input_ui_schema":{},
			"output_schema":{"type":"object","additionalProperties":false,"properties":{
				"%[1]s":{"type":"object","additionalProperties":false,"required":["resource"],"properties":{
					"resource":{"type":"object","required":["locator","type"],"properties":{"locator":`+locator+`,"type":{"type":"string"}}}
				}}
			}}
		}`, node, ports)
	}
	registry := taskProviderResolverForTest(t, map[uint]string{
		101: contract("candidate_save_1", ""),
		102: contract("vehicle", source),
		103: contract("merge", pair),
		104: contract("aerial_model_1", source),
		105: contract("export", source),
	})
	binding := func(value string) map[string]interface{} {
		return map[string]interface{}{"locator": value}
	}
	candidate := binding("{{detect.outputs.candidate_save_1.resource.locator}}")
	layer := binding("{{cars.outputs.vehicle.resource.locator}}")
	merge := map[string]interface{}{
		"source_resource": binding("{{base.outputs.aerial_model_1.resource.locator}}"),
		"layer_resource":  layer,
	}
	steps := models.Steps{
		{ID: "detect", Name: "车辆检测", Provider: "develop", TaskType: "workflow", TaskID: 101},
		{ID: "cars", Name: "车辆建模", Provider: "develop", TaskType: "workflow", TaskID: 102, DependsOn: []string{"detect"},
			Parameters: map[string]interface{}{"vehicle": map[string]interface{}{"source_resource": candidate}}},
		{ID: "base", Name: "影像底图", Provider: "develop", TaskType: "workflow", TaskID: 104},
		{ID: "city", Name: "场景合成", Provider: "develop", TaskType: "workflow", TaskID: 103, DependsOn: []string{"base", "cars"},
			Parameters: map[string]interface{}{"merge": merge}},
		{ID: "viewer", Name: "离线网页", Provider: "develop", TaskType: "workflow", TaskID: 105, DependsOn: []string{"city"},
			Parameters: map[string]interface{}{"export": map[string]interface{}{"source_resource": binding("{{city.outputs.merge.resource.locator}}")}}},
	}
	validate := func() error {
		if err := models.ValidateSteps(steps); err != nil {
			return err
		}
		return registry.ValidateStepTaskReferences(context.Background(), 7, steps)
	}
	if err := validate(); err != nil {
		t.Fatal(err)
	}
	result := func(node, uri string) models.StepResult {
		return models.StepResult{Status: "success", Result: map[string]interface{}{
			"outputs": map[string]interface{}{node: map[string]interface{}{"resource": map[string]interface{}{"locator": uri, "type": "file"}}},
		}}
	}
	const ground = "addp://engine/1/path/results/base.glb?type=file"
	const vehicles = "addp://engine/1/path/results/cars.glb?type=file"
	resolved, err := (&Executor{}).resolveTemplateReferences(steps[3].Parameters, models.StepResults{
		"base": result("aerial_model_1", ground), "cars": result("vehicle", vehicles),
	})
	if err != nil {
		t.Fatal(err)
	}
	ports := resolved["merge"].(map[string]interface{})
	if ports["source_resource"].(map[string]interface{})["locator"] != ground || ports["layer_resource"].(map[string]interface{})["locator"] != vehicles {
		t.Fatalf("unexpected scene inputs: %v", ports)
	}

	steps[3].DependsOn = []string{"base"}
	if err := models.ValidateSteps(steps); err == nil || !strings.Contains(err.Error(), "depends_on does not include") {
		t.Fatalf("missing layer dependency: %v", err)
	}
	steps[3].DependsOn = []string{"base", "cars"}
	for _, tc := range []struct {
		name             string
		target           map[string]interface{}
		key, value, want string
	}{
		{"metadata", layer, "locator", "{{cars.metadata.result.produced_targets.0.locator}}", "declared output"},
		{"wrong node", layer, "locator", "{{cars.outputs.unknown.resource.locator}}", "undeclared output"},
		{"unknown input", merge, "unknown_resource", "{{cars.outputs.vehicle.resource.locator}}", "not allowed by input_schema"},
		{"object as locator", candidate, "locator", "{{detect.outputs.candidate_save_1}}", "type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, exists := tc.target[tc.key]
			tc.target[tc.key] = tc.value
			defer func() {
				if exists {
					tc.target[tc.key] = before
				} else {
					delete(tc.target, tc.key)
				}
			}()
			if err := registry.ValidateStepTaskReferences(context.Background(), 7, steps); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

func TestGetTaskExecutionContractRequiresValidTaskDetailContract(t *testing.T) {
	registry := taskProviderResolverForTest(t, map[uint]string{
		1: `{"input_schema":{"type":"object"}}`,
	})
	provider, err := registry.GetProvider(context.Background(), "develop")
	if err != nil {
		t.Fatal(err)
	}
	_, err = registry.GetTaskExecutionContract(context.Background(), provider, "workflow", 1, 7)
	if err == nil || !strings.Contains(err.Error(), "execution_contract") {
		t.Fatalf("error = %v, want invalid execution_contract", err)
	}
}

func TestValidateStepTaskReferencesRejectsUndeclaredAndDeprecatedTaskTypesBeforeDetailCall(t *testing.T) {
	registry := taskProviderResolverForTest(t, map[uint]string{})
	provider, err := registry.GetProvider(context.Background(), "develop")
	if err != nil {
		t.Fatal(err)
	}
	provider.Capabilities = capabilityJSONForTest("query", false)
	err = registry.ValidateStepTaskReferences(context.Background(), 7, models.Steps{{
		ID: "workflow", Name: "Workflow", Provider: "develop", TaskType: "workflow", TaskID: 1,
	}})
	if err == nil || !strings.Contains(err.Error(), "not declared") {
		t.Fatalf("undeclared error = %v", err)
	}

	provider.Capabilities = capabilityJSONForTest("workflow", true)
	err = registry.ValidateStepTaskReferences(context.Background(), 7, models.Steps{{
		ID: "workflow", Name: "Workflow", Provider: "develop", TaskType: "workflow", TaskID: 1,
	}})
	if err == nil || !strings.Contains(err.Error(), "deprecated") {
		t.Fatalf("deprecated error = %v", err)
	}
}

func taskProviderResolverForTest(t *testing.T, contracts map[uint]string) *TaskProviderResolver {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer tenant-token" {
			http.Error(response, "missing token", http.StatusUnauthorized)
			return
		}
		var taskID uint
		if _, err := fmt.Sscanf(request.URL.Path, "/tasks/workflow/%d", &taskID); err != nil {
			http.NotFound(response, request)
			return
		}
		contract, exists := contracts[taskID]
		if !exists {
			http.NotFound(response, request)
			return
		}
		response.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(response, `{"id":%d,"task_type":"workflow","execution_contract":%s}`, taskID, contract)
	}))
	t.Cleanup(server.Close)
	tokenSource := registrationServiceTokens("tenant-token")
	systemClient := commonClient.NewSystemServiceClient(server.URL, tokenSource, server.Client())
	provider := &commonModels.TaskProvider{
		ModuleName: "develop", Backends: taskProviderBackendsForTest(server.URL), Available: true, Enabled: true,
		TaskProviderDeclaration: commonModels.TaskProviderDeclaration{
			TaskDetailEndpoint: "/tasks/{task_type}/{id}", Capabilities: capabilityJSONForTest("workflow", false),
		},
	}
	return &TaskProviderResolver{
		systemClient: systemClient, httpClient: server.Client(),
		loadProvider: func(context.Context, string) (*commonModels.TaskProvider, error) { return provider, nil },
	}
}

func taskProviderBackendsForTest(baseURLs ...string) []commonModels.TaskProviderBackend {
	backends := make([]commonModels.TaskProviderBackend, 0, len(baseURLs))
	for index, baseURL := range baseURLs {
		backends = append(backends, commonModels.TaskProviderBackend{
			InstanceID: fmt.Sprintf("backend-%d", index+1), BaseURL: baseURL, LeaseExpiresAt: time.Now().Add(time.Hour),
		})
	}
	return backends
}

func TestTaskProviderResolverRoundRobinsCurrentBackendPool(t *testing.T) {
	provider := &commonModels.TaskProvider{
		ModuleName: "meta", Available: true, Backends: taskProviderBackendsForTest("http://meta-a:8082", "http://meta-b:8082"),
	}
	resolver := &TaskProviderResolver{
		loadProvider: func(context.Context, string) (*commonModels.TaskProvider, error) { return provider, nil },
	}

	first, err := resolver.GetProvider(context.Background(), "meta")
	if err != nil {
		t.Fatal(err)
	}
	firstURL := first.ResolvedBaseURL
	second, err := resolver.GetProvider(context.Background(), "meta")
	if err != nil {
		t.Fatal(err)
	}
	if firstURL != "http://meta-a:8082" || second.ResolvedBaseURL != "http://meta-b:8082" {
		t.Fatalf("resolved URLs = %q, %q", firstURL, second.ResolvedBaseURL)
	}
}

func capabilityJSONForTest(taskType string, deprecated bool) *commonModels.JSONString {
	raw := commonModels.JSONString(fmt.Sprintf(`{
		"schema_version":"task.capabilities/v2",
		"task_capabilities":[{
			"type":%q,"display_name":%q,"description":"task",
			"definition_schema":{"type":"object"},
			"supports_schedule":false,"supports_cancel":false,"supports_inline_execution":false,
			"create_url":"/tasks/create","edit_url":"/tasks/edit?id=:id","deprecated":%t
		}]
	}`, taskType, taskType, deprecated))
	return &raw
}

func executionContractJSON(inputSchema string) string {
	return `{
		"input_schema":` + inputSchema + `,
		"input_defaults":{},
		"input_ui_schema":{},
		"output_schema":{"type":"object","additionalProperties":false}
	}`
}

func taskCapabilitiesForTest(taskType string, deprecated bool, _ string) string {
	return string(*capabilityJSONForTest(taskType, deprecated))
}

func TestCity3DProfilesKeepDatasetBindingsAndHeightPolicy(t *testing.T) {
	const locator = `{"type":"string","format":"resource-locator"}`
	const resource = `{"type":"object","required":["locator"],"properties":{"locator":` + locator + `},"additionalProperties":false}`
	const contract = `{
		"input_schema":{"type":"object","additionalProperties":false,"properties":%s},
		"input_defaults":{},"input_ui_schema":{},
		"output_schema":{"type":"object","additionalProperties":false,"properties":%s}
	}`
	registry := taskProviderResolverForTest(t, map[uint]string{
		201: fmt.Sprintf(contract,
			`{"source_resource":`+resource+`}`,
			`{"buildings":{"type":"object","required":["resource"],"properties":{"resource":`+resource+`}}}`),
		202: fmt.Sprintf(contract,
			`{"building":{"type":"object","required":["source_resource","height_strategy"],"properties":{"source_resource":`+resource+`,"height_strategy":{"type":"string","enum":["dsm_dtm","footprint_heuristic"]},"height_confidence":{"type":"string","enum":["measured","low"]},"dsm_resource":`+resource+`},"additionalProperties":false}}`,
			`{"mesh":{"type":"object","required":["resource"],"properties":{"resource":`+resource+`}}}`),
		203: fmt.Sprintf(contract,
			`{"source_resource":`+resource+`,"image_resource":`+resource+`}`,
			`{"textured":{"type":"object","required":["resource"],"properties":{"resource":`+resource+`}}}`),
		204: fmt.Sprintf(contract,
			`{"source_resource":`+resource+`}`,
			`{"html":{"type":"object","required":["resource"],"properties":{"resource":`+resource+`}}}`),
	})
	profiles := []struct {
		name, rgb, buildings, dsm, heightStrategy, confidence string
	}{
		{name: "city3d-kowloon", rgb: "addp://kowloon/rgb", buildings: "addp://kowloon/buildings", dsm: "addp://kowloon/dsm", heightStrategy: "dsm_dtm", confidence: "measured"},
		{name: "city3d-taipei", rgb: "addp://taipei/rgb", buildings: "addp://taipei/buildings", dsm: "", heightStrategy: "footprint_heuristic", confidence: "low"},
	}
	for _, profile := range profiles {
		t.Run(profile.name, func(t *testing.T) {
			buildingInput := map[string]interface{}{
				"source_resource":   map[string]interface{}{"locator": "{{identify.outputs.buildings.resource.locator}}"},
				"height_strategy":   profile.heightStrategy,
				"height_confidence": profile.confidence,
			}
			if profile.dsm != "" {
				buildingInput["dsm_resource"] = map[string]interface{}{"locator": profile.dsm}
			}
			steps := models.Steps{
				{ID: "identify", Name: "建筑识别", Provider: "develop", TaskType: "workflow", TaskID: 201, Parameters: map[string]interface{}{"source_resource": map[string]interface{}{"locator": profile.buildings}}},
				{ID: "blocks", Name: "建筑拉伸", Provider: "develop", TaskType: "workflow", TaskID: 202, DependsOn: []string{"identify"}, Parameters: map[string]interface{}{"building": buildingInput}},
				{ID: "roof", Name: "建筑贴图", Provider: "develop", TaskType: "workflow", TaskID: 203, DependsOn: []string{"blocks", "identify"}, Parameters: map[string]interface{}{
					"source_resource": map[string]interface{}{"locator": "{{blocks.outputs.mesh.resource.locator}}"},
					"image_resource":  map[string]interface{}{"locator": profile.rgb},
				}},
				{ID: "viewer", Name: "导出网页", Provider: "develop", TaskType: "workflow", TaskID: 204, DependsOn: []string{"roof"}, Parameters: map[string]interface{}{"source_resource": map[string]interface{}{"locator": "{{roof.outputs.textured.resource.locator}}"}}},
			}
			if err := registry.ValidateStepTaskReferences(context.Background(), 7, steps); err != nil {
				t.Fatalf("profile bindings rejected: %v", err)
			}
			if profile.heightStrategy == "footprint_heuristic" && profile.confidence != "low" {
				t.Fatal("RGB-only profile must declare low height confidence")
			}
		})
	}
}

func TestCity3DRecognitionBranchesSaveBeforeSceneMerge(t *testing.T) {
	const locator = `{"type":"string","format":"resource-locator"}`
	const resource = `{"type":"object","required":["locator"],"properties":{"locator":` + locator + `},"additionalProperties":false}`
	const contract = `{"input_schema":{"type":"object","additionalProperties":false,"properties":%s},"input_defaults":{},"input_ui_schema":{},"output_schema":{"type":"object","additionalProperties":false,"properties":%s}}`
	contracts := map[uint]string{}
	for id := uint(301); id <= 304; id++ {
		contracts[id] = fmt.Sprintf(contract,
			`{"source_resource":`+resource+`}`,
			`{"candidate_save":{"type":"object","required":["resource"],"properties":{"resource":`+resource+`}}}`)
	}
	contracts[305] = fmt.Sprintf(contract,
		`{"building":{"type":"object","required":["locator"],"properties":{"locator":`+locator+`}},"road":{"type":"object","required":["locator"],"properties":{"locator":`+locator+`}},"tree":{"type":"object","required":["locator"],"properties":{"locator":`+locator+`}},"car":{"type":"object","required":["locator"],"properties":{"locator":`+locator+`}}}`,
		`{"scene":{"type":"object","required":["resource"],"properties":{"resource":`+resource+`}}}`)
	registry := taskProviderResolverForTest(t, contracts)
	branches := []struct {
		id, name string
		taskID   uint
	}{
		{id: "building", name: "建筑识别", taskID: 301},
		{id: "road", name: "道路识别", taskID: 302},
		{id: "tree", name: "树木识别", taskID: 303},
		{id: "car", name: "车辆检测", taskID: 304},
	}
	steps := make(models.Steps, 0, len(branches)+1)
	mergeParameters := map[string]interface{}{}
	for _, branch := range branches {
		steps = append(steps, models.Step{
			ID: branch.id, Name: branch.name, Provider: "develop", TaskType: "workflow", TaskID: branch.taskID,
			Parameters: map[string]interface{}{"source_resource": map[string]interface{}{"locator": "addp://input/" + branch.id}},
		})
		mergeParameters[branch.id] = map[string]interface{}{"locator": "{{" + branch.id + ".outputs.candidate_save.resource.locator}}"}
	}
	steps = append(steps, models.Step{
		ID: "scene", Name: "场景汇合", Provider: "develop", TaskType: "workflow", TaskID: 305,
		DependsOn: []string{"building", "road", "tree", "car"}, Parameters: mergeParameters,
	})
	if err := models.ValidateSteps(steps); err != nil {
		t.Fatalf("parallel branches must form a valid DAG: %v", err)
	}
	if err := registry.ValidateStepTaskReferences(context.Background(), 7, steps); err != nil {
		t.Fatalf("candidate outputs must bind to scene merge: %v", err)
	}

	steps[len(steps)-1].DependsOn = []string{"building", "road", "tree"}
	if err := models.ValidateSteps(steps); err == nil || !strings.Contains(err.Error(), "depends_on does not include") {
		t.Fatalf("missing car dependency must fail, got %v", err)
	}
}
