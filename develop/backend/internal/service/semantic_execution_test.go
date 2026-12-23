package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/client"
	"github.com/addp/common/execution"
	"github.com/addp/common/inference"
	"github.com/addp/common/models"
	developmodels "github.com/addp/develop/backend/internal/models"
	"github.com/google/uuid"
)

func semanticDAG() map[string]any {
	return map[string]any{"tasks": []any{
		map[string]any{"id": "load", "operator": "raster_load", "depends_on": []any{}, "params": map[string]any{"locator": "addp://engine/1/path/image.tif?type=file&item_id=8"}},
		map[string]any{"id": "segment", "operator": "semantic_segment", "depends_on": []any{"load"}, "params": map[string]any{"model_profile_id": "roof", "scale": 2, "threshold": 0.7, "image": map[string]any{"$ref": "load"}}},
		map[string]any{"id": "save", "operator": "raster_save", "depends_on": []any{"segment"}, "params": map[string]any{"input_raster": map[string]any{"$ref": "segment"}, "target_parent_locator": "addp://engine/1/path/results?type=directory", "target_name": "mask.tif", "write_mode": "create"}},
	}}
}

func semanticDiscovery(t *testing.T) *OperatorDiscoveryService {
	t.Helper()
	ctx := t.Context()
	discovery := newWorkflowValidationTestService(t)
	descriptor, _ := discovery.getRuntimeDescriptor(ctx, 7, 12)
	descriptor.EngineType = "ai_workflow"
	discovery.listWorkflowOperators = func(context.Context, *models.Engine) ([]models.OperatorDescriptor, error) {
		access := models.ParameterDescriptor{Name: "access_plan", Type: "object", Required: true}
		ops := []models.OperatorDescriptor{
			{ID: "raster_load", EngineType: "ai_workflow", Name: "raster_load", Effects: []string{"read"}, ExecutionModes: []string{"workflow"}, Parameters: []models.ParameterDescriptor{access}},
			{ID: "semantic_segment", EngineType: "ai_workflow", Name: "semantic_segment", Effects: []string{"read"}, ExecutionModes: []string{"workflow"}, Parameters: []models.ParameterDescriptor{
				{Name: "image", Type: "raster", ParamType: "input", Required: true},
				{Name: "model_profile_id", Type: "string", Required: true},
				{Name: "scale", Type: "integer"}, {Name: "threshold", Type: "float"},
			}},
			{ID: "raster_save", EngineType: "ai_workflow", Name: "raster_save", Effects: []string{"write"}, ExecutionModes: []string{"workflow"}, Parameters: []models.ParameterDescriptor{
				{Name: "input_raster", Type: "raster", ParamType: "input", Required: true}, access,
			}},
		}
		instance := ops[1]
		instance.Name, instance.ID = "instance_segment", "instance_segment"
		instance.Parameters = append(instance.Parameters, models.ParameterDescriptor{Name: "multi_view", Type: "boolean"})
		load, review, save := ops[0], ops[1], ops[2]
		load.Name, load.ID = "candidate_load", "candidate_load"
		review.Name, review.ID = "building_review", "building_review"
		review.Parameters = append(review.Parameters, models.ParameterDescriptor{Name: "candidates", Type: "vector", ParamType: "input", Required: true})
		save.Name, save.ID = "candidate_save", "candidate_save"
		save.Parameters = []models.ParameterDescriptor{{Name: "reviewed", Type: "vector", ParamType: "input", Required: true}, access}
		detection := instance
		detection.Parameters = append(detection.Parameters, models.ParameterDescriptor{Name: "window_m", Type: "float"},
			models.ParameterDescriptor{Name: "partition_index", Type: "integer"},
			models.ParameterDescriptor{Name: "partition_count", Type: "integer"},
			models.ParameterDescriptor{Name: "candidates", Type: "vector", ParamType: "input"})
		detection.Name, detection.ID = "oriented_object_detect", "oriented_object_detect"
		prompt := ops[1]
		prompt.Name, prompt.ID = "prompt_segment", "prompt_segment"
		prompt.Parameters = append(prompt.Parameters[:3:3], models.ParameterDescriptor{Name: "target", Type: "string", Required: true})
		previous := ops[0]
		previous.Name, previous.ID = "partition_load", "partition_load"
		segment := func(op models.OperatorDescriptor) models.OperatorDescriptor {
			op.Parameters = append(op.Parameters[:len(op.Parameters):len(op.Parameters)],
				models.ParameterDescriptor{Name: "partition_count", Type: "integer"},
				models.ParameterDescriptor{Name: "partition_index", Type: "integer"},
				models.ParameterDescriptor{Name: "previous", Type: "raster", ParamType: "input"})
			return op
		}
		ops[1] = segment(ops[1])
		return append(ops, segment(instance), detection, load, review, save, segment(prompt), previous), nil
	}
	return discovery
}

func TestSemanticDesignerContract(t *testing.T) {
	ctx := t.Context()
	discovery := semanticDiscovery(t)
	def := semanticDAG()
	result, err := discovery.ValidateWorkflowForTenant(ctx, 12, def, 7)
	if err != nil || !result.Valid {
		t.Fatalf("valid designer workflow: %+v %v", result, err)
	}
	resolved, err := discovery.resolveWorkflowExecutionParameters(ctx, 12, def, map[string]any{}, 7, false)
	if err != nil || len(resolved.EffectiveParameters) != 0 || resolved.Contract.OutputSchema["properties"].(map[string]any)["save"] == nil {
		t.Fatal(resolved, err)
	}
	if len(resolved.Contract.InputSchema["properties"].(map[string]any)) != 0 {
		t.Fatalf("unexpected execution inputs: %+v", resolved.Contract.InputSchema)
	}
	svc := &DevTaskService{operatorDiscovery: discovery}
	content := map[string]any{"workflow_definition": def, "inputs": map[string]any{"source": "other"}}
	config := map[string]any{"engine_id": 12}
	if err := svc.validateSavedWorkflow(ctx, "workflow", content, config, 7); err == nil {
		t.Fatal("accepted separate inputs")
	}
	content["inputs"] = map[string]any{}
	if err := svc.validateSavedWorkflow(ctx, "workflow", content, config, 7); err != nil {
		t.Fatal(err)
	}
	executor := DevExecutor{operatorDiscovery: discovery}
	plan, err := executor.buildWorkflowExecutionAuthorizationPlan(ctx, &developmodels.DevTask{Content: content, ExecutionConfig: config}, 7)
	if err != nil || len(plan.engineEffects) != 2 || strings.Join(plan.engineEffects[1], ",") != "read,write" || strings.Join(plan.engineEffects[12], ",") != "read,write" {
		t.Fatalf("authorization plan %+v err=%v", plan, err)
	}
	for node, field := range map[string]string{"load": "source_resource", "segment": "model_profile_id", "save": "target_resource"} {
		if _, err := discovery.resolveWorkflowExecutionParameters(ctx, 12, def, map[string]any{node: map[string]any{field: "other"}}, 7, false); err == nil {
			t.Errorf("accepted override %s", field)
		}
	}
	tasks, _ := workflowTasksFromInterface(def["tasks"])
	params := tasks[1]["params"].(map[string]any)
	for name, value := range map[string]any{"scale": 3, "threshold": 1.0, "image": map[string]any{"$ref": "load", "port": "other"}, "model_profile_id": " "} {
		old := params[name]
		params[name] = value
		result, err := discovery.ValidateWorkflowForTenant(ctx, 12, def, 7)
		if err != nil || result.Valid || len(result.Errors) != 1 || result.Errors[0].Code != "semantic_workflow_invalid" {
			t.Fatalf("%s: %+v %v", name, result, err)
		}
		params[name] = old
	}
	tasks[1]["depends_on"] = []any{}
	if err := svc.validateSavedWorkflow(ctx, "workflow", content, config, 7); err == nil {
		t.Fatal("accepted missing dependency")
	}
}

func TestInstanceMultiViewRequiresBooleanAndInstanceOperation(t *testing.T) {
	def := semanticDAG()
	nodes, _ := workflowTasksFromInterface(def["tasks"])
	params := nodes[1]["params"].(map[string]any)
	params["multi_view"] = true
	if _, err := segmentationFromDAG(def); err == nil {
		t.Fatal("multi_view accepted on semantic segmentation")
	}
	nodes[1]["operator"] = "instance_segment"
	for _, v := range []any{nil, 1, "false", []any{true}} {
		params["multi_view"] = v
		if _, err := segmentationFromDAG(def); err == nil {
			t.Fatalf("accepted multi_view=%v", v)
		}
	}
	for _, v := range []bool{false, true} {
		params["multi_view"] = v
		if _, err := segmentationFromDAG(def); err != nil {
			t.Fatal(err)
		}
	}
}

func configureDetection(nodes []map[string]any) {
	nodes[1]["operator"] = "oriented_object_detect"
	nodes[2]["operator"] = "candidate_save"
	save := nodes[2]["params"].(map[string]any)
	save["reviewed"], save["target_name"] = save["input_raster"], "vehicles.geojson"
	delete(save, "input_raster")
}

func TestDetectionGroundWindow(t *testing.T) {
	def := semanticDAG()
	nodes, _ := workflowTasksFromInterface(def["tasks"])
	params := nodes[1]["params"].(map[string]any)
	delete(params, "scale")
	params["window_m"] = 64.0
	if _, err := segmentationFromDAG(def); err == nil {
		t.Fatal("accepted ground window on semantic segmentation")
	}
	configureDetection(nodes)
	if _, err := segmentationFromDAG(def); err != nil {
		t.Fatal(err)
	}
	params["scale"] = 1.0
	if _, err := segmentationFromDAG(def); err == nil {
		t.Fatal("accepted two sampling modes")
	}
	delete(params, "scale")
	for _, value := range []any{nil, "64", true, 0.5, -1.0} {
		params["window_m"] = value
		if _, err := segmentationFromDAG(def); err == nil {
			t.Fatalf("accepted window_m=%v", value)
		}
	}
}

func TestSemanticOrchestrationInputs(t *testing.T) {
	for _, op := range []string{"semantic_segment", "instance_segment", "oriented_object_detect", "prompt_segment"} {
		t.Run(op, func(t *testing.T) { testOrchestrationInputs(t, op) })
	}
}

func testOrchestrationInputs(t *testing.T, op string) {
	ctx := t.Context()
	d := semanticDiscovery(t)
	def := semanticDAG()
	nodes, _ := workflowTasksFromInterface(def["tasks"])
	nodes[1]["operator"] = op
	if op == "prompt_segment" {
		p := nodes[1]["params"].(map[string]any)
		delete(p, "threshold")
		p["target"] = "tree"
	}
	if op == "oriented_object_detect" || op == "instance_segment" {
		nodes[1]["params"].(map[string]any)["multi_view"] = true
	}
	if op == "oriented_object_detect" {
		configureDetection(nodes)
		params := nodes[1]["params"].(map[string]any)
		delete(params, "scale")
		params["window_m"] = 64.0
		req, err := segmentationFromDAG(def)
		if err != nil || !req.detection || req.instance {
			t.Fatal(req, err)
		}
	}
	contract, err := d.WorkflowExecutionContractForTenant(ctx, 12, def, 7, true)
	if err != nil {
		t.Fatal(err)
	}
	const saved = "addp://engine/1/path/image.tif?type=file&item_id=8"
	const upstream = "addp://engine/4/path/upstream.tif?type=file"
	binding := func(locator string) map[string]any {
		return map[string]any{"load": map[string]any{"source_resource": map[string]any{"locator": locator}}}
	}
	if !reflect.DeepEqual(contract.InputDefaults, binding(saved)) || len(contract.InputUISchema) != 1 {
		t.Fatal(contract)
	}
	for _, tc := range []struct {
		params map[string]any
		want   string
	}{{nil, saved}, {binding(upstream), upstream}} {
		got, err := d.resolveWorkflowExecutionParameters(ctx, 12, def, tc.params, 7, true)
		if err != nil || !reflect.DeepEqual(got.EffectiveParameters, binding(tc.want)) ||
			firstTaskParams(t, got.Workflow)["locator"] != tc.want || firstTaskParams(t, def)["locator"] != saved {
			t.Fatal(got, err)
		}
		if op == "oriented_object_detect" || op == "instance_segment" {
			resolved, _ := workflowTasksFromInterface(got.Workflow["tasks"])
			if op == "oriented_object_detect" && resolved[1]["params"].(map[string]any)["window_m"] != 64.0 {
				t.Fatal("saved ground window lost")
			}
			if resolved[1]["params"].(map[string]any)["multi_view"] != true {
				t.Fatal("saved multi_view setting lost")
			}
		}
		executor := DevExecutor{operatorDiscovery: d}
		task := &developmodels.DevTask{Content: developmodels.DevTaskContent{"workflow_definition": got.Workflow}, ExecutionConfig: developmodels.DevTaskContent{"engine_id": 12}}
		plan, err := executor.buildWorkflowExecutionAuthorizationPlan(ctx, task, 7)
		if err != nil || !plan.semantic {
			t.Fatal(plan, err)
		}
		if tc.want == upstream && !reflect.DeepEqual(plan.engineEffects, map[uint][]string{1: {"write"}, 4: {"read"}, 12: {"read", "write"}}) {
			t.Fatal(plan.engineEffects)
		}
	}
	if _, err := d.resolveWorkflowExecutionParameters(ctx, 12, def, binding(upstream), 7, false); err == nil {
		t.Fatal("manual override accepted")
	}
	for _, params := range []map[string]any{
		{"load": map[string]any{"source_resource": map[string]any{"locator": upstream, "engine_id": 3}}},
		{"load": map[string]any{"locator": upstream}}, {"load": map[string]any{"access_plan": map[string]any{}}},
		{"segment": map[string]any{"model_profile_id": "other"}}, {"segment": map[string]any{"threshold": 0.5}},
		{"segment": map[string]any{"multi_view": false}}, {"segment": map[string]any{"target": "road"}},
		{"segment": map[string]any{"window_m": 32.0}}, {"segment": map[string]any{"scale": 4}}, {"save": map[string]any{"write_mode": "replace"}},
		{"save": map[string]any{"target_resource": map[string]any{"parent_locator": "addp://engine/4/path/results?type=directory", "name": "other.tif"}}},
	} {
		if _, err := d.resolveWorkflowExecutionParameters(ctx, 12, def, params, 7, true); err == nil {
			t.Errorf("accepted %v", params)
		}
	}
}

func TestSemanticAccessPlans(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]models.Engine{
		1: {ID: 1, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{"mount_path": "/data"}},
		2: {ID: 2, EngineType: "minio", LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{"endpoint": "target:9000", "access_key": "key", "secret_key": "secret"}},
	})
	meta := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(models.MetaItem{EngineID: 1, TenantID: 7, FullName: "image.tif"})
	}))
	defer meta.Close()
	svc.service.SetMetaClient(client.NewMetaClient(meta.URL, staticServiceTokenSource("addp_at_develop")))
	def := semanticDAG()
	if id, err := segmentationFromDAG(def); err != nil || id != (segmentationRequest{profileID: "roof"}) {
		t.Fatal(id, err)
	}
	processed, targets, err := svc.preprocessWorkflowParamsWithTargets(t.Context(), 7, "ai_workflow", def)
	if err != nil || len(targets) != 1 || targets[0].WriteMode != "create" {
		t.Fatal(targets, err)
	}
	raw, _ := json.Marshal(processed)
	if !strings.Contains(string(raw), "/data/results/mask.tif") || !strings.Contains(string(raw), "/data/image.tif") {
		t.Fatal(string(raw))
	}
	detection := semanticDAG()
	steps, _ := workflowTasksFromInterface(detection["tasks"])
	configureDetection(steps)
	detected, targets, err := svc.preprocessWorkflowParamsWithTargets(t.Context(), 7, "ai_workflow", detection)
	if err != nil || len(targets) != 1 || targets[0].WriteMode != "create" {
		t.Fatal(targets, err)
	}
	raw, _ = json.Marshal(detected)
	if !strings.Contains(string(raw), "/data/results/vehicles.geojson") || !strings.Contains(string(raw), `"format":"geojson"`) {
		t.Fatal(string(raw))
	}
	mixed := reviewDAG()
	extra, _ := workflowTasksFromInterface(mixed["tasks"])
	configureDetection(extra)
	if _, err := segmentationFromDAG(mixed); err == nil {
		t.Fatal("accepted extra candidate source in detection")
	}
	review := reviewDAG()
	nodes, _ := workflowTasksFromInterface(review["tasks"])
	nodes[3]["params"].(map[string]any)["locator"] = "addp://engine/1/path/candidates.geojson?type=file"
	reviewed, targets, err := svc.preprocessWorkflowParamsWithTargets(t.Context(), 7, "ai_workflow", review)
	if err != nil || len(targets) != 1 || targets[0].WriteMode != "create" {
		t.Fatal(targets, err)
	}
	raw, _ = json.Marshal(reviewed)
	for _, expected := range []string{"/data/results/review.geojson", "/data/candidates.geojson", "/data/image.tif", `"format":"geojson"`, `"reviewed":{"$ref":"segment"}`} {
		if !strings.Contains(string(raw), expected) {
			t.Fatalf("missing %s in %s", expected, raw)
		}
	}
	for _, tc := range []struct {
		index int
		key   string
		value any
	}{
		{0, "locator", "addp://engine/2/path/x.png?type=file"}, {0, "locator", "addp://engine/2/path/x.tif?type=directory"}, {0, "access_plan", map[string]any{}}, {1, "image", map[string]any{"$ref": "save"}}, {1, "threshold", 1.0}, {1, "scale", 3}, {1, "endpoint", "external"}, {2, "write_mode", "replace"}, {2, "profile", "png"},
	} {
		bad := semanticDAG()
		tasks, _ := workflowTasksFromInterface(bad["tasks"])
		tasks[tc.index]["params"].(map[string]any)[tc.key] = tc.value
		if _, err := segmentationFromDAG(bad); err == nil {
			t.Errorf("accepted %s", tc.key)
		}
	}
	tasks, _ := workflowTasksFromInterface(def["tasks"])
	tasks[2]["params"].(map[string]any)["target_parent_locator"] = "addp://engine/2/path/business/results?type=prefix"
	if _, _, err := svc.preprocessWorkflowParamsWithTargets(t.Context(), 7, "ai_workflow", def); err == nil {
		t.Fatal("accepted object-store publication")
	}
}

type semanticQueueTest struct {
	operation string
	item      execution.TaskExecution
	binding   inference.SemanticExecution
}

func (q *semanticQueueTest) FreezeSemantic(_ context.Context, _ execution.Lease, b inference.SemanticExecution) error {
	q.binding = b
	return nil
}
func (q *semanticQueueTest) SemanticAttempt(context.Context, uint, string) (*execution.TaskExecution, inference.SemanticExecution, error) {
	return &q.item, q.binding, nil
}
func (q *semanticQueueTest) ResolveProfileAtRuntime(_ context.Context, req inference.ResolveProfileRequest) (*inference.ResolveProfileResponse, string, error) {
	if req.Operation != q.operation || req.Modality != "image" || req.TenantID != 7 {
		return nil, "", errSemanticBinding
	}
	return &inference.ResolveProfileResponse{SchemaVersion: inference.SchemaVersion, ModelProfileID: req.ModelProfileID, ProfileVersion: 2, DeploymentID: "cpu"}, "http://inference:8191", nil
}

func TestSemanticLiveOwner(t *testing.T) {
	id, token := uuid.New(), uuid.NewString()
	actor, membership, version, auth := int64(22), int64(23), int64(4), int64(12)
	until := time.Now().Add(time.Hour)
	q := &semanticQueueTest{operation: inference.OperationSemanticSegment, item: execution.TaskExecution{TenantID: 7, ExecutionID: id.String(), Module: "develop", Source: "develop", TaskType: "workflow", TriggerType: "manual", ExecutionBoundary: "bounded", Status: "running", Attempt: 2, LeaseToken: &token, LeaseExpiresAt: &until, ExecutionAuthorizationID: &auth, AuthorizationExpiresAt: &until, ActorPrincipalID: &actor, ActorTenantMembershipID: &membership, IssuedAuthorizationVersion: &version, ExecutionConfig: models.JSONMap{"engine_id": 5, "content": map[string]any{"workflow_definition": semanticDAG()}}}}
	engine := models.Engine{ID: 5, EngineType: "ai_workflow", IsBuiltin: true, LifecycleState: "active", ConnectionStatus: "online", RuntimeRegistrar: "addp-ai-workflow", ConnectionVersion: 8}
	revoked := false
	system := authtest.NewExecutionServiceServer(t, "7", "addp-develop", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer addp_at_develop" {
			t.Error("unexpected owner request")
		}
		switch r.URL.Path {
		case "/api/v1/system/execution-authorizations/12/engine-accesses":
			_ = json.NewEncoder(w).Encode(client.ExecutionEngineAccess{AuthorizationID: "12", ExecutionID: id.String(), Audience: "develop", EngineID: "5", Effects: []string{"read", "write"}, ExpiresAt: until, Engine: &engine, RuntimeRegistrar: engine.RuntimeRegistrar})
		case "/api/v1/system/execution-authorizations/12/subject-roles":
			var req client.ExecutionSubjectRolesRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.Attempt != 2 || req.LeaseToken != token || req.ExecutionID != id.String() {
				t.Error("lease mismatch")
			}
			if revoked {
				w.WriteHeader(403)
				return
			}
			_ = json.NewEncoder(w).Encode(execution.SubjectRoles{AuthorizationID: "12", ExecutionID: id.String(), Owner: "develop", TenantID: "7", Attempt: 2, ActorPrincipalID: "22", TenantMembershipID: "23", AuthorizationVersion: "4", RoleKeys: []string{"tenant.data_engineer"}, ObservedAt: time.Now(), ExpiresAt: time.Now().Add(time.Minute)})
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}), "addp_at_develop")
	defer system.Close()
	c := client.NewSystemServiceClient(system.URL, staticServiceTokenSource("addp_at_develop"), nil)
	s := NewWorkflowEngineService(c)
	s.semantic = &SemanticExecutions{queue: q, system: c}
	s.profiles = q
	resolver := newWorkflowEngineAccessResolver(c, 7, id, &IssuedWorkflowExecutionAuthorization{AuthorizationID: 12})
	ctx := execution.ContextWithLease(t.Context(), execution.Lease{ExecutionID: id.String(), TenantID: 7, Attempt: 2, Token: token, Owner: "owner"})
	def := q.item.ExecutionConfig["content"].(map[string]any)["workflow_definition"].(map[string]any)
	nodes, _ := workflowTasksFromInterface(def["tasks"])
	nodes[1]["operator"] = "instance_segment"
	instance, err := segmentationFromDAG(def)
	if err != nil || !instance.instance || instance.profileID != "roof" {
		t.Fatal(instance, err)
	}
	b, err := s.bindSemantic(ctx, resolver, &engine, instance, def)
	if err != nil || !b.Instance {
		t.Fatal(b, err)
	}
	nodes[1]["operator"] = "semantic_segment"
	if _, err := s.semantic.Read(ctx, 7, id.String()); err == nil {
		t.Fatal("operator changed during an attempt")
	}
	bound, err := s.bindSemantic(ctx, resolver, &engine, segmentationRequest{profileID: "roof"}, def)
	if err != nil || bound.Profile.ProfileVersion != 2 {
		t.Fatal(err)
	}
	deny := func(tenant uint) {
		t.Helper()
		if _, err := s.semantic.Read(ctx, tenant, id.String()); err == nil {
			t.Fatal("accepted stale or unauthorized execution")
		}
	}
	deny(8)
	q.item.Attempt++
	deny(7)
	q.item.Attempt--
	q.item.Status = "cancelled"
	deny(7)
	q.item.Status = "running"
	expired := time.Now().Add(-time.Minute)
	q.item.LeaseExpiresAt = &expired
	deny(7)
	q.item.LeaseExpiresAt = &until
	engine.RuntimeRegistrar = "addp-other"
	deny(7)
	engine.RuntimeRegistrar = "addp-ai-workflow"
	engine.ConnectionVersion++
	deny(7)
	engine.ConnectionVersion--
	parent := uuid.NewString()
	q.item.Source = "orchestrator"
	q.item.ParentExecutionID = &parent
	deny(7)
	q.item.Metadata = models.JSONMap{"semantic_parent": "verified-by-store"}
	if _, err := s.semantic.Read(ctx, 7, id.String()); err != nil {
		t.Fatal(err)
	}
	nodes[1]["operator"] = "prompt_segment"
	params := nodes[1]["params"].(map[string]any)
	params["target"] = "tree"
	if _, err := segmentationFromDAG(def); err == nil {
		t.Fatal("threshold accepted")
	}
	delete(params, "threshold")
	for _, bad := range []any{nil, "", "building or car", " car", []any{"road"}} {
		params["target"] = bad
		if _, err := segmentationFromDAG(def); err == nil {
			t.Fatal(bad)
		}
	}
	params["target"] = "tree"
	q.operation = inference.OperationPromptSegment
	req, err := segmentationFromDAG(def)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := s.bindSemantic(ctx, resolver, &engine, req, def)
	if err != nil || batch.PromptTarget != "tree" || batch.Detection || batch.Instance {
		t.Fatal(batch, err)
	}
	params["target"] = "road"
	deny(7)
	params["target"] = inference.PromptBuildingInstances
	req, err = segmentationFromDAG(def)
	if err != nil {
		t.Fatal(err)
	}
	buildings, err := s.bindSemantic(ctx, resolver, &engine, req, def)
	if err != nil || buildings.PromptTarget != inference.PromptBuildingInstances || buildings.Instance || buildings.Detection || buildings.DispatchSHA256 == batch.DispatchSHA256 {
		t.Fatal(buildings, err)
	}
	if _, err := s.semantic.Read(ctx, 7, id.String()); err != nil {
		t.Fatal(err)
	}
	params["target"] = "building"
	deny(7)
	delete(params, "target")
	params["threshold"] = 0.7
	configureDetection(nodes)
	deny(7)
	q.operation = inference.OperationOrientedDetection
	detection, err := segmentationFromDAG(def)
	if err != nil {
		t.Fatal(err)
	}
	detected, err := s.bindSemantic(ctx, resolver, &engine, detection, def)
	if err != nil || !detected.Detection || detected.Instance || detected.DispatchSHA256 == bound.DispatchSHA256 {
		t.Fatal(detected, err)
	}
	q.binding.Detection = false
	deny(7)
	q.binding.Detection = true
	if _, err := s.semantic.Read(ctx, 7, id.String()); err != nil {
		t.Fatal(err)
	}
	// Restore the segmentation attempt to retain the trigger and revocation checks below.
	q.item.ExecutionConfig["content"].(map[string]any)["workflow_definition"] = semanticDAG()
	q.binding = *bound
	q.item.TriggerType = "scheduled"
	deny(7)
	q.item.TriggerType = "manual"
	revoked = true
	deny(7)
	q.item.Source = "develop"
	q.item.ParentExecutionID = nil
	q.item.Metadata = nil
	deny(7)
}

func reviewDAG() map[string]any {
	def := semanticDAG()
	nodes, _ := workflowTasksFromInterface(def["tasks"])
	nodes[1]["operator"] = "building_review"
	nodes[1]["depends_on"] = []any{"polygons", "load"}
	nodes[1]["params"].(map[string]any)["candidates"] = map[string]any{"$ref": "polygons", "port": "result"}
	nodes[2]["operator"] = "candidate_save"
	save := nodes[2]["params"].(map[string]any)
	save["reviewed"], save["target_name"] = save["input_raster"], "review.geojson"
	delete(save, "input_raster")
	def["tasks"] = append(def["tasks"].([]any), map[string]any{"id": "polygons", "operator": "candidate_load", "depends_on": []any{},
		"params": map[string]any{"locator": "addp://engine/3/path/fit.geojson?type=file"}})
	return def
}

func TestDetectionPartitions(t *testing.T) {
	def := semanticDAG()
	nodes, _ := workflowTasksFromInterface(def["tasks"])
	configureDetection(nodes)
	params := nodes[1]["params"].(map[string]any)
	params["partition_count"] = 2
	for _, index := range []any{nil, true, 0, 1.5, "1", 2, 3} {
		params["partition_index"] = index
		if _, err := segmentationFromDAG(def); err == nil {
			t.Fatalf("accepted index %v without previous candidates", index)
		}
	}
	params["partition_index"] = 1
	for _, count := range []any{nil, false, 1, 3.2, 65} {
		params["partition_count"] = count
		if _, err := segmentationFromDAG(def); err == nil {
			t.Fatalf("accepted count %v", count)
		}
	}
	params["partition_count"] = 3
	if _, err := segmentationFromDAG(def); err != nil {
		t.Fatal(err)
	}
	params["candidates"] = map[string]any{"$ref": "load"}
	if _, err := segmentationFromDAG(def); err == nil {
		t.Fatal("accepted extra candidates in first part")
	}
	def = reviewDAG()
	nodes, _ = workflowTasksFromInterface(def["tasks"])
	nodes[1]["operator"] = "oriented_object_detect"
	params = nodes[1]["params"].(map[string]any)
	params["partition_index"], params["partition_count"] = 1, 3
	if _, err := segmentationFromDAG(def); err == nil {
		t.Fatal("first partition accepted a candidate input")
	}
	params["partition_index"] = 2
	for _, key := range []string{"partition_count", "partition_index"} {
		if _, err := semanticDiscovery(t).resolveWorkflowExecutionParameters(t.Context(), 12, def,
			map[string]any{"segment": map[string]any{key: 3}}, 7, true); err == nil {
			t.Fatalf("accepted orchestration override of %s", key)
		}
	}
	checkCandidateBindings(t, def)
}

func TestBuildingReviewBindings(t *testing.T) {
	checkCandidateBindings(t, reviewDAG())
}

func checkCandidateBindings(t *testing.T, def map[string]any) {
	t.Helper()
	ctx, d := t.Context(), semanticDiscovery(t)
	result, err := d.ValidateWorkflowForTenant(ctx, 12, def, 7)
	if err != nil || !result.Valid {
		t.Fatal(result, err)
	}
	binding := func(uri string) map[string]any {
		return map[string]any{"source_resource": map[string]any{"locator": uri}}
	}
	defaults := map[string]any{"load": binding("addp://engine/1/path/image.tif?type=file&item_id=8"), "polygons": binding("addp://engine/3/path/fit.geojson?type=file")}
	saved, err := d.resolveWorkflowExecutionParameters(ctx, 12, def, nil, 7, true)
	if err != nil || !reflect.DeepEqual(saved.EffectiveParameters, defaults) ||
		saved.Contract.OutputSchema["properties"].(map[string]any)["save"] == nil {
		t.Fatal(saved, err)
	}
	inputs := map[string]any{"load": binding("addp://engine/4/path/latest.tif?type=file"), "polygons": binding("addp://engine/5/path/latest.geojson?type=file")}
	got, err := d.resolveWorkflowExecutionParameters(ctx, 12, def, inputs, 7, true)
	if err != nil || !reflect.DeepEqual(got.EffectiveParameters, inputs) {
		t.Fatal(got, err)
	}
	executor := DevExecutor{operatorDiscovery: d}
	task := &developmodels.DevTask{Content: developmodels.DevTaskContent{"workflow_definition": got.Workflow}, ExecutionConfig: developmodels.DevTaskContent{"engine_id": 12}}
	plan, err := executor.buildWorkflowExecutionAuthorizationPlan(ctx, task, 7)
	if err != nil || !plan.semantic || !reflect.DeepEqual(plan.engineEffects, map[uint][]string{1: {"write"}, 4: {"read"}, 5: {"read"}, 12: {"read", "write"}}) {
		t.Fatal(plan, err)
	}
	if _, err := d.resolveWorkflowExecutionParameters(ctx, 12, def, inputs, 7, false); err == nil {
		t.Fatal("accepted manual overrides")
	}
	for _, bad := range []map[string]any{
		{"segment": map[string]any{"model_profile_id": "other"}}, {"segment": map[string]any{"threshold": 0.1}},
		{"save": map[string]any{"write_mode": "replace"}}, {"polygons": map[string]any{"access_plan": map[string]any{}}},
		{"polygons": binding("addp://engine/3/path/not-a-vector.tif?type=file")},
	} {
		if _, err := d.resolveWorkflowExecutionParameters(ctx, 12, def, bad, 7, true); err == nil {
			t.Errorf("accepted override %v", bad)
		}
	}
	for _, bad := range []struct {
		index int
		field string
		value any
	}{
		{1, "candidates", map[string]any{"$ref": "load"}}, {1, "candidates", map[string]any{"$ref": "polygons", "port": "other"}},
		{1, "endpoint", "other"}, {2, "target_name", "review.tif"}, {2, "write_mode", "replace"}, {2, "reviewed", map[string]any{"$ref": "polygons"}},
		{3, "locator", "addp://engine/1/path/x.geojson?type=directory"}, {3, "locator", "addp://engine/1/path/x.tif?type=file"},
	} {
		tasks, _ := workflowTasksFromInterface(def["tasks"])
		params := tasks[bad.index]["params"].(map[string]any)
		original, present := params[bad.field]
		params[bad.field] = bad.value
		if _, err := segmentationFromDAG(def); err == nil {
			t.Errorf("accepted %v", bad)
		}
		if present {
			params[bad.field] = original
		} else {
			delete(params, bad.field)
		}
	}
	nodes, _ := workflowTasksFromInterface(def["tasks"])
	nodes[1]["depends_on"] = []any{"load", "load"}
	if _, err := segmentationFromDAG(def); err == nil {
		t.Fatal("accepted missing polygon dependency")
	}
}

func TestSegmentationPartitionInputs(t *testing.T) {
	for _, op := range []string{"prompt_segment", "semantic_segment", "instance_segment"} {
		t.Run(op, func(t *testing.T) {
			d := semanticDiscovery(t)
			def := semanticDAG()
			nodes, _ := workflowTasksFromInterface(def["tasks"])
			nodes[1]["operator"] = op
			params := nodes[1]["params"].(map[string]any)
			if op == "prompt_segment" {
				delete(params, "threshold")
				params["target"] = "road"
			}
			params["partition_count"], params["partition_index"] = 3, 1
			if _, err := segmentationFromDAG(def); err != nil {
				t.Fatal(err)
			}
			params["partition_index"] = 2
			if _, err := segmentationFromDAG(def); err == nil {
				t.Fatal("accepted missing prior")
			}
			params["previous"] = map[string]any{"$ref": "prior", "port": "result"}
			nodes[1]["depends_on"] = []any{"load", "prior"}
			prior := map[string]any{"id": "prior", "operator": "partition_load", "params": map[string]any{"locator": "addp://engine/3/path/previous.tif?type=file"}, "depends_on": []any{}}
			def["tasks"] = append(def["tasks"].([]any), prior)
			if res, err := d.ValidateWorkflowForTenant(t.Context(), 12, def, 7); err != nil || !res.Valid {
				t.Fatal(err, res)
			}
			binding := func(uri string) map[string]any {
				return map[string]any{"source_resource": map[string]any{"locator": uri}}
			}
			inputs := map[string]any{"load": binding("addp://engine/4/path/latest.tif?type=file"), "prior": binding("addp://engine/5/path/last.tif?type=file")}
			got, err := d.resolveWorkflowExecutionParameters(t.Context(), 12, def, inputs, 7, true)
			if err != nil || !reflect.DeepEqual(inputs, got.EffectiveParameters) {
				t.Fatal(err, got)
			}
			task := &developmodels.DevTask{Content: developmodels.DevTaskContent{"workflow_definition": got.Workflow}, ExecutionConfig: developmodels.DevTaskContent{"engine_id": 12}}
			plan, err := (&DevExecutor{operatorDiscovery: d}).buildWorkflowExecutionAuthorizationPlan(t.Context(), task, 7)
			if err != nil || !plan.semantic || !reflect.DeepEqual(plan.engineEffects, map[uint][]string{1: {"write"}, 4: {"read"}, 5: {"read"}, 12: {"read", "write"}}) {
				t.Fatal(err, plan)
			}
			for _, bad := range []map[string]any{
				{"prior": binding("addp://engine/5/path/prior.geojson?type=file")},
				{"segment": map[string]any{"partition_index": 1}},
				{"prior": map[string]any{"access_plan": map[string]any{}}},
			} {
				if _, err := d.resolveWorkflowExecutionParameters(t.Context(), 12, def, bad, 7, true); err == nil {
					t.Fatal("accepted", bad)
				}
			}
			params["partition_index"] = 1
			if _, err := segmentationFromDAG(def); err == nil {
				t.Fatal("first part accepted prior")
			}
			params["partition_index"] = 2
			params["previous"] = map[string]any{"$ref": "load"}
			if _, err := segmentationFromDAG(def); err == nil {
				t.Fatal("accepted RGB as previous")
			}
		})
	}
}
