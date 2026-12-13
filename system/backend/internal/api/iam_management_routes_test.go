package api

import (
	"context"
	commonauth "github.com/addp/common/authorization"
	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/addp/system/internal/iam"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestRegisterIAMManagementRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open("file:iam-management-routes?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewIAMRuntime(db, testIAMRuntimeConfig(), testIAMSecurityPolicy())
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	api := router.Group("/api/v1/system")
	if err := RegisterIAMManagementRoutes(api, runtime, NewModuleRegistryHandler(nil, []byte("test-key"))); err != nil {
		t.Fatalf("RegisterIAMManagementRoutes() error = %v", err)
	}

	actual := make([]string, 0, len(router.Routes()))
	for _, route := range router.Routes() {
		actual = append(actual, route.Method+" "+route.Path)
	}
	sort.Strings(actual)
	want := []string{
		"GET /api/v1/system/platform/audit/events",
		"GET /api/v1/system/platform/audit/events/:id",
		"GET /api/v1/system/platform/audit/events/export",
		"GET /api/v1/system/platform/audit/events/summary",
		"GET /api/v1/system/platform/audit/events/trends",
		"GET /api/v1/system/platform/administrator_changes",
		"GET /api/v1/system/platform/administrator_changes/candidates",
		"GET /api/v1/system/platform/administrator_changes/:id",
		"GET /api/v1/system/platform/modules",
		"GET /api/v1/system/platform/modules/:module_name",
		"GET /api/v1/system/platform/modules/:module_name/instances/:instance_id/logs",
		"GET /api/v1/system/platform/module-instances",
		"GET /api/v1/system/platform/module-log-sources",
		"GET /api/v1/system/platform/module_startup_failures",
		"GET /api/v1/system/platform/security_policy",
		"GET /api/v1/system/platform/tenant_administrator_candidates",
		"GET /api/v1/system/platform/tenants",
		"GET /api/v1/system/platform/tenants/:id",
		"GET /api/v1/system/platform/users",
		"GET /api/v1/system/platform/users/:id",
		"GET /api/v1/system/tenant/audit/events",
		"GET /api/v1/system/tenant/audit/events/:id",
		"GET /api/v1/system/tenant/audit/events/export",
		"GET /api/v1/system/tenant/audit/events/summary",
		"GET /api/v1/system/tenant/audit/events/trends",
		"GET /api/v1/system/tenant/departments",
		"GET /api/v1/system/tenant/departments/:id",
		"GET /api/v1/system/tenant/departments/:id/memberships",
		"GET /api/v1/system/tenant/memberships",
		"GET /api/v1/system/tenant/memberships/:id",
		"GET /api/v1/system/tenant/oauth_clients",
		"GET /api/v1/system/tenant/oauth_clients/:client_id",
		"GET /api/v1/system/tenant/role_assignments",
		"GET /api/v1/system/tenant/role_assignments/:id",
		"GET /api/v1/system/tenant/role_permissions",
		"GET /api/v1/system/tenant/roles",
		"GET /api/v1/system/tenant/service_accounts",
		"GET /api/v1/system/tenant/service_accounts/:id",
		"GET /api/v1/system/tenant/invitations",
		"GET /api/v1/system/tenant/invitations/:id",
		"GET /api/v1/system/tenant/project_groups",
		"GET /api/v1/system/tenant/project_groups/:id",
		"GET /api/v1/system/tenant/project_groups/:id/memberships",
		"POST /api/v1/system/platform/tenants",
		"POST /api/v1/system/platform/administrator_changes",
		"POST /api/v1/system/platform/administrator_changes/:id/cancel",
		"POST /api/v1/system/platform/administrator_changes/:id/approve",
		"POST /api/v1/system/platform/administrator_changes/:id/reject",
		"POST /api/v1/system/platform/tenants/:id/close",
		"POST /api/v1/system/platform/tenants/:id/initialization",
		"POST /api/v1/system/platform/tenants/:id/restore",
		"POST /api/v1/system/platform/tenants/:id/suspend",
		"POST /api/v1/system/platform/users",
		"POST /api/v1/system/platform/users/:id/reset-password",
		"POST /api/v1/system/platform/users/:id/reset-mfa",
		"POST /api/v1/system/platform/users/:id/reactivate",
		"POST /api/v1/system/platform/users/:id/security-lock",
		"POST /api/v1/system/platform/users/:id/security-unlock",
		"POST /api/v1/system/platform/users/:id/suspend",
		"POST /api/v1/system/tenant/departments",
		"POST /api/v1/system/tenant/departments/:id/disable",
		"POST /api/v1/system/tenant/departments/:id/memberships",
		"POST /api/v1/system/tenant/departments/:id/memberships/:membership_id/close",
		"POST /api/v1/system/tenant/departments/:id/restore",
		"POST /api/v1/system/tenant/memberships/:id/close",
		"POST /api/v1/system/tenant/memberships/:id/restore",
		"POST /api/v1/system/tenant/memberships/:id/suspend",
		"POST /api/v1/system/tenant/oauth_clients",
		"POST /api/v1/system/tenant/oauth_clients/:client_id/restore",
		"POST /api/v1/system/tenant/oauth_clients/:client_id/suspend",
		"POST /api/v1/system/tenant/invitations",
		"POST /api/v1/system/tenant/invitations/:id/revoke",
		"POST /api/v1/system/tenant/project_groups",
		"POST /api/v1/system/tenant/project_groups/:id/close",
		"POST /api/v1/system/tenant/project_groups/:id/memberships",
		"POST /api/v1/system/tenant/project_groups/:id/memberships/:membership_id/close",
		"POST /api/v1/system/tenant/role_assignments",
		"POST /api/v1/system/tenant/role_assignments/:id/revoke",
		"POST /api/v1/system/tenant/roles",
		"POST /api/v1/system/tenant/service_accounts",
		"POST /api/v1/system/tenant/service_accounts/:id/restore",
		"POST /api/v1/system/tenant/service_accounts/:id/rotate-secret",
		"POST /api/v1/system/tenant/service_accounts/:id/suspend",
		"DELETE /api/v1/system/tenant/roles/:id",
		"PUT /api/v1/system/platform/tenants/:id",
		"PUT /api/v1/system/platform/security_policy",
		"POST /api/v1/system/platform/modules",
		"PUT /api/v1/system/platform/modules/:module_name",
		"PUT /api/v1/system/platform/users/:id",
		"PUT /api/v1/system/tenant/departments/:id",
		"PUT /api/v1/system/tenant/departments/:id/memberships/:membership_id",
		"PUT /api/v1/system/tenant/memberships/:id",
		"PUT /api/v1/system/tenant/oauth_clients/:client_id",
		"PUT /api/v1/system/tenant/project_groups/:id",
		"PUT /api/v1/system/tenant/project_groups/:id/memberships/:membership_id",
		"PUT /api/v1/system/tenant/roles/:id",
		"PUT /api/v1/system/tenant/service_accounts/:id",
	}
	sort.Strings(want)
	if len(actual) != len(want) {
		t.Fatalf("routes = %#v, want %#v", actual, want)
	}
	for index := range want {
		if actual[index] != want[index] {
			t.Fatalf("routes = %#v, want %#v", actual, want)
		}
	}
}

type securityLockFake struct {
	iamPlatformUserService
	calls int
	input iam.ChangeUserSecurityLockInput
}

func (f *securityLockFake) ChangeSecurityLock(_ context.Context, in iam.ChangeUserSecurityLockInput) (*iam.ManagedUserStatusChangeResult, error) {
	f.calls++
	f.input = in
	return &iam.ManagedUserStatusChangeResult{User: iam.ManagedUser{ID: in.UserID, SecurityLocked: in.Locked}}, nil
}

func TestSecurityLockRouteRequiresPlatformAndExactPermission(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewIAMRuntime(db, testIAMRuntimeConfig(), testIAMSecurityPolicy())
	if err != nil {
		t.Fatal(err)
	}
	fake := &securityLockFake{}
	runtime.PlatformUserHandler.service = fake
	var scope, permission string
	runtime.Authentication = func(c *gin.Context) {
		auth := testIAMActorContext(scope)
		auth.Authorization.RoleAssignments = []commonauth.RoleAssignment{{AssignmentID: "1", RoleKey: "platform.security_administrator", SourceType: "manual", ValidFrom: time.Now().Add(-time.Minute), Scope: commonauth.AssignmentScope{Type: scope, TenantID: auth.Context.TenantID}, Permissions: []string{permission}}}
		if err := sharedauth.SetAuthContextForGin(c, auth); err != nil {
			t.Fatal(err)
		}
		c.Next()
	}
	runtime.FirstPartyCredential = func(c *gin.Context) { c.Next() }
	router := gin.New()
	if err := RegisterIAMManagementRoutes(router.Group(""), runtime, NewModuleRegistryHandler(nil, []byte("test-key"))); err != nil {
		t.Fatal(err)
	}
	const body = `{"authorization_version":"4","reason":"incident"}`
	for _, tc := range []struct {
		scope, permission, action, body string
		status                          int
	}{
		{"platform", "iam.user.suspend", "lock", body, 403},
		{"tenant", "iam.user_security_lock.create", "lock", body, 403},
		{"platform", "iam.user_security_lock.create", "unlock", body, 403},
		{"platform", "iam.user_security_lock.release", "lock", body, 403},
		{"platform", "iam.user_security_lock.create", "lock", `{"reason":"missing version"}`, 400},
		{"platform", "iam.user_security_lock.create", "lock", body, 200},
		{"platform", "iam.user_security_lock.release", "unlock", body, 200},
	} {
		scope, permission = tc.scope, tc.permission
		before := fake.calls
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/platform/users/8/security-"+tc.action, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer fixture")
		router.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatalf("%s %s %s: got %d want %d", scope, permission, tc.action, w.Code, tc.status)
		}
		if tc.status != 200 {
			if before != fake.calls {
				t.Fatal("denied write reached service")
			}
		} else if fake.calls != before+1 || fake.input.Locked != (tc.action == "lock") || fake.input.ExpectedVersion != 4 || fake.input.UserID != 8 || fake.input.AccessToken != "fixture" || fake.input.Reason != "incident" {
			t.Fatal("incorrect security lock binding")
		}
	}
}
