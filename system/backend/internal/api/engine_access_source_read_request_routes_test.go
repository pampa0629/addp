package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	shared "github.com/addp/common/authorization"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/middleware"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type sourceReadRequestTestService struct {
	created int
}

func (s *sourceReadRequestTestService) CreateSourceReadRequest(_ context.Context, input engineaccess.SourceReadRequestInput) (*engineaccess.SourceReadRequestResult, error) {
	s.created++
	now := time.Now().UTC()
	return &engineaccess.SourceReadRequestResult{Created: true, Request: &engineaccess.SourceReadRequest{RequestID: input.RequestID, TenantID: input.Actor.TenantID, EngineID: input.EngineID, ItemID: input.ItemID, SourceLocator: input.SourceLocator, Purpose: input.Purpose, Reason: input.Reason, RequestedAction: "read", ExpiryMode: "until_revoked", Status: "pending", RequestedAt: now, UpdatedAt: now}}, nil
}
func (s *sourceReadRequestTestService) GetSourceReadRequest(context.Context, engineaccess.Actor, uuid.UUID) (*engineaccess.SourceReadRequest, error) {
	return nil, nil
}
func (s *sourceReadRequestTestService) ListSourceReadRequests(context.Context, engineaccess.Actor, *int64, string, int, int) ([]engineaccess.SourceReadRequest, int64, error) {
	now := time.Now().UTC()
	return []engineaccess.SourceReadRequest{{RequestID: uuid.New(), EngineID: 39, ItemID: 49855, Status: "pending", RequestedAt: now, UpdatedAt: now}}, 1, nil
}
func (s *sourceReadRequestTestService) CancelSourceReadRequest(context.Context, engineaccess.Actor, uuid.UUID, iam.AuditMetadata) (*engineaccess.SourceReadRequest, error) {
	return nil, nil
}
func (s *sourceReadRequestTestService) ApproveSourceReadRequest(context.Context, engineaccess.SourceReadRequestDecisionInput) (*engineaccess.SourceReadRequestDecisionResult, error) {
	return nil, nil
}
func (s *sourceReadRequestTestService) RejectSourceReadRequest(context.Context, engineaccess.SourceReadRequestDecisionInput) (*engineaccess.SourceReadRequestDecisionResult, error) {
	return nil, nil
}

func sourceReadRequestTestRouter(t *testing.T, projection *shared.AuthContext, service sourceReadRequestService) *gin.Engine {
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
	if err := RegisterSourceReadRequestRoutes(router.Group("/api/v1/system"), &IAMRuntime{Authentication: authentication, UserAccessCredential: credential}, &SourceReadRequestHandler{service: service}); err != nil {
		t.Fatal(err)
	}
	return router
}

func TestParseSourceReadRequestLocatorRequiresExactDocumentItem(t *testing.T) {
	file, canonical, err := parseSourceReadRequestLocator("addp://engine/39/path/docs/manual.pdf?type=file&item_id=49855", 39, 49855)
	if err != nil || canonical == "" || file.EngineID != 39 {
		t.Fatalf("file locator parse failed: %+v %q %v", file, canonical, err)
	}
	object, _, err := parseSourceReadRequestLocator("addp://engine/39/path/bucket/docs/manual.pdf?type=object&item_id=49855", 39, 49855)
	if _, objectErr := plugin.RequireObjectLeafPath(object); err != nil || objectErr != nil {
		t.Fatalf("object locator parse failed: %+v %v", object, err)
	}
	for _, raw := range []string{
		"addp://engine/39/path/docs/manual.pdf?type=file&item_id=49856",
		"addp://engine/39/path/docs?type=directory&item_id=49855",
		"addp://engine/39/path/docs/manual.pdf?type=file",
	} {
		if _, _, err := parseSourceReadRequestLocator(raw, 39, 49855); err == nil {
			t.Fatalf("invalid locator accepted: %s", raw)
		}
	}
}

func TestSourceReadRequestRouteRequiresCatalogPermission(t *testing.T) {
	projection := testIAMActorContext("tenant")
	service := &sourceReadRequestTestService{}
	path := "/api/v1/system/source-read-requests"
	engineDelegationTestRequest(t, sourceReadRequestTestRouter(t, &projection, service), "POST", path, map[string]any{
		"engine_id": "39", "item_id": "49855", "locator": "addp://engine/39/path/docs/manual.pdf?type=file&item_id=49855", "purpose": "index", "reason": "need it",
	}, http.StatusForbidden)
	projection.Authorization.RoleAssignments = []shared.RoleAssignment{{AssignmentID: "1", RoleKey: "custom.catalog", SourceType: "manual", ValidFrom: time.Now().Add(-time.Minute), Scope: shared.AssignmentScope{Type: "tenant", TenantID: projection.Context.TenantID}, Permissions: []string{engineaccess.MetaCatalogReadPermission}}}
	response := engineDelegationTestRequest(t, sourceReadRequestTestRouter(t, &projection, service), "POST", path, map[string]any{
		"engine_id": "39", "item_id": "49855", "locator": "addp://engine/39/path/docs/manual.pdf?type=file&item_id=49855", "purpose": "index", "reason": "need it",
	}, http.StatusCreated)
	if service.created != 1 || response.Code != http.StatusCreated {
		t.Fatalf("catalog permission did not reach request service: calls=%d status=%d", service.created, response.Code)
	}
	requestID := uuid.New().String()
	if response := engineDelegationTestRequest(t, sourceReadRequestTestRouter(t, &projection, service), "POST", path+"/"+requestID+"/approve", map[string]any{"reason": "reviewed"}, http.StatusForbidden); response.Code != http.StatusForbidden {
		t.Fatalf("approval without grant approval permission status=%d", response.Code)
	}
}

func TestSourceReadRequestListRequiresApprovalPermissionAndSupportsEngineFilter(t *testing.T) {
	projection := testIAMActorContext("tenant")
	service := &sourceReadRequestTestService{}
	path := "/api/v1/system/source-read-requests"
	projection.Authorization.RoleAssignments = []shared.RoleAssignment{{AssignmentID: "1", RoleKey: "custom.approver", SourceType: "manual", ValidFrom: time.Now().Add(-time.Minute), Scope: shared.AssignmentScope{Type: "tenant", TenantID: projection.Context.TenantID}, Permissions: []string{"system.engine_access_grant.approve"}}}
	if response := engineDelegationTestRequest(t, sourceReadRequestTestRouter(t, &projection, service), "GET", path+"?engine_id=39&status=pending&page=1&page_size=20", nil, http.StatusOK); response.Code != http.StatusOK {
		t.Fatalf("approval permission did not reach list service: status=%d body=%s", response.Code, response.Body.String())
	}
	if response := engineDelegationTestRequest(t, sourceReadRequestTestRouter(t, &projection, service), "GET", path+"?page_size=101", nil, http.StatusBadRequest); response.Code != http.StatusBadRequest {
		t.Fatalf("invalid page size accepted: status=%d", response.Code)
	}
}
