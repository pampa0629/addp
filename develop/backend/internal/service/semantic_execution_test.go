package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/execution"
	"github.com/addp/common/inference"
	"github.com/addp/common/models"
	"github.com/google/uuid"
)

func semanticDAG() map[string]any {
	return map[string]any{"tasks": []any{
		map[string]any{"id": "load", "operator": "raster_load", "depends_on": []any{}, "params": map[string]any{"locator": "addp://engine/1/path/image.tif?type=file&item_id=8"}},
		map[string]any{"id": "segment", "operator": "semantic_segment", "depends_on": []any{"load"}, "params": map[string]any{"model_profile_id": "roof", "scale": 2, "threshold": 0.7, "image": map[string]any{"$ref": "load"}}},
		map[string]any{"id": "save", "operator": "raster_save", "depends_on": []any{"segment"}, "params": map[string]any{"input_raster": map[string]any{"$ref": "segment"}, "target_parent_locator": "addp://engine/1/path/results?type=directory", "target_name": "mask.tif", "write_mode": "create"}},
	}}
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
	if id, err := semanticProfileID(def); err != nil || id != "roof" {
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
	for _, tc := range []struct {
		index int
		key   string
		value any
	}{
		{0, "access_plan", map[string]any{}}, {1, "image", map[string]any{"$ref": "save"}}, {1, "threshold", 1.0}, {1, "scale", 3}, {1, "endpoint", "external"}, {2, "write_mode", "replace"}, {2, "profile", "png"},
	} {
		bad := semanticDAG()
		tasks, _ := workflowTasksFromInterface(bad["tasks"])
		tasks[tc.index]["params"].(map[string]any)[tc.key] = tc.value
		if _, err := semanticProfileID(bad); err == nil {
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
	item    execution.TaskExecution
	binding inference.SemanticExecution
}

func (q *semanticQueueTest) FreezeSemantic(_ context.Context, _ execution.Lease, b inference.SemanticExecution) error {
	q.binding = b
	return nil
}
func (q *semanticQueueTest) SemanticAttempt(context.Context, uint, string) (*execution.TaskExecution, inference.SemanticExecution, error) {
	return &q.item, q.binding, nil
}
func (q *semanticQueueTest) ResolveProfileAtRuntime(_ context.Context, req inference.ResolveProfileRequest) (*inference.ResolveProfileResponse, string, error) {
	if req.Operation != "semantic_segment" || req.Modality != "image" || req.TenantID != 7 {
		return nil, "", errSemanticBinding
	}
	return &inference.ResolveProfileResponse{SchemaVersion: inference.SchemaVersion, ModelProfileID: req.ModelProfileID, ProfileVersion: 2, DeploymentID: "cpu"}, "http://inference:8191", nil
}

func TestSemanticLiveOwner(t *testing.T) {
	id, token := uuid.New(), uuid.NewString()
	actor, membership, version, auth := int64(22), int64(23), int64(4), int64(12)
	until := time.Now().Add(time.Hour)
	q := &semanticQueueTest{item: execution.TaskExecution{TenantID: 7, ExecutionID: id.String(), Module: "develop", Source: "develop", TaskType: "workflow", TriggerType: "manual", ExecutionBoundary: "bounded", Status: "running", Attempt: 2, LeaseToken: &token, LeaseExpiresAt: &until, ExecutionAuthorizationID: &auth, AuthorizationExpiresAt: &until, ActorPrincipalID: &actor, ActorTenantMembershipID: &membership, IssuedAuthorizationVersion: &version, ExecutionConfig: models.JSONMap{"engine_id": 5, "content": map[string]any{"workflow_definition": semanticDAG()}}}}
	engine := models.Engine{ID: 5, EngineType: "ai_workflow", IsBuiltin: true, LifecycleState: "active", ConnectionStatus: "online", RuntimeRegistrar: "addp-ai-workflow", ConnectionVersion: 8}
	revoked := false
	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	}))
	defer system.Close()
	c := client.NewSystemServiceClient(system.URL, staticServiceTokenSource("addp_at_develop"), nil)
	s := NewWorkflowEngineService(c)
	s.semantic = &SemanticExecutions{queue: q, system: c}
	s.profiles = q
	resolver := newWorkflowEngineAccessResolver(c, 7, id, &IssuedWorkflowExecutionAuthorization{AuthorizationID: 12})
	ctx := execution.ContextWithLease(t.Context(), execution.Lease{ExecutionID: id.String(), TenantID: 7, Attempt: 2, Token: token, Owner: "owner"})
	bound, err := s.bindSemantic(ctx, resolver, &engine, "roof", semanticDAG())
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
	revoked = true
	deny(7)
}
