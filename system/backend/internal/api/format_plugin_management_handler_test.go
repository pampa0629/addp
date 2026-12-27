package api

import (
	"net/http"
	"strings"
	"testing"

	commonauth "github.com/addp/common/authorization"
	sharedauth "github.com/addp/common/middleware/auth"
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
		name, scope, permission, path string
		status                        int
	}{
		{"platform needs its permission", "platform", "system.format_activation.update", platformList, http.StatusForbidden},
		{"platform hosts needs its permission", "platform", "system.format_activation.update", platformList + "/hosts", http.StatusForbidden},
		{"tenant cannot list platform releases", "tenant", "system.format_release.update", platformList, http.StatusForbidden},
		{"tenant needs its permission", "tenant", "system.format_release.update", tenantList, http.StatusForbidden},
		{"platform cannot list tenant activations", "platform", "system.format_activation.update", tenantList, http.StatusForbidden},
		{"platform reaches its list only", "platform", "system.format_release.update", platformList + "?page_size=101", http.StatusBadRequest},
		{"tenant cannot substitute another tenant", "tenant", "system.format_activation.update", tenantList + "?tenant_id=9", http.StatusBadRequest},
		{"duplicate page rejected", "tenant", "system.format_activation.update", tenantList + "?page=1&page=2", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actor := testIAMActorContext(tc.scope)
			actor.Authorization.RoleAssignments = []commonauth.RoleAssignment{{
				AssignmentID: "91", RoleKey: "custom.format", Scope: commonauth.AssignmentScope{Type: tc.scope, TenantID: actor.Context.TenantID},
				Permissions: []string{tc.permission}, SourceType: "bootstrap", ValidFrom: actor.Token.IssuedAt,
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
			resp := performModuleRegistryRequest(router, http.MethodGet, tc.path, "")
			if resp.Code != tc.status {
				t.Fatalf("GET %s returned %d, want %d: %s", tc.path, resp.Code, tc.status, resp.Body)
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
