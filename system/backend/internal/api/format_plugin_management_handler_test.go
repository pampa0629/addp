package api

import (
	"net/http"
	"testing"

	commonauth "github.com/addp/common/authorization"
	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/gin-gonic/gin"
)

func TestFormatManagementListsKeepTheirUserContextAndPermission(t *testing.T) {
	const platformList = "/format/platform/format-releases"
	const tenantList = "/format/tenant/format-activations"
	for _, tc := range []struct {
		name, scope, permission, path string
		status                        int
	}{
		{"platform needs its permission", "platform", "system.format_activation.update", platformList, http.StatusForbidden},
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
