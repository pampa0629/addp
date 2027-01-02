package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	shared "github.com/addp/common/authorization"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/middleware"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type grantServiceFunc func(context.Context, engineaccess.RevokeGrantInput) (*engineaccess.GrantRevocation, error)

func (f grantServiceFunc) RevokeGrant(ctx context.Context, input engineaccess.RevokeGrantInput) (*engineaccess.GrantRevocation, error) {
	return f(ctx, input)
}

func (f grantServiceFunc) CreateIndependentGrant(context.Context, engineaccess.CreateIndependentGrantInput) (*engineaccess.SourceGrantView, error) {
	panic("unexpected grant creation")
}
func (f grantServiceFunc) ListSourceGrants(context.Context, engineaccess.Actor, int64, int, int, engineaccess.SourceGrantFilter) ([]engineaccess.SourceGrantView, int64, error) {
	panic("unexpected grant listing")
}
func (f grantServiceFunc) ListSourceGrantRelations(context.Context, engineaccess.Actor, int64, int, int, engineaccess.SourceGrantFilter) ([]engineaccess.SourceGrantRelation, int64, error) {
	panic("unexpected relation listing")
}

func grantTestRouter(t *testing.T, projection *shared.AuthContext, service engineAccessGrantService) *gin.Engine {
	t.Helper()
	authentication, err := middleware.NewIAMAuthenticationMiddleware(iamActorResolver{authContext: projection})
	if err != nil {
		t.Fatal(err)
	}
	credential, err := middleware.NewIAMCredentialGuard(middleware.IAMTokenTypeFirstPartyAccess, middleware.IAMTokenTypeOAuthAccess)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(commoni18n.I18nMiddleware())
	if err := RegisterEngineAccessGrantRoutes(router.Group("/api/v1/system"), &IAMRuntime{Authentication: authentication, UserAccessCredential: credential}, &EngineAccessGrantHandler{service: service}); err != nil {
		t.Fatal(err)
	}
	return router
}

func TestEngineGrantRevocationHTTPContract(t *testing.T) {
	id := uuid.New()
	const prefix = "/api/v1/system/engines/1/access_grants/"
	path := prefix + id.String() + "/revoke"
	unused := grantServiceFunc(func(context.Context, engineaccess.RevokeGrantInput) (*engineaccess.GrantRevocation, error) {
		t.Fatal("denied or invalid request reached service")
		return nil, nil
	})
	unauthenticated := httptest.NewRecorder()
	grantTestRouter(t, nil, unused).ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodPost, path, nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("missing credential=%d %s", unauthenticated.Code, unauthenticated.Body.String())
	}
	for _, projection := range []shared.AuthContext{
		testIAMActorContext("tenant"), testIAMActorContext("platform"), testIAMServiceActorContext("tenant", "addp-catalog"),
	} {
		router := grantTestRouter(t, &projection, unused)
		engineDelegationTestRequest(t, router, "POST", path, map[string]any{"reason": "withdraw"}, 403)
	}
	projection := testIAMActorContext("tenant")
	grantPermission := func(permission string) {
		projection.Authorization.RoleAssignments = []shared.RoleAssignment{{AssignmentID: "1", RoleKey: "custom.revoker", SourceType: "manual",
			ValidFrom: time.Now().Add(-time.Minute), Scope: shared.AssignmentScope{Type: "tenant", TenantID: projection.Context.TenantID}, Permissions: []string{permission}}}
	}
	// Delegation revoke and new handling are not Grant revocation Permission.
	for _, permission := range []string{"system.engine_access_delegation.revoke", "system.engine_access_fulfillment.create"} {
		grantPermission(permission)
		engineDelegationTestRequest(t, grantTestRouter(t, &projection, unused), "POST", path, nil, 403)
	}
	const list = prefix + "service-sources?item_id=53"
	revoke := prefix + "service-sources/" + id.String() + "/revoke"
	grantPermission("system.engine_access_grant.read")
	readOnly := grantTestRouter(t, &projection, unused)
	engineDelegationTestRequest(t, readOnly, "GET", list, nil, 200)
	engineDelegationTestRequest(t, readOnly, "GET", list+"&tenant_id=2", nil, 400)
	engineDelegationTestRequest(t, readOnly, "POST", revoke, map[string]any{"reason": "withdraw"}, 403)
	grantPermission("system.engine_access_grant.revoke")
	writer := grantTestRouter(t, &projection, unused)
	engineDelegationTestRequest(t, writer, "GET", list, nil, 403)
	engineDelegationTestRequest(t, writer, "POST", revoke, map[string]any{"reason": "withdraw", "tenant_id": "2"}, 400)
	engineDelegationTestRequest(t, writer, "POST", revoke, map[string]any{"reason": "withdraw"}, 204)
	router := grantTestRouter(t, &projection, unused)
	for _, body := range []any{nil, map[string]any{"reason": " "}, map[string]any{"reason": "withdraw", "tenant_id": "2"}, map[string]any{"reason": "withdraw", "operator": "2"}} {
		engineDelegationTestRequest(t, router, "POST", path, body, 400)
	}
	engineDelegationTestRequest(t, router, "POST", path+"?tenant_id=2", map[string]any{"reason": "withdraw"}, 400)
	engineDelegationTestRequest(t, router, "POST", prefix+"bad/revoke", map[string]any{"reason": "withdraw"}, 400)
	engineDelegationTestRequest(t, router, "POST", prefix+uuid.Nil.String()+"/revoke", map[string]any{"reason": "withdraw"}, 400)
	for _, operation := range []struct{ method, suffix string }{{"GET", ""}, {"DELETE", ""}, {"PUT", ""}, {"POST", "/restore"}} {
		engineDelegationTestRequest(t, router, operation.method, prefix+id.String()+operation.suffix, nil, 404)
	}
	result := &engineaccess.GrantRevocation{RequestID: id, RevokedByPrincipalID: 9007199254740993,
		RevokedByMembershipID: 9007199254740995, RevokedAt: time.Now().UTC(), Reason: "withdraw"}
	qualified := grantServiceFunc(func(_ context.Context, input engineaccess.RevokeGrantInput) (*engineaccess.GrantRevocation, error) {
		if input.EngineID != 1 || input.RequestID != id || input.Actor.PrincipalID <= 0 || input.Actor.MembershipID <= 0 || input.Actor.TenantID <= 0 {
			t.Fatalf("lost authenticated provenance: %+v", input)
		}
		return result, nil
	})
	response := engineDelegationTestRequest(t, grantTestRouter(t, &projection, qualified), "POST", path, map[string]any{"reason": "withdraw"}, 200)
	var fields map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &fields); err != nil || fields["revoked_by_principal_id"] != "9007199254740993" || fields["revoked_by_membership_id"] != "9007199254740995" {
		t.Fatalf("IAM IDs lost precision: %s %v", response.Body.String(), err)
	}
	conflict := grantServiceFunc(func(context.Context, engineaccess.RevokeGrantInput) (*engineaccess.GrantRevocation, error) {
		return nil, engineaccess.ErrGrantRevocationConflict
	})
	engineDelegationTestRequest(t, grantTestRouter(t, &projection, conflict), "POST", path, map[string]any{"reason": "different"}, 409)
	expired := grantServiceFunc(func(context.Context, engineaccess.RevokeGrantInput) (*engineaccess.GrantRevocation, error) {
		return nil, engineaccess.ErrGrantRevocationExpired
	})
	for language, message := range map[string]string{
		"zh-CN": "授权已到期，无须撤销",
		"en":    "This Grant has expired; revocation is unnecessary",
	} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"reason":"withdraw"}`))
		req.Header.Set("Authorization", "Bearer addp_at_fixture")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept-Language", language)
		response := httptest.NewRecorder()
		grantTestRouter(t, &projection, expired).ServeHTTP(response, req)
		var body map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || response.Code != 409 ||
			body["error_code"] != "engine_access_grant_expired" || body["error"] != message {
			t.Fatalf("expired response language=%s: status=%d body=%s err=%v", language, response.Code, response.Body.String(), err)
		}
	}
}
func (grantServiceFunc) MyCreateDirectories(context.Context, string) ([]engineaccess.CreateDirectoryCandidate, error) {
	panic("unexpected candidate query")
}

type ownDirectoryFixture struct {
	grantServiceFunc
	calls int
}

func (f *ownDirectoryFixture) MyCreateDirectories(_ context.Context, bearer string) ([]engineaccess.CreateDirectoryCandidate, error) {
	if bearer != "addp_at_fixture" {
		panic("unexpected credential")
	}
	f.calls++
	return []engineaccess.CreateDirectoryCandidate{}, nil
}

func TestOwnCreateDirectoriesHTTPContract(t *testing.T) {
	const path = "/api/v1/system/engine-access/my-create-directories"
	service := &ownDirectoryFixture{}
	projection := testIAMActorContext("tenant")
	engineDelegationTestRequest(t, grantTestRouter(t, &projection, service), "GET", path, nil, 403)
	projection.Authorization.RoleAssignments = []shared.RoleAssignment{{AssignmentID: "1", RoleKey: "custom.writer", SourceType: "manual", ValidFrom: time.Now().Add(-time.Minute), Scope: shared.AssignmentScope{Type: "tenant", TenantID: projection.Context.TenantID}, Permissions: []string{"develop.data_write.execute"}}}
	router := grantTestRouter(t, &projection, service)
	engineDelegationTestRequest(t, router, "GET", path+"?principal_id=17", nil, 400)
	response := engineDelegationTestRequest(t, router, "GET", path, nil, 200)
	if response.Header().Get("Cache-Control") != "no-store" || response.Body.String() != "[]" || service.calls != 1 {
		t.Fatal("not an uncached caller-only array")
	}
}

func (grantServiceFunc) ListServiceSources(_ context.Context, actor engineaccess.Actor, engine int64, item uint) ([]engineaccess.ServiceSourceGrant, error) {
	if actor.TenantID <= 0 || engine != 1 || item != 53 {
		panic("unexpected grant listing")
	}
	return []engineaccess.ServiceSourceGrant{}, nil
}

func (grantServiceFunc) RevokeServiceSource(_ context.Context, actor engineaccess.Actor, engine int64, revision, reason string) error {
	if _, err := uuid.Parse(revision); err != nil || actor.PrincipalID <= 0 || actor.TenantID <= 0 || engine != 1 || reason != "withdraw" {
		panic("unexpected revocation")
	}
	return nil
}

func TestKnowledgeGitApprovalHTTPGuards(t *testing.T) {
	const path = "/api/v1/system/engines/49/access_grants/knowledge-git-sources"
	router := func(projection shared.AuthContext) *gin.Engine {
		t.Helper()
		authentication, err := middleware.NewIAMAuthenticationMiddleware(iamActorResolver{authContext: &projection})
		if err != nil {
			t.Fatal(err)
		}
		credential, err := middleware.NewIAMCredentialGuard(middleware.IAMTokenTypeFirstPartyAccess, middleware.IAMTokenTypeOAuthAccess)
		if err != nil {
			t.Fatal(err)
		}
		r := gin.New()
		r.Use(commoni18n.I18nMiddleware())
		machine, err := middleware.NewIAMCredentialGuard(middleware.IAMTokenTypeServiceAccess)
		if err != nil {
			t.Fatal(err)
		}
		if err := registerKnowledgeGitRoutes(r.Group("/api/v1/system"), &IAMRuntime{Authentication: authentication, UserAccessCredential: credential, ServiceCredential: machine}, &engineaccess.Service{}, nil); err != nil {
			t.Fatal(err)
		}
		return r
	}
	for _, tc := range []struct {
		client     string
		permission bool
		status     int
	}{
		{"", true, 403}, {"addp-manager", true, 403}, {"addp-knowledge", false, 403}, {"addp-knowledge", true, 400},
	} {
		current := testIAMActorContext("tenant")
		if tc.client != "" {
			current = testIAMServiceActorContext("tenant", tc.client)
		}
		if tc.permission {
			current.Authorization.RoleAssignments = []shared.RoleAssignment{{AssignmentID: "1", RoleKey: "custom.executor", SourceType: "manual", ValidFrom: time.Now().Add(-time.Minute), Scope: shared.AssignmentScope{Type: "tenant", TenantID: current.Context.TenantID}, Permissions: []string{"system.execution_authorization.execute"}}}
		}
		engineDelegationTestRequest(t, router(current), "POST", "/api/v1/system/knowledge/git-source-checks", map[string]any{"tenant_id": 1}, tc.status)
		engineDelegationTestRequest(t, router(current), "POST", "/api/v1/system/knowledge/git-sync-accesses", map[string]any{"tenant_id": 1}, tc.status)
	}
	for _, req := range []struct{ method, suffix, action string }{
		{"POST", "", "create"}, {"GET", "/invalid", "read"}, {"POST", "/invalid/revoke", "revoke"},
	} {
		for _, actor := range []shared.AuthContext{testIAMActorContext("tenant"), testIAMActorContext("platform"), testIAMServiceActorContext("tenant", "addp-knowledge")} {
			engineDelegationTestRequest(t, router(actor), req.method, path+req.suffix, nil, 403)
		}
		actor := testIAMActorContext("tenant")
		actor.Authorization.RoleAssignments = []shared.RoleAssignment{{AssignmentID: "1", RoleKey: "custom.source", SourceType: "manual", ValidFrom: time.Now().Add(-time.Minute), Scope: shared.AssignmentScope{Type: "tenant", TenantID: actor.Context.TenantID}, Permissions: []string{"system.engine_access_grant." + req.action}}}
		engineDelegationTestRequest(t, router(actor), req.method, path+req.suffix, nil, 400)
		engineDelegationTestRequest(t, router(actor), req.method, path+req.suffix+"?tenant_id=2", nil, 400)
		if req.method == "POST" {
			engineDelegationTestRequest(t, router(actor), req.method, path+req.suffix, map[string]any{"reason": "test", "tenant_id": 2}, 400)
		}
	}
}
