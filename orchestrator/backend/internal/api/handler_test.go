package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	commonauth "github.com/addp/common/authorization"
	commonClient "github.com/addp/common/client"
	commonAuth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	commonModels "github.com/addp/common/models"
	"github.com/addp/orchestrator/internal/models"
	"github.com/addp/orchestrator/internal/repository"
	"github.com/addp/orchestrator/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type apiServiceTokens string

func (token apiServiceTokens) Token(context.Context, uint) (string, error) {
	return string(token), nil
}

func (token apiServiceTokens) PlatformToken(context.Context) (string, error) {
	return string(token), nil
}

func TestCreateLocalizesExecutionSchemaValidationError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	owner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":1,
			"task_type":"scan",
			"execution_contract":{
				"input_schema":{"type":"object","properties":{"limit":{"type":"integer"}},"additionalProperties":false},
				"input_defaults":{},
				"input_ui_schema":{},
				"output_schema":{"type":"object","additionalProperties":false}
			}
		}`))
	}))
	defer owner.Close()
	provider := taskProviderForAPITest("meta", owner.URL)
	capabilities := commonModels.JSONString(`{
		"schema_version":"task.capabilities/v2",
		"task_capabilities":[{
			"type":"scan",
			"display_name":"scan",
			"description":"scan task",
			"definition_schema":{"type":"object"},
			"supports_schedule":false,
			"supports_cancel":false,
			"supports_inline_execution":false,
			"create_url":"/meta/scan",
			"edit_url":"/meta/scan?task_id=:id",
			"deprecated":false
		}]
	}`)
	provider.Capabilities = &capabilities
	system := newTaskProviderSystemServerWithProvider(t, provider)
	defer system.Close()

	handler := &OrchestrationHandler{
		taskProviderResolver: newTaskProviderResolverForAPITest(system),
	}
	tests := []struct {
		name     string
		language string
		want     string
	}{
		{name: "Chinese", language: "zh-CN", want: "第 1 个步骤的执行参数 parameters.limit 必须是整数"},
		{name: "English", language: "en-US", want: "Execution parameter parameters.limit for step 1 must be an integer"},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			router := gin.New()
			router.Use(commoni18n.I18nMiddleware())
			router.Use(testTenantAuthorizationContext(7, 9))
			router.POST("/orchestrations", handler.Create)

			body := `{"name":"invalid parameters","steps":[{"id":"scan","name":"Scan","provider":"meta","task_type":"scan","task_id":1,"parameters":{"limit":"100"},"depends_on":[],"timeout":300}]}`
			req := httptest.NewRequest(http.MethodPost, "/orchestrations", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept-Language", testCase.language)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d, body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			var response map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if response["error"] != testCase.want {
				t.Fatalf("error = %q, want %q", response["error"], testCase.want)
			}
		})
	}
}

func TestCreateLocalizesJSONAndStepDefinitionErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &OrchestrationHandler{}
	tests := []struct {
		name     string
		language string
		body     string
		want     string
	}{
		{
			name: "malformed JSON", language: "zh-CN", body: `{"name":`,
			want: "请求体不是有效的编排定义",
		},
		{
			name: "unknown top-level field", language: "en-US", body: `{"name":"x","steps":[],"legacy":true}`,
			want: "Request body is not a valid orchestration definition",
		},
		{
			name: "client tenant field", language: "zh-CN", body: `{"name":"x","steps":[],"tenant_id":999}`,
			want: "请求体不是有效的编排定义",
		},
		{
			name: "unsupported step field", language: "zh-CN",
			body: `{"name":"x","steps":[{"id":"scan","name":"Scan","provider":"meta","task_type":"scan","task_id":1,"parameters":{},"depends_on":[],"timeout":300,"legacy":true}]}`,
			want: "编排步骤不支持字段 legacy",
		},
		{
			name: "steps required", language: "en-US", body: `{"name":"x","steps":[]}`,
			want: "An orchestration must contain at least one step",
		},
		{
			name: "provider required", language: "zh-CN",
			body: `{"name":"x","steps":[{"id":"scan","name":"Scan","task_type":"scan","task_id":1,"parameters":{},"depends_on":[],"timeout":300}]}`,
			want: "第 1 个步骤缺少任务提供者",
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			status, message := executeCreateValidationRequest(t, handler, testCase.language, testCase.body)
			if status != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", status, http.StatusBadRequest)
			}
			if message != testCase.want {
				t.Fatalf("error = %q, want %q", message, testCase.want)
			}
		})
	}
}

func TestLocalizeReferenceAndScheduleValidationErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name     string
		language string
		err      error
		want     string
	}{
		{
			name: "reference cycle", language: "zh-CN",
			err:  &service.OrchestrationReferenceValidationError{Code: service.OrchestrationReferenceCycle, Path: []uint{7, 8, 7}},
			want: "编排引用形成循环：7 -> 8 -> 7",
		},
		{
			name: "reference not found", language: "en-US",
			err:  &service.OrchestrationReferenceValidationError{Code: service.OrchestrationReferenceNotFound, OrchestrationID: 99},
			want: "Referenced orchestration 99 does not exist",
		},
		{
			name: "invalid schedule", language: "zh-CN",
			err:  &service.ScheduleValidationError{Code: service.ScheduleExpressionInvalid, Expression: "not-a-cron"},
			want: "调度表达式 not-a-cron 无效",
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			router := gin.New()
			router.Use(commoni18n.I18nMiddleware())
			router.GET("/", func(c *gin.Context) {
				c.String(http.StatusOK, localizeOrchestrationValidationError(c, testCase.err))
			})
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Accept-Language", testCase.language)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Body.String() != testCase.want {
				t.Fatalf("message = %q, want %q", rec.Body.String(), testCase.want)
			}
		})
	}
}

func TestLocalizeOutputBindingValidationError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(commoni18n.I18nMiddleware())
	router.GET("/", func(c *gin.Context) {
		err := &service.StepTaskValidationError{
			Code:      service.StepTaskParametersInvalid,
			StepIndex: 1,
			Cause: &service.OutputBindingValidationError{
				Code:          service.OutputBindingUndeclared,
				ParameterPath: "load_1.source_resource.locator",
				StepID:        "produce",
				OutputPath:    "save_3.resource.locator",
			},
		}
		c.String(http.StatusOK, localizeOrchestrationValidationError(c, err))
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Language", "zh-CN")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	want := "第 2 个步骤的参数 load_1.source_resource.locator 引用了上游步骤 produce 未声明的输出 save_3.resource.locator"
	if rec.Body.String() != want {
		t.Fatalf("message = %q, want %q", rec.Body.String(), want)
	}
}

func executeCreateValidationRequest(t *testing.T, handler *OrchestrationHandler, language, body string) (int, string) {
	t.Helper()
	router := gin.New()
	router.Use(commoni18n.I18nMiddleware())
	router.Use(testTenantAuthorizationContext(7, 9))
	router.POST("/orchestrations", handler.Create)
	req := httptest.NewRequest(http.MethodPost, "/orchestrations", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Language", language)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	var response map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v, body=%s", err, rec.Body.String())
	}
	return rec.Code, response["error"]
}

func TestRequireTenantIDRejectsTenantlessIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(commoni18n.I18nMiddleware())
	router.Use(func(c *gin.Context) {
		setTestAuthorizationContext(c, 0, 1)
		c.Next()
	})
	router.GET("/", func(c *gin.Context) {
		if _, ok := requireTenantID(c); ok {
			c.Status(http.StatusNoContent)
		}
	})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Language", "en-US")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not bound to a tenant") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func versionTestDB(t *testing.T) *gorm.DB {
	gin.SetMode(gin.TestMode)
	dsn := "file:" + strings.ReplaceAll(t.Name(), "/", "_") + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS orchestrator").Error; err != nil {
		t.Fatalf("attach orchestrator schema: %v", err)
	}
	if err := db.Exec(`CREATE TABLE orchestrator.orchestrations (
 version INTEGER DEFAULT 1, base_revision INTEGER DEFAULT 0, release_number INTEGER DEFAULT 0, online BOOLEAN DEFAULT false, draft_enabled BOOLEAN DEFAULT false, draft_schedule TEXT, business_period TEXT, business_timezone TEXT,
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		name TEXT NOT NULL,
		description TEXT,
		steps JSON NOT NULL,
		editor_layout JSON NOT NULL DEFAULT '{}',
		enabled BOOLEAN,
		schedule TEXT,
		last_run_at DATETIME,
		next_run_at DATETIME,
		last_execution_id TEXT,
			last_execution_status TEXT,
			created_by INTEGER,
			authorization_ref TEXT,
			authorization_subject_id INTEGER,
			authorization_definition_hash TEXT,
			authorization_principal_id INTEGER,
			authorization_membership_id INTEGER,
			authorization_version INTEGER,
			authorized_at DATETIME,
			created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create orchestration table: %v", err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	return db
}
func TestOrchestrationHandlersHideCrossTenantResources(t *testing.T) {
	db := versionTestDB(t)
	repo := repository.NewOrchestrationRepository(db)
	orch := models.Orchestration{
		TenantID: 7,
		Name:     "tenant-seven",
		Steps:    models.Steps{{ID: "scan", Name: "Scan", Provider: "meta", TaskType: "scan", TaskID: 1}},
	}
	if err := repo.Create(&orch); err != nil {
		t.Fatalf("create orchestration: %v", err)
	}
	handler := &OrchestrationHandler{orchRepo: repo}

	crossGet := executeTenantHandlerRequest(t, handler.Get, 8, http.MethodGet, fmt.Sprintf("/orchestrations/%d", orch.ID))
	if crossGet.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant get status=%d body=%s", crossGet.Code, crossGet.Body.String())
	}
	crossDelete := executeTenantHandlerRequest(t, handler.Delete, 8, http.MethodDelete, fmt.Sprintf("/orchestrations/%d", orch.ID))
	if crossDelete.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant delete status=%d body=%s", crossDelete.Code, crossDelete.Body.String())
	}
	if _, err := repo.GetByIDAndTenant(orch.ID, 7); err != nil {
		t.Fatalf("orchestration was changed by cross-tenant request: %v", err)
	}
	ownerGet := executeTenantHandlerRequest(t, handler.Get, 7, http.MethodGet, fmt.Sprintf("/orchestrations/%d", orch.ID))
	if ownerGet.Code != http.StatusOK {
		t.Fatalf("owner get status=%d body=%s", ownerGet.Code, ownerGet.Body.String())
	}
}

func executeTenantHandlerRequest(t *testing.T, handler gin.HandlerFunc, tenantID uint, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	router := gin.New()
	router.Use(commoni18n.I18nMiddleware())
	router.Use(testTenantAuthorizationContext(tenantID, 9))
	router.Handle(method, "/orchestrations/:id", handler)
	req := httptest.NewRequest(method, path, nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func testTenantAuthorizationContext(tenantID, userID uint) gin.HandlerFunc {
	return func(c *gin.Context) {
		setTestAuthorizationContext(c, tenantID, userID)
		c.Next()
	}
}

func setTestAuthorizationContext(c *gin.Context, tenantID, userID uint) {
	now := time.Now().UTC()
	clientID := "addp-web"
	authContext := commonauth.AuthContext{
		SchemaVersion: commonauth.AuthContextSchemaVersion,
		Principal:     commonauth.AuthPrincipal{Type: "user", ID: fmt.Sprint(userID)},
		Authentication: commonauth.AuthenticationFacts{
			Methods: []string{"password"}, AssuranceLevel: "aal1", AuthenticatedAt: now,
		},
		Client: commonauth.ClientConstraints{
			ClientID: &clientID, Audiences: []string{"addp.api"}, ScopeMode: "unrestricted", Scopes: []string{},
		},
		Organization: commonauth.OrganizationContext{
			Departments: []commonauth.DepartmentMembership{}, ProjectGroups: []commonauth.ProjectGroupMembership{},
		},
		Authorization: commonauth.AuthorizationFacts{AuthorizationVersion: "1", RoleAssignments: []commonauth.RoleAssignment{}},
		Token: commonauth.TokenFacts{
			Type: "first_party_access_token", IssuedAt: now, ExpiresAt: now.Add(time.Hour),
		},
	}
	if tenantID == 0 {
		authContext.Context = commonauth.AuthSessionContext{Type: "platform"}
		authContext.Authentication = commonauth.AuthenticationFacts{
			Methods: []string{"password", "totp"}, AssuranceLevel: "aal2", AuthenticatedAt: now,
		}
	} else {
		formattedTenantID := fmt.Sprint(tenantID)
		membershipID := "1"
		authContext.Context = commonauth.AuthSessionContext{
			Type: "tenant", TenantID: &formattedTenantID, TenantMembershipID: &membershipID,
		}
	}
	if err := commonAuth.SetAuthContextForGin(c, authContext); err != nil {
		panic(err)
	}
}

func TestStandardizeTaskListResponseRejectsTopLevelArray(t *testing.T) {
	handler := &OrchestrationHandler{}

	_, err := handler.standardizeTaskListResponse([]interface{}{
		map[string]interface{}{
			"id":   float64(1),
			"name": "Meta scan",
		},
	})
	if err == nil {
		t.Fatal("standardizeTaskListResponse error is nil, want top-level array rejected")
	}
}

func TestStandardizeTaskListResponseAcceptsStandardItemsShape(t *testing.T) {
	handler := &OrchestrationHandler{}

	result, err := handler.standardizeTaskListResponse(map[string]interface{}{
		"items": []interface{}{
			map[string]interface{}{
				"id":        float64(1),
				"name":      "Meta scan",
				"task_type": "scan",
			},
		},
		"total":     float64(1),
		"page":      float64(1),
		"page_size": float64(20),
	})
	if err != nil {
		t.Fatalf("standardizeTaskListResponse returned error: %v", err)
	}

	if result["total"] != 1 {
		t.Fatalf("total = %#v, want 1", result["total"])
	}
	if result["page"] != 1 {
		t.Fatalf("page = %#v, want 1", result["page"])
	}
	if result["page_size"] != 20 {
		t.Fatalf("page_size = %#v, want 20", result["page_size"])
	}
	items, ok := result["items"].([]interface{})
	if !ok || len(items) != 1 {
		t.Fatalf("items = %#v, want one item", result["items"])
	}
	item, ok := items[0].(map[string]interface{})
	if !ok {
		t.Fatalf("item = %#v, want object", items[0])
	}
	if item["display_name"] != "Meta scan" {
		t.Fatalf("display_name = %#v, want Meta scan", item["display_name"])
	}
}

func TestStandardizeTaskListResponseAcceptsEmptyStandardItemsShape(t *testing.T) {
	handler := &OrchestrationHandler{}

	result, err := handler.standardizeTaskListResponse(map[string]interface{}{
		"items":     []interface{}{},
		"total":     float64(0),
		"page":      float64(1),
		"page_size": float64(100),
	})
	if err != nil {
		t.Fatalf("standardizeTaskListResponse returned error: %v", err)
	}
	items, ok := result["items"].([]interface{})
	if !ok || len(items) != 0 {
		t.Fatalf("items = %#v, want empty array", result["items"])
	}
	if result["total"] != 0 || result["page"] != 1 || result["page_size"] != 100 {
		t.Fatalf("result = %#v, want empty standard pagination", result)
	}
}

func TestStandardizeTaskListResponseRejectsStatusDataWrapper(t *testing.T) {
	handler := &OrchestrationHandler{}

	_, err := handler.standardizeTaskListResponse(map[string]interface{}{
		"status": "success",
		"data": []interface{}{
			map[string]interface{}{
				"id":        float64(1),
				"name":      "Legacy scan",
				"task_type": "scan",
			},
		},
	})

	if err == nil {
		t.Fatal("standardizeTaskListResponse error is nil, want status/data wrapper rejected")
	}
	if !strings.Contains(err.Error(), "status") && !strings.Contains(err.Error(), "data") {
		t.Fatalf("error = %q, want status/data wrapper field rejection", err.Error())
	}
}

func TestStandardizeTaskListResponseRejectsLegacyTasksShape(t *testing.T) {
	handler := &OrchestrationHandler{}

	_, err := handler.standardizeTaskListResponse(map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":        float64(1),
				"name":      "Legacy query",
				"task_type": "query",
			},
		},
		"total":     float64(1),
		"page":      float64(1),
		"page_size": float64(20),
	})

	if err == nil {
		t.Fatal("standardizeTaskListResponse error is nil, want legacy tasks shape rejected")
	}
}

func TestStandardizeTaskListResponseRejectsMissingPaginationFields(t *testing.T) {
	handler := &OrchestrationHandler{}

	_, err := handler.standardizeTaskListResponse(map[string]interface{}{
		"items": []interface{}{},
		"total": float64(0),
		"page":  float64(1),
	})
	if err == nil {
		t.Fatal("standardizeTaskListResponse error is nil, want missing page_size rejected")
	}
	if !strings.Contains(err.Error(), "page_size") {
		t.Fatalf("error = %q, want page_size", err.Error())
	}
}

func TestStandardizeTaskListResponseRejectsNonArrayItems(t *testing.T) {
	handler := &OrchestrationHandler{}

	_, err := handler.standardizeTaskListResponse(map[string]interface{}{
		"items":     map[string]interface{}{},
		"total":     float64(0),
		"page":      float64(1),
		"page_size": float64(20),
	})
	if err == nil {
		t.Fatal("standardizeTaskListResponse error is nil, want non-array items rejected")
	}
	if !strings.Contains(err.Error(), "items must be an array") {
		t.Fatalf("error = %q, want items array", err.Error())
	}
}

func TestStandardizeTaskListResponseRejectsExtraFields(t *testing.T) {
	handler := &OrchestrationHandler{}

	_, err := handler.standardizeTaskListResponse(map[string]interface{}{
		"items":       []interface{}{},
		"total":       float64(0),
		"page":        float64(1),
		"page_size":   float64(20),
		"total_pages": float64(0),
	})
	if err == nil {
		t.Fatal("standardizeTaskListResponse error is nil, want extra field rejected")
	}
	if !strings.Contains(err.Error(), "total_pages") {
		t.Fatalf("error = %q, want total_pages", err.Error())
	}
}

func TestListProviderOrchestrationTasksRejectsUnsupportedTaskType(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := &OrchestrationHandler{}
	router := gin.New()
	router.GET("/tasks", handler.ListProviderOrchestrationTasks)

	req := httptest.NewRequest(http.MethodGet, "/tasks?task_type=query", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestListModuleTasksRejectsUndeclaredTaskTypeBeforeOwnerCall(t *testing.T) {
	gin.SetMode(gin.TestMode)
	called := false
	owner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer owner.Close()
	system := newTaskProviderSystemServer(t, "meta", owner.URL)
	defer system.Close()

	handler := &OrchestrationHandler{
		taskProviderResolver: newTaskProviderResolverForAPITest(system),
		httpClient:           owner.Client(),
	}
	router := gin.New()
	router.Use(testTenantAuthorizationContext(7, 9))
	router.GET("/tasks", handler.ListModuleTasks)

	req := httptest.NewRequest(http.MethodGet, "/tasks?module_name=meta&task_type=query", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if called {
		t.Fatal("owner task list endpoint was called for undeclared task_type")
	}
	if !strings.Contains(rec.Body.String(), "not declared") {
		t.Fatalf("body = %s, want not declared error", rec.Body.String())
	}
}

func TestListModuleTasksReturnsServiceUnavailableForOfflineProvider(t *testing.T) {
	gin.SetMode(gin.TestMode)
	provider := taskProviderForAPITest("meta", "")
	provider.Available = false
	system := newTaskProviderSystemServerWithProvider(t, provider)
	defer system.Close()

	handler := &OrchestrationHandler{
		taskProviderResolver: newTaskProviderResolverForAPITest(system),
	}
	router := gin.New()
	router.Use(testTenantAuthorizationContext(7, 9))
	router.GET("/tasks", handler.ListModuleTasks)

	req := httptest.NewRequest(http.MethodGet, "/tasks?module_name=meta&task_type=scan", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d, body=%s", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"error_code":"task_provider_unavailable"`) ||
		!strings.Contains(rec.Body.String(), `"error_type":"transient"`) {
		t.Fatalf("body = %s, want stable transient error", rec.Body.String())
	}
}

func TestListModuleTasksRefreshesOnlyCurrentTenant(t *testing.T) {
	var issued, reads atomic.Int32
	owner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/system/oauth/token" && r.Method == "POST" {
			if r.PostFormValue("tenant_id") != "7" {
				t.Error("wrong token tenant")
			}
			fmt.Fprintf(w, `{"access_token":"addp_at_7_%d","token_type":"Bearer","expires_in":300}`, issued.Add(1))
			return
		}
		n := reads.Add(1)
		if r.Method != "GET" || r.URL.RequestURI() != "/api/v1/meta/task-provider/tasks?page=2&page_size=100&task_type=scan" || r.Header.Get("Authorization") != fmt.Sprintf("Bearer addp_at_7_%d", n) {
			t.Error("changed list request or tenant credential")
		}
		if n == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"items":[],"total":0,"page":2,"page_size":100}`)
	}))
	defer owner.Close()
	system := newTaskProviderSystemServer(t, "meta", owner.URL)
	defer system.Close()
	source, err := commonClient.NewOAuthServiceTokenSource(owner.URL, "addp-orchestrator", strings.Repeat("x", 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := &OrchestrationHandler{taskProviderResolver: newTaskProviderResolverForAPITest(system), httpClient: owner.Client(), serviceTokens: source}
	router := gin.New()
	router.Use(testTenantAuthorizationContext(7, 9))
	router.GET("/tasks", handler.ListModuleTasks)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tasks?module_name=meta&task_type=scan&page=2&tenant_id=999", nil))
	if rec.Code != http.StatusOK || issued.Load() != 2 || reads.Load() != 2 {
		t.Fatalf("status=%d issues=%d reads=%d", rec.Code, issued.Load(), reads.Load())
	}
}

func TestListModuleTasksReturnsBadGatewayForOwnerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	owner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/meta/task-provider/tasks" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.URL.Query().Has("tenant_id") {
			t.Fatalf("client tenant_id was forwarded: %s", r.URL.RawQuery)
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"unsupported task_type"}`))
	}))
	defer owner.Close()
	system := newTaskProviderSystemServer(t, "meta", owner.URL)
	defer system.Close()

	handler := &OrchestrationHandler{
		taskProviderResolver: newTaskProviderResolverForAPITest(system),
		httpClient:           owner.Client(),
		serviceTokens:        apiServiceTokens("addp_at_orchestrator"),
	}
	router := gin.New()
	router.Use(testTenantAuthorizationContext(7, 9))
	router.GET("/tasks", handler.ListModuleTasks)

	req := httptest.NewRequest(http.MethodGet, "/tasks?module_name=meta&task_type=scan&tenant_id=999", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d, body=%s", rec.Code, http.StatusBadGateway, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"status_code":400`) {
		t.Fatalf("body = %s, want upstream status_code 400", rec.Body.String())
	}
}

func TestListModuleTasksReturnsBadGatewayForNonStandardOwnerResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	owner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[],"total":0}`))
	}))
	defer owner.Close()
	system := newTaskProviderSystemServer(t, "meta", owner.URL)
	defer system.Close()

	handler := &OrchestrationHandler{
		taskProviderResolver: newTaskProviderResolverForAPITest(system),
		httpClient:           owner.Client(),
		serviceTokens:        apiServiceTokens("addp_at_orchestrator"),
	}
	router := gin.New()
	router.Use(testTenantAuthorizationContext(7, 9))
	router.GET("/tasks", handler.ListModuleTasks)

	req := httptest.NewRequest(http.MethodGet, "/tasks?module_name=meta&task_type=scan", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d, body=%s", rec.Code, http.StatusBadGateway, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "data") {
		t.Fatalf("body = %s, want non-standard data field error", rec.Body.String())
	}
}

func TestExecuteProviderOrchestrationTaskRejectsUnknownFields(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := &OrchestrationHandler{}
	router := gin.New()
	router.POST("/tasks/:task_type/:id/execute", handler.ExecuteProviderOrchestrationTask)

	req := httptest.NewRequest(http.MethodPost, "/tasks/orchestration/1/execute", strings.NewReader(`{"legacy":true}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "unknown field") {
		t.Fatalf("body = %s, want unknown field error", rec.Body.String())
	}
}

func newTaskProviderSystemServer(t *testing.T, moduleName, ownerBaseURL string) *httptest.Server {
	t.Helper()

	provider := taskProviderForAPITest(moduleName, ownerBaseURL)
	return newTaskProviderSystemServerWithProvider(t, provider)
}

func newTaskProviderSystemServerWithProvider(t *testing.T, provider *commonModels.TaskProvider) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expectedPath := fmt.Sprintf("/api/v1/system/runtime/task-providers/%s", provider.ModuleName)
		if r.URL.Path != expectedPath {
			t.Fatalf("unexpected system path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer addp_at_orchestrator" ||
			r.Header.Get("X-Internal-API-Key") != "" || r.Header.Get("X-Tenant-ID") != "" {
			t.Fatalf("invalid System service authentication headers: %#v", r.Header)
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(provider); err != nil {
			t.Fatal(err)
		}
	}))
}

func newTaskProviderResolverForAPITest(system *httptest.Server) *service.TaskProviderResolver {
	systemClient := commonClient.NewSystemServiceClient(system.URL, apiServiceTokens("addp_at_orchestrator"), system.Client())
	return service.NewTaskProviderResolver(systemClient)
}

func taskProviderForAPITest(moduleName, baseURL string) *commonModels.TaskProvider {
	capabilities := commonModels.JSONString(`{
		"schema_version":"task.capabilities/v2",
		"task_capabilities":[{
			"type":"scan",
			"display_name":"scan",
			"description":"scan task",
			"definition_schema":{"type":"object"},
			"supports_schedule":false,
			"supports_cancel":false,
			"supports_inline_execution":false,
			"create_url":"/meta/scan",
			"edit_url":"/meta/scan?task_id=:id",
			"deprecated":false
		}]
	}`)
	return &commonModels.TaskProvider{
		ModuleName: moduleName, Enabled: true, Available: true,
		Backends: []commonModels.TaskProviderBackend{{
			InstanceID: "backend-1", BaseURL: baseURL, LeaseExpiresAt: time.Now().Add(time.Hour),
		}},
		TaskProviderDeclaration: commonModels.TaskProviderDeclaration{
			TaskListEndpoint:    "/api/v1/meta/task-provider/tasks",
			TaskDetailEndpoint:  "/api/v1/meta/task-provider/tasks/{task_type}/{id}",
			TaskExecuteEndpoint: "/api/v1/meta/task-provider/tasks/{task_type}/{id}/execute",
			TaskStatusEndpoint:  "/api/v1/meta/task-provider/executions/{execution_id}",
			Capabilities:        &capabilities,
		},
	}
}
