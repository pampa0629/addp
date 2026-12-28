package api

import (
	"bytes"
	"context"
	"encoding/json"
	commonauth "github.com/addp/common/authorization"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	engineplugin "github.com/addp/common/engine/plugin"
	redisplugin "github.com/addp/common/engine/plugins/redis"
	"github.com/addp/common/engine/plugins/trino"
	sharedauth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestListEnginesRejectsInvalidLifecycleStates(t *testing.T) {
	router := newEngineListTestRouter(t)

	req := httptest.NewRequest(http.MethodGet, "/engines?lifecycle_states=invalid", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400, body=%s", rec.Code, rec.Body.String())
	}
	var response models.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if strings.TrimSpace(response.Error) == "" {
		t.Fatalf("response = %#v, want non-empty error", response)
	}
}

func TestListEngineTypesReturnsPluginDescriptors(t *testing.T) {
	ginn := gin.New()
	handler := NewEngineHandler(nil)
	ginn.GET("/engine-types", handler.ListEngineTypes)

	req := httptest.NewRequest(http.MethodGet, "/engine-types", nil)
	rec := httptest.NewRecorder()
	ginn.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
	var response []engineplugin.EngineTypeDescriptor
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	expected, err := engineplugin.ListEngineTypeDescriptors("general")
	if err != nil {
		t.Fatalf("list registered descriptors: %v", err)
	}
	if len(response) != len(expected) {
		t.Fatalf("descriptor count = %d, want registry count %d", len(response), len(expected))
	}
	foundOceanBase := false
	foundDameng := false
	for index := 1; index < len(response); index++ {
		if response[index-1].Type >= response[index].Type {
			t.Fatalf("descriptors are not sorted: %q then %q", response[index-1].Type, response[index].Type)
		}
	}
	for index, descriptor := range response {
		if descriptor.RegistrationGroup == "" || descriptor.RegistrationGroup != expected[index].RegistrationGroup {
			t.Fatalf("descriptor[%d].registration_group = %q, want plugin group %q", index, descriptor.RegistrationGroup, expected[index].RegistrationGroup)
		}
		if descriptor.Type != expected[index].Type {
			t.Fatalf("descriptor[%d].type = %q, want registered type %q", index, descriptor.Type, expected[index].Type)
		}
		if descriptor.Type == "oceanbase" {
			foundOceanBase = true
			if descriptor.ConnectionSpec.DefaultPortValue() != 2881 || descriptor.ConnectionSpec.SchemaVersion != engineplugin.ConnectionSpecSchemaVersion {
				t.Fatalf("OceanBase descriptor = %#v", descriptor)
			}
		}
		if descriptor.Type == "dameng" {
			foundDameng = true
			if descriptor.ConnectionSpec.DefaultPortValue() != 5236 || descriptor.Capabilities.EngineType != "dameng" {
				t.Fatalf("DM8 descriptor = %#v", descriptor)
			}
		}
	}
	if !foundOceanBase {
		t.Fatal("OceanBase descriptor is missing")
	}
	if !foundDameng {
		t.Fatal("DM8 descriptor is missing")
	}
	if response[0].ConnectionSpec.SchemaVersion != engineplugin.ConnectionSpecSchemaVersion {
		t.Fatalf("connection spec schema = %q", response[0].ConnectionSpec.SchemaVersion)
	}
}

func TestListEnginesAcceptsAllLifecycleStates(t *testing.T) {
	router := newEngineListTestRouter(t)

	req := httptest.NewRequest(http.MethodGet, "/engines?lifecycle_states=active,disabled,deleting", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
	var response []models.EngineResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(response) != 0 {
		t.Fatalf("response = %#v, want empty list", response)
	}
}

func TestListEnginesReturnsCompleteArray(t *testing.T) {
	tenantID := uint(3)
	engines := make([]models.Engine, 12)
	for i := range engines {
		engines[i] = models.Engine{
			TenantID:       &tenantID,
			Name:           "engine-" + strconv.Itoa(i+1),
			EngineType:     "postgresql",
			EngineOrigin:   "general",
			ConnectionInfo: models.ConnectionInfo{},
			LifecycleState: models.EngineLifecycleActive,
		}
	}
	router := newEngineListTestRouter(t, engines...)

	req := httptest.NewRequest(http.MethodGet, "/engines", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
	var response []models.EngineResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v, body=%s", err, rec.Body.String())
	}
	if len(response) != len(engines) {
		t.Fatalf("response = %#v, want all %d engines in one response", response, len(engines))
	}
}

func TestCatalogSelectorExcludesConnectionAndOtherTenants(t *testing.T) {
	tenantID := uint(3)
	otherTenantID := uint(2)
	capabilities := models.JSONString(`{"schema_version":"engine.capabilities/v1","storage":{"catalog":{"supported":true,"real_time":true},"catalog_model":{"path_version":"catalog.path/v1","root_term":"server"}}}`)
	workflowCapabilities := models.JSONString(`{"schema_version":"engine.capabilities/v1","compute":{"workflow":{"supported":true}}}`)
	router := newEngineListTestRouter(t,
		models.Engine{
			TenantID: &tenantID, Name: "visible", EngineType: "postgresql",
			EngineOrigin: "general", LifecycleState: models.EngineLifecycleActive,
			ConnectionStatus: models.EngineConnectionOnline,
			ConnectionInfo:   models.ConnectionInfo{"host": "private.example", "password": "secret"},
			Capabilities:     &capabilities,
		},
		models.Engine{
			TenantID: &otherTenantID, Name: "hidden", EngineType: "postgresql",
			EngineOrigin: "general", LifecycleState: models.EngineLifecycleActive,
			ConnectionInfo: models.ConnectionInfo{"password": "other-secret"},
		},
		models.Engine{
			Name: "workflow-only", EngineType: "spark_workflow", EngineOrigin: "extension",
			LifecycleState: models.EngineLifecycleActive, Capabilities: &workflowCapabilities,
		},
		models.Engine{
			TenantID: &tenantID, Name: "spark-resource", EngineType: "spark",
			EngineOrigin: "general", LifecycleState: models.EngineLifecycleActive,
			Capabilities: &capabilities,
		},
	)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/engine-catalog/engines", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var selectors []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &selectors); err != nil {
		t.Fatal(err)
	}
	if len(selectors) != 2 || selectors[0]["name"] != "visible" || selectors[1]["name"] != "spark-resource" {
		t.Fatalf("selectors = %#v, want only current tenant catalog-capable engines", selectors)
	}
	if declared, ok := selectors[0]["capabilities"].(map[string]any); !ok || declared["schema_version"] != "engine.capabilities/v1" {
		t.Fatalf("selector capabilities = %#v, want structured capability object", selectors[0]["capabilities"])
	}
	for _, forbidden := range []string{"connection_info", "tenant_id", "identity_key", "check_message", "created_by", "version"} {
		if _, exists := selectors[0][forbidden]; exists {
			t.Fatalf("selector exposes %s: %#v", forbidden, selectors[0])
		}
	}
}

func TestRedisCatalogRequestsExposeStructuralRoot(t *testing.T) {
	tenantID := uint(3)
	capabilities, err := json.Marshal((&redisplugin.RedisPlugin{}).Capabilities())
	if err != nil {
		t.Fatal(err)
	}
	declared := models.JSONString(capabilities)
	router := newEngineListTestRouter(t, models.Engine{
		TenantID: &tenantID, Name: "Business Redis", EngineType: "redis",
		EngineOrigin: "general", LifecycleState: models.EngineLifecycleActive,
		ConnectionStatus: models.EngineConnectionOnline, Capabilities: &declared,
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/engines/1/catalog/children", strings.NewReader(`{"path":{"version":"catalog.path/v1","segments":[]}}`))
	req.Header.Set("Content-Type", "application/json/")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Redis live catalog root: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var response models.EngineCatalogListChildrenResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Nodes) != 1 || response.Nodes[0].Kind != "server" {
		t.Fatalf("Redis catalog must expose one server root: %#v", response.Nodes)
	}
}

func TestCatalogRequestsRejectWorkflowRuntimeWithoutLiveCatalog(t *testing.T) {
	tenantID := uint(3)
	workflowCapabilities := models.JSONString(`{"schema_version":"engine.capabilities/v1","compute":{"workflow":{"supported":true}}}`)
	router := newEngineListTestRouter(t, models.Engine{
		TenantID: &tenantID, Name: "workflow-only", EngineType: "spark_workflow",
		EngineOrigin: "extension", LifecycleState: models.EngineLifecycleActive,
		ConnectionStatus: models.EngineConnectionOnline, Capabilities: &workflowCapabilities,
	})
	for _, path := range []string{"/engines/1/catalog/children", "/engines/1/catalog/facts"} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"path":{"segments":[]}}`))
			req.Header.Set("Content-Type", "application/json/")
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422, body=%s", rec.Code, rec.Body.String())
			}
			var response models.ErrorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response.ErrorCode != "engine_catalog_operation_unsupported" {
				t.Fatalf("error_code = %q", response.ErrorCode)
			}
		})
	}
}

func newEngineListTestRouter(t *testing.T, engines ...models.Engine) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	if len(engines) > 0 {
		if err := db.Create(&engines).Error; err != nil {
			t.Fatalf("seed engines: %v", err)
		}
	}

	handler := NewEngineHandler(service.NewEngineService(repository.NewEngineRepository(db), nil, nil))
	router := gin.New()
	router.Use(commoni18n.I18nMiddleware())
	router.Use(func(c *gin.Context) {
		if err := sharedauth.SetAuthContextForGin(c, testIAMActorContext("tenant")); err != nil {
			t.Fatal(err)
		}
		c.Next()
	})
	router.GET("/engines", handler.List)
	router.POST("/engines/:id/test", handler.TestConnection)
	router.GET("/engine-catalog/engines", handler.ListCatalogSelectors)
	router.POST("/engines/:id/catalog/children", handler.ListEngineCatalogChildren)
	router.POST("/engines/:id/catalog/facts", handler.DescribeEngineCatalogFacts)
	return router
}

func TestTestConnectionBeforeCreateProbesCustomWorkflowRuntime(t *testing.T) {
	gin.SetMode(gin.TestMode)

	engineType := "acme_geo_workflow"
	healthChecked := false
	operatorsListed := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			healthChecked = true
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "healthy", "service": "test-workflow", "version": "1.0.0"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/operators":
			operatorsListed = true
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"operators": []map[string]interface{}{
					{
						"id":              "raster_to_cog",
						"name":            "raster_to_cog",
						"display_name":    "TIFF to COG",
						"engine_type":     engineType,
						"type":            "raster",
						"category":        "Raster",
						"category_path":   []string{"Raster"},
						"description":     "Convert TIFF to COG",
						"execution_modes": []string{"direct"},
						"effects":         []string{"read", "write"},
						"parameters":      []map[string]interface{}{},
						"output_ports": []map[string]interface{}{
							{"name": "default", "type": "object", "is_default": true},
						},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	capabilities, err := engineplugin.MarshalEngineCapabilities(engineplugin.NewWorkflowCapabilities(engineType, engineplugin.WorkflowRuntimeAPIAddpV1))
	if err != nil {
		t.Fatalf("MarshalEngineCapabilities: %v", err)
	}
	body := map[string]interface{}{
		"engine_type":     engineType,
		"engine_origin":   "extension",
		"name":            "ACME Geo Workflow",
		"connection_info": systemTestWorkflowConnectionInfo(t, server.URL),
		"capabilities":    json.RawMessage(capabilities),
	}
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	router := gin.New()
	handler := NewEngineHandler(nil)
	router.POST("/engines/test-connection", handler.TestConnectionBeforeCreate)

	req := httptest.NewRequest(http.MethodPost, "/engines/test-connection", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json/")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
	var response map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response["success"] != true {
		t.Fatalf("response = %#v, want success=true", response)
	}
	probe, ok := response["probe"].(map[string]interface{})
	if !ok {
		t.Fatalf("probe = %#v, want object", response["probe"])
	}
	if probe["runtime_protocol"] != engineplugin.WorkflowRuntimeAPIAddpV1 || probe["operators_count"] != float64(1) {
		t.Fatalf("probe = %#v, want workflow protocol and operator count", probe)
	}
	if !healthChecked || !operatorsListed {
		t.Fatalf("healthChecked=%v operatorsListed=%v, want both true", healthChecked, operatorsListed)
	}
}

func TestProbeWorkflowRuntimeBeforeSaveRejectsMismatchedOperatorEngineType(t *testing.T) {
	engineType := "acme_geo_workflow"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "healthy", "service": "test-workflow", "version": "1.0.0"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/operators":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"operators": []map[string]interface{}{
					{
						"id":              "raster_to_cog",
						"name":            "raster_to_cog",
						"display_name":    "TIFF to COG",
						"engine_type":     "geopython_workflow",
						"type":            "raster",
						"category":        "Raster",
						"category_path":   []string{"Raster"},
						"description":     "Convert TIFF to COG",
						"execution_modes": []string{"direct"},
						"effects":         []string{"read", "write"},
						"parameters":      []map[string]interface{}{},
						"output_ports": []map[string]interface{}{
							{"name": "default", "type": "object", "is_default": true},
						},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	capabilities, err := engineplugin.MarshalEngineCapabilities(engineplugin.NewWorkflowCapabilities(engineType, engineplugin.WorkflowRuntimeAPIAddpV1))
	if err != nil {
		t.Fatalf("MarshalEngineCapabilities: %v", err)
	}
	capabilitiesJSON := models.JSONString(capabilities)
	handler := NewEngineHandler(nil)

	err = handler.probeWorkflowRuntimeBeforeSave(&models.EngineCreateRequest{
		EngineType:     engineType,
		EngineOrigin:   "extension",
		Name:           "ACME Geo Workflow",
		ConnectionInfo: models.ConnectionInfo(systemTestWorkflowConnectionInfo(t, server.URL)),
		Capabilities:   &capabilitiesJSON,
	})
	if err == nil {
		t.Fatal("probeWorkflowRuntimeBeforeSave() error = nil, want engine_type mismatch")
	}
	if !strings.Contains(err.Error(), "engine_type=geopython_workflow") || !strings.Contains(err.Error(), "runtime engine_type=acme_geo_workflow") {
		t.Fatalf("error = %v, want operator/runtime engine_type mismatch", err)
	}
}

func systemTestWorkflowConnectionInfo(t *testing.T, rawURL string) map[string]interface{} {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	host, portText, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatalf("split test server host: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse test server port: %v", err)
	}
	return map[string]interface{}{
		"protocol": parsed.Scheme,
		"host":     host,
		"port":     port,
	}
}

func TestManualWorkflowRegistrationAndConnectionRejectUnreadyRuntime(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// A superficially successful HTTP response must not bypass readiness.
		_, _ = w.Write([]byte(`{"status":"healthy","service":"test","version":"1","dependencies":{"pdal":{"required":true,"available":false}}}`))
	}))
	defer server.Close()
	const engineType = "unready_workflow"
	caps, err := engineplugin.MarshalEngineCapabilities(engineplugin.NewWorkflowCapabilities(engineType, engineplugin.WorkflowRuntimeAPIAddpV1))
	if err != nil {
		t.Fatal(err)
	}
	capabilities := models.JSONString(caps)
	connection := models.ConnectionInfo(systemTestWorkflowConnectionInfo(t, server.URL))
	handler := NewEngineHandler(nil)
	if err := handler.probeWorkflowRuntimeBeforeSave(&models.EngineCreateRequest{
		EngineType: engineType, EngineOrigin: "extension", Name: "Unready", ConnectionInfo: connection, Capabilities: &capabilities,
	}); err == nil {
		t.Fatal("manual creation accepted an unready runtime")
	}
	if _, err := handler.testEngineConnection(&models.Engine{
		EngineType: engineType, EngineOrigin: "extension", ConnectionInfo: connection, Capabilities: &capabilities,
	}); err == nil {
		t.Fatal("manual connection test accepted an unready runtime")
	}
}

func TestSparkMasterRegistrationUsesNativeStateAndLocalizedErrors(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	nativeCalls := 0
	state := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nativeCalls++
		if r.Method != "GET" || r.URL.Path != "/json/" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected native request")
		}
		_, _ = w.Write([]byte(`{"url":"spark://internal-master:7077","status":"ALIVE","aliveworkers":1,"workers":[{"id":"worker-a","state":"ALIVE"}]}`))
	}))
	defer state.Close()
	handler := NewEngineHandler(nil)
	router := gin.New()
	router.Use(commoni18n.I18nMiddleware())
	router.POST("/test", handler.TestConnectionBeforeCreate)
	connection := map[string]interface{}{"host": "127.0.0.1", "port": listener.Addr().(*net.TCPAddr).Port, "web_ui_url": state.URL}
	run := func(lang string) map[string]interface{} {
		payload, _ := json.Marshal(map[string]interface{}{"name": "Spark cluster", "engine_type": "spark", "engine_origin": "general", "connection_info": connection})
		req := httptest.NewRequest(http.MethodPost, "/test", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json/")
		req.Header.Set("Accept-Language", lang)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusOK {
			t.Fatalf("probe response: %d %s", recorder.Code, recorder.Body.String())
		}
		var response map[string]interface{}
		if json.Unmarshal(recorder.Body.Bytes(), &response) != nil {
			t.Fatal("invalid probe response")
		}
		return response
	}
	if result := run("zh-cn"); result["success"] != true {
		t.Fatalf("native probe failed: %#v", result)
	}
	if nativeCalls != 1 {
		t.Fatalf("native calls=%d", nativeCalls)
	}
	connection["password"] = "private-sentinel"
	for _, lang := range []string{"zh-cn", "en"} {
		result := run(lang)
		if result["success"] != false || result["error"] != commoni18n.ForLanguage(lang, "engine.spark.configuration") {
			t.Fatalf("unexpected localized response: %#v", result)
		}
		if strings.Contains(result["error"].(string), "private-sentinel") {
			t.Fatal("configuration leaked")
		}
	}
	if nativeCalls != 1 {
		t.Fatal("invalid legacy config reached native service")
	}
}

// Cleanup needs lifecycle facts after deleting has closed connection access.
// Exercise the real handlers rather than a mock that returns decrypted details
// for a Service Principal's deleting Engine.
func TestCleanupEngineLifecycleUsesMaskedDescriptorForServicePrincipal(t *testing.T) {
	for _, principal := range []string{"user", "service_principal"} {
		t.Run(principal, func(t *testing.T) {
			tenant, foreign := uint(3), uint(8)
			capabilities := models.JSONString(`{"schema_version":"engine.capabilities/v1","engine_type":"postgresql","engine_family":"relational","storage":{}}`)
			rows := []models.Engine{}
			for i, state := range []string{"active", "disabled", "deleting", "deleted"} {
				rows = append(rows, models.Engine{ID: uint(i + 1), TenantID: &tenant, Name: "owned", EngineType: "postgresql", LifecycleState: state, Capabilities: &capabilities, ConnectionInfo: models.ConnectionInfo{"password": "private-secret", "host": "private-host"}})
			}
			rows = append(rows, models.Engine{ID: 9, TenantID: &foreign, Name: "foreign", EngineType: "postgresql", LifecycleState: "deleting", Capabilities: &capabilities})
			db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			if err := db.AutoMigrate(&models.Engine{}); err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&rows).Error; err != nil {
				t.Fatal(err)
			}
			router := gin.New()
			router.Use(commoni18n.I18nMiddleware())
			router.Use(func(c *gin.Context) {
				actor := testIAMActorContext("tenant")
				if principal == "service_principal" {
					actor = testIAMServiceActorContext("tenant", "addp-manager")
				}
				if err := sharedauth.SetAuthContextForGin(c, actor); err != nil {
					t.Fatal(err)
				}
				c.Next()
			})
			handler := NewEngineHandler(service.NewEngineService(repository.NewEngineRepository(db), nil, nil))
			router.GET("/engines/:id", handler.GetByID)
			router.GET("/runtime/engine-descriptors/:id", handler.GetRuntimeDescriptor)
			for i, state := range []string{"active", "disabled", "deleting", "deleted"} {
				request := httptest.NewRequest(http.MethodGet, "/runtime/engine-descriptors/"+strconv.Itoa(i+1), nil)
				response := httptest.NewRecorder()
				router.ServeHTTP(response, request)
				if response.Code != 200 {
					t.Fatalf("%s descriptor status=%d", state, response.Code)
				}
				if strings.Contains(response.Body.String(), "private-") || strings.Contains(response.Body.String(), "connection_info") {
					t.Fatal("descriptor exposed connection data")
				}
				var descriptor models.EngineRuntimeDescriptor
				if err := json.Unmarshal(response.Body.Bytes(), &descriptor); err != nil || descriptor.ID != uint(i+1) || descriptor.LifecycleState != state {
					t.Fatal("descriptor identity/lifecycle differs")
				}
				if principal == "service_principal" && (state == "deleting" || state == "deleted") {
					blocked := httptest.NewRecorder()
					router.ServeHTTP(blocked, httptest.NewRequest(http.MethodGet, "/engines/"+strconv.Itoa(i+1), nil))
					if blocked.Code != 409 {
						t.Fatalf("%s connection detail status=%d", state, blocked.Code)
					}
				}
			}
			for path, status := range map[string]int{"/runtime/engine-descriptors/9": 403, "/runtime/engine-descriptors/99": 404} {
				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
				if response.Code != status {
					t.Fatalf("descriptor visibility status=%d, want %d", response.Code, status)
				}
			}
		})
	}
}

type successfulTrinoProbe struct{ trino.Plugin }

func (*successfulTrinoProbe) TestConnection(context.Context, engineplugin.ConnectionInfo) error {
	return nil
}

func TestSavedTrinoProbeRefreshesDeclarationButFormOverrideDoesNot(t *testing.T) {
	current, err := engineplugin.Get(trino.Type)
	if err != nil {
		t.Fatal(err)
	}
	engineplugin.Register(&successfulTrinoProbe{})
	t.Cleanup(func() { engineplugin.Register(current) })

	tenant := uint(3)
	old := current.Capabilities()
	old.Compute.Query.Federation.SourceEngineTypes = []string{"postgresql", "mysql"}
	raw, err := engineplugin.MarshalEngineCapabilities(old)
	if err != nil {
		t.Fatal(err)
	}
	caps := models.JSONString(raw)
	router := newEngineListTestRouter(t, models.Engine{
		TenantID: &tenant, Name: "Trino", EngineType: trino.Type, EngineOrigin: "general",
		LifecycleState: models.EngineLifecycleActive, ConnectionStatus: models.EngineConnectionOffline,
		ConnectionInfo: models.ConnectionInfo{"host": "trino.internal", "port": 8443, "protocol": "https"},
		Capabilities:   &caps,
	})
	for _, tc := range []struct {
		body    string
		version int64
		status  string
	}{
		{`{"connection_info":{"port":9443}}`, 1, models.EngineConnectionOffline},
		{`{}`, 2, models.EngineConnectionOnline},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/engines/1/test", strings.NewReader(tc.body)))
		var result models.EngineConnectionTestResponse
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &result) != nil || !result.Success {
			t.Fatalf("probe failed: %d %s", rec.Code, rec.Body)
		}
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/engines", nil))
		var engines []models.EngineResponse
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &engines) != nil || len(engines) != 1 {
			t.Fatalf("list failed: %d %s", rec.Code, rec.Body)
		}
		got := engines[0]
		if got.Version != tc.version || got.ConnectionVersion != 1 || got.ConnectionStatus != tc.status {
			t.Fatalf("after %s: version=%d connection=%d status=%s", tc.body, got.Version, got.ConnectionVersion, got.ConnectionStatus)
		}
	}
}

func TestDorisReplicaManagementScopes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	handler := NewEngineHandler(service.NewEngineService(repository.NewEngineRepository(db), []byte("addp-dev-encryption-key-2025!!!!"), nil))
	request := func(method, path, body string, perms ...string) *httptest.ResponseRecorder {
		t.Helper()
		projection := testIAMActorContext("tenant")
		projection.Authorization.RoleAssignments = []commonauth.RoleAssignment{{AssignmentID: "1", RoleKey: "custom.delegator", SourceType: "manual", ValidFrom: time.Now().Add(-time.Minute), Scope: commonauth.AssignmentScope{Type: "tenant", TenantID: projection.Context.TenantID}, Permissions: perms}}
		router := gin.New()
		router.Use(commoni18n.I18nMiddleware(), func(c *gin.Context) {
			if err := sharedauth.SetAuthContextForGin(c, projection); err != nil {
				t.Fatal(err)
			}
		})
		router.POST("/engines", handler.Create)
		router.PUT("/engines/:id", handler.Update)
		router.GET("/engines", handler.List)
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	const create = "system.engine.create"
	const update = "system.engine.update"
	const manage = "system.engine_access_delegation.create"
	const payload = `{"name":"primary","engine_type":"doris","connection_info":{"host":"source","database":"business","user":"normal"},"doris_replica":{"name":"copy","connection_info":{"host":"target","database":"business","user":"reader","password":"test-secret"}}}`
	if got := request("POST", "/engines", payload, create); got.Code != 403 {
		t.Fatalf("missing binding permission %d", got.Code)
	}
	if got := request("POST", "/engines", payload, create, manage); got.Code != 201 {
		t.Fatalf("registration %d", got.Code)
	}
	if got := request("POST", "/engines", payload, create, manage); got.Code != 200 {
		t.Fatalf("replay %d", got.Code)
	}
	got := request("GET", "/engines", "", "system.engine.read")
	var rows []engineResponse
	if got.Code != 200 || strings.Contains(got.Body.String(), "test-secret") || strings.Contains(got.Body.String(), "_doris_source_id") || json.Unmarshal(got.Body.Bytes(), &rows) != nil || len(rows) != 2 || rows[0].DorisSourceID != nil || rows[1].DorisSourceID == nil || *rows[1].DorisSourceID != rows[0].ID {
		t.Fatal("incorrect public binding or credential projection")
	}
	if got := request("PUT", "/engines/"+strconv.Itoa(int(rows[0].ID)), `{"version":1,"doris_replica":{"name":"another","connection_info":{}}}`, update, manage); got.Code != 403 {
		t.Fatalf("missing create permission %d", got.Code)
	}
	if got := request("PUT", "/engines/"+strconv.Itoa(int(rows[1].ID)), `{"version":1,"connection_info":{"user":"other"}}`, update); got.Code != 403 {
		t.Fatalf("missing binding management permission %d", got.Code)
	}
}

func TestCreatePersistsCreatorMembershipFromIAMContext(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	handler := NewEngineHandler(service.NewEngineService(repository.NewEngineRepository(db), []byte("addp-dev-encryption-key-2025!!!!"), nil))
	projection := testIAMActorContext("tenant")
	projection.Authorization.RoleAssignments = []commonauth.RoleAssignment{{
		AssignmentID: "1",
		RoleKey:      "tenant.engine_creator",
		SourceType:   "manual",
		ValidFrom:    time.Now().Add(-time.Minute),
		Scope:        commonauth.AssignmentScope{Type: "tenant", TenantID: projection.Context.TenantID},
		Permissions:  []string{"system.engine.create"},
	}}
	router := gin.New()
	router.Use(commoni18n.I18nMiddleware(), func(c *gin.Context) {
		if err := sharedauth.SetAuthContextForGin(c, projection); err != nil {
			t.Fatal(err)
		}
	})
	router.POST("/engines", handler.Create)
	request := httptest.NewRequest(http.MethodPost, "/engines", strings.NewReader(`{
		"name":"membership-bound runtime",
		"engine_type":"redis",
		"engine_origin":"general",
		"connection_info":{"host":"membership-redis.internal","port":6379,"database":0}
	}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("create status = %d body=%s, want 201", response.Code, response.Body.String())
	}
	var stored models.Engine
	if err := db.Where("name = ?", "membership-bound runtime").First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.CreatedBy == nil || *stored.CreatedBy != 12 || stored.CreatedByMembershipID == nil || *stored.CreatedByMembershipID != 4 {
		t.Fatalf("creator binding = principal=%v membership=%v, want principal=12 membership=4", stored.CreatedBy, stored.CreatedByMembershipID)
	}
	if stored.TenantID == nil || *stored.TenantID != 3 {
		t.Fatalf("tenant binding = %v, want 3", stored.TenantID)
	}
}
