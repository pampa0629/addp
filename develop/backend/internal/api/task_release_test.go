package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/execution"
	common "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/config"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/protection"
	"github.com/addp/develop/backend/internal/repository"
	"github.com/addp/develop/backend/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const releaseServiceToken = "addp_at_develop_pair"

func TestTaskReleaseLifecycle(t *testing.T) {
	db := newNotebookHandlerTestDB(t)
	if err := db.AutoMigrate(&models.DevTaskRevision{}, &models.TaskRelease{}); err != nil {
		t.Fatal(err)
	}
	if err := execution.EnsureReleaseStore(db); err != nil {
		t.Fatal(err)
	}
	tasks := repository.NewDevTaskRepository(db)
	executions := execution.NewTaskExecutionRepository(db)
	var calls atomic.Int32
	var deny atomic.Bool
	var withdrawWhileIssuing atomic.Bool
	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/system/runtime/engine-descriptors":
			writeReleaseEngines(w)
		case "/api/v1/system/auth/execution-authorizations":
			if r.Header.Get("Authorization") != "Bearer addp_at_test" {
				t.Error("wrong actor")
			}
			var req client.IssueExecutionAuthorizationRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			n := calls.Add(1)
			if withdrawWhileIssuing.Load() {
				event := models.TaskRelease{TenantID: 7, TaskID: 42, Action: "offline", ActorID: 9, Message: "offline while System authorizes"}
				if err := tasks.AppendRelease(r.Context(), &event, 3); err != nil {
					t.Error(err)
				}
			}
			if deny.Load() {
				http.Error(w, "denied", 403)
				return
			}
			json.NewEncoder(w).Encode(client.IssuedExecutionAuthorization{ID: fmt.Sprint(90 + n), TenantID: "7", ExecutionID: req.ExecutionID, Audience: req.Audience, Accesses: req.Accesses, ExpiresAt: time.Now().Add(time.Minute * 10), ActorPrincipalID: "9", TenantMembershipID: "1", IssuedAuthorizationVersion: "1"})
		default:
			t.Errorf("unexpected RPC %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer system.Close()
	tenant := uint(7)
	exec, _, post := releaseFixture(t, db, system, &tenant)
	ctx := t.Context()
	publish := func(number, head int64) string {
		t.Helper()
		testID := post("/42/execute", gin.H{}, 202)["execution_id"].(string)
		stored, err := tasks.FindByID(42, 7)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tasks.SubmitRevision(ctx, 7, 42, 9, models.SubmitTaskRevision{Version: stored.Version, Message: "revision"}); err != nil {
			t.Fatal(err)
		}
		req := gin.H{"action": "publish", "revision_number": number, "expected_head": head, "message": "deploy", "test_execution_id": testID}
		post("/42/release-checks", req, 409)
		if err := db.Model(&execution.TaskExecution{}).Where("execution_id=?", testID).Update("status", execution.ExecutionStatusSuccess).Error; err != nil {
			t.Fatal(err)
		}
		if number == 2 {
			original, _ := tasks.Release(ctx, 7, 42, 1)
			req["test_execution_id"] = original.TestExecutionID
			post("/42/release-checks", req, 409)
			req["test_execution_id"] = testID
		}
		count := calls.Load()
		preview := post("/42/release-checks", req, 200)["release"].(map[string]any)
		post("/42/releases", req, 409)
		req["plan_hash"] = preview["plan_hash"]
		post("/42/releases", req, 200)
		post("/42/releases", req, 409)
		if calls.Load() != count {
			t.Fatal("publishing issued an execution credential")
		}
		return testID
	}
	testID := publish(1, 0)
	changed, err := tasks.FindByID(42, 7)
	if err != nil {
		t.Fatal(err)
	}
	changed.Content["query"] = "SELECT 2"
	changed.ProductionBindings = nil
	if err := tasks.Update(changed); err != nil {
		t.Fatal(err)
	}
	tenant = 8
	post("/42/releases/1/executions", gin.H{}, 404)
	tenant = 7
	post("/42/releases/1/executions", gin.H{"parameters": gin.H{"engine_id": 7}}, 400)
	run := func(head int64) string {
		t.Helper()
		id := post(fmt.Sprintf("/42/releases/%d/executions", head), gin.H{}, 202)["execution_id"].(string)
		row, err := executions.GetByExecutionID(ctx, id, 7)
		if err != nil {
			t.Fatal(err)
		}
		cfg := row.ExecutionConfig
		origin := cfg["inputs"].(map[string]any)["task_origin"].(map[string]any)
		resources := cfg["inputs"].(map[string]any)["production_resources"].([]any)
		if len(resources) == 0 || fmt.Sprint(resources[0].(map[string]any)["engine_id"]) != "8" {
			t.Fatal("lost pinned production resource", resources)
		}
		if cfg["content"].(map[string]any)["query"] != "SELECT 1" || fmt.Sprint(cfg["engine_id"]) != "8" || origin["environment"] != "production" || fmt.Sprint(origin["release_number"]) != fmt.Sprint(head) || fmt.Sprint(origin["revision_number"]) != "1" {
			t.Fatalf("drift %v", origin)
		}
		return id
	}
	runID := run(1)
	post("/runs/"+runID+"/retry", gin.H{}, 409)
	publish(2, 1)
	post("/42/releases/1/executions", gin.H{}, 409)
	req := gin.H{"action": "rollback", "rollback_from": 1, "expected_head": 2, "message": "rollback"}
	row := post("/42/release-checks", req, 200)["release"].(map[string]any)
	if row["test_execution_id"] != testID {
		t.Fatal("lost provenance")
	}
	req["plan_hash"] = row["plan_hash"]
	post("/42/releases", req, 200)
	run(3)
	deny.Store(true)
	post("/42/releases/3/executions", gin.H{}, 403)
	if calls.Load() != 5 {
		t.Fatal("unexpected execution issuance count", calls.Load())
	}
	post("/42/release-withdrawals", gin.H{"action": "publish", "message": "no", "expected_head": 3, "revision_number": 1}, 400)
	deny.Store(false)
	withdrawWhileIssuing.Store(true)
	post("/42/releases/3/executions", gin.H{}, 409)
	post("/42/release-withdrawals", gin.H{"action": "offline", "message": "stale", "expected_head": 3}, 409)
	var count int64
	if err := db.Model(&execution.TaskExecution{}).Count(&count).Error; err != nil || count != 4 || calls.Load() != 6 {
		t.Fatalf("late authorization enqueued, count=%d calls=%d err=%v", count, calls.Load(), err)
	}
	post("/42/releases/3/executions", gin.H{}, 409)
	stored, err := executions.GetByExecutionID(ctx, runID, 7)
	if err != nil || stored.Status != execution.ExecutionStatusPending {
		t.Fatal("offline cancelled old admission", err)
	}

	// A parent already admitted against release 1 still owns its frozen read
	// after the draft, the online head and even the withdrawal have changed.
	original, err := tasks.Release(ctx, 7, 42, 1)
	if err != nil {
		t.Fatal(err)
	}
	step, token := "read", uuid.NewString()
	until := time.Now().UTC().Add(time.Minute)
	principal, membership, version := int64(9), int64(1), int64(1)
	triggered := 9
	parent := &execution.TaskExecution{TenantID: 7, ExecutionID: uuid.NewString(), Module: "orchestrator", TaskType: "orchestration", Source: "orchestrator", SourceTaskID: execution.NewSourceTaskIDFromUint(18), Status: "running", TriggerType: "manual", CurrentStep: &step, LeaseToken: &token, LeaseExpiresAt: &until, ActorPrincipalID: &principal, ActorTenantMembershipID: &membership, IssuedAuthorizationVersion: &version, TriggeredBy: &triggered,
		ExecutionConfig: common.JSONMap{"schema_version": execution.ProductionSchema, "production": execution.ProductionPlan{Release: execution.ReleaseRef{Module: "orchestrator", TaskType: "orchestration", TaskID: 18, Number: 1, Revision: 1, Digest: original.PlanHash}, Steps: map[string]execution.ReleaseRef{step: {Module: "develop", TaskType: "query", TaskID: 42, Number: 1, Revision: 1, Digest: original.PlanHash}}}},
		Metadata:        common.JSONMap{"step_results": map[string]any{step: gin.H{"phase": "dispatching", "status": "running"}}}}
	if err = execution.FreezeDisplayLanguage(parent, "zh-cn"); err != nil {
		t.Fatal(err)
	}
	if err = executions.Create(ctx, parent); err != nil {
		t.Fatal(err)
	}
	submit := func(params map[string]any) (string, error) {
		return exec.ExecuteWithParamsFromParentExecution(ctx, 42, params, 7, parent.TriggerType, "orchestrator", parent.ExecutionID, "query")
	}
	if _, err = submit(gin.H{"engine_id": 7}); err == nil {
		t.Fatal("production accepted overrides")
	}
	child, err := submit(nil)
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := executions.GetByExecutionID(ctx, child, 7)
	if err != nil || fmt.Sprint(frozen.ExecutionConfig["engine_id"]) != "8" || frozen.ExecutionConfig["content"].(map[string]any)["query"] != "SELECT 1" || calls.Load() != 6 {
		t.Fatalf("pinned child drift or extra issuance: %v", err)
	}
	if _, err = submit(nil); err == nil {
		t.Fatal("duplicate production dispatch")
	}
	batch, err := execution.BusinessInterval("day", "Asia/Shanghai", time.Date(2026, 1, 1, 17, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	batch.ID = uuid.NewString()
	parent.ID = 0
	parent.ExecutionID = uuid.NewString()
	parent.TriggerType = execution.TriggerTypeScheduled
	plan := parent.ExecutionConfig["production"].(execution.ProductionPlan)
	plan.Batch = &batch
	parent.ExecutionConfig["production"] = plan
	if err = executions.Create(ctx, parent); err != nil {
		t.Fatal(err)
	}
	if _, err = submit(gin.H{"business_batch": batch}); err == nil {
		t.Fatal("accepted caller-supplied batch")
	}
	child, err = submit(nil)
	if err != nil {
		t.Fatal(err)
	}
	frozen, err = executions.GetByExecutionID(ctx, child, 7)
	if err != nil {
		t.Fatal(err)
	}
	inherited, ok := frozen.ExecutionConfig["business_batch"].(map[string]any)
	if !ok || inherited["id"] != batch.ID || inherited["business_date"] != "2026-01-01" || calls.Load() != 6 {
		t.Fatalf("batch not inherited: %v", inherited)
	}
}

func releaseFixture(t *testing.T, db *gorm.DB, system *httptest.Server, tenant *uint) (*service.DevExecutor, *service.SQLEngineService, func(string, any, int) map[string]any) {
	task := models.DevTask{ID: 42, TenantID: 7, Name: "release", Status: "active", Timeout: 60, DevType: "query", Content: models.DevTaskContent{"query_type": "sql", "query": "SELECT 1"}, ExecutionConfig: models.DevTaskContent{"engine_id": 7}, EditorLayout: common.JSONMap{}, ProductionBindings: []models.TaskBinding{{Role: "engine", Field: "engine_id", Development: models.EnvironmentResource{EngineID: 7}, Production: models.EnvironmentResource{EngineID: 8}}}}
	return releaseTaskFixture(t, db, system, tenant, task, nil)
}

func releaseTaskFixture(t *testing.T, db *gorm.DB, system *httptest.Server, tenant *uint, task models.DevTask, gate *protection.Gate) (*service.DevExecutor, *service.SQLEngineService, func(string, any, int) map[string]any) {
	t.Helper()
	tasks := repository.NewDevTaskRepository(db)
	executions := execution.NewTaskExecutionRepository(db)
	systemClient := client.NewSystemServiceClient(system.URL, staticDevelopServiceTokens(releaseServiceToken), system.Client())
	svc := service.NewDevTaskService(tasks, systemClient)
	sql := service.NewSQLEngineService(&config.Config{}, systemClient, client.NewSystemExecutionAuthorizationClient(system.URL, system.Client()))
	var meta *client.MetaClient
	var workflow *service.WorkflowEngineService
	var discovery *service.OperatorDiscoveryService
	permissions := []string{"develop.data_read.execute", "develop.task.execute", "develop.task.read", "develop.task.update"}
	if task.DevType == "workflow" {
		workflow = service.NewWorkflowEngineService(systemClient)
		meta = client.NewMetaClient(system.URL, staticDevelopServiceTokens(releaseServiceToken))
		workflow.SetProtectionGate(gate)
		workflow.SetMetaClient(meta)
		discovery = service.NewOperatorDiscoveryService(systemClient)
		svc.SetOperatorDiscovery(discovery)
		permissions = append(permissions, "develop.data_write.execute")
		slices.Sort(permissions)
	}
	exec := service.NewDevExecutor(tasks, executions, workflow, discovery, meta, sql, nil, nil)
	h := releaseHandler{tasks: svc, executor: exec}
	handler := NewExecutionHandler(exec, nil, nil)
	router := gin.New()

	router.Use(func(c *gin.Context) {
		setTenantAuthContextWithPermissionsForTest(c, *tenant, 9, permissions)
		c.Next()
	}, executionAuthContextMiddleware)
	router.POST("/:id/execute", handler.ExecuteDevTask)
	router.POST("/:id/release-checks", h.CheckRelease)
	router.POST("/:id/releases", h.PublishRelease)
	router.POST("/:id/release-withdrawals", h.WithdrawRelease)
	router.POST("/:id/releases/:number/executions", h.RunRelease)
	router.POST("/runs/:execution_id/retry", handler.RetryExecution)
	post := func(path string, body any, status int) map[string]any {
		t.Helper()
		data, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", path, bytes.NewReader(data))
		req.Header.Set("Authorization", "Bearer addp_at_test")
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		if status != out.Code {
			t.Fatalf("%s expected %d, got %d %s", path, status, out.Code, out.Body.String())
		}
		var result map[string]any
		if err := json.Unmarshal(out.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}

	if err := tasks.Create(&task); err != nil {
		t.Fatal(err)
	}

	return exec, sql, post
}

func writeReleaseEngines(w http.ResponseWriter) {
	caps := common.JSONString(`{"schema_version":"engine.capabilities/v1","engine_type":"postgresql","engine_family":"tabular","compute":{"query":{"supported":true,"languages":["sql"]}},"storage":{"catalog":{"supported":true}}}`)
	var engines []common.EngineRuntimeDescriptor
	for _, id := range []uint{7, 8} {
		engines = append(engines, common.EngineRuntimeDescriptor{ID: id, EngineType: "postgresql", Capabilities: &caps, LifecycleState: common.EngineLifecycleActive, ConnectionStatus: common.EngineConnectionOnline})
	}
	json.NewEncoder(w).Encode(gin.H{"data": engines, "total": 2, "page": 1, "page_size": 100})
}
