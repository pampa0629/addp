package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	commonauth "github.com/addp/common/authorization"
	engineplugin "github.com/addp/common/engine/plugin"
	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestServiceRuntimeEngineDescriptorsAreTenantScopedAndMasked(t *testing.T) {
	router := newEngineDescriptorServiceRuntimeRouter(t, serviceRuntimeDescriptorContext(t, "tenant", true))
	request := httptest.NewRequest(http.MethodGet, "/api/v1/system/runtime/engine-descriptors?page=1&page_size=10", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		Data  []models.EngineRuntimeDescriptor `json:"data"`
		Total int64                            `json:"total"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.Total != 2 || len(payload.Data) != 2 {
		t.Fatalf("descriptor count = %d/%d, want 2/2", payload.Total, len(payload.Data))
	}
	if payload.Data[0].RuntimeEndpoint == nil || payload.Data[0].RuntimeEndpoint.Host != "workflow.internal" {
		t.Fatalf("workflow runtime endpoint = %#v", payload.Data[0].RuntimeEndpoint)
	}
	if payload.Data[1].RuntimeEndpoint != nil {
		t.Fatalf("data engine exposed runtime endpoint: %#v", payload.Data[1].RuntimeEndpoint)
	}
	for _, forbidden := range []string{`"version"`, "connection_info", "secret-value", "tenant-8.internal", "other_database"} {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Fatalf("descriptor response leaked %q: %s", forbidden, response.Body.String())
		}
	}
	detail := httptest.NewRecorder()
	router.ServeHTTP(detail, httptest.NewRequest(http.MethodGet, "/api/v1/system/runtime/engine-descriptors/2", nil))
	var engine models.EngineRuntimeDescriptor
	if detail.Code != http.StatusOK || json.Unmarshal(detail.Body.Bytes(), &engine) != nil || engine.ID != 2 || engine.Version != 23 || engine.LifecycleState != models.EngineLifecycleActive || engine.ConnectionStatus != "offline" {
		t.Fatalf("single descriptor status=%d id=%d version=%d", detail.Code, engine.ID, engine.Version)
	}
	if strings.Contains(detail.Body.String(), "connection_info") || strings.Contains(detail.Body.String(), "secret-value") {
		t.Fatal("single descriptor exposed connection details")
	}
}

func TestServiceRuntimeEngineDescriptorsRequireTenantPermission(t *testing.T) {
	for _, testCase := range []struct {
		name        string
		contextType string
		permission  bool
	}{
		{name: "platform context", contextType: "platform", permission: true},
		{name: "missing permission", contextType: "tenant", permission: false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			router := newEngineDescriptorServiceRuntimeRouter(
				t,
				serviceRuntimeDescriptorContext(t, testCase.contextType, testCase.permission),
			)
			request := httptest.NewRequest(http.MethodGet, "/api/v1/system/runtime/engine-descriptors", nil)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403, body=%s", response.Code, response.Body.String())
			}
		})
	}
}

func TestRegisterIAMServiceRuntimeRoutesRejectsMissingAuthorizationHandlers(t *testing.T) {
	router := gin.New()
	api := router.Group("/api/v1/system")
	runtime := &IAMRuntime{
		Authentication:       func(c *gin.Context) { c.Next() },
		ServiceCredential:    func(c *gin.Context) { c.Next() },
		InternalAuditHandler: &IAMInternalAuditHandler{},
	}
	if err := RegisterIAMServiceRuntimeRoutes(
		api,
		runtime,
		NewModuleRegistryHandler(nil, []byte("test-key")),
		NewTaskProviderHandler(nil),
		&EngineHandler{},
	); err == nil {
		t.Fatal("RegisterIAMServiceRuntimeRoutes() accepted missing authorization handlers")
	}
}

func TestCatalogRecipientRuntimeRouteRequiresAllOrganizationPermissions(t *testing.T) {
	service := &fakeIAMCatalogReferenceService{candidateResults: []iam.CatalogReferenceCandidate{{SubjectType: iam.CatalogSubjectTypeProjectGroup, ID: 50, Name: "Delivery", Code: "delivery", Status: "active"}}, candidateTotal: 1}
	handler, err := NewIAMCatalogReferenceHandler(service)
	if err != nil {
		t.Fatal(err)
	}
	permissions := []string{"iam.department.read", "iam.project_group.read", "iam.tenant_membership.read"}
	for missing := -1; missing < len(permissions); missing++ {
		auth := testIAMServiceActorContext("tenant", "addp-catalog")
		keys := make([]string, 0, len(permissions))
		for i, permission := range permissions {
			if i != missing {
				keys = append(keys, permission)
			}
		}
		auth.Authorization.RoleAssignments = []commonauth.RoleAssignment{{AssignmentID: "901", RoleKey: "tenant.catalog_runtime", Scope: commonauth.AssignmentScope{Type: "tenant", TenantID: auth.Context.TenantID}, Permissions: keys, SourceType: "bootstrap", ValidFrom: auth.Token.IssuedAt}}
		router := newEngineDescriptorServiceRuntimeRouter(t, auth, handler)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/system/runtime/catalog-references/candidates?subject_type=project_group", nil))
		want := http.StatusForbidden
		if missing == -1 {
			want = http.StatusOK
		}
		if response.Code != want {
			t.Fatalf("missing permission %d: status=%d want=%d body=%s", missing, response.Code, want, response.Body.String())
		}
	}
}

func newEngineDescriptorServiceRuntimeRouter(t *testing.T, authContext commonauth.AuthContext, catalogHandlers ...*IAMCatalogReferenceHandler) *gin.Engine {
	t.Helper()
	router, _ := descriptorRouterWithDB(t, authContext, catalogHandlers...)
	return router
}

func descriptorRouterWithDB(t *testing.T, authContext commonauth.AuthContext, catalogHandlers ...*IAMCatalogReferenceHandler) (*gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	tenant3 := uint(3)
	tenant8 := uint(8)
	capabilities, err := engineplugin.MarshalEngineCapabilities(
		engineplugin.NewWorkflowCapabilities("geopython_workflow", engineplugin.WorkflowRuntimeAPIAddpV1),
	)
	if err != nil {
		t.Fatal(err)
	}
	deleted := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	restored := deleted.Add(time.Hour)
	capabilitiesJSON := models.JSONString(capabilities)
	for _, engine := range []models.Engine{
		{
			TenantID: &tenant3, Name: "Workflow", EngineType: "geopython_workflow",
			EngineOrigin: "extension", LifecycleState: models.EngineLifecycleActive,
			Capabilities: &capabilitiesJSON, ConnectionStatus: "online",
			ConnectionInfo: models.ConnectionInfo{
				"protocol": "http", "host": "workflow.internal", "port": 8099,
			},
		},
		{
			TenantID: &tenant3, Name: "PostgreSQL", EngineType: "postgresql", Version: 23, DeletedAt: &deleted, RestoredAt: &restored, ConnectionStatus: "offline",
			EngineOrigin: "general", LifecycleState: models.EngineLifecycleActive,
			ConnectionInfo: models.ConnectionInfo{
				"host": "database.internal", "port": 5432, "database": "business", "password": "secret-value",
			},
		},
		{
			TenantID: &tenant8, Name: "Other Tenant", EngineType: "postgresql", ConnectionStatus: "online",
			EngineOrigin: "general", LifecycleState: models.EngineLifecycleActive,
			ConnectionInfo: models.ConnectionInfo{
				"host": "tenant-8.internal", "port": 5432, "database": "other_database",
			},
		},
	} {
		engine := engine
		if err := db.Create(&engine).Error; err != nil {
			t.Fatal(err)
		}
	}

	runtime := &IAMRuntime{
		Authentication: func(c *gin.Context) {
			if err := sharedauth.SetAuthContextForGin(c, authContext); err != nil {
				panic(err)
			}
			c.Next()
		},
		ServiceCredential:               func(c *gin.Context) { c.Next() },
		InternalAuditHandler:            &IAMInternalAuditHandler{},
		ExecutionAuthorizationHandler:   &IAMExecutionAuthorizationHandler{},
		TaskAuthorizationSubjectHandler: &IAMTaskAuthorizationSubjectHandler{},
		CatalogReferenceHandler:         &IAMCatalogReferenceHandler{},
		PlatformTenantHandler:           &IAMPlatformTenantHandler{},
	}
	if len(catalogHandlers) > 0 {
		runtime.CatalogReferenceHandler = catalogHandlers[0]
	}
	router := gin.New()
	api := router.Group("/api/v1/system")
	engineHandler := NewEngineHandler(service.NewEngineService(repository.NewEngineRepository(db), nil, nil))
	if err := RegisterIAMServiceRuntimeRoutes(
		api,
		runtime,
		NewModuleRegistryHandler(nil, []byte("test-key")),
		NewTaskProviderHandler(nil),
		engineHandler,
	); err != nil {
		t.Fatal(err)
	}
	return router, db
}

func serviceRuntimeDescriptorContext(t *testing.T, contextType string, permission bool) commonauth.AuthContext {
	t.Helper()
	authContext := testIAMServiceActorContext(contextType, "addp-develop")
	if permission {
		scope := commonauth.AssignmentScope{Type: "platform"}
		if contextType == "tenant" {
			tenantID := "3"
			scope = commonauth.AssignmentScope{Type: "tenant", TenantID: &tenantID}
		}
		authContext.Authorization.RoleAssignments = []commonauth.RoleAssignment{{
			AssignmentID: "901",
			RoleKey:      "tenant.develop_runtime",
			Scope:        scope,
			Permissions:  []string{"system.engine_descriptor.read"},
			SourceType:   "bootstrap",
			ValidFrom:    authContext.Token.IssuedAt,
		}}
	}
	return authContext
}

func TestCDCSourceCheckReturnsOnlyIdentityMatch(t *testing.T) {
	const frozen = "6d8981df723972eba919b7f95fa7da90fce7157361641804a816bf2e6ebf95a0"
	const path = "/api/v1/system/runtime/engine-descriptors/"
	for _, tc := range []struct {
		name, clientID, id, db, fingerprint string
		permission                          bool
		status                              int
		body                                string
	}{
		{"frozen", "addp-transfer", "3", "other_database", frozen, true, 200, `{"matched":true}`},
		{"address changed", "addp-transfer", "3", "other_database", strings.Repeat("f", 64), true, 200, `{"matched":false}`},
		{"database changed", "addp-transfer", "3", "wrong", frozen, true, 200, `{"matched":false}`},
		{"offline", "addp-transfer", "2", "business", "d99c8ad5ca1f50140f4a763b4f362644969dd3ac4ef33df29ca2dbc51df02357", true, 200, `{"matched":false}`},
		{"foreign engine", "addp-transfer", "2", "other_database", frozen, true, 403, ""},
		{"other client", "addp-develop", "3", "other_database", frozen, true, 403, ""},
		{"no permission", "addp-transfer", "3", "other_database", frozen, false, 403, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auth := serviceRuntimeDescriptorContext(t, "tenant", tc.permission)
			auth.Client.ClientID = &tc.clientID
			if tc.name != "offline" {
				*auth.Context.TenantID = "8"
				if tc.permission {
					auth.Authorization.RoleAssignments[0].Scope.TenantID = auth.Context.TenantID
				}
			}
			router := newEngineDescriptorServiceRuntimeRouter(t, auth)
			response := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, path+tc.id+"/cdc-source-check", strings.NewReader(`{"provider":"postgresql","database":"`+tc.db+`","fingerprint":"`+tc.fingerprint+`"}`))
			router.ServeHTTP(response, req)
			if response.Code != tc.status || (tc.body != "" && response.Body.String() != tc.body) || strings.Contains(response.Body.String(), "private-") {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
		})
	}
}

func TestSemanticInferenceDiscovery(t *testing.T) {
	for _, route := range []struct{ path, other, permission string }{
		{"/api/v1/system/runtime/semantic-inference", "/api/v1/system/runtime/detection-inference", "inference.semantic_segment.execute"},
		{"/api/v1/system/runtime/detection-inference", "/api/v1/system/runtime/semantic-inference", "inference.oriented_detection.execute"},
		{"/api/v1/system/runtime/prompt-inference", "/api/v1/system/runtime/semantic-inference", "inference.prompt_segment.execute"},
	} {
		path := route.path
		for _, tc := range []struct {
			name, context, client string
			granted               bool
		}{
			{"wrong client", "tenant", "addp-develop", true},
			{"platform", "platform", "addp-ai-workflow", true},
			{"missing grant", "tenant", "addp-ai-workflow", false},
			{"tenant workflow", "tenant", "addp-ai-workflow", true},
		} {
			t.Run(route.permission+"/"+tc.name, func(t *testing.T) {
				auth := serviceRuntimeDescriptorContext(t, tc.context, tc.granted)
				auth.Client.ClientID = &tc.client
				if tc.granted {
					auth.Authorization.RoleAssignments[0].Permissions = []string{route.permission}
				}
				router, db := descriptorRouterWithDB(t, auth)
				get := func(uri string, want int) *httptest.ResponseRecorder {
					t.Helper()
					rec := httptest.NewRecorder()
					router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, uri, nil))
					if rec.Code != want {
						t.Fatalf("got %d want %d: %s", rec.Code, want, rec.Body.String())
					}
					return rec
				}
				if tc.name != "tenant workflow" {
					get(path, 403)
					return
				}
				get(route.other, 403)
				get("/api/v1/system/runtime/engine-descriptors", 403)
				get(path, 503)
				caps := models.JSONString(`{"schema_version":"engine.capabilities/v1","engine_type":"inference_runtime","engine_family":"inference","compute":{"inference":{"supported":true,"runtime_api":"addp.inference/v1","operations":["semantic_segment"]}}}`)
				seed := func(host, status string, tenant *uint) {
					t.Helper()
					e := models.Engine{Name: host, EngineType: "inference_runtime", IsBuiltin: true, TenantID: tenant, EngineOrigin: "extension", LifecycleState: "active", ConnectionStatus: status, Capabilities: &caps, ConnectionInfo: models.ConnectionInfo{"host": host, "port": 8191, "protocol": "http"}}
					if err := db.Create(&e).Error; err != nil {
						t.Fatal(err)
					}
				}
				tenant := uint(3)
				seed("offline.internal", "offline", nil)
				seed("tenant.internal", "online", &tenant)
				get(path, 503)
				seed("inference.internal", "online", nil)
				rec := get(path, 200)
				if rec.Header().Get("Cache-Control") != "no-store" || rec.Body.String() != `{"origin":"http://inference.internal:8191"}` {
					t.Fatal(rec.Body.String())
				}
				seed("duplicate.internal", "online", nil)
				get(path, 503)
			})
		}
	}
}
