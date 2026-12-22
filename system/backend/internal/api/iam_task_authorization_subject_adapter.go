package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	commonapi "github.com/addp/common/api"
	commonauth "github.com/addp/common/authorization"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/middleware"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type IAMTaskAuthorizationSubjectRequest struct {
	OwnerModule    string `json:"owner_module"`
	TaskType       string `json:"task_type"`
	TaskRef        string `json:"task_ref"`
	DefinitionHash string `json:"definition_hash"`
}

type IAMResolveTaskSubjectRequest struct {
	IAMTaskAuthorizationSubjectRequest
	AuthorizedAt *time.Time `json:"authorized_at,omitempty"`
}

type IAMTaskAuthorizationSubjectResponse struct {
	ID                            string    `json:"id"`
	OwnerModule                   string    `json:"owner_module"`
	TaskType                      string    `json:"task_type"`
	TaskRef                       string    `json:"task_ref"`
	DefinitionHash                string    `json:"definition_hash"`
	TenantID                      string    `json:"tenant_id"`
	PrincipalID                   string    `json:"principal_id"`
	TenantMembershipID            string    `json:"tenant_membership_id"`
	AuthorizationVersion          string    `json:"authorization_version"`
	ExecutionAuthorizationVersion string    `json:"execution_authorization_version,omitempty"`
	AuthorizedAt                  time.Time `json:"authorized_at"`
}

type taskAuthorizationSubjectService interface {
	Authorize(context.Context, iam.AuthorizeTaskSubjectInput) (*iam.ResolvedTaskAuthorizationSubject, error)
	Resolve(context.Context, iam.ResolveTaskSubjectInput) (*iam.ResolvedTaskAuthorizationSubject, error)
}

type IAMTaskAuthorizationSubjectHandler struct {
	service taskAuthorizationSubjectService
}

func NewIAMTaskAuthorizationSubjectHandler(service taskAuthorizationSubjectService) (*IAMTaskAuthorizationSubjectHandler, error) {
	if service == nil {
		return nil, fmt.Errorf("%w: task authorization subject service is required", commonapi.ErrBadRequest)
	}
	return &IAMTaskAuthorizationSubjectHandler{service: service}, nil
}

// Authorize godoc
// @Summary      授权持久任务主体 | Authorize a persisted task subject
// @Description  从当前 Tenant User AuthContext 为一个版本化任务定义创建或替换任务授权主体，不保存 Access Token | Create or replace a task authorization subject for a versioned task definition from the current tenant user context without storing an access token
// @Tags         认证 | Authentication
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body IAMTaskAuthorizationSubjectRequest true "任务定义身份 | Task definition identity"
// @Success      200 {object} IAMTaskAuthorizationSubjectResponse
// @Failure      400 {object} IAMErrorResponse
// @Failure      401 {object} IAMErrorResponse
// @Failure      403 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.execution_authorization.create"]
// @x-addp-conditional-permissions ["orchestrator.workflow.execute","transfer.task.execute"]
// @Router       /auth/task-authorization-subjects [post]
func (h *IAMTaskAuthorizationSubjectHandler) Authorize(c *gin.Context) {
	var request IAMTaskAuthorizationSubjectRequest
	taskRef, ok := bindTaskAuthorizationSubjectRequest(c, &request, &request.TaskRef)
	if !ok {
		return
	}
	permission := iam.TaskAuthorizationExecutePermission(request.OwnerModule, request.TaskType)
	if permission == "" {
		respondExecutionAuthorizationError(c, commonapi.ErrBadRequest)
		return
	}
	facts, ok := middleware.IAMAuthContextFromGin(c)
	if !ok || !commonauth.HasContextPermissions(facts, permission) {
		respondExecutionAuthorizationError(c, commonapi.ErrForbidden)
		return
	}
	principalID, tenantID, principalType, err := iamTenantActor(c)
	if err != nil || principalType != string(iam.PrincipalTypeUser) {
		if err == nil {
			err = commonapi.ErrForbidden
		}
		respondExecutionAuthorizationError(c, err)
		return
	}
	authContext, exists := middleware.IAMAuthContextFromGin(c)
	if !exists || authContext.Context.TenantMembershipID == nil {
		respondExecutionAuthorizationError(c, commonapi.ErrUnauthorized)
		return
	}
	membershipID, err := parseCanonicalIAMInt64(*authContext.Context.TenantMembershipID)
	if err != nil {
		respondExecutionAuthorizationError(c, commonapi.ErrUnauthorized)
		return
	}
	authorizationVersion, err := parseCanonicalIAMInt64(authContext.Authorization.AuthorizationVersion)
	if err != nil {
		respondExecutionAuthorizationError(c, commonapi.ErrUnauthorized)
		return
	}
	result, err := h.service.Authorize(c.Request.Context(), iam.AuthorizeTaskSubjectInput{
		OwnerModule: request.OwnerModule, TaskType: request.TaskType, TaskRef: taskRef,
		DefinitionHash: request.DefinitionHash, TenantID: int64(tenantID),
		PrincipalID: int64(principalID), TenantMembershipID: membershipID,
		AuthorizationVersion: authorizationVersion,
		Audit:                iamAuditMetadataWithStatus(c, http.StatusOK),
	})
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	c.JSON(http.StatusOK, mapTaskAuthorizationSubject(result))
}

// Resolve godoc
// @Summary      解析定时任务授权主体 | Resolve a scheduled task authorization subject
// @Description  限对应模块解析原任务。Transfer 须提供原授权时间 authorized_at，同时返回保存版本和本次执行版本，原主体失去调度资格返回 403 task_authorization_revoked。 | Only the owning module may resolve the bound task. Transfer requires the original authorized_at and returns saved and current execution versions. Loss of the original actor's eligibility returns 403 task_authorization_revoked.
// @Tags         Runtime 执行授权 | Runtime Execution Authorization
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "任务授权主体 ID | Task authorization subject ID"
// @Param        request body IAMResolveTaskSubjectRequest true "任务定义身份 | Task definition identity"
// @Success      200 {object} IAMTaskAuthorizationSubjectResponse
// @Failure      400 {object} IAMErrorResponse
// @Failure      401 {object} IAMErrorResponse
// @Failure      403 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.task_authorization.execute"]
// @Router       /runtime/task-authorization-subjects/{id}/resolve [post]
func (h *IAMTaskAuthorizationSubjectHandler) Resolve(c *gin.Context) {
	subjectID, err := parseCanonicalIAMInt64(c.Param("id"))
	if err != nil {
		respondExecutionAuthorizationError(c, fmt.Errorf("%w: invalid task authorization subject ID", commonapi.ErrBadRequest))
		return
	}
	var request IAMResolveTaskSubjectRequest
	taskRef, ok := bindTaskAuthorizationSubjectRequest(c, &request, &request.TaskRef)
	if !ok {
		return
	}
	principalID, tenantID, principalType, err := iamTenantActor(c)
	if err != nil || principalType != string(iam.PrincipalTypeServicePrincipal) {
		if err == nil {
			err = commonapi.ErrForbidden
		}
		respondExecutionAuthorizationError(c, err)
		return
	}
	authContext, exists := middleware.IAMAuthContextFromGin(c)
	if !exists || authContext.Client.ClientID == nil {
		respondExecutionAuthorizationError(c, commonapi.ErrUnauthorized)
		return
	}
	result, err := h.service.Resolve(c.Request.Context(), iam.ResolveTaskSubjectInput{
		SubjectID: subjectID, AuthorizedAt: request.AuthorizedAt, OwnerModule: request.OwnerModule, TaskType: request.TaskType,
		TaskRef: taskRef, DefinitionHash: request.DefinitionHash, TenantID: int64(tenantID),
		ServicePrincipalID: int64(principalID), ServiceClientID: *authContext.Client.ClientID,
		Audit: iamAuditMetadataWithStatus(c, http.StatusOK),
	})
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	c.JSON(http.StatusOK, mapTaskAuthorizationSubject(result))
}

func bindTaskAuthorizationSubjectRequest(c *gin.Context, request any, ref *string) (uuid.UUID, bool) {
	if err := commonapi.BindOptionalJSONStrict(c, request); err != nil {
		respondExecutionAuthorizationError(c, fmt.Errorf("%w: invalid task authorization subject request", commonapi.ErrBadRequest))
		return uuid.Nil, false
	}
	taskRef, err := uuid.Parse(*ref)
	if err != nil || taskRef == uuid.Nil || taskRef.String() != *ref {
		respondExecutionAuthorizationError(c, fmt.Errorf("%w: invalid task authorization task_ref", commonapi.ErrBadRequest))
		return uuid.Nil, false
	}
	return taskRef, true
}

func mapTaskAuthorizationSubject(subject *iam.ResolvedTaskAuthorizationSubject) IAMTaskAuthorizationSubjectResponse {
	result := IAMTaskAuthorizationSubjectResponse{
		ID: strconv.FormatInt(subject.ID, 10), OwnerModule: subject.OwnerModule,
		TaskType: subject.TaskType, TaskRef: subject.TaskRef.String(), DefinitionHash: subject.DefinitionHash,
		TenantID: strconv.FormatInt(subject.TenantID, 10), PrincipalID: strconv.FormatInt(subject.PrincipalID, 10),
		TenantMembershipID:   strconv.FormatInt(subject.TenantMembershipID, 10),
		AuthorizationVersion: strconv.FormatInt(subject.AuthorizationVersion, 10),
		AuthorizedAt:         subject.AuthorizedAt.UTC(),
	}
	if subject.ExecutionAuthorizationVersion > 0 {
		result.ExecutionAuthorizationVersion = strconv.FormatInt(subject.ExecutionAuthorizationVersion, 10)
	}
	return result
}
