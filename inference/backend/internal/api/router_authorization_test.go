package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/inference/internal/config"
	"github.com/addp/inference/internal/repository"
	"github.com/addp/inference/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestModelLabelRouteEnforcesNarrowTenantPermission(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tokenPermissions := map[string][]string{
		"Bearer no-permission": {},
		"Bearer labels-only":   {"inference.model_label.read"},
		"Bearer provider-read": {"inference.provider.read"},
	}
	authServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/system/auth/context" {
			http.NotFound(w, r)
			return
		}
		permissions, exists := tokenPermissions[r.Header.Get("Authorization")]
		if !exists {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		authContext := authtest.NewTenantUserAuthContext("7", "9", permissions)
		if len(permissions) == 0 {
			authContext.Authorization.RoleAssignments = authContext.Authorization.RoleAssignments[:0]
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(authContext); err != nil {
			t.Errorf("encode AuthContext: %v", err)
		}
	}))
	defer authServer.Close()

	db, err := gorm.Open(sqlite.Open("file:inference_model_label_route?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS inference").Error; err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE inference.provider_connections (id TEXT PRIMARY KEY, scope_type TEXT, tenant_id INTEGER, allow_all_tenants INTEGER, status TEXT, adapter_type TEXT, endpoint TEXT, credential_ciphertext TEXT, created_at DATETIME)`,
		`CREATE TABLE inference.model_deployments (id TEXT PRIMARY KEY, provider_connection_id TEXT, upstream_model TEXT, operations TEXT, modalities TEXT, status TEXT, verified_cpu TEXT, created_at DATETIME)`,
		`CREATE TABLE inference.model_profiles (id TEXT PRIMARY KEY, name TEXT, scope_type TEXT, tenant_id INTEGER, model_deployment_id TEXT, status TEXT, created_at DATETIME)`,
		`INSERT INTO inference.provider_connections (id, scope_type, tenant_id, allow_all_tenants) VALUES ('provider-7', 'tenant', 7, 0), ('provider-8', 'tenant', 8, 0)`,
		`INSERT INTO inference.model_deployments (id, provider_connection_id, upstream_model) VALUES ('deployment-7', 'provider-7', 'model-7'), ('deployment-8', 'provider-8', 'model-8')`,
		`INSERT INTO inference.model_profiles (id, name, scope_type, tenant_id, model_deployment_id, created_at) VALUES ('profile-7', 'visible', 'tenant', 7, 'deployment-7', CURRENT_TIMESTAMP), ('profile-8', 'hidden', 'tenant', 8, 'deployment-8', CURRENT_TIMESTAMP)`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}

	control := service.NewControlPlane(repository.NewStore(db), nil)
	router := SetupRouter(&config.Config{SystemURL: authServer.URL}, NewHandler(control, nil), modulelifecycle.NewStandalone("inference"))
	request := func(method, path, token string) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		httpRequest := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		if token != "" {
			httpRequest.Header.Set("Authorization", "Bearer "+token)
		}
		router.ServeHTTP(response, httpRequest)
		return response
	}

	for _, test := range []struct {
		name, method, path, token string
		want                      int
	}{
		{"unauthenticated", http.MethodGet, "/api/v1/inference/model-labels", "", http.StatusUnauthorized},
		{"batch labels require label read", http.MethodGet, "/api/v1/inference/prompt-profile-labels", "provider-read", http.StatusForbidden},
		{"semantic labels require label read", http.MethodGet, "/api/v1/inference/semantic-profile-labels", "provider-read", http.StatusForbidden},
		{"zero permission", http.MethodGet, "/api/v1/inference/model-labels", "no-permission", http.StatusForbidden},
		{"management read cannot replace label read", http.MethodGet, "/api/v1/inference/model-labels", "provider-read", http.StatusForbidden},
		{"label read cannot list management resources", http.MethodGet, "/api/v1/inference/provider-templates", "labels-only", http.StatusForbidden},
		{"label read cannot create management resources", http.MethodPost, "/api/v1/inference/provider-connections", "labels-only", http.StatusForbidden},
		{"management read can list provider templates", http.MethodGet, "/api/v1/inference/provider-templates", "provider-read", http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := request(test.method, test.path, test.token)
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d; body=%s", response.Code, test.want, response.Body.String())
			}
		})
	}

	semantic := request(http.MethodGet, "/api/v1/inference/semantic-profile-labels", "labels-only")
	if semantic.Code != http.StatusOK || semantic.Header().Get("Cache-Control") != "no-store" || semantic.Body.String() != "[]" {
		t.Fatalf("unexpected semantic labels %d %s", semantic.Code, semantic.Body)
	}
	response := request(http.MethodGet, "/api/v1/inference/model-labels", "labels-only")
	if response.Code != http.StatusOK {
		t.Fatalf("model labels status = %d, want 200; body=%s", response.Code, response.Body.String())
	}
	var labels []service.ModelLabel
	if err := json.Unmarshal(response.Body.Bytes(), &labels); err != nil {
		t.Fatal(err)
	}
	if len(labels) != 1 || labels[0].ID != "profile-7" || labels[0].Name != "visible" || labels[0].UpstreamModel != "model-7" {
		t.Fatalf("tenant model labels = %+v, want only profile-7", labels)
	}
	if strings.Contains(response.Body.String(), "profile-8") || strings.Contains(response.Body.String(), "provider_connection_id") {
		t.Fatalf("model label projection leaked hidden or management fields: %s", response.Body.String())
	}
	digest := strings.Repeat("a", 64)
	for _, statement := range []string{
		`INSERT INTO inference.provider_connections (id, scope_type, allow_all_tenants, status, adapter_type, endpoint) VALUES ('cpu', 'platform', 1, 'active', 'local_onnx_cpu', 'local://cpu')`,
		`INSERT INTO inference.model_deployments (id, provider_connection_id, upstream_model, operations, modalities, status) VALUES ('cpu-deployment', 'cpu', '` + digest + `', '["semantic_segment"]', '["image"]', 'active')`,
		`INSERT INTO inference.model_profiles (id,name,scope_type,status,model_deployment_id) VALUES ('roof','Roof','platform','active','cpu-deployment')`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		digest   string
		verified bool
	}{{strings.Repeat("b", 64), false}, {digest, true}} {
		if err := db.Exec(`UPDATE inference.model_deployments SET verified_cpu = ? WHERE id = 'cpu-deployment'`, `{"digest":"`+tc.digest+`","instance_markers":true,"building_foreground":true}`).Error; err != nil {
			t.Fatal(err)
		}
		semantic = request(http.MethodGet, "/api/v1/inference/semantic-profile-labels", "labels-only")
		var rows []map[string]any
		if semantic.Code != http.StatusOK || semantic.Header().Get("Cache-Control") != "no-store" ||
			json.Unmarshal(semantic.Body.Bytes(), &rows) != nil || len(rows) != 1 || len(rows[0]) != 5 ||
			rows[0]["id"] != "roof" || rows[0]["name"] != "Roof" || rows[0]["verified"] != tc.verified ||
			rows[0]["instance_markers"] != tc.verified || rows[0]["building_foreground"] != tc.verified {
			t.Fatalf("unexpected compatibility projection %d %s", semantic.Code, semantic.Body)
		}
	}
	for _, statement := range []string{
		`UPDATE inference.provider_connections SET adapter_type='local_image_segmentation',status='active',endpoint='http://127.0.0.1:8888',credential_ciphertext='fixture' WHERE id IN ('provider-7','provider-8')`,
		`UPDATE inference.model_deployments SET operations='["segmentation"]',modalities='["image"]',status='active',upstream_model='sam3' WHERE id IN ('deployment-7','deployment-8')`,
		`UPDATE inference.model_profiles SET status='active' WHERE id IN ('profile-7','profile-8')`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	batch := request(http.MethodGet, "/api/v1/inference/prompt-profile-labels", "labels-only")
	if batch.Code != 200 || batch.Header().Get("Cache-Control") != "no-store" || batch.Body.String() != `[{"id":"profile-7","name":"visible"}]` {
		t.Fatal(batch.Code, batch.Body)
	}
}

func TestSemanticServiceSeparation(t *testing.T) {
	auth := authtest.NewTenantServiceAuthContextServer(t, "7", map[string]authtest.TenantServiceIdentity{
		"Bearer batch":            {ClientID: "addp-ai-workflow", Permissions: []string{"inference.prompt_segment.execute"}},
		"Bearer batch-reader":     {ClientID: "addp-develop", Permissions: []string{"inference.prompt_profile.read"}},
		"Bearer manager":          {ClientID: "addp-manager", Permissions: []string{"inference.prompt_segment.execute"}},
		"Bearer detector":         {ClientID: "addp-ai-workflow", Permissions: []string{"inference.oriented_detection.execute"}},
		"Bearer detection-reader": {ClientID: "addp-develop", Permissions: []string{"inference.detection_profile.read"}},
		"Bearer wrong-client":     {ClientID: "addp-manager", Permissions: []string{"inference.oriented_detection.execute"}},
		"Bearer workflow":         {ClientID: "addp-ai-workflow", Permissions: []string{"inference.semantic_segment.execute"}},
		"Bearer other":            {ClientID: "addp-manager", Permissions: []string{"inference.semantic_segment.execute"}},
		"Bearer generic":          {ClientID: "addp-ai-workflow", Permissions: []string{"inference.runtime.execute"}},
		"Bearer develop":          {ClientID: "addp-develop", Permissions: []string{"inference.semantic_profile.read"}},
	})
	defer auth.Close()
	router := SetupRouter(&config.Config{SystemURL: auth.URL}, NewHandler(nil, service.NewRuntime(nil, nil)), modulelifecycle.NewStandalone("inference"))
	for _, tc := range []struct {
		token, path, body string
		want              int
	}{
		{"workflow", "prompt/check", "{}", 403},
		{"detector", "prompt/window", "{}", 403},
		{"manager", "prompt/window", "{}", 403},
		{"batch", "segment", "{}", 403},
		{"batch", "semantic/check", "{}", 403},
		{"batch", "detection/check", "{}", 403},
		{"batch", "prompt/check", `{"tenant_id":"8"}`, 403},
		{"batch", "prompt/check", `{"tenant_id":"7"}`, 400},
		{"batch", "prompt/window", `{"execution":{"tenant_id":"7"},"prompt":"tree"}`, 400},
		{"generic", "profiles/resolve", `{"tenant_id":7,"operation":"prompt_segment"}`, 400},
		{"develop", "prompt/profiles/resolve", "{}", 403},
		{"batch-reader", "prompt/profiles/resolve", `{"tenant_id":7,"operation":"segmentation","modality":"image"}`, 400},
		{"workflow", "detection/check", "{}", 403},
		{"detector", "semantic/window", "{}", 403},
		{"detector", "detection/check", `{"tenant_id":"8"}`, 403},
		{"detector", "detection/check", `{"tenant_id":"7"}`, 400},
		{"detector", "detection/window", `{"execution":{"tenant_id":"7"},"path":"not-allowed"}`, 400},
		{"wrong-client", "detection/window", "{}", 403},
		{"generic", "detection/window", "{}", 403},
		{"generic", "profiles/resolve", `{"tenant_id":7,"operation":"oriented_detection"}`, 400},
		{"develop", "detection/profiles/resolve", "{}", 403},
		{"detection-reader", "detection/profiles/resolve", `{"tenant_id":7,"operation":"semantic_segment","modality":"image"}`, 400},
		{"workflow", "semantic/check", `{"tenant_id":"7"}`, 400},
		{"workflow", "semantic/check", `{"tenant_id":"8"}`, 403},
		{"workflow", "semantic/window", `{"execution":{"tenant_id":"7"},"path":"/tmp/input"}`, 400},
		{"other", "semantic/window", "{}", 403},
		{"generic", "semantic/window", "{}", 403},
		{"workflow", "chat", "{}", 403},
		{"workflow", "semantic/profiles/resolve", "{}", 403},
		{"generic", "profiles/resolve", `{"tenant_id":7,"operation":"semantic_segment"}`, 400},
		{"develop", "semantic/profiles/resolve", `{"tenant_id":7,"operation":"chat","modality":"image"}`, 400},
		{"develop", "semantic/check", "{}", 403},
	} {
		r := httptest.NewRequest("POST", "/api/v1/inference/internal/"+tc.path, strings.NewReader(tc.body))
		r.Header.Set("Authorization", "Bearer "+tc.token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s %s got %d want %d", tc.token, tc.path, w.Code, tc.want)
		}
	}
}
