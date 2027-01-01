package api

import (
	"net/http"
	"strings"
	"testing"

	commonauth "github.com/addp/common/authorization"
	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/addp/system/internal/authorization"
	"github.com/addp/system/internal/repository"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestFormatManagementQueryAcceptsBoundedSearch(t *testing.T) {
	page, size, search, err := formatManagementQuery("page=2&page_size=50&search=  LAS  ")
	if err != nil || page != 2 || size != 50 || search != "LAS" {
		t.Fatalf("query = %d, %d, %q, %v", page, size, search, err)
	}
	if _, _, _, err = formatManagementQuery("search=" + strings.Repeat("a", 129)); err == nil {
		t.Fatal("oversized search accepted")
	}
	if _, _, _, err = formatManagementQuery("search=%00"); err == nil {
		t.Fatal("control character search accepted")
	}
}

func TestFormatManagementListsKeepTheirUserContextAndPermission(t *testing.T) {
	const platformList = "/format/platform/format-releases"
	const tenantList = "/format/tenant/format-activations"
	for _, tc := range []struct {
		name, scope, permission, method, path string
		status                                int
	}{
		{"platform needs its permission", "platform", "system.format_activation.update", http.MethodGet, platformList, http.StatusForbidden},
		{"platform capabilities require release permission", "platform", "system.format_activation.update", http.MethodGet, platformList + "/capabilities", http.StatusForbidden},
		{"tenant capabilities require activation permission", "tenant", "system.format_release.update", http.MethodGet, tenantList + "/capabilities", http.StatusForbidden},
		{"tenant cannot discover platform hosts", "tenant", "system.format_release.update", http.MethodGet, platformList + "/hosts", http.StatusForbidden},
		{"platform hosts needs its permission", "platform", "system.format_activation.update", http.MethodGet, platformList + "/hosts", http.StatusForbidden},
		{"tenant cannot list platform releases", "tenant", "system.format_release.update", http.MethodGet, platformList, http.StatusForbidden},
		{"tenant needs its permission", "tenant", "system.format_release.update", http.MethodGet, tenantList, http.StatusForbidden},
		{"platform cannot list tenant activations", "platform", "system.format_activation.update", http.MethodGet, tenantList, http.StatusForbidden},
		{"tenant cannot register hosts", "tenant", "platform.engine_deployment.create,system.format_release.update", http.MethodPost, platformList + "/hosts", http.StatusForbidden},
		{"deployment alone cannot register hosts", "platform", "platform.engine_deployment.create", http.MethodPost, platformList + "/hosts", http.StatusForbidden},
		{"approval alone cannot register hosts", "platform", "system.format_release.update", http.MethodPost, platformList + "/hosts", http.StatusForbidden},
		{"registration requires a valid origin", "platform", "platform.engine_deployment.create,system.format_release.update", http.MethodPost, platformList + "/hosts", http.StatusBadRequest},
		{"platform reaches its list only", "platform", "system.format_release.update", http.MethodGet, platformList + "?page_size=101", http.StatusBadRequest},
		{"tenant cannot substitute another tenant", "tenant", "system.format_activation.update", http.MethodGet, tenantList + "?tenant_id=9", http.StatusBadRequest},
		{"duplicate page rejected", "tenant", "system.format_activation.update", http.MethodGet, tenantList + "?page=1&page=2", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actor := testIAMActorContext(tc.scope)
			actor.Authorization.RoleAssignments = []commonauth.RoleAssignment{{
				AssignmentID: "91", RoleKey: "custom.format", Scope: commonauth.AssignmentScope{Type: tc.scope, TenantID: actor.Context.TenantID},
				Permissions: strings.Split(tc.permission, ","), SourceType: "bootstrap", ValidFrom: actor.Token.IssuedAt,
			}}
			runtime := &IAMRuntime{
				Authentication: func(c *gin.Context) {
					if err := sharedauth.SetAuthContextForGin(c, actor); err != nil {
						t.Fatal(err)
					}
					c.Next()
				},
				UserAccessCredential: func(c *gin.Context) { c.Next() },
				ServiceCredential:    func(c *gin.Context) { c.Next() },
			}
			router := gin.New()
			if err := RegisterFormatPluginRoutes(router.Group("/format"), runtime, &FormatPluginHandler{}); err != nil {
				t.Fatal(err)
			}
			resp := performModuleRegistryRequest(router, tc.method, tc.path, "")
			if resp.Code != tc.status {
				t.Fatalf("%s %s returned %d, want %d: %s", tc.method, tc.path, resp.Code, tc.status, resp.Body)
			}
		})
	}
}

func TestWithdrawMissingFormatReleaseReturnsNotFound(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := db.Exec(`CREATE TABLE format_plugin_releases (
		plugin_id VARCHAR(128) NOT NULL,
		release_version VARCHAR(128) NOT NULL,
		format_id VARCHAR(128) NOT NULL,
		manifest_digest VARCHAR(71) NOT NULL,
		declaration TEXT NOT NULL,
		approved BOOLEAN NOT NULL
	)`).Error; err != nil {
		t.Fatal(err)
	}
	actor := testIAMActorContext("platform")
	actor.Authorization.RoleAssignments = []commonauth.RoleAssignment{{
		AssignmentID: "91", RoleKey: "custom.format", Scope: commonauth.AssignmentScope{Type: "platform"},
		Permissions: []string{"system.format_release.update"}, SourceType: "bootstrap", ValidFrom: actor.Token.IssuedAt,
	}}
	runtime := &IAMRuntime{
		Authentication: func(c *gin.Context) {
			if err := sharedauth.SetAuthContextForGin(c, actor); err != nil {
				t.Fatal(err)
			}
			c.Next()
		},
		UserAccessCredential: func(c *gin.Context) { c.Next() },
	}
	router := gin.New()
	if err := RegisterFormatPluginRoutes(router.Group("/format"), runtime, &FormatPluginHandler{db: db}); err != nil {
		t.Fatal(err)
	}
	response := performModuleRegistryRequest(router, http.MethodDelete, "/format/platform/format-releases/missing?version=1.0.0", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("DELETE missing release status=%d want=%d body=%s", response.Code, http.StatusNotFound, response.Body.String())
	}
}

func TestFormatBindingAllowsGeoPythonHostAndRejectsOtherClients(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	for _, statement := range []string{
		`CREATE TABLE engines (id INTEGER PRIMARY KEY, tenant_id INTEGER, is_builtin BOOLEAN, engine_type TEXT, runtime_registrar TEXT, lifecycle_state TEXT, connection_status TEXT, capabilities TEXT)`,
		`CREATE TABLE format_plugin_releases (plugin_id TEXT, release_version TEXT, format_id TEXT, manifest_digest TEXT, declaration TEXT, approved BOOLEAN)`,
		`CREATE TABLE format_plugin_deployments (engine_id INTEGER, format_id TEXT, plugin_id TEXT, release_version TEXT, registrar TEXT)`,
		`CREATE TABLE format_plugin_activations (tenant_id INTEGER, format_id TEXT, engine_id INTEGER, plugin_id TEXT, PRIMARY KEY (tenant_id, format_id))`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	const manifest = `{"protocol":"addp.format.table/v1","descriptor":{"id":"geology.well-log-las","version":"1.0.0","format":"well_log_las","data_type":"table","layouts":["single"],"identification":{"extensions":[".las"]}}}`
	const digest = "sha256:3120c32f53a0b9e40b1891555c9806a653f1487671dd9e1f8e796efc86c5106a"
	capabilities := `{"extensions":{"format_plugins":[{"plugin_id":"geology.well-log-las","version":"1.0.0","manifest_digest":"` + digest + `","protocol":"addp.format.table/v1"}]}}`
	if err := db.Exec(`INSERT INTO engines (id,tenant_id,is_builtin,engine_type,runtime_registrar,lifecycle_state,connection_status,capabilities) VALUES (6,NULL,TRUE,'geopython_workflow','addp-geopython','active','online',?)`, capabilities).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO format_plugin_releases (plugin_id,release_version,format_id,manifest_digest,declaration,approved) VALUES (?,?,?,?,?,TRUE)`, "geology.well-log-las", "1.0.0", "well_log_las", digest, manifest).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO format_plugin_deployments (engine_id,format_id,plugin_id,release_version,registrar) VALUES (6,'well_log_las','geology.well-log-las','1.0.0','addp-geopython')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO format_plugin_activations (tenant_id,format_id,engine_id,plugin_id) VALUES (3,'well_log_las',6,'geology.well-log-las')`).Error; err != nil {
		t.Fatal(err)
	}

	actor := testIAMServiceActorContext("tenant", "addp-geopython")
	actor.Authorization.RoleAssignments = []commonauth.RoleAssignment{{
		AssignmentID: "91", RoleKey: "tenant.geopython_runtime", Scope: commonauth.AssignmentScope{Type: "tenant", TenantID: actor.Context.TenantID},
		Permissions: []string{authorization.PermissionSystemEngineDescriptorRead}, SourceType: "bootstrap", ValidFrom: actor.Token.IssuedAt,
	}}
	runtime := &IAMRuntime{
		Authentication: func(c *gin.Context) {
			if err := sharedauth.SetAuthContextForGin(c, actor); err != nil {
				t.Fatal(err)
			}
			c.Next()
		},
		ServiceCredential: func(c *gin.Context) { c.Next() },
	}
	router := gin.New()
	if err := RegisterFormatPluginRoutes(router.Group("/format"), runtime, &FormatPluginHandler{db: db}); err != nil {
		t.Fatal(err)
	}
	response := performModuleRegistryRequest(router, http.MethodGet, "/format/runtime/format-bindings/well_log_las", "")
	if response.Code != http.StatusOK {
		t.Fatalf("GeoPython binding status=%d want=%d body=%s", response.Code, http.StatusOK, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), `"engine_id":6`) {
		t.Fatalf("GeoPython binding response=%s", response.Body.String())
	}

	if err := repository.DisableFormatPlugin(db, 3, "well_log_las"); err != nil {
		t.Fatal(err)
	}
	response = performModuleRegistryRequest(router, http.MethodGet, "/format/runtime/format-bindings/well_log_las", "")
	if response.Code != http.StatusNotFound || strings.Contains(response.Body.String(), digest) {
		t.Fatalf("paused format binding status=%d, want 404 without deployment", response.Code)
	}
	if err := repository.EnableFormatPlugin(db, 3, 6, "well_log_las", "geology.well-log-las"); err != nil {
		t.Fatal(err)
	}
	response = performModuleRegistryRequest(router, http.MethodGet, "/format/runtime/format-bindings/well_log_las", "")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), digest) {
		t.Fatalf("resumed format binding status=%d, want 200 with matching deployment", response.Code)
	}

	unknownClient := "addp-unknown"
	actor.Client.ClientID = &unknownClient
	response = performModuleRegistryRequest(router, http.MethodGet, "/format/runtime/format-bindings/well_log_las", "")
	if response.Code != http.StatusForbidden {
		t.Fatalf("unknown service client status=%d want=%d body=%s", response.Code, http.StatusForbidden, response.Body.String())
	}
}
