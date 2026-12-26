package service

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
)

var additionalConversionCases = []struct {
	engineType, operator, sourceFormat, targetName string
}{
	{"model3d_workflow", "aerial_model", "tif", "aerial.glb"},
	{"model3d_workflow", "tree_model", "geojson", "trees.glb"},
	{"model3d_workflow", "road_model", "geojson", "roads.glb"},
	{"model3d_workflow", "vehicle_model", "geojson", "vehicles.glb"},
	{"model3d_workflow", "building_extrude", "geojson", "scene.glb"},
	{"model3d_workflow", "building_facade", "glb", "facade.glb"},
	{"model3d_workflow", "glb_to_html", "glb", "scene.html"},
	{"model3d_workflow", "dae_to_glb", "dae", "scene.glb"},
	{"model3d_workflow", "3ds_to_glb", "3ds", "scene.glb"},
	{"model3d_workflow", "max_to_glb", "max", "scene.glb"},
	{"supermap_workflow", "sgm_to_osgb", "sgm", "scene.osgb"},
	{"document_workflow", "document_to_pdf", "pptx", "slides.pdf"},
}

func additionalConversionDiscovery(t *testing.T, engineType, operator string) *OperatorDiscoveryService {
	t.Helper()
	discovery := newWorkflowValidationTestService(t)
	getDescriptor := discovery.getRuntimeDescriptor
	discovery.getRuntimeDescriptor = func(ctx context.Context, tenantID, engineID uint) (*commonModels.EngineRuntimeDescriptor, error) {
		descriptor, err := getDescriptor(ctx, tenantID, engineID)
		descriptor.EngineType = engineType
		return descriptor, err
	}
	discovery.listWorkflowOperators = func(context.Context, *commonModels.Engine) ([]commonModels.OperatorDescriptor, error) {
		parameters := []commonModels.ParameterDescriptor{{Name: "access_plan", Type: "object", Required: true}}
		if operator == "terrain_model" {
			parameters = append(parameters, commonModels.ParameterDescriptor{Name: "dtm_access_plan", Type: "object", Required: true})
		} else if operator == "building_ground" || operator == "tree_ground" || operator == "road_drape" {
			parameters = append(parameters, commonModels.ParameterDescriptor{Name: "terrain_access_plan", Type: "object", Required: true})
		} else if operator == "building_roof_reconstruct" {
			parameters = append(parameters, commonModels.ParameterDescriptor{Name: "roof_access_plan", Type: "object", Required: true})
		} else if operator == "scene_compose" {
			parameters = append(parameters, commonModels.ParameterDescriptor{Name: "layer_access_plan", Type: "object", Required: true})
		} else if operator == "building_texture" {
			parameters = append(parameters, commonModels.ParameterDescriptor{Name: "image_access_plan", Type: "object", Required: true})
		} else if operator != "sgm_to_osgb" {
			parameters = append(parameters, commonModels.ParameterDescriptor{Name: "options", Type: "object"})
		}
		return []commonModels.OperatorDescriptor{{
			ID: operator, Name: operator, DisplayName: operator, EngineType: engineType,
			ExecutionModes: []string{"workflow", "direct"}, Effects: []string{"read", "write"}, Parameters: parameters,
		}}, nil
	}
	return discovery
}

func additionalConversionWorkflow(operator, sourceFormat, targetName string) map[string]interface{} {
	return map[string]interface{}{"tasks": []interface{}{map[string]interface{}{
		"id": "convert", "operator": operator, "depends_on": []interface{}{},
		"params": map[string]interface{}{
			"locator":               "addp://engine/1/path/source/scene." + sourceFormat + "?type=file&item_id=8",
			"target_parent_locator": "addp://engine/2/path/business/results?type=prefix",
			"target_name":           targetName, "write_mode": "create",
		},
	}}}
}

func TestAdditionalConversionsPublishResourceControlsAndStableOutputs(t *testing.T) {
	for _, tc := range additionalConversionCases {
		t.Run(tc.operator, func(t *testing.T) {
			discovery := additionalConversionDiscovery(t, tc.engineType, tc.operator)
			operators, err := discovery.GetOperatorsByWorkflowEngineIDForTenant(context.Background(), 12, 7)
			if err != nil || len(operators) != 1 {
				t.Fatalf("discovery = %#v, err = %v", operators, err)
			}
			parameters := operators[0].PublicParameters
			for _, parameter := range parameters {
				if parameter.Name == "access_plan" || parameter.Name == "options" {
					t.Fatalf("runtime parameter exposed publicly: %#v", parameter)
				}
			}
			for _, name := range []string{"source_resource", "target_resource"} {
				picker := parameterByName(t, parameters, name)
				types, _ := picker.UIConfig["engine_types"].([]string)
				allowObjects := (tc.operator != "building_extrude" && tc.operator != "building_facade" && tc.operator != "aerial_model" && tc.operator != "tree_model" && tc.operator != "road_model" && tc.operator != "vehicle_model" && tc.operator != "glb_to_html") || name != "target_resource"
				if picker.UIType != "resource_tree_picker" || !slices.Contains(types, "nfs") || slices.Contains(types, "minio") != allowObjects || slices.Contains(types, "postgresql") {
					t.Fatalf("picker = %#v", picker)
				}
			}
			workflow := additionalConversionWorkflow(tc.operator, tc.sourceFormat, tc.targetName)
			validation, err := discovery.ValidateWorkflowForTenant(context.Background(), 12, workflow, 7)
			if err != nil || !validation.Valid {
				t.Fatalf("public workflow validation = %#v, err = %v", validation, err)
			}
			contract, err := discovery.WorkflowExecutionContractForTenant(context.Background(), 12, workflow, 7, false)
			if err != nil {
				t.Fatal(err)
			}
			if _, exists := contract.OutputSchema["properties"].(map[string]interface{})["convert"]; !exists {
				t.Fatalf("missing stable resource output: %#v", contract.OutputSchema)
			}
			input := contract.InputSchema["properties"].(map[string]interface{})["convert"].(map[string]interface{})["properties"].(map[string]interface{})
			if input["access_plan"] != nil || input["options"] != nil || input["source_resource"] == nil || input["target_resource"] == nil {
				t.Fatalf("invalid execution input schema: %#v", input)
			}
			firstTaskParams(t, workflow)["access_plan"] = map[string]interface{}{}
			validation, err = discovery.ValidateWorkflowForTenant(context.Background(), 12, workflow, 7)
			if err != nil || validation.Valid {
				t.Fatalf("private access plan must be rejected: %#v, err = %v", validation, err)
			}
		})
	}
}

func TestAdditionalConversionOptionsWithObjectSourceAndMountedTarget(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		1: {ID: 1, EngineType: "minio", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"endpoint": "minio:9000", "access_key": "key", "secret_key": "secret"}},
		2: {ID: 2, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/business"}},
	})
	for _, tc := range []struct {
		engineType, operator, format, target, kind, entrypoint string
		options                                                commonModels.JSONMap
	}{
		{"model3d_workflow", "glb_to_html", "glb", "scene.html", "file", "", commonModels.JSONMap{"viewer_title": "场景 A"}},
		{"model3d_workflow", "tree_model", "geojson", "trees.glb", "file", "", commonModels.JSONMap{"height_field": "height", "trunk_radius_m": 0.15, "segments": float64(8)}},
		{"model3d_workflow", "road_model", "geojson", "roads.glb", "file", "", commonModels.JSONMap{"thickness_m": 0.1}},
		{"model3d_workflow", "vehicle_model", "geojson", "cars.glb", "file", "", commonModels.JSONMap{"vehicle_style": "saloon"}},
		{"model3d_workflow", "building_facade", "glb", "facade.glb", "file", "", commonModels.JSONMap{"facade_style": "office", "bay_width_m": 3.5, "floor_height_m": 3.8}},
		{"model3d_workflow", "building_extrude", "geojson", "houses.glb", "file", "", commonModels.JSONMap{"height_strategy": "attribute", "height_field": "height", "min_area_m2": 10.5, "facade_style_field": "template"}},
		{"model3d_workflow", "max_to_glb", "max", "scene.glb", "directory", "scene.max", commonModels.JSONMap{"source_unit": "cm", "texture_files": map[string]interface{}{"wall.png": "textures/wall.png"}}},
		{"document_workflow", "document_to_pdf", "pptx", "slides.pdf", "file", "", commonModels.JSONMap{"strip_embedded_media": false}},
	} {
		t.Run(tc.operator, func(t *testing.T) {
			workflow := additionalConversionWorkflow(tc.operator, tc.format, tc.target)
			params := firstTaskParams(t, workflow)
			params["locator"] = "addp://engine/1/path/bucket/models/scene." + tc.format + "?type=object&item_id=8"
			params["target_parent_locator"] = "addp://engine/2/path/results?type=directory"
			for name, value := range tc.options {
				params[name] = value
			}
			got, targets, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, tc.engineType, workflow)
			if err != nil {
				t.Fatal(err)
			}
			runtime := firstTaskParams(t, got)
			if !reflect.DeepEqual(runtime["options"], tc.options) {
				t.Fatalf("options = %#v, want %#v", runtime["options"], tc.options)
			}
			for name := range tc.options {
				if _, exists := runtime[name]; exists {
					t.Fatalf("public option %s leaked into runtime top level", name)
				}
				if !reflect.DeepEqual(params[name], tc.options[name]) {
					t.Fatalf("saved workflow option %s mutated", name)
				}
			}
			plan := runtime["access_plan"].(commonModels.JSONMap)
			source := plan["source"].(commonModels.JSONMap)
			target := plan["target"].(commonModels.JSONMap)
			if source["kind"] != tc.kind || stringParam(source, "entrypoint") != tc.entrypoint ||
				source["access"].(commonModels.JSONMap)["method"] != "object_store" ||
				target["access"].(commonModels.JSONMap)["method"] != "mounted_path" {
				t.Fatalf("invalid source/target access plan: %#v", plan)
			}
			if len(targets) != 1 || targets[0].TaskID != "convert" || targets[0].EngineID != 2 || targets[0].WriteMode != "create" {
				t.Fatalf("invalid produced targets: %#v", targets)
			}
		})
	}
}

func TestAdditionalConversionsAuthorizeSourceAndTargetSeparately(t *testing.T) {
	for _, tc := range additionalConversionCases {
		t.Run(tc.operator, func(t *testing.T) {
			executor := &DevExecutor{operatorDiscovery: additionalConversionDiscovery(t, tc.engineType, tc.operator)}
			plan, err := executor.buildWorkflowExecutionAuthorizationPlan(context.Background(), &models.DevTask{
				DevType: "workflow", ExecutionConfig: models.DevTaskContent{"engine_id": float64(12)},
				Content: models.DevTaskContent{"workflow_definition": additionalConversionWorkflow(tc.operator, tc.sourceFormat, tc.targetName)},
			}, 7)
			if err != nil {
				t.Fatal(err)
			}
			want := map[uint][]string{1: {"read"}, 2: {"write"}, 12: {"read", "write"}}
			if !reflect.DeepEqual(plan.engineEffects, want) {
				t.Fatalf("effects = %#v, want %#v", plan.engineEffects, want)
			}
		})
	}
}

func TestConversionAdapterPreservesExplicitReplaceForReplaceCapableTarget(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		1: {ID: 1, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/data"}},
		2: {ID: 2, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/business"}},
	})
	workflow := additionalConversionWorkflow("document_to_pdf", "pptx", "slides.pdf")
	firstTaskParams(t, workflow)["write_mode"] = "replace"

	got, targets, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "document_workflow", workflow)
	if err != nil {
		t.Fatalf("preprocess explicit replace: %v", err)
	}
	params := firstTaskParams(t, got)
	plan, ok := params["access_plan"].(commonModels.JSONMap)
	if !ok {
		t.Fatalf("access_plan = %#v", params["access_plan"])
	}
	target, ok := plan["target"].(commonModels.JSONMap)
	if !ok || target["write_mode"] != "replace" {
		t.Fatalf("target write mode = %#v, want replace", plan["target"])
	}
	if len(targets) != 1 || targets[0].WriteMode != "replace" {
		t.Fatalf("produced targets = %#v, want explicit replace", targets)
	}
}

func TestMountedCreateOnlyAdapterRejectsExplicitReplace(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		1: {ID: 1, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/data"}},
		2: {ID: 2, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/business"}},
	})
	workflow := additionalConversionWorkflow("scene_compose", "glb", "scene.glb")
	params := firstTaskParams(t, workflow)
	params["layer_locator"] = "addp://engine/1/path/source/layer.glb?type=file&item_id=9"
	params["write_mode"] = "replace"

	if _, _, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "model3d_workflow", workflow); err == nil || !strings.Contains(err.Error(), "unsupported target access or write mode") {
		t.Fatalf("explicit replace error = %v, want create-only rejection", err)
	}
}

func TestNormalizeWorkflowRequestedWriteMode(t *testing.T) {
	for _, tc := range []struct {
		input, want string
	}{
		{"", "create"},
		{"create", "create"},
		{"overwrite", "overwrite"},
		{"replace", "overwrite"},
		{" OVERWRITE ", "overwrite"},
	} {
		got, err := normalizeWorkflowRequestedWriteMode(tc.input)
		if err != nil || got != tc.want {
			t.Fatalf("normalizeWorkflowRequestedWriteMode(%q) = %q, %v, want %q", tc.input, got, err, tc.want)
		}
	}
	for _, input := range []string{"append", "upsert", "invalid"} {
		if _, err := normalizeWorkflowRequestedWriteMode(input); err == nil {
			t.Fatalf("normalizeWorkflowRequestedWriteMode(%q) accepted invalid mode", input)
		}
	}
}

func TestAdditionalConversionsRejectRuntimeOverridesAndInvalidTargetNames(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		1: {ID: 1, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/data"}},
		2: {ID: 2, EngineType: "minio", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"endpoint": "minio:9000", "access_key": "key", "secret_key": "secret"}},
	})
	for _, tc := range additionalConversionCases {
		t.Run(tc.operator, func(t *testing.T) {
			for _, name := range []string{"access_plan", "options"} {
				if name == "options" && tc.operator == "sgm_to_osgb" {
					continue
				}
				workflow := additionalConversionWorkflow(tc.operator, tc.sourceFormat, tc.targetName)
				firstTaskParams(t, workflow)[name] = map[string]interface{}{}
				_, _, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, tc.engineType, workflow)
				if err == nil || !strings.Contains(err.Error(), name) {
					t.Fatalf("runtime override %s error = %v", name, err)
				}
			}
			workflow := additionalConversionWorkflow(tc.operator, tc.sourceFormat, "wrong.txt")
			if _, _, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, tc.engineType, workflow); err == nil {
				t.Fatal("invalid target extension accepted")
			}
		})
	}
}

func TestConversionOptionLocalizationDoesNotMutateRegistry(t *testing.T) {
	for _, tc := range []struct{ engineType, operator, parameter, chinese, english string }{
		{"model3d_workflow", "glb_to_html", "viewer_title", "网页标题", "Page title"},
		{"model3d_workflow", "building_extrude", "height_strategy", "楼高策略", "Building height strategy"},
		{"model3d_workflow", "tree_model", "trunk_radius_m", "树干半径（米）", "Trunk radius (m)"},
		{"model3d_workflow", "tree_model", "segments", "树冠分段数", "Crown segments"},
		{"model3d_workflow", "road_model", "thickness_m", "路面厚度（米）", "Road thickness (m)"},
		{"model3d_workflow", "vehicle_model", "vehicle_style", "示意车型", "Illustrative vehicle style"},
		{"model3d_workflow", "building_facade", "facade_style", "示意立面样式", "Illustrative facade style"},
		{"model3d_workflow", "building_facade", "bay_width_m", "参考开间宽度（米）", "Reference bay width (m)"},
		{"model3d_workflow", "terrain_model", "dtm_resource", "地面高程（DTM）", "Ground elevation (DTM)"},
		{"model3d_workflow", "building_ground", "terrain_resource", "地形模型", "Terrain model"},
		{"model3d_workflow", "scene_compose", "layer_resource", "待合成图层", "Layer to add"},
		{"model3d_workflow", "building_roof_reconstruct", "roof_resource", "屋面重建数据", "Roof reconstruction data"},
		{"model3d_workflow", "building_texture", "image_resource", "屋顶影像", "Roof imagery"},
		{"model3d_workflow", "building_extrude", "height_field", "高度字段", "Height field"},
		{"model3d_workflow", "building_extrude", "facade_style_field", "立面样式字段", "Facade style field"},
		{"model3d_workflow", "max_to_glb", "source_unit", "源模型单位", "Source model unit"},
		{"model3d_workflow", "max_to_glb", "texture_files", "贴图映射", "Texture mapping"},
		{"document_workflow", "document_to_pdf", "strip_embedded_media", "移除嵌入媒体", "Remove embedded media"},
	} {
		t.Run(tc.parameter, func(t *testing.T) {
			discovery := additionalConversionDiscovery(t, tc.engineType, tc.operator)
			operators, err := discovery.GetOperatorsByWorkflowEngineIDForTenant(context.Background(), 12, 7)
			if err != nil {
				t.Fatal(err)
			}
			if got := parameterByName(t, operators[0].PublicParameters, tc.parameter); got.DisplayName != tc.chinese {
				t.Fatalf("default parameter = %#v", got)
			}
			operators[0].LocalizeAdapterParameters(tc.engineType, "en")
			if got := parameterByName(t, operators[0].PublicParameters, tc.parameter); got.DisplayName != tc.english || strings.HasPrefix(got.Description, "develop.") {
				t.Fatalf("English parameter = %#v", got)
			}
			operators[0].LocalizeAdapterParameters(tc.engineType, "zh-cn")
			if got := parameterByName(t, operators[0].PublicParameters, tc.parameter); got.DisplayName != tc.chinese {
				t.Fatalf("Chinese parameter = %#v", got)
			}
			fresh, _ := discovery.GetOperatorsByWorkflowEngineIDForTenant(context.Background(), 12, 7)
			if got := parameterByName(t, fresh[0].PublicParameters, tc.parameter); got.DisplayName != tc.chinese {
				t.Fatalf("registry mutated: %#v", got)
			}
		})
	}
}

func TestAdditionalConversionOptionsCanBeOverriddenForOneExecution(t *testing.T) {
	for _, tc := range []struct {
		engineType, operator, format, target string
		saved, override                      map[string]interface{}
	}{
		{"model3d_workflow", "vehicle_model", "geojson", "cars.glb",
			map[string]interface{}{"vehicle_style": "auto"}, map[string]interface{}{"vehicle_style": "utility"}},
		{"model3d_workflow", "building_facade", "glb", "facade.glb",
			map[string]interface{}{"facade_style": "residential"}, map[string]interface{}{"facade_style": "auto"}},
		{"model3d_workflow", "max_to_glb", "max", "scene.glb",
			map[string]interface{}{"source_unit": "m", "texture_files": map[string]interface{}{}},
			map[string]interface{}{"source_unit": "cm", "texture_files": map[string]interface{}{"wall.png": "textures/wall.png"}}},
		{"document_workflow", "document_to_pdf", "pptx", "slides.pdf",
			map[string]interface{}{"strip_embedded_media": true}, map[string]interface{}{"strip_embedded_media": false}},
	} {
		t.Run(tc.operator, func(t *testing.T) {
			discovery := additionalConversionDiscovery(t, tc.engineType, tc.operator)
			workflow := additionalConversionWorkflow(tc.operator, tc.format, tc.target)
			for name, value := range tc.saved {
				firstTaskParams(t, workflow)[name] = value
			}
			resolved, err := discovery.resolveWorkflowExecutionParameters(context.Background(), 12, workflow,
				map[string]interface{}{"convert": tc.override}, 7, false)
			if err != nil {
				t.Fatal(err)
			}
			for name, value := range tc.override {
				if !reflect.DeepEqual(firstTaskParams(t, resolved.Workflow)[name], value) ||
					!reflect.DeepEqual(firstTaskParams(t, workflow)[name], tc.saved[name]) {
					t.Fatalf("execution override %s did not remain isolated", name)
				}
			}
			invalid := map[string]interface{}{"strip_embedded_media": "false"}
			if tc.operator == "vehicle_model" {
				invalid = map[string]interface{}{"vehicle_style": "unknown"}
			} else if tc.operator == "building_facade" {
				invalid = map[string]interface{}{"facade_style": "photo"}
			} else if tc.operator == "max_to_glb" {
				invalid = map[string]interface{}{"source_unit": "invalid-unit"}
			}
			if _, err := discovery.resolveWorkflowExecutionParameters(context.Background(), 12, workflow,
				map[string]interface{}{"convert": invalid}, 7, false); err == nil {
				t.Fatal("invalid conversion option accepted")
			}
		})
	}
}

func TestModelSourceBindingAndTargetBoundaries(t *testing.T) {
	for operator, format := range map[string]string{"building_extrude": "geojson", "building_facade": "glb", "aerial_model": "tif", "tree_model": "geojson", "road_model": "geojson", "vehicle_model": "geojson", "glb_to_html": "glb"} {
		t.Run(operator, func(t *testing.T) {
			testModelSourceBindingAndTargetBoundaries(t, operator, format)
		})
	}
}

func testModelSourceBindingAndTargetBoundaries(t *testing.T, operator, format string) {
	t.Helper()
	ctx := context.Background()
	discovery := additionalConversionDiscovery(t, "model3d_workflow", operator)
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		1: {ID: 1, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/data"}},
		2: {ID: 2, EngineType: "minio", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"endpoint": "minio:9000", "access_key": "key", "secret_key": "secret"}},
	})
	name := "scene.glb"
	if operator == "glb_to_html" {
		name = "scene.html"
	}
	workflow := additionalConversionWorkflow(operator, format, name)
	saved := firstTaskParams(t, workflow)
	defaultLocator := saved["locator"]
	saved["target_parent_locator"] = "addp://engine/1/path/results?type=directory"
	upstream := "addp://engine/1/path/results/roof." + format + "?type=file"
	resolved, err := discovery.resolveWorkflowExecutionParameters(ctx, 12, workflow, map[string]interface{}{
		"convert": map[string]interface{}{"source_resource": map[string]interface{}{"locator": upstream}},
	}, 7, true)
	if err != nil {
		t.Fatal(err)
	}
	if firstTaskParams(t, resolved.Workflow)["locator"] != upstream || saved["locator"] != defaultLocator {
		t.Fatal("expected a per-execution source binding with the saved source unchanged")
	}
	got, targets, err := svc.preprocessWorkflowParamsWithTargets(ctx, 7, "model3d_workflow", resolved.Workflow)
	if err != nil || len(targets) != 1 || targets[0].WriteMode != "create" {
		t.Fatalf("produced targets = %#v, err = %v", targets, err)
	}
	if operator == "glb_to_html" {
		runtime := firstTaskParams(t, got)
		target := runtime["access_plan"].(commonModels.JSONMap)["target"].(commonModels.JSONMap)
		if len(runtime) != 1 || target["format"] != "html" || target["content_type"] != "text/html" || target["name"] != name {
			t.Fatalf("invalid offline viewer plan: %#v", runtime)
		}
	}
	invalidSource := "addp://engine/1/path/results/roof.tif?type=file"
	if operator == "aerial_model" {
		invalidSource = "addp://engine/1/path/results/roof.glb?type=file"
	}
	for param, value := range map[string]string{
		"target_name":           "wrong.txt",
		"locator":               invalidSource,
		"target_parent_locator": "addp://engine/2/path/bucket/results?type=prefix",
		"write_mode":            "replace",
	} {
		original := saved[param]
		saved[param] = value
		if _, _, err := svc.preprocessWorkflowParamsWithTargets(ctx, 7, "model3d_workflow", workflow); err == nil {
			t.Fatalf("unexpectedly accepted %s = %s", param, value)
		}
		saved[param] = original
	}
}

type textureReadGate struct {
	allowDevelopProtectionGate
	deny uint
	seen []uint
}

func (g *textureReadGate) BeginCatalogPath(_ context.Context, _ uint, _ plugin.EnginePlugin, path plugin.EngineCatalogPath) (func(), error) {
	g.seen = append(g.seen, path.EngineID)
	if path.EngineID == g.deny {
		return nil, errors.New("protected input")
	}
	return func() {}, nil
}

func TestModelBindsAndAuthorizesBothActualInputs(t *testing.T) {
	t.Run("terrain_model", func(t *testing.T) { testModelInputs(t, "terrain_model", "dtm", "tif", "glb") })
	for _, op := range []string{"building_ground", "tree_ground", "road_drape"} {
		t.Run(op, func(t *testing.T) { testModelInputs(t, op, "terrain", "glb", "tif") })
	}
	t.Run("building_roof_reconstruct", func(t *testing.T) { testModelInputs(t, "building_roof_reconstruct", "roof", "geojson", "tif") })
	t.Run("building_texture", func(t *testing.T) { testModelInputs(t, "building_texture", "image", "tif", "glb") })
	t.Run("scene_compose", func(t *testing.T) { testModelInputs(t, "scene_compose", "layer", "glb", "tif") })
}

func testModelInputs(t *testing.T, operator, port, extension, invalid string) {
	t.Helper()
	locator, private := port+"_locator", port+"_access_plan"
	ctx := context.Background()
	discovery := additionalConversionDiscovery(t, "model3d_workflow", operator)
	workflow := additionalConversionWorkflow(operator, "glb", "roof.glb")
	saved := firstTaskParams(t, workflow)
	saved["target_parent_locator"] = "addp://engine/2/path/out?type=directory"
	saved[locator] = "addp://engine/1/path/default." + extension + "?type=file"
	model := "addp://engine/1/path/new.glb?type=file"
	image := "addp://engine/3/path/image." + extension + "?type=file"
	resolved, err := discovery.resolveWorkflowExecutionParameters(ctx, 12, workflow, map[string]interface{}{
		"convert": map[string]interface{}{
			"source_resource":  map[string]interface{}{"locator": model},
			port + "_resource": map[string]interface{}{"locator": image},
		},
	}, 7, true)
	if err != nil {
		t.Fatal(err)
	}
	if saved[locator] == image || saved["locator"] == model {
		t.Fatal("saved defaults changed")
	}
	params := firstTaskParams(t, resolved.Workflow)
	if params[locator] != image || params["locator"] != model {
		t.Fatalf("bindings: %#v", params)
	}
	executor := &DevExecutor{operatorDiscovery: discovery}
	plan, err := executor.buildWorkflowExecutionAuthorizationPlan(ctx, &models.DevTask{
		DevType: "workflow", ExecutionConfig: models.DevTaskContent{"engine_id": float64(12)},
		Content: models.DevTaskContent{"workflow_definition": resolved.Workflow},
	}, 7)
	if err != nil {
		t.Fatal(err)
	}
	want := map[uint][]string{1: {"read"}, 2: {"write"}, 3: {"read"}, 12: {"read", "write"}}
	if !reflect.DeepEqual(plan.engineEffects, want) {
		t.Fatalf("effects = %#v", plan.engineEffects)
	}
	other := uint(8)
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		1: {ID: 1, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/models"}},
		2: {ID: 2, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/target"}},
		3: {ID: 3, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/images"}},
		4: {ID: 4, TenantID: &other, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/other"}},
	})
	gate := &textureReadGate{}
	svc.service.SetProtectionGate(gate)
	run := func() (map[string]interface{}, []WorkflowProducedTarget, error) {
		return svc.preprocessWorkflowParamsWithTargets(ctx, 7, "model3d_workflow", resolved.Workflow)
	}
	prepared, targets, err := run()
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(gate.seen)
	if !slices.Equal(gate.seen, []uint{1, 3}) {
		t.Fatalf("protected = %v", gate.seen)
	}
	runtime := firstTaskParams(t, prepared)
	photo := runtime[private].(commonModels.JSONMap)
	if len(runtime) != 2 || photo["target"] != nil || photo["source"].(commonModels.JSONMap)["access"].(commonModels.JSONMap)["path"] != "/images/image."+extension {
		t.Fatal("expected private source-only image plan")
	}
	facts := workflowLineageFacts(resolved.Workflow, workflowExecutionOutputs(targets))
	out := " -> addp://engine/2/path/out/roof.glb?type=file"
	assertWorkflowLineageEdges(t, facts, model+out, image+out)
	for _, id := range []uint{1, 3} {
		gate.deny = id
		if _, _, err := run(); err == nil || !strings.Contains(err.Error(), "protected input") {
			t.Fatalf("protection %d: %v", id, err)
		}
	}
	gate.deny = 0
	for _, bad := range []string{"", "addp://engine/1/path/new." + invalid + "?type=file", "addp://engine/4/path/other." + extension + "?type=file"} {
		params[locator] = bad
		if _, _, err := run(); err == nil {
			t.Fatalf("unexpected image %q", bad)
		}
	}
	params[locator] = image
	params[private] = map[string]interface{}{}
	if _, _, err := run(); err == nil {
		t.Fatal("accepted injected image access plan")
	}
}
