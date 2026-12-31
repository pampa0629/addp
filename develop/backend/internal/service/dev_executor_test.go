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

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	commonformat "github.com/addp/common/format"
	commoni18n "github.com/addp/common/middleware/i18n"
	commonModels "github.com/addp/common/models"
	commonquery "github.com/addp/common/query"
	"github.com/addp/develop/backend/internal/config"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/repository"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestWholeParquetOutputScansExactPrefixWithoutChangingItemIdentity(t *testing.T) {
	item := "addp://engine/4/path/addp/results/run?type=object"
	target := WorkflowProducedTarget{EngineID: 4, Type: "object", Path: []string{"addp", "results", "run"}, Locator: item, Layout: "whole", WriteMode: "create"}
	opts := workflowProducedTargetScanOptions(target)
	if !reflect.DeepEqual(opts.Targets, []string{"addp://engine/4/path/addp/results/run?type=prefix"}) || len(opts.RefGroups) != 0 || target.Locator != item {
		t.Fatalf("whole result scan options = %#v", opts)
	}
	target.Locator = "malformed-locator"
	if invalid := workflowProducedTargetScanOptions(target); len(invalid.Targets) != 1 || invalid.Targets[0] != target.Locator {
		t.Fatalf("invalid item must reach Meta validation, never become an engine-wide scan: %#v", invalid)
	}
}

func TestDevelopLineageFactsUsesWorkflowDefinitionResourcesAndOutputs(t *testing.T) {
	task := &models.DevTask{
		DevType: commonExecution.TaskTypeWorkflow,
		Content: map[string]interface{}{
			"inputs": map[string]interface{}{},
			"workflow_definition": map[string]interface{}{
				"tasks": []interface{}{
					map[string]interface{}{
						"id":       "load_1",
						"operator": "load",
						"params": map[string]interface{}{
							"locator": "addp://engine/1/path/public/source?type=table&item_id=11",
						},
					},
					map[string]interface{}{
						"id": "save_3", "operator": "save",
						"params": map[string]interface{}{"input": map[string]interface{}{"$ref": "load_1", "port": "default"}},
					},
				},
			},
		},
	}
	outputs := commonModels.JSONMap{"save_3": map[string]interface{}{"resource": map[string]interface{}{"locator": "addp://engine/1/path/public/target?type=table", "write_mode": "replace"}}}
	facts := developLineageFacts(task, outputs)
	if facts == nil || len(facts.Inputs) != 1 || len(facts.Outputs) != 1 {
		t.Fatalf("facts = %#v", facts)
	}
	if facts.Inputs[0].Locator != "addp://engine/1/path/public/source?type=table&item_id=11" {
		t.Fatalf("input locator = %q", facts.Inputs[0].Locator)
	}
	if facts.Outputs[0].Locator != "addp://engine/1/path/public/target?type=table" {
		t.Fatalf("output locator = %q", facts.Outputs[0].Locator)
	}
	if facts.Outputs[0].WriteMode != "replace" {
		t.Fatalf("output write_mode = %q, want replace", facts.Outputs[0].WriteMode)
	}
	if facts.SchemaVersion != commonExecution.LineageFactsSchemaVersion || facts.Operations[0].Operator != "save" {
		t.Fatalf("facts = %#v", facts)
	}
}

func TestStartPreparedContentExecutionOnlyNotifiesSupervisor(t *testing.T) {
	for _, kind := range []string{"query", "workflow", "script"} {
		t.Run(kind, func(t *testing.T) {
			notifications := 0
			executor := &DevExecutor{}
			executor.SetExecutionNotifier(func() { notifications++ })
			executor.startPreparedContentExecution(&preparedContentExecution{execution: &commonExecution.TaskExecution{ExecutionID: uuid.NewString()}, devTask: &models.DevTask{DevType: kind}})
			if notifications != 1 {
				t.Fatalf("notifications=%d", notifications)
			}
		})
	}
}

func TestExecuteWithParamsFromParentExecutionQueuesWithoutBackendAuthorization(t *testing.T) {
	for _, scenario := range []string{"query", "workflow", "semantic"} {
		t.Run(scenario, func(t *testing.T) {
			taskType := scenario
			db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared"), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("ATTACH DATABASE ':memory:' AS develop").Error; err != nil {
				t.Fatalf("attach develop schema: %v", err)
			}
			if err := executiontest.EnsureSQLiteStore(db); err != nil {
				t.Fatalf("ensure SQLite execution store: %v", err)
			}
			for _, statement := range []string{
				`CREATE TABLE develop.dev_tasks (
            version INTEGER NOT NULL DEFAULT 1, production_bindings TEXT,
			id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, name TEXT NOT NULL,
			display_name TEXT, dev_type TEXT NOT NULL, content JSON NOT NULL, execution_config JSON,
			editor_layout JSON, timeout INTEGER, description TEXT, tags TEXT, created_by INTEGER,
			updated_by INTEGER, created_at DATETIME, updated_at DATETIME, deleted_at DATETIME,
			status TEXT, last_execution_id TEXT, last_execution_status TEXT, last_run_at DATETIME
		)`,
			} {
				if err := db.Exec(statement).Error; err != nil {
					t.Fatalf("create execution fixture table: %v", err)
				}
			}
			devTaskRepo := repository.NewDevTaskRepository(db)
			executionRepo := commonExecution.NewTaskExecutionRepository(db)
			devTask := &models.DevTask{
				TenantID: 7, Name: "scheduled query", DevType: commonExecution.TaskTypeQuery,
				Status: "active", Timeout: 60,
				Content:         models.DevTaskContent{"query_type": "sql", "query": "SELECT 1"},
				ExecutionConfig: models.DevTaskContent{"engine_id": float64(12)},
			}
			if err := devTaskRepo.Create(devTask); err != nil {
				t.Fatalf("create DevTask: %v", err)
			}
			parentExecutionID := uuid.New().String()
			principalID, membershipID, authorizationVersion := int64(31), int64(37), int64(5)
			parent := &commonExecution.TaskExecution{
				TenantID: 7, ExecutionID: parentExecutionID, Module: commonExecution.ModuleOrchestrator,
				TaskType: commonExecution.TaskTypeOrchestration, Source: commonExecution.ModuleOrchestrator,
				Status: commonExecution.ExecutionStatusRunning, TriggerType: commonExecution.TriggerTypeScheduled,
				ActorPrincipalID: &principalID, ActorTenantMembershipID: &membershipID,
				IssuedAuthorizationVersion: &authorizationVersion, CreatedAt: time.Now(), UpdatedAt: time.Now(),
			}
			semantic := taskType == "semantic"
			if semantic {
				taskType = "workflow"
				parent.TriggerType = "manual"
				token, owner, until := uuid.NewString(), "worker", time.Now().Add(time.Minute)
				parent.LeaseToken, parent.LeaseOwner, parent.LeaseExpiresAt = &token, &owner, &until
				parent.ExecutionBoundary, parent.Attempt = "bounded", 1
			}
			if err := commonExecution.FreezeDisplayLanguage(parent, "en"); err != nil {
				t.Fatal(err)
			}
			if err := executionRepo.Create(context.Background(), parent); err != nil {
				t.Fatalf("create parent execution: %v", err)
			}

			called := false
			system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				called = true
				if request.URL.Path != "/api/v1/system/runtime/execution-authorizations" ||
					request.Header.Get("Authorization") != "Bearer addp_at_develop" ||
					request.Header.Get("X-Internal-API-Key") != "" || request.Header.Get("X-Tenant-ID") != "" {
					t.Fatalf("invalid authorization request: path=%s headers=%#v", request.URL.Path, request.Header)
				}
				http.Error(w, `{"error":"denied"}`, http.StatusForbidden)
			}))
			defer system.Close()
			systemClient := commonClient.NewSystemServiceClient(
				system.URL,
				staticServiceTokenSource("addp_at_develop"),
				system.Client(),
			)
			executor := &DevExecutor{
				devTaskRepo: devTaskRepo, taskExecutionRepo: executionRepo,
				sqlEngine:         NewSQLEngineService(&config.Config{}, systemClient, nil),
				operatorDiscovery: newWorkflowValidationTestService(t),
			}
			if taskType == "workflow" {
				devTask.DevType = "workflow"
				devTask.Content = models.DevTaskContent{"workflow_definition": map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "buffer", "operator": "buffer", "depends_on": []interface{}{}, "params": map[string]interface{}{"distance": 1.0}}}}}
				if semantic {
					executor.operatorDiscovery = semanticDiscovery(t)
					devTask.Content = models.DevTaskContent{"workflow_definition": semanticDAG()}
				}
				if err := db.Model(devTask).Updates(map[string]interface{}{"dev_type": devTask.DevType, "content": devTask.Content}).Error; err != nil {
					t.Fatal(err)
				}
			}
			notifications := 0
			executor.SetExecutionNotifier(func() { notifications++ })
			childContext, _ := commoni18n.WithLanguage(context.Background(), "zh-cn")
			var params map[string]any
			const upstream = "addp://engine/4/path/new.tif?type=file"
			if semantic {
				params = map[string]any{"load": map[string]any{"source_resource": map[string]any{"locator": upstream}}}
				if _, err := executor.ExecuteWithParamsFromParentExecution(childContext, devTask.ID, params, 7, "scheduled", "orchestrator", parentExecutionID, taskType); err == nil {
					t.Fatal("scheduled execution")
				}
			}
			childExecutionID, err := executor.ExecuteWithParamsFromParentExecution(
				childContext, devTask.ID, params, 7, parent.TriggerType,
				commonExecution.ModuleOrchestrator, parentExecutionID, taskType,
			)
			if err != nil || childExecutionID == "" || called || notifications != 1 {
				t.Fatalf("child execution id=%q error=%v called=%t notifications=%d", childExecutionID, err, called, notifications)
			}
			child, loadErr := executionRepo.GetByExecutionID(context.Background(), childExecutionID, 7)
			if loadErr != nil {
				t.Fatalf("load failed child execution: %v", loadErr)
			}
			if child.Status != commonExecution.ExecutionStatusPending || child.CompletedAt != nil ||
				child.ExecutionBoundary != commonExecution.ExecutionBoundaryBounded || child.MaxAttempts != 1 ||
				child.ParentExecutionID == nil || *child.ParentExecutionID != parentExecutionID ||
				child.ActorPrincipalID == nil || *child.ActorPrincipalID != principalID ||
				child.ActorTenantMembershipID == nil || *child.ActorTenantMembershipID != membershipID ||
				child.IssuedAuthorizationVersion == nil || *child.IssuedAuthorizationVersion != authorizationVersion ||
				child.ExecutionAuthorizationID != nil {
				t.Fatalf("queued child execution facts = %#v", child)
			}
			if lang, err := commonExecution.DisplayLanguage(child); err != nil || lang != "en" {
				t.Fatalf("child language = %q, %v", lang, err)
			}
			if _, ok := child.ExecutionConfig["content"]; !ok {
				t.Fatalf("queued child did not freeze content: %#v", child.ExecutionConfig)
			}
			if semantic {
				frozen, err := devRuntimeTaskFromExecution(child)
				if err != nil || !repository.ValidSemanticSource(child) || firstTaskParams(t, workflowDefinition(frozen))["locator"] != upstream {
					t.Fatal("invalid semantic child", err)
				}
			}
			if taskType == "query" {
				inputs, _ := mapValue(child.ExecutionConfig["inputs"])
				if inputs["query_source_digest"] != commonquery.SourceDigest("SELECT 1") {
					t.Fatalf("source digest not frozen before compilation: %#v", inputs)
				}
			}
			delete(parent.ExecutionConfig, commonExecution.DisplayLanguageKey)
			if err := db.Model(parent).Update("execution_config", parent.ExecutionConfig).Error; err != nil {
				t.Fatal(err)
			}
			rejected, err := executor.ExecuteWithParamsFromParentExecution(childContext, devTask.ID, nil, 7, parent.TriggerType, commonExecution.ModuleOrchestrator, parentExecutionID, taskType)
			if err == nil || rejected != "" || notifications != 1 {
				t.Fatal("missing parent language queued another child")
			}

		})
	}
}

func TestIssueSQLExecutionAuthorizationFromExecutionCarriesClaimLease(t *testing.T) {
	parentExecutionID := uuid.New()
	executionID := uuid.New()
	leaseToken := uuid.New()
	expiresAt := time.Now().UTC().Add(5 * time.Minute)

	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/system/runtime/execution-authorizations" {
			t.Fatalf("unexpected authorization request: %s %s", request.Method, request.URL.Path)
		}
		var input commonClient.IssueExecutionAuthorizationFromExecutionRequest
		if err := json.NewDecoder(request.Body).Decode(&input); err != nil {
			t.Fatalf("decode authorization request: %v", err)
		}
		if input.ParentExecutionID != parentExecutionID.String() || input.ExecutionID != executionID.String() ||
			input.Attempt != 2 || input.LeaseToken != leaseToken.String() {
			t.Fatalf("authorization provenance = %#v", input)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(commonClient.IssuedExecutionAuthorization{
			ID: "41", ExecutionID: executionID.String(), Audience: commonExecution.AudienceDevelop,
			Accesses:  []commonClient.ExecutionEngineAccessScope{{EngineID: "12", Effects: []string{"read"}}},
			ExpiresAt: expiresAt, ActorPrincipalID: "31", TenantID: "7",
			TenantMembershipID: "37", IssuedAuthorizationVersion: "5", SourceType: "user",
		})
	}))
	defer system.Close()

	service := NewSQLEngineService(
		&config.Config{},
		commonClient.NewSystemServiceClient(system.URL, staticServiceTokenSource("addp_at_develop"), system.Client()),
		nil,
	)
	authorization, err := service.IssueSQLExecutionAuthorizationFromExecution(
		context.Background(), 7, parentExecutionID, executionID, 12, 2, leaseToken.String(), "SELECT 1", 60,
	)
	if err != nil {
		t.Fatalf("issue authorization: %v", err)
	}
	if authorization.AuthorizationID != 41 || authorization.ActorPrincipalID != 31 {
		t.Fatalf("authorization = %#v", authorization)
	}
}

func TestApplySQLExecutionAuthorizationFactsPersistsOnlyReferences(t *testing.T) {
	expiresAt := time.Date(2026, 7, 29, 10, 15, 0, 0, time.UTC)
	execution := &commonExecution.TaskExecution{ExecutionID: "execution-1"}
	applySQLExecutionAuthorizationFacts(execution, &IssuedSQLExecutionAuthorization{
		AuthorizationID: 71, Effects: []SQLExecutionEffect{SQLExecutionEffectRead}, ActorPrincipalID: 11,
		ActorTenantMembershipID: 13, IssuedAuthorizationVersion: 17, ExpiresAt: expiresAt,
	})
	if execution.ExecutionAuthorizationID == nil || *execution.ExecutionAuthorizationID != 71 ||
		execution.ActorPrincipalID == nil || *execution.ActorPrincipalID != 11 ||
		execution.ActorTenantMembershipID == nil || *execution.ActorTenantMembershipID != 13 ||
		execution.IssuedAuthorizationVersion == nil || *execution.IssuedAuthorizationVersion != 17 ||
		execution.AuthorizationExpiresAt == nil || !execution.AuthorizationExpiresAt.Equal(expiresAt) {
		t.Fatalf("execution authorization facts = %#v", execution)
	}
	encoded, err := json.Marshal(execution)
	if err != nil {
		t.Fatal(err)
	}
	for _, secretMarker := range []string{"addp_at_", "connection_info", "access_plan", "user_token", "service_token"} {
		if strings.Contains(string(encoded), secretMarker) {
			t.Fatalf("execution serialization leaked %q: %s", secretMarker, encoded)
		}
	}
}

func TestCompileRelationPreviewQueryUsesEffectiveTableBinding(t *testing.T) {
	template := &models.DevTask{
		DevType: commonExecution.TaskTypeQuery,
		Content: models.DevTaskContent{
			"query": "SELECT * FROM source WHERE id > :minimum", "query_type": "sql",
			"query_parameters": []interface{}{
				map[string]interface{}{"name": "source", "type": "relation"},
				map[string]interface{}{"name": "minimum", "type": "integer", "default": 0},
			},
		},
		ExecutionConfig:   models.DevTaskContent{"engine_id": 12},
		RuntimeParameters: map[string]interface{}{"minimum": 3},
	}
	compiled, err := compileRelationPreviewQuery(template, map[string]interface{}{
		"source": map[string]interface{}{"locator": "addp://engine/12/path/public/source?type=table"},
	}, "postgresql")
	if err != nil {
		t.Fatal(err)
	}
	if got := compiled.Content["query"]; got != `SELECT * FROM "public"."source" WHERE id > :minimum` {
		t.Fatalf("compiled query = %q", got)
	}
	compiled.Timeout, compiled.QueryResultLimit = 45, 500
	// Exercise the durable boundary rather than only checking compiler text.
	config := devTaskExecutionRecordConfig(compiled, commonModels.JSONMap{
		"effective_inputs": map[string]interface{}{"source": map[string]interface{}{"locator": "addp://engine/12/path/public/source?type=table"}},
	})
	payload, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	var restored commonModels.JSONMap
	if err := json.Unmarshal(payload, &restored); err != nil {
		t.Fatal(err)
	}
	frozen, err := devQueryTaskFromExecution(&commonExecution.TaskExecution{TenantID: 7, ExecutionConfig: restored})
	if err != nil {
		t.Fatalf("compiled preview rejected by Worker: %v", err)
	}
	if frozen.Content["query"] != compiled.Content["query"] {
		t.Fatal("Worker changed the compiled query")
	}
	if _, relations, err := relationParameterBindingsFromContent(frozen.Content); err != nil || relations {
		t.Fatalf("compiled preview still contains consumed relation parameters: %v", err)
	}
	definitions, err := queryParameterDefinitions(frozen.Content)
	if err != nil || len(definitions) != 1 || definitions[0].Name != "minimum" || frozen.RuntimeParameters["minimum"] != float64(3) {
		t.Fatalf("compiled preview lost its value parameter: %#v, %v", definitions, err)
	}
	if template.Content["query"] != "SELECT * FROM source WHERE id > :minimum" {
		t.Fatal("compiler mutated the task template")
	}
	if _, relations, _ := relationParameterBindingsFromContent(template.Content); !relations {
		t.Fatal("compiler removed the template's relation parameter")
	}
	inputs, _ := mapValue(restored["inputs"])
	effective, _ := mapValue(inputs["effective_inputs"])
	exportInputs := queryExportInputs(effective)
	if len(exportInputs) != 1 || exportInputs[0].Name != "source" {
		t.Fatal("compiled snapshot lost frozen export input lineage")
	}
}

func TestApplyWorkflowExecutionAuthorizationFactsPersistsOnlyReferences(t *testing.T) {
	expiresAt := time.Date(2026, 7, 29, 10, 15, 0, 0, time.UTC)
	execution := &commonExecution.TaskExecution{ExecutionID: "execution-2"}
	applyWorkflowExecutionAuthorizationFacts(execution, &IssuedWorkflowExecutionAuthorization{
		AuthorizationID: 81, ActorPrincipalID: 21, ActorTenantMembershipID: 23,
		IssuedAuthorizationVersion: 27, Effects: []string{"read", "write"}, ExpiresAt: expiresAt,
		EngineEffects: map[uint][]string{12: {"read"}, 13: {"write"}},
	})
	if execution.ExecutionAuthorizationID == nil || *execution.ExecutionAuthorizationID != 81 ||
		execution.ActorPrincipalID == nil || *execution.ActorPrincipalID != 21 ||
		execution.ActorTenantMembershipID == nil || *execution.ActorTenantMembershipID != 23 ||
		execution.IssuedAuthorizationVersion == nil || *execution.IssuedAuthorizationVersion != 27 ||
		execution.AuthorizationExpiresAt == nil || !execution.AuthorizationExpiresAt.Equal(expiresAt) {
		t.Fatalf("execution authorization facts = %#v", execution)
	}
	encoded, err := json.Marshal(execution)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"connection_info", "access_plan", "engine_effects", "user_token", "service_token"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("execution serialization leaked %q: %s", forbidden, encoded)
		}
	}
}

func TestExecuteWorkflowRejectsInvalidWorkflowDefinitionBeforeRuntime(t *testing.T) {
	executor := &DevExecutor{}
	result, outputs, errorMessage := executor.executeWorkflow(context.Background(), &models.DevTask{
		DevType: commonExecution.TaskTypeWorkflow,
		Content: models.DevTaskContent{
			"workflow_definition": map[string]interface{}{
				"tasks": []interface{}{
					map[string]interface{}{
						"id":       "task1",
						"operator": "load",
						"params":   map[string]interface{}{},
					},
				},
			},
		},
		ExecutionConfig: models.DevTaskContent{
			"engine_id": float64(7),
		},
	}, "execution-1", 1, nil)

	if result != nil {
		t.Fatalf("result = %#v, want nil", result)
	}
	if outputs != nil {
		t.Fatalf("outputs = %#v, want nil", outputs)
	}
	if errorMessage == nil || !strings.Contains(errorMessage.Error(), "depends_on") {
		t.Fatalf("errorMessage = %q, want depends_on validation error", errorMessage)
	}
}

func TestWorkflowProducedTargetScanOptionsUseRefGroupsForFileTargets(t *testing.T) {
	opts := workflowProducedTargetScanOptions(WorkflowProducedTarget{
		EngineID: 26,
		Type:     "file",
		Path:     []string{"supermap", "result.udbx"},
		Locator:  "addp://engine/26/path/supermap/result.udbx?type=file",
	})

	if opts.EngineID != 26 || opts.ScanDepth != "deep" || !opts.Force {
		t.Fatalf("scan options base fields = %#v", opts)
	}
	if len(opts.Targets) != 0 {
		t.Fatalf("file target should not use locator targets: %#v", opts.Targets)
	}
	if len(opts.RefGroups) != 1 || opts.RefGroups[0].Primary != "supermap/result.udbx" {
		t.Fatalf("ref_groups = %#v, want primary supermap/result.udbx", opts.RefGroups)
	}
}

func TestWorkflowExecutionOutputsAreAddressedByTaskID(t *testing.T) {
	outputs := workflowExecutionOutputs([]WorkflowProducedTarget{
		{TaskID: "save_3", Type: "table", Locator: "addp://engine/7/path/public/roads_buffered?type=table", WriteMode: "replace"},
	})
	taskOutput, ok := outputs["save_3"].(map[string]interface{})
	if !ok {
		t.Fatalf("outputs = %#v, want save_3 object", outputs)
	}
	resource, ok := taskOutput["resource"].(map[string]interface{})
	if !ok || resource["type"] != "table" || resource["locator"] == "" || resource["write_mode"] != "replace" {
		t.Fatalf("resource output = %#v", taskOutput["resource"])
	}
}

func TestWorkflowExecutionOutputsCarryOfflineModel3DPreviewPolicy(t *testing.T) {
	outputs := workflowExecutionOutputs([]WorkflowProducedTarget{{
		TaskID: "viewer", Type: "file", Locator: "addp://engine/7/path/public/scene.html?type=file",
		PreviewPolicy: commonformat.OfflineModel3DPreviewPolicy,
	}})
	resource := outputs["viewer"].(map[string]interface{})["resource"].(map[string]interface{})
	if resource["preview_policy"] != commonformat.OfflineModel3DPreviewPolicy {
		t.Fatalf("resource output = %#v", resource)
	}
}

func TestWorkflowFinalResultForExecutionKeepsSmallStructuredResult(t *testing.T) {
	result, ok := workflowFinalResultForExecution(`[{"area":42}]`)
	if !ok {
		t.Fatal("workflowFinalResultForExecution() ok = false, want true")
	}
	rows, ok := result.([]interface{})
	if !ok || len(rows) != 1 || rows[0].(map[string]interface{})["area"] != float64(42) {
		t.Fatalf("result = %#v, want one row with area 42", result)
	}
}

func TestWorkflowFinalResultForExecutionSkipsLargeResult(t *testing.T) {
	result, ok := workflowFinalResultForExecution(strings.Repeat("x", workflowExecutionResultPreviewLimitBytes+1))
	if ok || result != nil {
		t.Fatalf("workflowFinalResultForExecution() = (%#v, %v), want (nil, false)", result, ok)
	}
}

func TestWorkflowProducedTargetCarriesCanonicalWriteMode(t *testing.T) {
	params := map[string]interface{}{
		"target_parent_locator": "addp://engine/7/path/public?type=schema",
		"target_name":           "roads_buffered",
		"mode":                  "overwrite",
	}
	targets, err := deriveWorkflowResourceParams(params, workflowPythonSaveAdapterSpec())
	if err != nil {
		t.Fatalf("deriveWorkflowResourceParams() error = %v", err)
	}
	if len(targets) != 1 || targets[0].WriteMode != "replace" {
		t.Fatalf("targets = %#v, want replace write mode", targets)
	}
}

func TestNotifyExecutionLineageFailureDoesNotMutateSuccessfulExecution(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatalf("ensure SQLite execution store: %v", err)
	}
	executionID := uuid.New().String()
	if err := db.Exec(`INSERT INTO common.task_executions
		(tenant_id, execution_id, module, task_type, source, status, progress, trigger_type, metadata, created_at, updated_at)
		VALUES (7, ?, 'develop', 'workflow', 'develop', 'success', 100, 'manual', '{"lineage_facts":{}}', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, executionID).Error; err != nil {
		t.Fatalf("insert execution: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"temporary failure"}`, http.StatusServiceUnavailable)
	}))
	defer server.Close()
	executor := &DevExecutor{
		taskExecutionRepo: commonExecution.NewTaskExecutionRepository(db),
		metaClient:        commonClient.NewMetaClient(server.URL, staticServiceTokenSource("addp_at_develop")),
	}

	executor.notifyExecutionLineage(context.Background(), 7, executionID)

	execution, err := executor.taskExecutionRepo.GetByExecutionID(context.Background(), executionID, 7)
	if err != nil {
		t.Fatalf("load execution: %v", err)
	}
	if execution.Status != commonExecution.ExecutionStatusSuccess {
		t.Fatalf("execution status = %q, want success", execution.Status)
	}
}

func TestWorkflowProducedTargetScanOptionsUseTargetsForTableTargets(t *testing.T) {
	locator := "addp://engine/8/path/public/result?type=table"
	opts := workflowProducedTargetScanOptions(WorkflowProducedTarget{
		EngineID: 8,
		Type:     "table",
		Path:     []string{"public", "result"},
		Locator:  locator,
	})

	if !reflect.DeepEqual(opts.Targets, []string{locator}) {
		t.Fatalf("targets = %#v, want locator target", opts.Targets)
	}
	if len(opts.RefGroups) != 0 {
		t.Fatalf("table target should not use ref_groups: %#v", opts.RefGroups)
	}
}

func TestQueryResultAppliesPreviewLimitAndTruncation(t *testing.T) {
	executor := &DevExecutor{}
	result, rowsAffected, err := executor.queryResult(
		2,
		[]string{"id"},
		nil,
		[]map[string]interface{}{{"id": 1}, {"id": 2}, {"id": 3}},
		3,
		SQLExecutionEffectRead,
		"table",
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	if rowsAffected != nil {
		t.Fatalf("rowsAffected = %v", rowsAffected)
	}
	if result["rows_count"] != 2 || result["result_limit"] != 2 || result["truncated"] != true {
		t.Fatalf("result limit metadata = %#v", result)
	}
	if _, exists := result["rows_affected"]; exists {
		t.Fatalf("read preview must not expose rows_affected: %#v", result)
	}
	summary, ok := result["summary"].(map[string]interface{})
	if !ok {
		t.Fatalf("summary = %#v", result["summary"])
	}
	rows, ok := summary["preview_rows"].([]map[string]interface{})
	if !ok || len(rows) != 2 {
		t.Fatalf("preview_rows = %#v", summary["preview_rows"])
	}
}

func TestQueryResultPreservesRowsAffectedForWrite(t *testing.T) {
	executor := &DevExecutor{}
	result, rowsAffected, err := executor.queryResult(
		2,
		nil,
		nil,
		nil,
		7,
		SQLExecutionEffectWrite,
		"table",
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	if rowsAffected == nil || *rowsAffected != 7 {
		t.Fatalf("rowsAffected = %v", rowsAffected)
	}
	if result["rows_affected"] != int64(7) {
		t.Fatalf("write result rows_affected = %#v", result["rows_affected"])
	}
}

func TestGraphResultCapabilityAndPreviewLimit(t *testing.T) {
	capabilitiesJSON, err := plugin.MarshalEngineCapabilities(plugin.NewGraphCapabilities("neo4j"))
	if err != nil {
		t.Fatal(err)
	}
	capabilities := commonModels.JSONString(capabilitiesJSON)
	engine := &commonModels.Engine{Capabilities: &capabilities}
	if !engineSupportsQueryResultKind(engine, "graph") {
		t.Fatal("graph capability was not detected")
	}

	graph, truncated := truncateGraphData(&plugin.GraphData{
		Nodes: []plugin.GraphNode{
			{ElementId: "1"}, {ElementId: "2"}, {ElementId: "3"},
		},
		Relationships: []plugin.GraphRelationship{
			{ElementId: "r1", StartNodeId: "1", EndNodeId: "2"},
			{ElementId: "r2", StartNodeId: "2", EndNodeId: "3"},
		},
	}, 2)
	if !truncated || len(graph.Nodes) != 2 || len(graph.Relationships) != 1 {
		t.Fatalf("graph = %#v, truncated = %v", graph, truncated)
	}
}

func TestExecutionStatusForQueryTimeout(t *testing.T) {
	if got := executionStatusForError("查询执行失败: context deadline exceeded"); got != commonExecution.ExecutionStatusTimeout {
		t.Fatalf("status = %q, want timeout", got)
	}
	if got := executionStatusForError("查询执行失败: connection refused"); got != commonExecution.ExecutionStatusFailed {
		t.Fatalf("status = %q, want failed", got)
	}
}

func TestProducedScanFreezesOutputsBeforeSubmittingParent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatal(err)
	}
	repo := commonExecution.NewTaskExecutionRepository(db)
	parent := &commonExecution.TaskExecution{TenantID: 7, ExecutionID: uuid.New().String(), Module: "develop", TaskType: "workflow", Status: "pending", Source: "develop", ExecutionBoundary: commonExecution.ExecutionBoundaryBounded, TriggerType: "manual", Metadata: commonModels.JSONMap{"preserved": true, "result": map[string]interface{}{"preserved_result": true}}}
	if err := repo.Create(context.Background(), parent); err != nil {
		t.Fatal(err)
	}
	claimed, lease, err := commonExecution.ClaimPending(t.Context(), db, commonExecution.PendingIdentity{ExecutionID: parent.ExecutionID, TenantID: 7, Module: "develop", TaskType: "workflow", Source: "develop"}, commonExecution.ClaimOptions{Module: "develop", TaskType: "workflow", WorkerID: "workflow-test", LeaseDuration: time.Minute}, nil)
	if err != nil || claimed == nil {
		t.Fatalf("claim workflow fixture: %v", err)
	}
	ctx := commonExecution.ContextWithLease(t.Context(), *lease)
	locator := "addp://engine/9/path/result/results/parquet-run?type=object"
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var request map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if request["parent_execution_id"] != parent.ExecutionID || request["source"] != commonExecution.ModuleDevelop || r.Header.Get("Authorization") != "Bearer test-scan-service" {
			t.Error("scan provenance or machine credentials missing")
		}
		stored, err := repo.GetByExecutionID(context.Background(), parent.ExecutionID, 7)
		if err != nil {
			t.Error(err)
			return
		}
		encoded, _ := json.Marshal(stored.Metadata)
		if !strings.Contains(string(encoded), locator) || stored.Metadata["preserved"] != true {
			t.Error("outputs not durable before scan submission")
		}
		result := stored.Metadata["result"].(map[string]interface{})
		targets, targetsExist := result["produced_targets"].([]interface{})
		if result["preserved_result"] != true || !targetsExist || len(targets) != 1 || targets[0].(map[string]interface{})["layout"] != "whole" ||
			!reflect.DeepEqual(request["targets"], []interface{}{"addp://engine/9/path/result/results/parquet-run?type=prefix"}) {
			t.Error("whole layout provenance must be durable before submitting the exact prefix scan")
		}
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"execution_id":"scan-child","status":"pending"}`))
	}))
	defer server.Close()
	executor := &DevExecutor{taskExecutionRepo: repo, metaClient: commonClient.NewMetaClient(server.URL, staticServiceTokenSource("test-scan-service"))}
	targets := []WorkflowProducedTarget{{TaskID: "save", EngineID: 9, Type: "object", Path: []string{"result", "results", "parquet-run"}, Locator: locator, Layout: "whole", WriteMode: "create"}}
	runs := executor.createWorkflowProducedTargetScanRuns(ctx, 7, parent.ExecutionID, targets)
	if calls != 1 || len(runs) != 1 || runs[0]["execution_id"] != "scan-child" {
		t.Fatalf("scan submissions: %d %#v", calls, runs)
	}
	if err := commonExecution.CompleteWithLease(ctx, db, *lease, commonExecution.ExecutionStatusSuccess, nil); err != nil {
		t.Fatal(err)
	}
	runs = executor.createWorkflowProducedTargetScanRuns(ctx, 7, parent.ExecutionID, targets)
	if calls != 1 || len(runs) != 1 || runs[0]["status"] != "failed" {
		t.Fatal("invalid provenance submitted a scan")
	}
	if err := db.Model(&commonExecution.TaskExecution{}).Where("execution_id = ?", parent.ExecutionID).Updates(map[string]interface{}{"status": "running", "completed_at": nil, "execution_time_ms": nil, "lease_owner": lease.Owner, "lease_token": lease.Token, "lease_expires_at": time.Now().UTC().Add(time.Minute)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TRIGGER common.reject_output_save BEFORE UPDATE OF metadata ON task_executions BEGIN SELECT RAISE(ABORT, 'output persistence fixture failure'); END`).Error; err != nil {
		t.Fatal(err)
	}
	runs = executor.createWorkflowProducedTargetScanRuns(ctx, 7, parent.ExecutionID, targets)
	if calls != 1 || len(runs) != 1 || runs[0]["error_code"] != "develop.workflow.scan_provenance_unavailable" {
		t.Fatal("failed output persistence submitted a scan")
	}
}

func TestWorkflowSubmissionFreezesRequestLanguageWithoutChangingTask(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS develop").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE develop.dev_tasks (
 version INTEGER NOT NULL DEFAULT 1, production_bindings TEXT, id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, name TEXT NOT NULL,
 display_name TEXT, dev_type TEXT NOT NULL, content JSON NOT NULL, execution_config JSON,
 editor_layout JSON, timeout INTEGER, description TEXT, tags TEXT, created_by INTEGER,
 updated_by INTEGER, created_at DATETIME, updated_at DATETIME, deleted_at DATETIME,
 status TEXT, last_execution_id TEXT, last_execution_status TEXT, last_run_at DATETIME
 )`).Error; err != nil {
		t.Fatal(err)
	}
	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/system/auth/execution-authorizations" || r.Header.Get("Authorization") != "Bearer addp_at_test" {
			t.Error("unexpected authorization call")
			http.Error(w, "denied", 403)
			return
		}
		var request commonClient.IssueExecutionAuthorizationRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		json.NewEncoder(w).Encode(commonClient.IssuedExecutionAuthorization{ID: "91", TenantID: "7", ExecutionID: request.ExecutionID, Audience: request.Audience, Accesses: request.Accesses, ExpiresAt: time.Now().Add(10 * time.Minute), ActorPrincipalID: "31", TenantMembershipID: "37", IssuedAuthorizationVersion: "5"})
	}))
	defer system.Close()
	taskRepo := repository.NewDevTaskRepository(db)
	executionRepo := commonExecution.NewTaskExecutionRepository(db)
	executor := &DevExecutor{devTaskRepo: taskRepo, taskExecutionRepo: executionRepo, operatorDiscovery: newWorkflowValidationTestService(t), sqlEngine: NewSQLEngineService(&config.Config{}, nil, commonClient.NewSystemExecutionAuthorizationClient(system.URL, system.Client()))}
	content := models.DevTaskContent{"workflow_definition": map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "buffer", "operator": "buffer", "depends_on": []interface{}{}, "params": map[string]interface{}{"distance": 1.0}}}}}
	config := models.DevTaskContent{"engine_id": float64(12)}
	task := &models.DevTask{TenantID: 7, Name: "language snapshot", DevType: "workflow", Status: "active", Timeout: 60, Content: content, ExecutionConfig: config}
	if err := taskRepo.Create(task); err != nil {
		t.Fatal(err)
	}
	for _, language := range []string{"zh-cn", "en"} {
		ctx, _ := commoni18n.WithLanguage(context.Background(), language)
		for _, saved := range []bool{false, true} {
			var id string
			if saved {
				id, err = executor.ExecuteWithParams(ctx, task.ID, nil, 7, 31, "addp_at_test")
			} else {
				id, err = executor.ExecuteContent(ctx, "workflow", content, config, nil, 7, 31, "addp_at_test", "manual", 60, "")
			}
			if err != nil {
				t.Fatal(err)
			}
			stored, err := executionRepo.GetByExecutionID(context.Background(), id, 7)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := commonExecution.DisplayLanguage(stored); err != nil || got != language {
				t.Fatalf("submission language %q, %v", got, err)
			}
		}
	}
	if _, exists := config[commonExecution.DisplayLanguageKey]; exists {
		t.Fatal("submission changed input config")
	}
	storedTask, err := taskRepo.FindByID(task.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := storedTask.ExecutionConfig[commonExecution.DisplayLanguageKey]; exists {
		t.Fatal("execution language persisted on task definition")
	}
	if err := validateDevTaskExecutionConfig("workflow", content, map[string]interface{}{"engine_id": 12, commonExecution.DisplayLanguageKey: "en"}); err == nil {
		t.Fatal("client supplied frozen language")
	}
}

func TestSemanticScanWaitsForOwnSuccessfulRun(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatal(err)
	}
	executor := DevExecutor{taskExecutionRepo: commonExecution.NewTaskExecutionRepository(db)}
	parent := &commonExecution.TaskExecution{ExecutionID: uuid.NewString(), TenantID: 7}
	scan := &commonExecution.TaskExecution{TenantID: 7, ExecutionID: uuid.NewString(), Module: "meta", TaskType: "scan", Source: "develop", ParentExecutionID: &parent.ExecutionID, Status: "pending", TriggerType: "manual", ExecutionConfig: commonModels.JSONMap{}}
	if err := db.Create(scan).Error; err != nil {
		t.Fatal(err)
	}
	runs := []map[string]any{{"status": "submitted", "execution_id": scan.ExecutionID}}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if executor.waitSemanticScan(ctx, parent, runs) != context.DeadlineExceeded {
		t.Fatal("did not wait for scan")
	}
	for _, status := range []string{"failed", "cancelled", "success"} {
		if err := db.Model(scan).Update("status", status).Error; err != nil {
			t.Fatal(err)
		}
		if err := executor.waitSemanticScan(t.Context(), parent, runs); (err == nil) != (status == "success") {
			t.Fatal(status, err)
		}
	}
	parent.ExecutionID = uuid.NewString()
	if executor.waitSemanticScan(t.Context(), parent, runs) == nil || executor.waitSemanticScan(t.Context(), parent, nil) == nil {
		t.Fatal("missing or unrelated scan accepted")
	}
}
