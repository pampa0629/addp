package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/repository"
)

func TestRasterMosaicCollectionRequiresReferences(t *testing.T) {
	svc := newWorkflowValidationTestService(t)
	svc.listWorkflowOperators = func(context.Context, *commonModels.Engine) ([]commonModels.OperatorDescriptor, error) {
		return []commonModels.OperatorDescriptor{
			{ID: "source", Name: "source", ExecutionModes: []string{"workflow"}, Effects: []string{"read"}},
			{ID: "raster_mosaic", Name: "raster_mosaic", ExecutionModes: []string{"workflow"}, Effects: []string{"read"}, Parameters: []commonModels.ParameterDescriptor{
				{Name: "input_rasters", Type: "array", ItemType: "raster", ParamType: "input", Required: true},
			}},
		}, nil
	}
	ref := map[string]interface{}{"$ref": "source", "port": "default"}
	for _, tc := range []struct {
		name  string
		value interface{}
		valid bool
	}{
		{"references", []interface{}{ref, ref, ref}, true},
		{"empty", []interface{}{}, false},
		{"bare-ref", ref, false},
		{"raw-path", []interface{}{"/private/a.tif", "/private/b.tif"}, false},
		{"mixed-forged", []interface{}{ref, map[string]interface{}{"runtime_type": "raster"}}, false},
		{"null", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := svc.ValidateWorkflowForTenant(context.Background(), 12, map[string]interface{}{"tasks": []interface{}{
				map[string]interface{}{"id": "source", "operator": "source", "params": map[string]interface{}{}, "depends_on": []interface{}{}},
				map[string]interface{}{"id": "mosaic", "operator": "raster_mosaic", "params": map[string]interface{}{"input_rasters": tc.value}, "depends_on": []interface{}{"source"}},
			}}, 7)
			if err != nil || result.Valid != tc.valid {
				t.Fatalf("result=%#v err=%v", result, err)
			}
			if !tc.valid && (len(result.Errors) != 1 || result.Errors[0].Code != "raster_reference_required") {
				t.Fatalf("errors=%#v", result.Errors)
			}
		})
	}
}

func TestOperatorDiscoveryReturnsWorkflowCapableOperatorsOnly(t *testing.T) {
	capabilities, err := plugin.MarshalEngineCapabilities(plugin.NewWorkflowCapabilities("acme_geo_workflow", "addp.workflow/v1"))
	if err != nil {
		t.Fatalf("MarshalEngineCapabilities() error = %v", err)
	}
	capabilitiesJSON := commonModels.JSONString(capabilities)
	descriptor := &commonModels.EngineRuntimeDescriptor{
		ID:               12,
		Name:             "acme geo workflow",
		EngineType:       "geopython_workflow",
		LifecycleState:   "active",
		ConnectionStatus: commonModels.EngineConnectionOnline,
		Capabilities:     &capabilitiesJSON,
		RuntimeEndpoint: &commonModels.EngineRuntimeEndpoint{
			Protocol: "http", Host: "workflow", Port: 8099,
		},
	}

	service := &OperatorDiscoveryService{
		getRuntimeDescriptor: func(_ context.Context, _ uint, id uint) (*commonModels.EngineRuntimeDescriptor, error) {
			if id != descriptor.ID {
				t.Fatalf("engine id = %d, want %d", id, descriptor.ID)
			}
			return descriptor, nil
		},
		listWorkflowOperators: func(ctx context.Context, engine *commonModels.Engine) ([]commonModels.OperatorDescriptor, error) {
			return []commonModels.OperatorDescriptor{
				{
					ID:             "load",
					Name:           "load",
					ExecutionModes: []string{"workflow"},
					Effects:        []string{"read"},
					Parameters: []commonModels.ParameterDescriptor{
						{Name: "connection_info", Type: "object"},
						{Name: "schema", Type: "string"},
						{Name: "table", Type: "string"},
						{Name: "path", Type: "string"},
					},
				},
				{
					ID:             "raster_to_cog",
					Name:           "raster_to_cog",
					ExecutionModes: []string{"workflow", "direct"},
					Effects:        []string{"read"},
					Parameters: []commonModels.ParameterDescriptor{
						{Name: "access_plan", Type: "object"},
						{Name: "options", Type: "object"},
					},
				},
				{
					ID:             "direct_only",
					Name:           "direct_only",
					ExecutionModes: []string{"direct"},
					Effects:        []string{"read"},
				},
			}, nil
		},
	}

	operators, err := service.GetOperatorsByWorkflowEngineIDForTenant(context.Background(), descriptor.ID, 7)
	if err != nil {
		t.Fatalf("GetOperatorsByWorkflowEngineID() error = %v", err)
	}
	if len(operators) != 2 {
		t.Fatalf("operators len = %d, want 2: %+v", len(operators), operators)
	}
	if operators[0].Name != "load" || operators[1].Name != "raster_to_cog" {
		t.Fatalf("unexpected operators: %+v", operators)
	}
	publicNames := map[string]bool{}
	for _, parameter := range operators[0].PublicParameters {
		publicNames[parameter.Name] = true
	}
	for _, name := range []string{"source_resource", "locator"} {
		if !publicNames[name] {
			t.Fatalf("load public parameters = %+v, missing %s", operators[0].PublicParameters, name)
		}
	}
	for _, name := range []string{"connection_info", "schema", "table"} {
		if publicNames[name] {
			t.Fatalf("load public parameters = %+v, runtime param %s leaked", operators[0].PublicParameters, name)
		}
	}
	for _, name := range []string{"source_type", "format", "geojson", "文件"} {
		if publicNames[name] {
			t.Fatalf("load public parameters = %+v, obsolete param %s leaked", operators[0].PublicParameters, name)
		}
	}
	if len(operators[0].Parameters) != 4 {
		t.Fatalf("runtime parameters should remain intact for runtime contract: %+v", operators[0].Parameters)
	}
	assertResourceBinding(t, operators[0].PublicParameters, "source_resource", map[string]interface{}{
		"mode":                  "existing",
		"locator_param":         "locator",
		"geometry_column_param": "geom_column",
	})
	loadPicker := parameterByName(t, operators[0].PublicParameters, "source_resource")
	if loadPicker.DisplayName != "数据源" {
		t.Fatalf("load display_name = %q, want 数据源", loadPicker.DisplayName)
	}
	formats, ok := loadPicker.UIConfig["file_formats"].([]string)
	if !ok || len(formats) == 0 {
		t.Fatalf("load file_formats = %#v, want non-empty string list", loadPicker.UIConfig["file_formats"])
	}
	for _, name := range []string{"locator", "target_parent_locator", "target_name", "write_mode", "source_crs"} {
		parameterByName(t, operators[1].PublicParameters, name)
	}
	for _, parameter := range operators[1].PublicParameters {
		if parameter.Name == "access_plan" || parameter.Name == "options" {
			t.Fatalf("raster conversion leaked runtime parameter: %+v", parameter)
		}
	}
}

func TestOperatorDiscoveryPublishesTargetResourceBinding(t *testing.T) {
	operators := []commonModels.OperatorDescriptor{{
		ID: "save",
		Parameters: []commonModels.ParameterDescriptor{
			{Name: "mode", Type: "string"},
			{Name: "connection_info", Type: "object"},
			{Name: "schema", Type: "string"},
			{Name: "table", Type: "string"},
			{Name: "path", Type: "string"},
		},
	}}

	publicOperators := publicWorkflowOperators(testWorkflowRuntimeEngine("geopython_workflow"), operators)
	if len(publicOperators) != 1 {
		t.Fatalf("operators len = %d, want 1", len(publicOperators))
	}
	assertResourceBinding(t, publicOperators[0].PublicParameters, "target_resource", map[string]interface{}{
		"mode":                 "target",
		"parent_locator_param": "target_parent_locator",
		"name_param":           "target_name",
	})
	publicNames := map[string]bool{}
	for _, parameter := range publicOperators[0].PublicParameters {
		publicNames[parameter.Name] = true
	}
	for _, name := range []string{"target_type", "format", "文件目标"} {
		if publicNames[name] {
			t.Fatalf("save public parameters = %+v, obsolete param %s leaked", publicOperators[0].PublicParameters, name)
		}
	}
}

func TestSparkSaveResourceBindingDoesNotForceDatabaseModeOntoObjectResults(t *testing.T) {
	operators := publicWorkflowOperators(testWorkflowRuntimeEngine("spark_workflow"), []commonModels.OperatorDescriptor{{
		ID: "save",
		Parameters: []commonModels.ParameterDescriptor{
			{Name: "mode", Type: "string"},
			{Name: "connection_info", Type: "object"},
			{Name: "schema", Type: "string"},
			{Name: "table", Type: "string"},
			{Name: "path", Type: "string"},
		},
	}})

	picker := parameterByName(t, operators[0].PublicParameters, "target_resource")
	if picker.DisplayName != "保存目标" {
		t.Fatalf("save display_name = %q, want 保存目标", picker.DisplayName)
	}
	binding := picker.UIConfig["resource_binding"].(map[string]interface{})
	if defaults, exists := binding["default_params"]; exists {
		t.Fatalf("save binding must let the target adapter derive its mode: %#v", defaults)
	}
}

func TestSparkLoadFormatIsDerivedRuntimeParameter(t *testing.T) {
	operators := publicWorkflowOperators(testWorkflowRuntimeEngine("spark_workflow"), []commonModels.OperatorDescriptor{{
		ID:         "load",
		Parameters: []commonModels.ParameterDescriptor{{Name: "format", Type: "string"}},
	}})
	for _, parameter := range operators[0].PublicParameters {
		if parameter.Name == "format" {
			t.Fatal("derived file format was published as a user parameter")
		}
	}
	spec, _ := workflowOperatorAdapterSpecFor("spark_workflow", "load")
	if err := rejectDirectWorkflowRuntimeParams(map[string]interface{}{"format": "parquet"}, spec); err == nil {
		t.Fatal("task-supplied format was accepted instead of resource facts")
	}
}

func TestSparkLoadIndexIsDerivedAndSelectableOnlyForRead(t *testing.T) {
	operators := publicWorkflowOperators(testWorkflowRuntimeEngine("spark_workflow"), []commonModels.OperatorDescriptor{{ID: "load", Parameters: []commonModels.ParameterDescriptor{{Name: "index", Type: "string"}, {Name: "array_fields", Type: "array"}}}})
	picker := parameterByName(t, operators[0].PublicParameters, "source_resource")
	if values := picker.UIConfig["resource_binding"].(map[string]interface{})["type_values"].(map[string]interface{}); values["index"] != "index" {
		t.Fatalf("missing index binding: %#v", values)
	}
	for _, parameter := range operators[0].PublicParameters {
		if parameter.Name == "index" {
			t.Fatal("runtime index leaked into public parameters")
		}
	}
	parameterByName(t, operators[0].PublicParameters, "array_fields")
	spec, _ := workflowOperatorAdapterSpecFor("spark_workflow", "load")
	if err := rejectDirectWorkflowRuntimeParams(map[string]interface{}{"index": "private"}, spec); err == nil {
		t.Fatal("direct index accepted")
	}
}

func TestOperatorDiscoveryPublishesSuperMapUdbxNFSTargetOnly(t *testing.T) {
	operators := []commonModels.OperatorDescriptor{{
		ID: "datasource.create",
		Parameters: []commonModels.ParameterDescriptor{
			{Name: "connection_info", Type: "object"},
			{Name: "path", Type: "string"},
		},
	}}

	publicOperators := publicWorkflowOperators(testWorkflowRuntimeEngine("supermap_workflow"), operators)
	if len(publicOperators) != 1 {
		t.Fatalf("operators len = %d, want 1", len(publicOperators))
	}
	picker := parameterByName(t, publicOperators[0].PublicParameters, "target_resource")
	if picker.DisplayName != "UDBX 保存目录" {
		t.Fatalf("target display_name = %q, want UDBX 保存目录", picker.DisplayName)
	}
	families, ok := picker.UIConfig["engine_families"].([]string)
	if !ok || len(families) != 1 || families[0] != "file" {
		t.Fatalf("engine_families = %#v, want file only", picker.UIConfig["engine_families"])
	}
	engineTypes, ok := picker.UIConfig["engine_types"].([]string)
	if !ok || len(engineTypes) != 2 || engineTypes[0] != "postgresql" || engineTypes[1] != "nfs" {
		t.Fatalf("engine_types = %#v, want runtime write range intersected with file family", picker.UIConfig["engine_types"])
	}
	parentTypes, ok := picker.UIConfig["selectable_parent_node_types"].([]string)
	if !ok {
		t.Fatalf("selectable_parent_node_types = %#v, want string list", picker.UIConfig["selectable_parent_node_types"])
	}
	for _, parentType := range parentTypes {
		if parentType == "bucket" || parentType == "prefix" {
			t.Fatalf("SuperMap UDBX target should not expose object storage parent type: %#v", parentTypes)
		}
	}
}

func assertResourceBinding(t *testing.T, parameters []commonModels.ParameterDescriptor, parameterName string, expected map[string]interface{}) {
	t.Helper()
	parameter := parameterByName(t, parameters, parameterName)
	binding, ok := parameter.UIConfig["resource_binding"].(map[string]interface{})
	if !ok {
		t.Fatalf("parameter %s resource_binding = %#v, want object", parameterName, parameter.UIConfig["resource_binding"])
	}
	for key, value := range expected {
		if binding[key] != value {
			t.Fatalf("parameter %s resource_binding[%s] = %#v, want %#v", parameterName, key, binding[key], value)
		}
	}
}

func parameterByName(t *testing.T, parameters []commonModels.ParameterDescriptor, parameterName string) commonModels.ParameterDescriptor {
	t.Helper()
	for _, parameter := range parameters {
		if parameter.Name == parameterName {
			return parameter
		}
	}
	t.Fatalf("public parameters = %+v, missing %s", parameters, parameterName)
	return commonModels.ParameterDescriptor{}
}

func TestValidateWorkflowOperatorContractsRejectsPublicResourceParamInRuntimeSpec(t *testing.T) {
	err := validateWorkflowOperatorContracts("geopython_workflow", []commonModels.OperatorDescriptor{{
		ID:      "load",
		Effects: []string{"read"},
		Parameters: []commonModels.ParameterDescriptor{
			{Name: "locator", Type: "string"},
		},
	}})
	if err == nil {
		t.Fatal("validateWorkflowOperatorContracts() error = nil, want public resource param error")
	}
}

func TestValidateWorkflowOperatorContractsRequiresAdapterRuntimeParams(t *testing.T) {
	err := validateWorkflowOperatorContracts("supermap_workflow", []commonModels.OperatorDescriptor{{
		ID:      "datasource.open_postgis",
		Effects: []string{"read"},
		Parameters: []commonModels.ParameterDescriptor{
			{Name: "connection_info", Type: "object"},
			{Name: "schema", Type: "string"},
		},
	}})
	if err == nil {
		t.Fatal("validateWorkflowOperatorContracts() error = nil, want missing table error")
	}
}

func TestValidateWorkflowOperatorContractsAcceptsSuperMapS3MAccessPlanOnly(t *testing.T) {
	err := validateWorkflowOperatorContracts("supermap_workflow", []commonModels.OperatorDescriptor{{
		ID:      "osgb_scene_to_s3m",
		Effects: []string{"read", "write"},
		Parameters: []commonModels.ParameterDescriptor{
			{Name: "access_plan", Type: "object"},
		},
	}})
	if err != nil {
		t.Fatalf("validateWorkflowOperatorContracts() error = %v, want nil", err)
	}
}

func TestValidateWorkflowOperatorContractsRejectsDuplicateRuntimeParam(t *testing.T) {
	err := validateWorkflowOperatorContracts("acme_workflow", []commonModels.OperatorDescriptor{{
		ID:      "duplicate",
		Effects: []string{"read"},
		Parameters: []commonModels.ParameterDescriptor{
			{Name: "mode", Type: "string"},
			{Name: "mode", Type: "string"},
		},
	}})
	if err == nil {
		t.Fatal("validateWorkflowOperatorContracts() error = nil, want duplicate parameter error")
	}
}

func TestValidateWorkflowOperatorContractsRequiresEffects(t *testing.T) {
	err := validateWorkflowOperatorContracts("acme_workflow", []commonModels.OperatorDescriptor{{
		ID: "missing_effects",
	}})
	if err == nil {
		t.Fatal("validateWorkflowOperatorContracts() error = nil, want missing effects error")
	}
}

func TestValidateWorkflowOperatorContractsRejectsUnsupportedAndDuplicateEffects(t *testing.T) {
	for name, effects := range map[string][]string{
		"unsupported": {"network"},
		"duplicate":   {"read", "read"},
	} {
		t.Run(name, func(t *testing.T) {
			err := validateWorkflowOperatorContracts("acme_workflow", []commonModels.OperatorDescriptor{{
				ID:      name,
				Effects: effects,
			}})
			if err == nil {
				t.Fatalf("validateWorkflowOperatorContracts() error = nil, want effects validation error for %v", effects)
			}
		})
	}
}

func TestValidateWorkflowAcceptsPublicOperatorParameters(t *testing.T) {
	service := newWorkflowValidationTestService(t)
	result, err := service.ValidateWorkflowForTenant(context.Background(), 12, map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":         "buffer_1",
				"operator":   "buffer",
				"params":     map[string]interface{}{"distance": float64(50)},
				"depends_on": []interface{}{},
			},
		},
	}, 7)
	if err != nil {
		t.Fatalf("ValidateWorkflow() error = %v", err)
	}
	if !result.Valid || len(result.Errors) != 0 {
		t.Fatalf("ValidateWorkflow() result = %+v, want valid", result)
	}
}

func TestValidateWorkflowRejectsUnknownOperatorAndPrivateParameter(t *testing.T) {
	service := newWorkflowValidationTestService(t)
	result, err := service.ValidateWorkflowForTenant(context.Background(), 12, map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":         "unknown_1",
				"operator":   "missing",
				"params":     map[string]interface{}{},
				"depends_on": []interface{}{},
			},
			map[string]interface{}{
				"id":         "buffer_1",
				"operator":   "buffer",
				"params":     map[string]interface{}{"connection_info": map[string]interface{}{}},
				"depends_on": []interface{}{"unknown_1"},
			},
		},
	}, 7)
	if err != nil {
		t.Fatalf("ValidateWorkflow() error = %v", err)
	}
	if result.Valid {
		t.Fatalf("ValidateWorkflow() result = %+v, want invalid", result)
	}
	codes := map[string]bool{}
	for _, issue := range result.Errors {
		codes[issue.Code] = true
	}
	for _, code := range []string{"operator_not_found", "required_parameter_missing", "parameter_not_public"} {
		if !codes[code] {
			t.Fatalf("ValidateWorkflow() errors = %+v, missing code %s", result.Errors, code)
		}
	}
}

func TestDevExecutorRejectsWorkflowBeforeCreatingExecution(t *testing.T) {
	executor := &DevExecutor{operatorDiscovery: newWorkflowValidationTestService(t)}
	err := executor.validateWorkflowBeforeExecution(
		context.Background(),
		map[string]interface{}{
			"workflow_definition": map[string]interface{}{
				"tasks": []interface{}{
					map[string]interface{}{
						"id":         "buffer_1",
						"operator":   "missing",
						"params":     map[string]interface{}{},
						"depends_on": []interface{}{},
					},
				},
			},
		},
		map[string]interface{}{"engine_id": float64(12)},
		3,
	)
	if err == nil {
		t.Fatal("validateWorkflowBeforeExecution() error = nil, want validation failure")
	}
}

func TestOperatorDiscoveryRejectsAnotherTenantEngine(t *testing.T) {
	service := newWorkflowValidationTestService(t)
	service.getRuntimeDescriptor = func(_ context.Context, tenantID, _ uint) (*commonModels.EngineRuntimeDescriptor, error) {
		if tenantID == 3 {
			return nil, fmt.Errorf("System API returned HTTP 403")
		}
		return nil, nil
	}

	_, err := service.GetOperatorsByWorkflowEngineIDForTenant(context.Background(), 12, 3)
	if err == nil {
		t.Fatal("GetOperatorsByWorkflowEngineIDForTenant() error = nil, want access denial")
	}
}

func newWorkflowValidationTestService(t *testing.T) *OperatorDiscoveryService {
	t.Helper()
	capabilities, err := plugin.MarshalEngineCapabilities(plugin.NewWorkflowCapabilities("acme_workflow", "addp.workflow/v1"))
	if err != nil {
		t.Fatalf("MarshalEngineCapabilities() error = %v", err)
	}
	capabilitiesJSON := commonModels.JSONString(capabilities)
	descriptor := &commonModels.EngineRuntimeDescriptor{
		ID:               12,
		Name:             "acme workflow",
		EngineType:       "acme_workflow",
		LifecycleState:   "active",
		ConnectionStatus: commonModels.EngineConnectionOnline,
		Capabilities:     &capabilitiesJSON,
		RuntimeEndpoint: &commonModels.EngineRuntimeEndpoint{
			Protocol: "http", Host: "workflow", Port: 8099,
		},
	}
	return &OperatorDiscoveryService{
		getRuntimeDescriptor: func(_ context.Context, _ uint, _ uint) (*commonModels.EngineRuntimeDescriptor, error) {
			return descriptor, nil
		},
		listWorkflowOperators: func(context.Context, *commonModels.Engine) ([]commonModels.OperatorDescriptor, error) {
			return []commonModels.OperatorDescriptor{{
				ID:             "buffer",
				Name:           "buffer",
				ExecutionModes: []string{"workflow"},
				Effects:        []string{"read"},
				Parameters: []commonModels.ParameterDescriptor{{
					Name: "distance", Type: "float", Required: true,
				}},
			}}, nil
		},
	}
}

func TestValidateWorkflowRequiresRasterPortReference(t *testing.T) {
	svc := newWorkflowValidationTestService(t)
	svc.listWorkflowOperators = func(context.Context, *commonModels.Engine) ([]commonModels.OperatorDescriptor, error) {
		return []commonModels.OperatorDescriptor{
			{ID: "source", Name: "source", ExecutionModes: []string{"workflow"}, Effects: []string{"read"}},
			{ID: "statistics", Name: "statistics", ExecutionModes: []string{"workflow"}, Effects: []string{"read"}, Parameters: []commonModels.ParameterDescriptor{{Name: "input_raster", Type: "raster", ParamType: "input", Required: true}}},
		}, nil
	}
	for _, tc := range []struct {
		name  string
		value interface{}
		valid bool
	}{
		{"reference", map[string]interface{}{"$ref": "load", "port": "default"}, true},
		{"forged", map[string]interface{}{"path": "/etc/input.tif"}, false},
		{"raw_path", "/etc/input.tif", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := svc.ValidateWorkflowForTenant(context.Background(), 12, map[string]interface{}{"tasks": []interface{}{
				map[string]interface{}{"id": "load", "operator": "source", "params": map[string]interface{}{}, "depends_on": []interface{}{}},
				map[string]interface{}{"id": "stats", "operator": "statistics", "params": map[string]interface{}{"input_raster": tc.value}, "depends_on": []interface{}{"load"}},
			}}, 7)
			if err != nil || result.Valid != tc.valid {
				t.Fatalf("result = %+v, err = %v", result, err)
			}
		})
	}
}

func TestResourcePickerUsesRuntimeInstanceAccessNotOperatorWhitelist(t *testing.T) {
	first := testWorkflowRuntimeEngine("spark_workflow")
	caps := plugin.NewWorkflowCapabilities("spark_workflow", "addp.workflow/v1")
	caps.Compute.Workflow.StorageAccess = &plugin.WorkflowStorageAccessCapability{ReadEngineTypes: []string{"custom_store"}, WriteEngineTypes: []string{}}
	raw, err := plugin.MarshalEngineCapabilities(caps)
	if err != nil {
		t.Fatal(err)
	}
	value := commonModels.JSONString(raw)
	second := &commonModels.Engine{EngineType: "spark_workflow", Capabilities: &value}
	save := commonModels.OperatorDescriptor{ID: "save"}
	firstPicker := parameterByName(t, publicOperatorParameters(first, save), "target_resource")
	secondPicker := parameterByName(t, publicOperatorParameters(second, save), "target_resource")
	if len(firstPicker.UIConfig["engine_types"].([]string)) == 0 || len(secondPicker.UIConfig["engine_types"].([]string)) != 0 {
		t.Fatal("same runtime type ignored instance access")
	}
	loadPicker := parameterByName(t, publicOperatorParameters(second, commonModels.OperatorDescriptor{ID: "load"}), "source_resource")
	if types := loadPicker.UIConfig["engine_types"].([]string); len(types) != 1 || types[0] != "custom_store" {
		t.Fatalf("dynamic connector discarded: %#v", types)
	}
	missing := parameterByName(t, publicOperatorParameters(&commonModels.Engine{EngineType: "spark_workflow"}, save), "target_resource")
	if types := missing.UIConfig["engine_types"].([]string); types == nil || len(types) != 0 {
		t.Fatalf("missing access must publish empty array: %#v", types)
	}
}

func TestWorkflowPreflightRejectsProvidedParameterTypes(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		value      interface{}
		valid      bool
	}{
		{"scalar-resolution", "array", float64(90), false},
		{"paired-resolution", "array", []interface{}{float64(90), float64(90)}, true},
		{"string-number", "float", "90", false},
		{"fractional-integer", "integer", 1.5, false},
		{"null-object", "object", nil, false},
		{"object", "object", map[string]interface{}{"nested": "value"}, true},
		{"string-boolean", "boolean", "false", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newWorkflowValidationTestService(t)
			svc.listWorkflowOperators = func(context.Context, *commonModels.Engine) ([]commonModels.OperatorDescriptor, error) {
				return []commonModels.OperatorDescriptor{{ID: "probe", Name: "probe", ExecutionModes: []string{"workflow"}, Effects: []string{"read"}, Parameters: []commonModels.ParameterDescriptor{{Name: "value", Type: tc.kind}}}}, nil
			}
			workflow := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "node", "operator": "probe", "params": map[string]interface{}{"value": tc.value}, "depends_on": []interface{}{}}}}
			result, err := svc.ValidateWorkflowForTenant(context.Background(), 12, workflow, 7)
			if err != nil || result.Valid != tc.valid {
				t.Fatalf("valid=%v result=%#v err=%v", tc.valid, result, err)
			}
			if !tc.valid && (len(result.Errors) != 1 || result.Errors[0].Code != "parameter_type_invalid" || result.Errors[0].Path != "workflow_definition.tasks[0].params.value") {
				t.Fatalf("issues=%#v", result.Errors)
			}
		})
	}
}

func TestWorkflowSaveRejectsInvalidTypesWithoutWritingTask(t *testing.T) {
	db := newNotebookBindingTestDB(t)
	svc := NewDevTaskService(repository.NewDevTaskRepository(db), nil)
	svc.SetOperatorDiscovery(newWorkflowValidationTestService(t))
	workflow := func(value interface{}) map[string]interface{} {
		return map[string]interface{}{"workflow_definition": map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "buffer", "operator": "buffer", "params": map[string]interface{}{"distance": value}, "depends_on": []interface{}{}}}}}
	}
	config := map[string]interface{}{"engine_id": float64(12)}
	request := &models.CreateDevTaskRequest{Name: "typed", DevType: "workflow", Content: workflow("90"), ExecutionConfig: config}
	if _, err := svc.CreateDevTask(context.Background(), "", request, 7, 3); err == nil {
		t.Fatal("invalid create accepted")
	}
	var count int64
	db.Table("develop.dev_tasks").Count(&count)
	if count != 0 {
		t.Fatalf("invalid create wrote %d rows", count)
	}
	request.Content = workflow(float64(90))
	created, err := svc.CreateDevTask(context.Background(), "", request, 7, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.UpdateDevTask(context.Background(), "", created.ID, &models.UpdateDevTaskRequest{Version: created.Version, Content: workflow("90")}, 7, 3); err == nil {
		t.Fatal("invalid update accepted")
	}
	stored, err := svc.GetDevTask(created.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	tasks, _ := workflowTasksFromInterface(stored.Content["workflow_definition"].(map[string]interface{})["tasks"])
	if value := tasks[0]["params"].(map[string]interface{})["distance"]; value != float64(90) {
		t.Fatalf("stored value changed: %#v", value)
	}
}

func TestWorkflowExecutionRejectsInvalidSavedParameterTypes(t *testing.T) {
	svc := newWorkflowValidationTestService(t)
	workflow := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "buffer", "operator": "buffer", "params": map[string]interface{}{"distance": "90"}, "depends_on": []interface{}{}}}}
	if resolved, err := svc.resolveWorkflowExecutionParameters(context.Background(), 12, workflow, map[string]interface{}{}, 7, false); err == nil || resolved != nil {
		t.Fatalf("invalid execution resolved=%#v err=%v", resolved, err)
	}
	tasks, _ := workflowTasksFromInterface(workflow["tasks"])
	if tasks[0]["params"].(map[string]interface{})["distance"] != "90" {
		t.Fatal("execution mutated persisted parameter")
	}
}

func TestWorkflowDeclaredNestedTypesSharePreflightAndExecutionSchema(t *testing.T) {
	parameter := commonModels.ParameterDescriptor{Name: "options", Type: "object", Properties: map[string]commonModels.ParameterDescriptor{"values": {Type: "array", ItemType: "float"}}}
	svc := newWorkflowValidationTestService(t)
	svc.listWorkflowOperators = func(context.Context, *commonModels.Engine) ([]commonModels.OperatorDescriptor, error) {
		return []commonModels.OperatorDescriptor{{ID: "probe", Name: "probe", ExecutionModes: []string{"workflow"}, Effects: []string{"read"}, Parameters: []commonModels.ParameterDescriptor{parameter}}}, nil
	}
	for _, tc := range []struct {
		value interface{}
		valid bool
	}{{[]interface{}{float64(1), float64(2)}, true}, {[]interface{}{float64(1), "2"}, false}, {float64(90), false}} {
		workflow := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "node", "operator": "probe", "params": map[string]interface{}{"options": map[string]interface{}{"values": tc.value}}, "depends_on": []interface{}{}}}}
		result, err := svc.ValidateWorkflowForTenant(context.Background(), 12, workflow, 7)
		if err != nil || result.Valid != tc.valid {
			t.Fatalf("preflight %#v = %#v %v", tc.value, result, err)
		}
		_, err = svc.resolveWorkflowExecutionParameters(context.Background(), 12, workflow, map[string]interface{}{}, 7, false)
		if (err == nil) != tc.valid {
			t.Fatalf("execution %#v = %v", tc.value, err)
		}
	}
}
