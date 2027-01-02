package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/execution"
	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type fakeExecutionAuthorizationService struct {
	transferExpiry             time.Time
	cleanupInput               iam.AuthorizeCleanupInput
	rolesInput                 iam.ResolveExecutionSubjectRolesInput
	internalInput              iam.AuthorizeInternalTaskInput
	issueInput                 iam.IssueExecutionAuthorizationInput
	issueFromExecution         iam.IssueExecutionAuthorizationFromExecutionInput
	issueFromServiceDefinition iam.IssueExecutionAuthorizationFromServiceDefinitionInput
	consumeInput               iam.AuthorizeExecutionEngineAccessInput
}

func (s *fakeExecutionAuthorizationService) AuthorizeInternalTask(_ context.Context, input iam.AuthorizeInternalTaskInput) (*iam.AuthorizedInternalTask, error) {
	s.internalInput = input
	return &iam.AuthorizedInternalTask{AuthorizationID: input.AuthorizationID, ExecutionID: input.ExecutionID,
		TenantID: input.TenantID, Audience: "ontology", InternalTask: input.InternalTask, Attempt: input.Attempt,
		ExpiresAt: time.Now().Add(time.Minute)}, nil
}

func (service *fakeExecutionAuthorizationService) IssueFromServiceDefinition(
	_ context.Context,
	input iam.IssueExecutionAuthorizationFromServiceDefinitionInput,
) (*iam.IssuedExecutionAuthorization, error) {
	service.issueFromServiceDefinition = input
	definitionID := input.DefinitionID
	definitionVersion := input.DefinitionVersion
	return &iam.IssuedExecutionAuthorization{
		ID: 93, ExecutionID: input.ExecutionID, Audience: "duckdb",
		Accesses: input.Accesses, ExpiresAt: time.Now().UTC().Add(time.Minute),
		ActorPrincipalID: 7, TenantID: input.TenantID, TenantMembershipID: 8, IssuedAuthorizationVersion: 3,
		SourceType: "service_definition", SourceDefinitionID: &definitionID,
		SourceDefinitionVersion: &definitionVersion,
	}, nil
}

func (service *fakeExecutionAuthorizationService) IssueFromExecution(
	_ context.Context,
	input iam.IssueExecutionAuthorizationFromExecutionInput,
) (*iam.IssuedExecutionAuthorization, error) {
	service.issueFromExecution = input
	return &iam.IssuedExecutionAuthorization{
		ID: 92, ExecutionID: input.ExecutionID, Audience: input.Audience,
		Accesses: []iam.ExecutionEngineAccessScope{{EngineID: 12, Effects: []string{"read"}}}, ExpiresAt: time.Now().UTC().Add(time.Minute),
		ActorPrincipalID: 7, TenantID: input.TenantID, TenantMembershipID: 8, IssuedAuthorizationVersion: 3,
	}, nil
}

func (service *fakeExecutionAuthorizationService) Issue(
	_ context.Context,
	input iam.IssueExecutionAuthorizationInput,
) (*iam.IssuedExecutionAuthorization, error) {
	service.issueInput = input
	return &iam.IssuedExecutionAuthorization{
		ID: 91, ExecutionID: input.ExecutionID, Audience: input.Audience,
		Accesses: []iam.ExecutionEngineAccessScope{{EngineID: 12, Effects: []string{"read"}}}, ExpiresAt: time.Now().UTC().Add(time.Minute),
		ActorPrincipalID: 7, TenantID: 5, TenantMembershipID: 8, IssuedAuthorizationVersion: 3,
	}, nil
}

func (service *fakeExecutionAuthorizationService) AuthorizeEngineAccess(
	_ context.Context,
	input iam.AuthorizeExecutionEngineAccessInput,
) (*iam.AuthorizedExecutionEngineAccess, error) {
	service.consumeInput = input
	audience, expiry := "develop", time.Now().UTC().Add(time.Minute)
	if input.ServiceClientID == "addp-transfer" {
		audience = "transfer"
		if !service.transferExpiry.IsZero() {
			expiry = service.transferExpiry
		}
	}
	return &iam.AuthorizedExecutionEngineAccess{
		AuthorizationID: input.AuthorizationID, ExecutionID: input.ExecutionID,
		Audience: audience, EngineID: input.EngineID, Effects: input.RequiredEffects,
		DevelopSQLWrite: len(input.RequiredEffects) == 1 && input.RequiredEffects[0] == "write",
		TenantID:        input.TenantID, ExpiresAt: expiry,
	}, nil
}

type fakeExecutionEngineResolver struct{}

func (fakeExecutionEngineResolver) GetForExecution(id, tenantID uint) (*models.Engine, error) {
	return &models.Engine{ID: id, TenantID: &tenantID, ConnectionInfo: models.ConnectionInfo{"password": "plain"}}, nil
}

func TestIAMExecutionAuthorizationHandlerUsesUserAndServiceActors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	executionID := "9a21ab1a-2900-42a5-ae91-821339b3fcdd"
	fakeService := &fakeExecutionAuthorizationService{}
	handler, err := NewIAMExecutionAuthorizationHandler(fakeService, fakeExecutionEngineResolver{})
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/api/v1/system/auth/execution-authorizations", handler.Issue)
	router.POST("/api/v1/system/execution-authorizations/:id/engine-accesses", func(c *gin.Context) {
		if err := sharedauth.SetAuthContextForGin(c, testIAMServiceActorContext("tenant", "addp-develop")); err != nil {
			t.Fatal(err)
		}
		c.Next()
	}, handler.AuthorizeEngineAccess)

	issue := performIAMJSONRequest(t, router, http.MethodPost, "/api/v1/system/auth/execution-authorizations", map[string]any{
		"audience": "develop", "execution_id": executionID,
		"accesses": []map[string]any{{"engine_id": "12", "effects": []string{"read"}}}, "expires_in": 600,
	}, map[string]string{"Authorization": "Bearer addp_at_user"})
	if issue.Code != http.StatusCreated || fakeService.issueInput.SourceAccessToken != "addp_at_user" ||
		fakeService.issueInput.ExecutionID != uuid.MustParse(executionID) {
		t.Fatalf("issue status=%d input=%#v body=%s", issue.Code, fakeService.issueInput, issue.Body.String())
	}

	consume := performIAMJSONRequest(t, router, http.MethodPost, "/api/v1/system/execution-authorizations/91/engine-accesses", map[string]any{
		"execution_id": executionID, "engine_id": "12", "required_effects": []string{"read"},
	}, nil)
	if consume.Code != http.StatusOK || fakeService.consumeInput.ServiceClientID != "addp-develop" ||
		fakeService.consumeInput.AuthorizationID != 91 || fakeService.consumeInput.EngineID != 12 {
		t.Fatalf("consume status=%d input=%#v body=%s", consume.Code, fakeService.consumeInput, consume.Body.String())
	}
	var response IAMExecutionEngineAccessResponse
	if err := json.Unmarshal(consume.Body.Bytes(), &response); err != nil || response.Engine == nil ||
		response.Engine.ConnectionInfo["password"] != "plain" {
		t.Fatalf("consume response=%#v error=%v", response, err)
	}
	denied := performIAMJSONRequest(t, router, http.MethodPost, "/api/v1/system/execution-authorizations/91/engine-accesses", map[string]any{
		"execution_id": executionID, "engine_id": "12", "required_effects": []string{"write"},
	}, nil)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("unproven write status=%d", denied.Code)
	}
}

func TestIAMExecutionAuthorizationHandlerParsesCurrentLeaseBoundary(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fakeService := &fakeExecutionAuthorizationService{}
	handler, err := NewIAMExecutionAuthorizationHandler(fakeService, fakeExecutionEngineResolver{})
	if err != nil {
		t.Fatal(err)
	}
	handler.engineAccess = &engineaccess.Service{}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if err := sharedauth.SetAuthContextForGin(c, testIAMServiceActorContext("tenant", "addp-transfer")); err != nil {
			t.Fatal(err)
		}
		c.Next()
	})
	router.POST("/api/v1/system/runtime/execution-authorizations", handler.IssueFromExecution)
	router.POST("/api/v1/system/execution-authorizations/:id/engine-accesses", handler.AuthorizeEngineAccess)
	parentExecutionID := uuid.NewString()
	executionID := uuid.NewString()
	leaseToken := uuid.New()
	response := performIAMJSONRequest(t, router, http.MethodPost, "/api/v1/system/runtime/execution-authorizations", map[string]any{
		"parent_execution_id": parentExecutionID, "audience": "transfer", "execution_id": executionID,
		"attempt": 3, "lease_token": leaseToken.String(),
		"accesses": []map[string]any{{"engine_id": "12", "effects": []string{"read"}}}, "expires_in": 60,
	}, nil)
	if response.Code != http.StatusCreated || fakeService.issueFromExecution.TransferCheck == nil || fakeService.issueFromExecution.Attempt != 3 ||
		fakeService.issueFromExecution.LeaseToken != leaseToken || fakeService.issueFromExecution.ServiceClientID != "addp-transfer" {
		t.Fatalf("issue from execution status=%d input=%#v body=%s", response.Code, fakeService.issueFromExecution, response.Body.String())
	}

	consume := performIAMJSONRequest(t, router, http.MethodPost, "/api/v1/system/execution-authorizations/92/engine-accesses", map[string]any{
		"execution_id": executionID, "engine_id": "12", "required_effects": []string{"read"},
	}, nil)
	if consume.Code != http.StatusOK || fakeService.consumeInput.TransferCheck == nil {
		t.Fatal("missing Transfer check during connection redemption", consume.Code)
	}

	fakeService.transferExpiry = time.Now().Add(-time.Second)
	late := performIAMJSONRequest(t, router, http.MethodPost, "/api/v1/system/execution-authorizations/92/engine-accesses", map[string]any{
		"execution_id": executionID, "engine_id": "12", "required_effects": []string{"read"},
	}, nil)
	if late.Code != http.StatusForbidden || strings.Contains(late.Body.String(), "plain") {
		t.Fatal("expired Transfer response returned engine credentials", late.Code)
	}
	invalid := performIAMJSONRequest(t, router, http.MethodPost, "/api/v1/system/runtime/execution-authorizations", map[string]any{
		"parent_execution_id": parentExecutionID, "audience": "transfer", "execution_id": uuid.NewString(),
		"attempt": 3, "accesses": []map[string]any{{"engine_id": "12", "effects": []string{"read"}}}, "expires_in": 60,
	}, nil)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("partial lease boundary status=%d body=%s", invalid.Code, invalid.Body.String())
	}
}

func (s *fakeExecutionAuthorizationService) ResolveSubjectRoles(_ context.Context, input iam.ResolveExecutionSubjectRolesInput) (*execution.SubjectRoles, error) {
	s.rolesInput = input
	return &execution.SubjectRoles{RoleKeys: []string{"tenant.data_engineer"}}, nil
}

func (s *fakeExecutionAuthorizationService) AuthorizeCleanup(_ context.Context, input iam.AuthorizeCleanupInput) (*iam.AuthorizedCleanup, error) {
	s.cleanupInput = input
	return &iam.AuthorizedCleanup{AuthorizationID: input.AuthorizationID, ExecutionID: input.ExecutionID, TenantID: input.TenantID, Stage: input.Stage, Attempt: input.Attempt, Scope: input.Scope, ExpiresAt: time.Now().Add(time.Minute)}, nil
}

func (s *fakeExecutionAuthorizationService) AuthorizeCleanupEngineConnection(ctx context.Context, input iam.AuthorizeCleanupInput, engineID int64, read func(context.Context, *gorm.DB, uint, uint) error) (*iam.AuthorizedCleanupEngineConnection, error) {
	s.cleanupInput = input
	if err := read(ctx, nil, uint(engineID), uint(input.TenantID)); err != nil {
		return nil, err
	}
	return &iam.AuthorizedCleanupEngineConnection{Access: &iam.AuthorizedCleanup{AuthorizationID: input.AuthorizationID, ExecutionID: input.ExecutionID, TenantID: input.TenantID, Stage: "effect", Attempt: input.Attempt, Scope: input.Scope, ExpiresAt: time.Now().Add(time.Minute)}, EngineID: engineID}, nil
}
func (fakeExecutionEngineResolver) GetForCleanupConnection(_ context.Context, _ *gorm.DB, id, tenantID uint) (*models.Engine, error) {
	return &models.Engine{ID: id, TenantID: &tenantID, EngineType: "postgresql", LifecycleState: "deleting", ConnectionInfo: models.ConnectionInfo{"password": "plain", "database": "fixture"}}, nil
}
