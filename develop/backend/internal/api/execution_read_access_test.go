package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/authorization"
	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	commonAuth "github.com/addp/common/middleware/auth"
	commonModels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/protection"
	"github.com/addp/develop/backend/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type icebergHistoryGate struct {
	allowQueryProtectionGate
	expected plugin.EngineCatalogPath
	managed  bool
	active   bool
}

func (g *icebergHistoryGate) BeginCatalogPath(_ context.Context, tenant uint, provider plugin.EnginePlugin, path plugin.EngineCatalogPath) (func(), error) {
	if g.managed || tenant != 7 || provider.Type() != "iceberg_rest" || !reflect.DeepEqual(path, g.expected) {
		return nil, protection.ErrRequired
	}
	g.active = true
	return func() { g.active = false }, nil
}

func TestIcebergExecutionHistoryRechecksDelivery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatal(err)
	}
	repo := commonExecution.NewTaskExecutionRepository(db)
	actor, member, version, by := int64(9), int64(1), int64(1), 9
	target := plugin.EngineCatalogPath{Version: plugin.EngineCatalogPathVersion, EngineID: 11, Segments: []plugin.EngineCatalogSegment{
		{Term: "server", Kind: "server"}, {Term: "namespace", Kind: "namespace", Name: "a.b"},
		{Term: "namespace", Kind: "namespace", Name: "north"}, {Term: "table", Kind: "table", Name: "contacts"},
	}}
	const tableUUID = "398c7d20-a189-4af0-b8d7-bc715c5b6b07"
	for _, audience := range []string{"duckdb", "spark", "malformed", "projected", "selected", "filtered", "and", "legacy"} {
		filtered := audience == "filtered" || audience == "and" || audience == "legacy"
		query := `SELECT * FROM "lake"."a.b"."north"."contacts"`
		if audience == "spark" {
			query = strings.ReplaceAll(query, `"`, "`")
		}
		binding := models.FederatedQueryBinding{SchemaVersion: "addp.federated_query_binding/v1", SelectedEngineID: 9, RuntimeEngineID: 9, Audience: audience, SourceEngineIDs: []uint{11},
			Iceberg: &models.IcebergQueryTable{Target: target, TableUUID: tableUUID, EngineVersion: 6, Alias: "lake"}}
		if audience == "projected" || audience == "selected" || filtered {
			binding.Iceberg.ExplicitProjection = audience != "projected"
			// #633 persisted the chosen fields but no explicit projection flag.
			binding.Audience = "duckdb"
			query = strings.Replace(query, "*", `"id"`, 1)
			binding.Iceberg.Fields = []datatype.IcebergReadField{{TableUUID: tableUUID, FieldID: 1, Name: "id", Type: datatype.FieldTypeBigInt}}
		}
		if filtered {
			query += ` WHERE "hidden" IS NOT NULL`
			binding.Iceberg.Filter = &client.IcebergFilter{Groups: []client.IcebergFilterGroup{{Field: datatype.IcebergReadField{TableUUID: tableUUID, FieldID: 7, Name: "hidden", Type: datatype.FieldTypeString}, Terms: []client.IcebergTerm{{Op: "not_null"}}}}}
		}
		if audience == "and" {
			query = strings.Replace(query, " WHERE ", ` WHERE "id" IS NOT NULL AND `, 1)
			binding.Iceberg.Filter.Groups = []client.IcebergFilterGroup{
				{Field: binding.Iceberg.Fields[0], Terms: []client.IcebergTerm{{Op: "not_null"}}},
				binding.Iceberg.Filter.Groups[0],
			}
		}
		if audience == "malformed" {
			binding.Iceberg.TableUUID = ""
		}
		label := "phone"
		if audience == "selected" || filtered {
			label = "id"
		}
		item := &commonExecution.TaskExecution{ExecutionID: audience, TenantID: 7, Module: "develop", TaskType: "query", Source: "develop", Status: "success", Attempt: 1, TriggerType: "manual", TriggeredBy: &by,
			ActorPrincipalID: &actor, ActorTenantMembershipID: &member, IssuedAuthorizationVersion: &version,
			ExecutionConfig: commonModels.JSONMap{"engine_id": 9, "federated_query_binding": binding, "content": commonModels.JSONMap{"query": query}},
			Metadata:        commonModels.JSONMap{"result": map[string]any{"summary": map[string]any{"preview_rows": []map[string]any{{label: "private-row"}}}}}}
		if audience == "legacy" {
			data, err := json.Marshal(binding)
			if err != nil {
				t.Fatal(err)
			}
			var stored map[string]any
			if err := json.Unmarshal(data, &stored); err != nil {
				t.Fatal(err)
			}
			ice := stored["iceberg"].(map[string]any)
			ice["filter"] = ice["filter"].(map[string]any)["groups"].([]any)[0]
			item.ExecutionConfig["federated_query_binding"] = stored
		}
		if err := repo.Create(t.Context(), item); err != nil {
			t.Fatal(err)
		}
	}
	gate := &icebergHistoryGate{expected: target}
	fieldID, hiddenID := 1, 7
	currentUUID, engineVersion, grantStatus := tableUUID, 6, 200
	readChecks := 0
	user := authtest.NewTenantUserAuthContext("7", "9", []string{"develop.task.read", "develop.data_read.execute"})
	parent := uint(14)
	item := commonModels.MetaItem{ID: 17, EngineID: 11, TenantID: 7, NodeID: 15, ItemType: "table", Name: "contacts", FullName: "a.b/north/contacts"}
	owners := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := json.NewEncoder(w).Encode
		switch r.URL.Path {
		case "/api/v1/system/auth/context":
			write(user)
		case "/api/v1/system/runtime/engine-descriptors/11":
			write(commonModels.EngineRuntimeDescriptor{ID: 11, EngineType: "iceberg_rest", Name: "lake", Version: int64(engineVersion), LifecycleState: "active", ConnectionStatus: "online"})
		case "/api/v1/meta/items/by-catalog-path":
			if r.URL.Query().Get("catalog_path") != item.FullName {
				t.Error("lost namespace segments")
			}
			write(item)
		case "/api/v1/meta/items/17/ancestors":
			current := item
			current.Attributes = map[string]any{"type_info": map[string]any{"table": map[string]any{"native": map[string]any{"table_uuid": currentUUID}, "fields": datatype.FieldInfoPayload([]datatype.FieldInfo{{Name: "id", Type: datatype.FieldTypeBigInt, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: currentUUID, FieldID: fieldID}}, {Name: "hidden", Type: datatype.FieldTypeString, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: currentUUID, FieldID: hiddenID}}})}}}
			write(commonModels.MetaItemAncestors{Item: current, Ancestors: []commonModels.MetaNode{
				{ID: 14, TenantID: 7, EngineID: 11, Name: "a.b", FullName: "a.b", NodeType: "namespace"},
				{ID: 15, TenantID: 7, EngineID: 11, Name: "north", FullName: "a.b/north", ParentNodeID: &parent, NodeType: "namespace"},
			}})
		case "/api/v1/system/engine-access/read-checks/develop-workflow-result":
			var check struct{ Targets []plugin.EngineCatalogPath }
			if !gate.active || r.Header.Get("Authorization") != "Bearer addp_at_current" || json.NewDecoder(r.Body).Decode(&check) != nil || !reflect.DeepEqual(check.Targets, []plugin.EngineCatalogPath{target}) {
				t.Error("wrong User, source or gate")
			}
			readChecks++
			w.WriteHeader(grantStatus)
			write(map[string]any{"observed_at": time.Now()})
		default:
			t.Error("unexpected read or lease", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer owners.Close()
	tokens := staticDevelopServiceTokens("addp_at_service")
	sql := service.NewSQLEngineService(nil, client.NewSystemServiceClient(owners.URL, tokens, owners.Client()), nil)
	sql.SetProtectionGate(gate)
	handler := NewExecutionHandler(service.NewDevExecutor(nil, repo, nil, nil, client.NewMetaClient(owners.URL, tokens), sql, nil, nil), nil, nil)
	router := gin.New()
	router.Use(commonAuth.MustNewMiddleware(commonAuth.MiddlewareConfig{SystemURL: owners.URL}), commonAuth.MustNewContextGuard("tenant"), executionAuthContextMiddleware, commonAuth.MustNewPermissionGuard("develop.task.read"))
	router.GET("/executions", handler.ListExecutions)
	router.GET("/executions/:execution_id", handler.GetExecution)
	router.GET("/executions/:execution_id/result", handler.GetQueryResult)
	read := func(path string, status int, visible bool) {
		t.Helper()
		req := httptest.NewRequest("GET", "/executions"+path, nil)
		req.Header.Set("Authorization", "Bearer addp_at_current")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		body := w.Body.String()
		if w.Code != status || strings.Contains(body, "private-row") != visible || gate.active || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("path %s, want status %d visible %t, got %d %s", path, status, visible, w.Code, body)
		}
		if status == 200 && (!strings.Contains(body, `"status":"success"`) || !visible && strings.Contains(body, `"result":`)) {
			t.Fatalf("wrong audit projection %s", body)
		}
		if status == 403 && !strings.Contains(body, "data_protection_required") {
			t.Fatalf("wrong refusal %s", body)
		}
	}
	read("", 200, false)
	read("/malformed", 200, false)
	read("/malformed/result", 403, false)
	read("/projected", 200, false)
	read("/projected/result", 403, false)
	fieldID = 2
	read("/selected", 200, false)
	read("/selected/result", 403, false)
	fieldID = 1
	hiddenID = 8
	read("/filtered", 200, false)
	read("/filtered/result", 403, false)
	read("/and", 200, false)
	read("/and/result", 403, false)
	read("/legacy", 200, false)
	read("/legacy/result", 403, false)
	read("/selected/result", 200, true)
	hiddenID = 7
	for _, id := range []string{"/duckdb", "/spark", "/selected", "/filtered", "/and", "/legacy"} {
		before := readChecks
		read(id, 200, true)
		read(id+"/result", 200, true)
		if readChecks != before+2 {
			t.Fatal("reused a prior grant check")
		}
		deny := func() { t.Helper(); read(id, 200, false); read(id+"/result", 403, false) }
		gate.managed = true
		deny()
		gate.managed = false
		grantStatus = 403
		deny()
		grantStatus = 503
		deny()
		grantStatus = 200
		currentUUID = "5ce5d5a0-c8c9-45b0-b6dd-834db5c59e17"
		deny()
		currentUUID = tableUUID
		engineVersion++
		deny()
		engineVersion--
		read(id, 200, true)
	}
}

func TestProfessionalExecutionReadEnforcesCurrentActorAndPermissions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatal(err)
	}
	repo := commonExecution.NewTaskExecutionRepository(db)
	actor, membership, version, triggered := int64(9), int64(1), int64(1), 9
	sourceTask := "deleted-definition"
	traceID := strings.Repeat("a", 32)
	traceRef := &commonExecution.TraceReference{TraceID: traceID, SpanID: strings.Repeat("b", 16), ModuleName: "develop", Role: "backend", InstanceID: "private-trace-instance", StartedAt: time.Now().UTC()}
	rows := []commonExecution.TaskExecution{
		{ExecutionID: "mine", TaskType: "query"},
		{ExecutionID: "saved", TaskType: "workflow", SourceTaskID: &sourceTask},
		{ExecutionID: "notebook", TaskType: "script"},
		{ExecutionID: "other", TaskType: "query"},
		{ExecutionID: "cross-tenant", TaskType: "query"},
		{ExecutionID: "missing-origin", TaskType: "query"},
		{ExecutionID: "wrong-membership", TaskType: "query"},
		{ExecutionID: "other-module", TaskType: "query"},
	}
	for i := range rows {
		row := &rows[i]
		row.TenantID = 7
		row.Module = "develop"
		row.Source = "develop"
		row.Status = "success"
		row.TriggerType = "manual"
		row.TriggeredBy = &triggered
		row.ActorPrincipalID = &actor
		row.ActorTenantMembershipID = &membership
		row.IssuedAuthorizationVersion = &version
		row.ExecutionConfig = map[string]interface{}{"content": map[string]interface{}{"query": "SELECT own_private_snapshot"}}
		row.Metadata = map[string]interface{}{"result": map[string]interface{}{"rows": []string{"own-result"}}}
		if err := commonExecution.FreezeEnqueueTrace(row, traceRef); err != nil {
			t.Fatal(err)
		}
		row.Metadata, err = commonExecution.LatestTraceMetadata(row.Metadata, traceRef)
		if err != nil {
			t.Fatal(err)
		}
		switch row.ExecutionID {
		case "saved":
			row.ExecutionConfig["content"] = map[string]interface{}{"workflow_definition": map[string]interface{}{
				"tasks": []map[string]interface{}{{"id": "frozen-load", "operator": "load", "params": map[string]interface{}{"locator": "private-parameter"}}},
			}}
			row.Metadata["result"].(map[string]interface{})["logs"] = []interface{}{map[string]interface{}{"timestamp": "2026-11-17T08:00:00Z", "level": "INFO", "event": "workflow_started"}}
		case "notebook":
			row.Metadata["result"].(map[string]interface{})["logs"] = []string{"private-placeholder"}
		case "other":
			p, by := int64(10), 10
			row.ActorPrincipalID = &p
			row.TriggeredBy = &by
		case "cross-tenant":
			row.TenantID = 8
		case "missing-origin":
			row.ActorPrincipalID = nil
		case "wrong-membership":
			m := int64(2)
			row.ActorTenantMembershipID = &m
		case "other-module":
			row.Module = "transfer"
		}
		if err := repo.Create(t.Context(), row); err != nil {
			t.Fatal(err)
		}
	}
	all := []string{"develop.task.read", "develop.data_read.execute", "develop.notebook.read"}
	tokens := map[string]authorization.AuthContext{
		"all":       authtest.NewTenantUserAuthContext("7", "9", all),
		"read-only": authtest.NewTenantUserAuthContext("7", "9", []string{"develop.task.read"}),
		"data-only": authtest.NewTenantUserAuthContext("7", "9", []string{"develop.data_read.execute"}),
		"revoked":   authtest.NewTenantUserAuthContext("7", "9", all),
	}
	revoked := tokens["revoked"]
	revoked.Authorization.AuthorizationVersion = "2"
	tokens["revoked"] = revoked
	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		facts, ok := tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		if !ok {
			w.WriteHeader(401)
			return
		}
		_ = json.NewEncoder(w).Encode(facts)
	}))
	defer system.Close()
	executor := service.NewDevExecutor(nil, repo, nil, nil, nil, nil, nil, nil)
	handler := NewExecutionHandler(executor, nil, nil)
	router := gin.New()
	router.Use(commonAuth.MustNewMiddleware(commonAuth.MiddlewareConfig{SystemURL: system.URL}), commonAuth.MustNewContextGuard("tenant"), executionAuthContextMiddleware)
	group := router.Group("/executions", commonAuth.MustNewPermissionGuard("develop.task.read"))
	group.GET("", handler.ListExecutions)
	group.GET("/statistics", handler.GetExecutionStatistics)
	group.GET("/:execution_id", handler.GetExecution)
	group.GET("/:execution_id/result", handler.GetQueryResult)
	group.GET("/:execution_id/logs", handler.GetExecutionLogs)
	for _, test := range []struct {
		token, path string
		status      int
	}{
		{"all", "/executions/mine", 200}, {"all", "/executions/mine/result", 200},
		{"all", "/executions/other/result", 404}, {"all", "/executions/cross-tenant/result", 404}, {"all", "/executions/wrong-membership/result", 404},
		{"revoked", "/executions/mine/result", 404}, {"read-only", "/executions/mine/result", 404}, {"data-only", "/executions/mine/result", 403},
		{"all", "/executions/saved/result", 409}, {"all", "/executions/notebook/result", 403}, {"all", "/executions/saved", 200}, {"all", "/executions/notebook", 200},
		{"read-only", "/executions/saved", 404}, {"revoked", "/executions/saved", 404}, {"data-only", "/executions/saved", 403},
		{"all", "/executions/other", 404}, {"all", "/executions/cross-tenant", 404}, {"all", "/executions/missing-origin", 404}, {"all", "/executions/wrong-membership", 404}, {"all", "/executions/other-module", 404},
		{"all", "/executions/saved/logs", 200}, {"all", "/executions/mine/logs", 200}, {"all", "/executions/notebook/logs", 503}, {"read-only", "/executions/saved/logs", 404}, {"revoked", "/executions/saved/logs", 404}, {"all", "/executions/other/logs", 404}, {"read-only", "/executions/mine", 404}, {"data-only", "/executions/mine", 403}, {"revoked", "/executions/mine", 404},
		{"all", "/executions", 200}, {"all", "/executions/statistics", 200}, {"read-only", "/executions", 200}, {"revoked", "/executions/statistics", 200},
		{"all", "/executions?page_size=101", 400},
	} {
		t.Run(test.token+test.path, func(t *testing.T) {
			request := httptest.NewRequest("GET", test.path, nil)
			request.Header.Set("Authorization", "Bearer "+test.token)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if test.path == "/executions/saved" && test.status == 200 {
				var body struct {
					Process json.RawMessage `json:"workflow_process"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if got := string(body.Process); got != `{"nodes":[{"id":"frozen-load","operator":"load","status":"unknown"}],"definition_links":[]}` {
					t.Fatalf("unexpected frozen process: %s", got)
				}
				if response.Header().Get("Cache-Control") != "no-store" {
					t.Fatal("execution detail can be cached")
				}
			} else if strings.Contains(response.Body.String(), `"workflow_process"`) {
				t.Fatal("workflow process is visible outside authorized workflow detail")
			}
			if strings.HasSuffix(test.path, "/logs") && test.status == 200 {
				var body ExecutionLogsResponse
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if response.Header().Get("Cache-Control") != "no-store" {
					t.Fatal("logs can be cached")
				}
				if body.Logs == nil {
					t.Fatal("missing logs must be an empty array")
				}
				if test.path == "/executions/saved/logs" && (len(body.Logs) != 1 || body.Logs[0].Event != "workflow_started") {
					t.Fatal("persisted logs lost")
				}
				if test.path == "/executions/mine/logs" && len(body.Logs) != 0 {
					t.Fatal("historical logs fabricated")
				}
			}
			if strings.HasSuffix(test.path, "/logs") && strings.Contains(response.Body.String(), "private-placeholder") {
				t.Fatal("invalid log body leaked")
			}
			if strings.HasSuffix(test.path, "/result") && test.status == 200 && response.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("current query result permits HTTP caching")
			}
			if strings.Contains(response.Body.String(), "actor_principal_id") || strings.Contains(response.Body.String(), "execution_authorization_id") {
				t.Fatal("authorization facts leaked")
			}
			for _, private := range []string{"observability", "trace_id", "span_id", traceID, "private-trace-instance"} {
				if strings.Contains(response.Body.String(), private) {
					t.Fatal("private execution trace association leaked through professional response")
				}
			}
			if test.path == "/executions" || test.path == "/executions/statistics" {
				var body map[string]interface{}
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				field := "total"
				if test.path == "/executions/statistics" {
					field = "total_executions"
				}
				want := float64(3)
				if test.token != "all" {
					want = 0
				}
				if body[field] != want {
					t.Fatalf("%s=%v want%v", field, body[field], want)
				}
			}
			if test.path == "/executions/mine" && test.status == 200 && !strings.Contains(response.Body.String(), "own-result") {
				t.Fatal("own professional result lost")
			}
			if test.path == "/executions/mine" && test.status == 200 && !strings.Contains(response.Body.String(), "SELECT own_private_snapshot") {
				t.Fatal("private namespace filtering removed the owner's existing business configuration")
			}
		})
	}
	stored, err := repo.GetByExecutionID(t.Context(), "mine", 7)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := commonExecution.EnqueueTrace(stored)
	if err != nil || ref == nil || ref.TraceID != traceID {
		t.Fatal("professional projection changed the persisted private trace fact")
	}
}
