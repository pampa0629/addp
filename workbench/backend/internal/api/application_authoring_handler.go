package api

import (
	"net/http"
	"strings"

	commonapi "github.com/addp/common/api"
	commoni18n "github.com/addp/common/middleware/i18n"
	requestidmiddleware "github.com/addp/common/middleware/requestid"
	workbenchi18n "github.com/addp/workbench/i18n"
	"github.com/addp/workbench/internal/models"
	"github.com/addp/workbench/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type ApplicationAuthoringHandler struct {
	authoring *service.ApplicationAuthoringService
}

func NewApplicationAuthoringHandler(authoring *service.ApplicationAuthoringService) *ApplicationAuthoringHandler {
	return &ApplicationAuthoringHandler{authoring: authoring}
}

// CreateWorkspace creates an empty external AI application workspace.
// @Summary 创建外部 AI 应用工作区 | Create an external AI application workspace
// @Description 创建不含可运行组件的空工作区，外部工具完成声明式工件后再回流 Workbench | Create an empty workspace without runnable components; external tools submit a declarative artifact back to Workbench
// @Tags Workbench Application Authoring
// @Accept json
// @Produce json
// @Param request body models.ApplicationAuthoringWorkspaceCreateRequest true "工作区名称和说明 | Workspace name and description"
// @Success 201 {object} models.ApplicationAuthoringWorkspaceResponse
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["workbench.data_application.create"]
// @Router /application_workspaces [post]
// @Security BearerAuth
func (h *ApplicationAuthoringHandler) CreateWorkspace(c *gin.Context) {
	tenantID, userID, ok := actor(c)
	if !ok {
		return
	}
	var input models.ApplicationAuthoringWorkspaceCreateRequest
	if err := commonapi.BindOptionalJSONStrict(c, &input); err != nil {
		respondError(c, service.ErrInvalidDataApplication)
		return
	}
	response, err := h.authoring.CreateWorkspace(tenantID, userID, input)
	if err != nil {
		respondApplicationAuthoringError(c, err)
		return
	}
	commonapi.RespondCreated(c, response)
}

// GetWorkspace returns the current workspace and capability manifest.
// @Summary 获取外部 AI 应用工作区 | Get an external AI application workspace
// @Tags Workbench Application Authoring
// @Produce json
// @Param id path string true "Workspace UUID"
// @Success 200 {object} models.ApplicationAuthoringWorkspaceResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["workbench.data_application.update"]
// @Router /application_workspaces/{id} [get]
// @Security BearerAuth
func (h *ApplicationAuthoringHandler) GetWorkspace(c *gin.Context) {
	tenantID, userID, workspaceID, ok := authoringActor(c)
	if !ok {
		return
	}
	response, err := h.authoring.GetWorkspace(tenantID, userID, workspaceID)
	if err != nil {
		respondApplicationAuthoringError(c, err)
		return
	}
	commonapi.RespondSuccess(c, response)
}

// ValidateArtifact validates an external AI artifact without changing a workspace or draft.
// @Summary 校验外部 AI 应用工件 | Validate an external AI application artifact
// @Description 只校验和归一化工件，不写入 Data Application 草稿 | Validate and normalize the artifact without writing the Data Application draft
// @Tags Workbench Application Authoring
// @Accept json
// @Produce json
// @Param id path string true "Workspace UUID"
// @Param request body models.ApplicationArtifact true "Declarative application artifact"
// @Success 200 {object} models.ApplicationArtifactValidationResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["workbench.data_application.update"]
// @Router /application_workspaces/{id}/artifacts/validate [post]
// @Security BearerAuth
func (h *ApplicationAuthoringHandler) ValidateArtifact(c *gin.Context) {
	tenantID, userID, workspaceID, ok := authoringActor(c)
	if !ok {
		return
	}
	var artifact models.ApplicationArtifact
	if err := commonapi.BindOptionalJSONStrict(c, &artifact); err != nil {
		respondApplicationAuthoringError(c, service.ErrInvalidApplicationArtifact)
		return
	}
	response := h.authoring.Validate(c.Request.Context(), tenantID, userID, workspaceID, authoringDescriptorRequest(c), artifact)
	commonapi.RespondSuccess(c, response)
}

// ImportArtifact validates and writes an external AI artifact into a Data Application draft.
// @Summary 导入外部 AI 应用工件 | Import an external AI application artifact
// @Description 校验通过后创建或更新 Data Application 草稿，不自动发布 | Create or update a Data Application draft after validation, without publishing
// @Tags Workbench Application Authoring
// @Accept json
// @Produce json
// @Param id path string true "Workspace UUID"
// @Param request body models.ApplicationArtifact true "Declarative application artifact"
// @Success 201 {object} models.ApplicationArtifactImportResponse
// @Success 200 {object} models.ApplicationArtifactImportResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 503 {object} map[string]interface{}
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["workbench.data_application.update"]
// @Router /application_workspaces/{id}/artifacts/import [post]
// @Security BearerAuth
func (h *ApplicationAuthoringHandler) ImportArtifact(c *gin.Context) {
	tenantID, userID, workspaceID, ok := authoringActor(c)
	if !ok {
		return
	}
	var artifact models.ApplicationArtifact
	if err := commonapi.BindOptionalJSONStrict(c, &artifact); err != nil {
		respondApplicationAuthoringError(c, service.ErrInvalidApplicationArtifact)
		return
	}
	response, err := h.authoring.Import(c.Request.Context(), tenantID, userID, workspaceID, authoringDescriptorRequest(c), artifact)
	if err != nil {
		respondApplicationAuthoringError(c, err)
		return
	}
	status := http.StatusOK
	if response.Status == "draft_imported" && response.Application.Version == 1 {
		status = http.StatusCreated
	}
	c.JSON(status, response)
}

func authoringActor(c *gin.Context) (int64, int64, string, bool) {
	tenantID, userID, ok := actor(c)
	if !ok {
		return 0, 0, "", false
	}
	id, err := uuid.Parse(strings.TrimSpace(c.Param("id")))
	if err != nil || id == uuid.Nil {
		respondError(c, service.ErrInvalidApplicationArtifact)
		return 0, 0, "", false
	}
	return tenantID, userID, id.String(), true
}

func authoringDescriptorRequest(c *gin.Context) service.DescriptorRequest {
	return service.DescriptorRequest{
		BearerToken:    strings.TrimSpace(strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")),
		AcceptLanguage: c.GetHeader("Accept-Language"),
		RequestID:      requestidmiddleware.FromGinContext(c),
	}
}

func respondApplicationAuthoringError(c *gin.Context, err error) {
	switch err {
	case service.ErrApplicationAuthoringWorkspaceNotFound:
		c.JSON(http.StatusNotFound, gin.H{"error": commoni18n.T(c, workbenchi18n.MsgDataApplicationNotFound)})
	case service.ErrApplicationAuthoringWorkspaceVersionConflict:
		c.JSON(http.StatusConflict, gin.H{"error": "application authoring workspace version conflict", "error_code": "workbench_application_authoring_version_conflict"})
	case service.ErrInvalidApplicationArtifact:
		respondError(c, service.ErrInvalidDataApplication)
	default:
		respondError(c, err)
	}
}
