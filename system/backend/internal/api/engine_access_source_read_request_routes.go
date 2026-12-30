package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/resourcetree"
	"github.com/addp/system/internal/authorization"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/middleware"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type sourceReadRequestService interface {
	CreateSourceReadRequest(context.Context, engineaccess.SourceReadRequestInput) (*engineaccess.SourceReadRequestResult, error)
	GetSourceReadRequest(context.Context, engineaccess.Actor, uuid.UUID) (*engineaccess.SourceReadRequest, error)
	ListSourceReadRequests(context.Context, engineaccess.Actor, *int64, string, int, int) ([]engineaccess.SourceReadRequest, int64, error)
	CancelSourceReadRequest(context.Context, engineaccess.Actor, uuid.UUID, iam.AuditMetadata) (*engineaccess.SourceReadRequest, error)
	ApproveSourceReadRequest(context.Context, engineaccess.SourceReadRequestDecisionInput) (*engineaccess.SourceReadRequestDecisionResult, error)
	RejectSourceReadRequest(context.Context, engineaccess.SourceReadRequestDecisionInput) (*engineaccess.SourceReadRequestDecisionResult, error)
}

type SourceReadRequestHandler struct{ service sourceReadRequestService }

type CreateSourceReadRequestRequest struct {
	EngineID  string `json:"engine_id" binding:"required"`
	ItemID    string `json:"item_id" binding:"required"`
	Locator   string `json:"locator" binding:"required"`
	LibraryID string `json:"library_id,omitempty"`
	Purpose   string `json:"purpose" binding:"required"`
	Reason    string `json:"reason" binding:"required"`
}

type SourceReadRequestResponse struct {
	RequestID             string  `json:"request_id"`
	EngineID              string  `json:"engine_id"`
	ItemID                string  `json:"item_id"`
	LibraryID             *string `json:"library_id,omitempty"`
	Locator               string  `json:"locator"`
	Purpose               string  `json:"purpose"`
	Reason                string  `json:"reason"`
	RequestedAction       string  `json:"requested_action"`
	ExpiryMode            string  `json:"expiry_mode"`
	Status                string  `json:"status"`
	RequestedAt           string  `json:"requested_at"`
	UpdatedAt             string  `json:"updated_at"`
	RequesterPrincipalID  string  `json:"requester_principal_id,omitempty"`
	RequesterMembershipID string  `json:"requester_membership_id,omitempty"`
}

type DecideSourceReadRequestRequest struct {
	Reason string `json:"reason" binding:"required"`
}

type SourceReadRequestDecisionResponse struct {
	Request SourceReadRequestResponse     `json:"request"`
	Grant   *engineaccess.SourceGrantView `json:"grant,omitempty"`
}

func RegisterSourceReadRequestRoutes(api *gin.RouterGroup, runtime *IAMRuntime, handler *SourceReadRequestHandler) error {
	if api == nil || runtime == nil || runtime.Authentication == nil || runtime.UserAccessCredential == nil || handler == nil || handler.service == nil {
		return errors.New("source read request route dependencies required")
	}
	tenant, err := middleware.NewIAMContextGuard("tenant")
	if err != nil {
		return err
	}
	catalog, err := middleware.NewIAMPermissionGuard(engineaccess.MetaCatalogReadPermission)
	if err != nil {
		return err
	}
	routes := api.Group("/source-read-requests")
	routes.Use(runtime.Authentication, runtime.UserAccessCredential, tenant, catalog)
	routes.POST("", handler.Create)
	routes.GET("/:request_id", handler.Get)
	routes.DELETE("/:request_id", handler.Cancel)
	decisionRoutes := api.Group("/source-read-requests")
	decisionRoutes.Use(runtime.Authentication, runtime.UserAccessCredential, tenant)
	grantCreate, err := middleware.NewIAMPermissionGuard(authorization.PermissionSystemEngineAccessGrantCreate)
	if err != nil {
		return err
	}
	grantApprove, err := middleware.NewIAMPermissionGuard(authorization.PermissionSystemEngineAccessGrantApprove)
	if err != nil {
		return err
	}
	decisionRoutes.POST("/:request_id/approve", grantCreate, grantApprove, handler.Approve)
	decisionRoutes.POST("/:request_id/reject", grantApprove, handler.Reject)
	decisionRoutes.GET("", grantApprove, handler.List)
	return nil
}

// Create godoc
// @Summary 申请原始数据读取权限 | Request original source-data read access
// @Description 登记当前用户对一个精确文档来源的读取意图。该接口不读取原件、不返回凭据、不直接签发 Grant；审批由 System 的授权办理流程完成。调用方必须拥有 Meta 目录读取权限。 | Registers a current user's intent to read one exact document source. It reads no source bytes, returns no credential and does not issue a Grant. Approval remains in System's grant workflow. The caller must have Meta catalog-read permission.
// @Tags 源数据读取申请 | Source Data Read Requests
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body CreateSourceReadRequestRequest true "精确来源和申请用途 | Exact source and request purpose"
// @Success 201 {object} SourceReadRequestResponse "新建申请 | Created request"
// @Success 200 {object} SourceReadRequestResponse "已有待审批申请 | Existing pending request"
// @Failure 400,401,403,404,409,500,503 {object} IAMErrorResponse "请求失败 | Request failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["meta.catalog.read"]
// @Router /source-read-requests [post]
func (h *SourceReadRequestHandler) Create(c *gin.Context) {
	if c.Request.URL.RawQuery != "" {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	var request CreateSourceReadRequestRequest
	if commonapi.BindOptionalJSONStrict(c, &request) != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	engineID, err := parseIAMDecimalID(request.EngineID)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	itemID, err := parseIAMDecimalID(request.ItemID)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	path, canonicalLocator, err := parseSourceReadRequestLocator(request.Locator, engineID, itemID)
	if err != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	var libraryID *int64
	if strings.TrimSpace(request.LibraryID) != "" {
		value, parseErr := parseIAMDecimalID(request.LibraryID)
		if parseErr != nil {
			respondIAMError(c, parseErr)
			return
		}
		libraryID = &value
	}
	actor, err := engineDelegationActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	result, err := h.service.CreateSourceReadRequest(c.Request.Context(), engineaccess.SourceReadRequestInput{
		Actor: actor, RequestID: uuid.New(), EngineID: engineID, ItemID: itemID, CatalogPath: path,
		SourceLocator: canonicalLocator, LibraryID: libraryID, Purpose: request.Purpose, Reason: request.Reason,
		Audit: iamAuditMetadataWithStatus(c, http.StatusCreated),
	})
	if err != nil {
		respondSourceReadRequestError(c, err)
		return
	}
	status := http.StatusCreated
	if !result.Created {
		status = http.StatusOK
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(status, mapSourceReadRequest(*result.Request))
}

// Get godoc
// @Summary 查询原始数据读取申请 | Get source-read request
// @Description 仅返回当前申请人的摘要状态。approved 不是访问令牌，实际预览、关联、刷新和检索仍须重新核验当前 Grant。 | Returns only the current requester's summary state. approved is not an access token; preview, linking, refresh and search still recheck the current Grant.
// @Tags 源数据读取申请 | Source Data Read Requests
// @Produce json
// @Security BearerAuth
// @Param request_id path string true "申请编号 | Request ID"
// @Success 200 {object} SourceReadRequestResponse "申请状态 | Request state"
// @Failure 400,401,403,404,500 {object} IAMErrorResponse "请求失败 | Request failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["meta.catalog.read"]
// @Router /source-read-requests/{request_id} [get]
func (h *SourceReadRequestHandler) Get(c *gin.Context) {
	actor, err := engineDelegationActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	id, err := uuid.Parse(c.Param("request_id"))
	if err != nil || id == uuid.Nil || id.String() != c.Param("request_id") {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	row, err := h.service.GetSourceReadRequest(c.Request.Context(), actor, id)
	if err != nil {
		respondSourceReadRequestError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, mapSourceReadRequest(*row))
}

// Cancel godoc
// @Summary 撤回待审批的原始数据读取申请 | Cancel pending source-read request
// @Description 申请人只能撤回 pending 申请。撤回不会撤销已经签发的 Grant。 | The requester may cancel only a pending request. Cancellation never revokes an already issued Grant.
// @Tags 源数据读取申请 | Source Data Read Requests
// @Produce json
// @Security BearerAuth
// @Param request_id path string true "申请编号 | Request ID"
// @Success 200 {object} SourceReadRequestResponse "已撤回申请 | Cancelled request"
// @Failure 400,401,403,404,409,500 {object} IAMErrorResponse "请求失败 | Request failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["meta.catalog.read"]
// @Router /source-read-requests/{request_id} [delete]
func (h *SourceReadRequestHandler) Cancel(c *gin.Context) {
	actor, err := engineDelegationActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	id, err := uuid.Parse(c.Param("request_id"))
	if err != nil || id == uuid.Nil || id.String() != c.Param("request_id") {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	row, err := h.service.CancelSourceReadRequest(c.Request.Context(), actor, id, iamAuditMetadataWithStatus(c, http.StatusOK))
	if err != nil {
		respondSourceReadRequestError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, mapSourceReadRequest(*row))
}

// List godoc
// @Summary 查看待办理的源数据读取申请 | List source-read requests for fulfillment
// @Description 仅返回当前租户的申请摘要，不读取原件、不返回凭据。需要源授权办理权限，可按引擎和状态筛选。 | Returns request summaries for the current tenant only. It performs no source IO and returns no credentials. Requires source-access approval permission and supports engine and status filters.
// @Tags 源数据读取申请 | Source Data Read Requests
// @Produce json
// @Security BearerAuth
// @Param engine_id query string false "引擎编号 | Engine ID"
// @Param status query string false "申请状态 | Request status" Enums(pending,approved,rejected,expired,cancelled)
// @Param page query int false "页码 | Page" default(1)
// @Param page_size query int false "每页条数 | Page size" default(20) maximum(100)
// @Success 200 {object} object{data=[]SourceReadRequestResponse,total=int64,page=int,page_size=int,total_pages=int} "申请摘要 | Request summaries"
// @Failure 400,401,403,500 {object} IAMErrorResponse "请求失败 | Request failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_access_grant.approve"]
// @Router /source-read-requests [get]
func (h *SourceReadRequestHandler) List(c *gin.Context) {
	actor, err := engineDelegationActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	page, size := 1, 20
	var engineID *int64
	status := ""
	for key, values := range query {
		if len(values) != 1 {
			respondIAMError(c, commonapi.ErrBadRequest)
			return
		}
		switch key {
		case "engine_id":
			value, parseErr := parseIAMDecimalID(values[0])
			if parseErr != nil {
				respondIAMError(c, parseErr)
				return
			}
			engineID = &value
		case "status":
			status = values[0]
		case "page", "page_size":
			value, parseErr := strconv.Atoi(values[0])
			if parseErr != nil || value < 1 || value > 100 {
				respondIAMError(c, commonapi.ErrBadRequest)
				return
			}
			if key == "page" {
				page = value
			} else {
				size = value
			}
		default:
			respondIAMError(c, commonapi.ErrBadRequest)
			return
		}
	}
	rows, total, err := h.service.ListSourceReadRequests(c.Request.Context(), actor, engineID, status, page, size)
	if err != nil {
		respondSourceReadRequestError(c, err)
		return
	}
	data := make([]SourceReadRequestResponse, 0, len(rows))
	for _, row := range rows {
		data = append(data, mapSourceReadRequest(row))
	}
	totalPages := 0
	if total > 0 {
		totalPages = int((total + int64(size) - 1) / int64(size))
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"data": data, "total": total, "page": page, "page_size": size, "total_pages": totalPages})
}

func parseSourceReadRequestDecision(c *gin.Context) (uuid.UUID, string, bool) {
	id, err := uuid.Parse(c.Param("request_id"))
	if err != nil || id == uuid.Nil || id.String() != c.Param("request_id") {
		respondIAMError(c, commonapi.ErrBadRequest)
		return uuid.Nil, "", false
	}
	var request DecideSourceReadRequestRequest
	if c.Request.URL.RawQuery != "" || commonapi.BindOptionalJSONStrict(c, &request) != nil || strings.TrimSpace(request.Reason) == "" || len([]rune(strings.TrimSpace(request.Reason))) > 2000 {
		respondIAMError(c, commonapi.ErrBadRequest)
		return uuid.Nil, "", false
	}
	return id, strings.TrimSpace(request.Reason), true
}

// Approve godoc
// @Summary 审批源数据读取申请并签发授权 | Approve a source-read request and issue the Grant
// @Description 当前租户授权办理人将申请转为既有精确源读取 Grant。申请状态与 Grant 在同一事务中提交；审批不会返回源凭据。 | A tenant authorization operator turns the request into the existing exact-source read Grant. The request status and Grant commit in one transaction; no source credential is returned.
// @Tags 源数据读取申请 | Source Data Read Requests
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request_id path string true "申请编号 | Request ID"
// @Param request body DecideSourceReadRequestRequest true "审批原因 | Approval reason"
// @Success 200 {object} SourceReadRequestDecisionResponse "已审批并签发 | Approved and issued"
// @Failure 400,401,403,404,409,500,503 {object} IAMErrorResponse "请求失败 | Request failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_access_grant.create","system.engine_access_grant.approve"]
// @Router /source-read-requests/{request_id}/approve [post]
func (h *SourceReadRequestHandler) Approve(c *gin.Context) {
	actor, err := engineDelegationActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	id, reason, ok := parseSourceReadRequestDecision(c)
	if !ok {
		return
	}
	result, err := h.service.ApproveSourceReadRequest(c.Request.Context(), engineaccess.SourceReadRequestDecisionInput{Actor: actor, RequestID: id, Reason: reason, Audit: iamAuditMetadataWithStatus(c, http.StatusOK)})
	if err != nil {
		respondSourceReadRequestError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, SourceReadRequestDecisionResponse{Request: mapSourceReadRequest(*result.Request), Grant: result.Grant})
}

// Reject godoc
// @Summary 拒绝源数据读取申请 | Reject a source-read request
// @Description 当前租户授权办理人拒绝待审批申请，不改变任何既有 Grant。 | A tenant authorization operator rejects a pending request without changing any existing Grant.
// @Tags 源数据读取申请 | Source Data Read Requests
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request_id path string true "申请编号 | Request ID"
// @Param request body DecideSourceReadRequestRequest true "拒绝原因 | Rejection reason"
// @Success 200 {object} SourceReadRequestDecisionResponse "已拒绝 | Rejected"
// @Failure 400,401,403,404,409,500 {object} IAMErrorResponse "请求失败 | Request failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_access_grant.approve"]
// @Router /source-read-requests/{request_id}/reject [post]
func (h *SourceReadRequestHandler) Reject(c *gin.Context) {
	actor, err := engineDelegationActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	id, reason, ok := parseSourceReadRequestDecision(c)
	if !ok {
		return
	}
	result, err := h.service.RejectSourceReadRequest(c.Request.Context(), engineaccess.SourceReadRequestDecisionInput{Actor: actor, RequestID: id, Reason: reason, Audit: iamAuditMetadataWithStatus(c, http.StatusOK)})
	if err != nil {
		respondSourceReadRequestError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, SourceReadRequestDecisionResponse{Request: mapSourceReadRequest(*result.Request)})
}

func parseSourceReadRequestLocator(raw string, engineID, itemID int64) (plugin.EngineCatalogPath, string, error) {
	locator, err := resourcetree.ParseURI(strings.TrimSpace(raw))
	if err != nil || locator == nil || int64(locator.EngineID) != engineID || locator.ItemID == nil || int64(*locator.ItemID) != itemID || locator.NodeID != nil || len(locator.Path) == 0 {
		return plugin.EngineCatalogPath{}, "", commonapi.ErrBadRequest
	}
	var target plugin.EngineCatalogPath
	switch locator.Type {
	case resourcetree.TypeFile:
		target = plugin.FileItemPath(locator.EngineID, locator.PathString())
	case resourcetree.TypeObject:
		bucket, objectPath, splitErr := plugin.SplitObjectRefPath(locator.PathString())
		if splitErr != nil {
			return plugin.EngineCatalogPath{}, "", commonapi.ErrBadRequest
		}
		target = plugin.ObjectItemPath(locator.EngineID, bucket, objectPath)
	default:
		return plugin.EngineCatalogPath{}, "", commonapi.ErrBadRequest
	}
	if _, err := plugin.RequireFileLeafPath(target); err != nil {
		if _, objectErr := plugin.RequireObjectLeafPath(target); objectErr != nil {
			return plugin.EngineCatalogPath{}, "", commonapi.ErrBadRequest
		}
	}
	return target, locator.ToURI(), nil
}

func mapSourceReadRequest(row engineaccess.SourceReadRequest) SourceReadRequestResponse {
	var libraryID *string
	if row.LibraryID != nil {
		value := strconv.FormatInt(*row.LibraryID, 10)
		libraryID = &value
	}
	return SourceReadRequestResponse{
		RequestID: row.RequestID.String(), EngineID: strconv.FormatInt(row.EngineID, 10), ItemID: strconv.FormatInt(row.ItemID, 10),
		LibraryID: libraryID, Locator: row.SourceLocator, Purpose: row.Purpose, Reason: row.Reason,
		RequestedAction: row.RequestedAction, ExpiryMode: row.ExpiryMode, Status: row.Status,
		RequestedAt: row.RequestedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: row.UpdatedAt.UTC().Format(time.RFC3339Nano),
		RequesterPrincipalID:  strconv.FormatInt(row.RequesterPrincipalID, 10),
		RequesterMembershipID: strconv.FormatInt(row.RequesterMembershipID, 10),
	}
}

func respondSourceReadRequestError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, engineaccess.ErrSourceReadRequestAlreadyGranted):
		c.JSON(http.StatusConflict, gin.H{"error": "当前账号已经拥有该文档的读取授权", "error_code": "source_read_already_granted"})
	case errors.Is(err, engineaccess.ErrSourceReadRequestNotPending):
		c.JSON(http.StatusConflict, gin.H{"error": "只有待审批申请可以撤回", "error_code": "source_read_request_not_pending"})
	case errors.Is(err, engineaccess.ErrAuthorizationBoundaryChanged):
		c.JSON(http.StatusConflict, gin.H{"error": "文档元数据已变化，请刷新后重新申请", "error_code": "source_read_request_stale"})
	case errors.Is(err, engineaccess.ErrSourceReadRequestDecisionConflict):
		c.JSON(http.StatusConflict, gin.H{"error": "该读取申请已被办理，不能重复操作", "error_code": "source_read_request_decision_conflict"})
	default:
		respondIAMError(c, err)
	}
}
