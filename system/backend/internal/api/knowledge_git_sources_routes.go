package api

import (
	"errors"
	"net/http"

	commonapi "github.com/addp/common/api"
	"github.com/addp/system/internal/authorization"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/middleware"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
)

type knowledgeGitHandler struct {
	service *engineaccess.Service
	engines *service.EngineService
}

func registerKnowledgeGitRoutes(api *gin.RouterGroup, runtime *IAMRuntime, svc *engineaccess.Service, engines *service.EngineService) error {
	if api == nil || runtime == nil || runtime.Authentication == nil || runtime.UserAccessCredential == nil || runtime.ServiceCredential == nil || svc == nil {
		return errors.New("knowledge Git permission dependencies required")
	}
	tenant, err := middleware.NewIAMContextGuard("tenant")
	if err != nil {
		return err
	}
	group := api.Group("/engines/:id/access_grants/knowledge-git-sources")
	group.Use(runtime.Authentication, runtime.UserAccessCredential, tenant)
	h := knowledgeGitHandler{svc, engines}
	create, err := middleware.NewIAMPermissionGuard(authorization.PermissionSystemEngineAccessGrantCreate)
	if err != nil {
		return err
	}
	read, err := middleware.NewIAMPermissionGuard(authorization.PermissionSystemEngineAccessGrantRead)
	if err != nil {
		return err
	}
	revoke, err := middleware.NewIAMPermissionGuard(authorization.PermissionSystemEngineAccessGrantRevoke)
	if err != nil {
		return err
	}
	machine, err := middleware.NewIAMServiceContextGuard("tenant")
	if err != nil {
		return err
	}
	client, err := middleware.NewIAMClientGuard("addp-knowledge")
	if err != nil {
		return err
	}
	execute, err := middleware.NewIAMPermissionGuard("system.execution_authorization.execute")
	if err != nil {
		return err
	}
	api.POST("/knowledge/git-source-checks", runtime.Authentication, runtime.ServiceCredential, machine, client, execute, h.check)
	api.POST("/knowledge/git-sync-accesses", runtime.Authentication, runtime.ServiceCredential, machine, client, execute, h.syncAccess)
	group.POST("", create, h.issue)
	group.GET("/:revision", read, h.inspect)
	group.POST("/:revision/revoke", revoke, h.revoke)
	return nil
}

// @Summary 批准知识库单文件 Git 索引来源 | Approve one library Git indexing source
// @Description 仅为一个发布版本登记许可，不产生个人读取权限。 | Record approval for one revision without granting user access.
// @Tags 源数据授权 | Source Data Grants
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "引擎 ID | Engine ID"
// @Param request body engineaccess.ApproveKnowledgeGitSource true "发布范围和期限 | Publication scope and expiry"
// @Success 201 {object} engineaccess.KnowledgeGitSource
// @Failure 400,401,403,404,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_access_grant.create"]
// @Router /engines/{id}/access_grants/knowledge-git-sources [post]
func (h knowledgeGitHandler) issue(c *gin.Context) {
	a, id, ok := engineAccessActor(c)
	if !ok {
		return
	}
	var req engineaccess.ApproveKnowledgeGitSource
	if bindManagerFileRequest(c, &req, "revision", "library_id", "initial_generation", "item_id", "item_fingerprint",
		"connection_version", "source_format", "expiry_mode", "expires_at", "reason") != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	row, err := h.service.IssueKnowledgeGitSource(c.Request.Context(), a, id, req)
	if err != nil {
		respondIndependentGrantError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, row)
}

// @Summary 查看知识库 Git 来源许可记录 | Inspect a library Git source approval
// @Description 返回批准和撤销记录，实际执行仍需核验当前范围。 | Return recorded approval and withdrawal. Execution requires fresh scope checks.
// @Tags 源数据授权 | Source Data Grants
// @Produce json
// @Security BearerAuth
// @Param id path string true "引擎 ID | Engine ID"
// @Param revision path string true "发布版本 | Publication revision"
// @Success 200 {object} engineaccess.KnowledgeGitSource
// @Failure 400,401,403,404,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_access_grant.read"]
// @Router /engines/{id}/access_grants/knowledge-git-sources/{revision} [get]
func (h knowledgeGitHandler) inspect(c *gin.Context) {
	a, id, ok := engineAccessActor(c)
	if !ok {
		return
	}
	if c.Request.URL.RawQuery != "" {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	row, err := h.service.KnowledgeGitSource(c.Request.Context(), a, id, c.Param("revision"))
	if err != nil {
		respondIAMError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, row)
}

// @Summary 撤销知识库 Git 来源许可 | Revoke a library Git source approval
// @Description 只撤销指定发布版本。 | Withdraw only the specified publication revision.
// @Tags 源数据授权 | Source Data Grants
// @Accept json
// @Security BearerAuth
// @Param id path string true "引擎 ID | Engine ID"
// @Param revision path string true "发布版本 | Publication revision"
// @Param request body RevokeEngineAccessGrantRequest true "撤销原因 | Revocation reason"
// @Success 204 "已撤销 | Revoked"
// @Failure 400,401,403,404,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_access_grant.revoke"]
// @Router /engines/{id}/access_grants/knowledge-git-sources/{revision}/revoke [post]
func (h knowledgeGitHandler) revoke(c *gin.Context) {
	a, id, ok := engineAccessActor(c)
	if !ok {
		return
	}
	var req RevokeEngineAccessGrantRequest
	if bindManagerFileRequest(c, &req, "reason") != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	if err := h.service.RevokeKnowledgeGitSource(c.Request.Context(), a, id, c.Param("revision"), req.Reason); err != nil {
		respondIndependentGrantError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// KnowledgeGitCheck contains the published, externally visible identity only.
type KnowledgeGitCheck struct {
	Revision          string `json:"revision"`
	LibraryID         int64  `json:"library_id"`
	EngineID          int64  `json:"engine_id"`
	InitialGeneration string `json:"initial_generation"`
	ItemID            int64  `json:"item_id"`
	ItemFingerprint   string `json:"item_fingerprint"`
	SourceFormat      string `json:"source_format"`
}

// @Summary 核对知识库 Git 许可 | Check a Knowledge Git source approval
// @Description 仅租户内 Knowledge 服务可核对指定发布版本。不签发执行授权，不返回原件。 | Tenant Knowledge only. This check grants no execution or content access.
// @Tags 源数据授权 | Source Data Grants
// @Accept json
// @Security BearerAuth
// @Param request body KnowledgeGitCheck true "知识库发布记录 | Knowledge publication"
// @Success 204 "许可当前有效 | Current approval matches"
// @Failure 400,401,403,404,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.execution_authorization.execute"]
// @Router /knowledge/git-source-checks [post]
func (h knowledgeGitHandler) check(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	_, tenant, ok := knowledgeMachine(c)
	if !ok {
		return
	}
	var req KnowledgeGitCheck
	if bindManagerFileRequest(c, &req, "revision", "library_id", "engine_id", "item_id", "initial_generation", "item_fingerprint", "source_format") != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	scope := engineaccess.KnowledgeGitScope{Revision: req.Revision, LibraryID: req.LibraryID, InitialGeneration: req.InitialGeneration,
		ItemID: req.ItemID, ItemFingerprint: req.ItemFingerprint, SourceFormat: req.SourceFormat}
	if err := h.service.CheckKnowledgeGitSource(c.Request.Context(), int64(tenant), req.EngineID, scope); err != nil {
		respondIndependentGrantError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func knowledgeMachine(c *gin.Context) (uint, uint, bool) {
	actor, tenant, typ, err := iamTenantActor(c)
	current, ok := middleware.IAMAuthContextFromGin(c)
	if err != nil || !ok || typ != string(iam.PrincipalTypeServicePrincipal) || current.Delegation != nil || current.Token.Type != middleware.IAMTokenTypeServiceAccess || current.Client.ClientID == nil || *current.Client.ClientID != "addp-knowledge" {
		respondIAMError(c, commonapi.ErrForbidden)
		return 0, 0, false
	}
	return actor, tenant, true
}
