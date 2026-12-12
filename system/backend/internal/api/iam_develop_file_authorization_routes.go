package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/jsonmap"
	sharedauth "github.com/addp/common/middleware/auth"
	systemauth "github.com/addp/system/internal/authorization"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/middleware"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type iamDevelopFileAuthorizationService interface {
	Issue(context.Context, iam.IssueDevelopFileAuthorizationInput) (*client.IssuedDevelopFileAuthorization, error)
	ApproveCreate(context.Context, iam.ApproveDevelopFileCreateInput) (*iam.DevelopFileCreateApprovalReceipt, error)
	ReadCreateApprovalContext(context.Context, iam.ReadDevelopFileCreateApprovalContextInput) (*iam.DevelopFileCreateApprovalContext, error)
	PublicationRecoveryAccess(context.Context, iam.CheckDevelopFileInput, uuid.UUID) (*client.DevelopFilePublicationRecoveryAccess, error)
	ReadPublicationHistory(context.Context, iam.CheckDevelopFileInput, uuid.UUID) (*client.DevelopFilePublicationHistory, error)
	AuthorizePublication(context.Context, iam.CheckDevelopFileInput, client.DevelopFilePublicationRequest) (*client.DevelopFilePublicationObservation, error)
	Check(context.Context, iam.CheckDevelopFileInput) (*client.DevelopFileAdmissionObservation, *client.DevelopFileSourceAccessObservation, error)
}
type IAMDevelopFileAuthorizationHandler struct {
	service iamDevelopFileAuthorizationService
}
type IAMIssueDevelopFileRequest struct {
	ExecutionID  string `json:"execution_id"`
	IntentDigest string `json:"intent_digest"`
}

type IAMApproveDevelopFileCreateRequest struct {
	TargetIndex *int      `json:"target_index"`
	ScopeDigest string    `json:"scope_digest"`
	ExpiresAt   time.Time `json:"expires_at"`
}

func RegisterIAMDevelopFileAuthorizationRoutes(api *gin.RouterGroup, runtime *IAMRuntime, h *IAMDevelopFileAuthorizationHandler) error {
	if api == nil || runtime == nil || runtime.Authentication == nil || runtime.UserAccessCredential == nil || runtime.ServiceCredential == nil || h == nil || h.service == nil {
		return errors.New("Develop file authorization dependencies required")
	}
	tenant, err := middleware.NewIAMContextGuard("tenant")
	if err != nil {
		return err
	}
	service, err := middleware.NewIAMServiceContextGuard("tenant")
	if err != nil {
		return err
	}
	develop, err := middleware.NewIAMClientGuard("addp-develop")
	if err != nil {
		return err
	}
	issue, err := middleware.NewIAMPermissionGuard("develop.task.execute", "develop.data_read.execute")
	if err != nil {
		return err
	}
	consume, err := middleware.NewIAMPermissionGuard("system.execution_authorization.execute")
	if err != nil {
		return err
	}
	approve, err := middleware.NewIAMPermissionGuard(systemauth.PermissionSystemDevelopFileCreateApprovalCreate)
	if err != nil {
		return err
	}
	api.POST("/auth/execution-authorizations/develop-file-workflows", runtime.Authentication, runtime.UserAccessCredential, tenant, issue, h.Issue)
	api.POST("/runtime/execution-authorizations/develop-file-workflows", runtime.Authentication, runtime.ServiceCredential, service, develop, consume, h.IssueFromParent)
	api.POST("/execution-authorizations/:id/develop-geopackage-create-approvals", runtime.Authentication, runtime.UserAccessCredential, tenant, approve, h.ApproveCreate)
	api.GET("/execution-authorizations/develop-file-workflows/:execution_id/create-approval-context", runtime.Authentication, runtime.UserAccessCredential, tenant, approve, h.ReadCreateApprovalContext)
	api.POST("/execution-authorizations/:id/develop-file-admission-checks", runtime.Authentication, runtime.ServiceCredential, service, develop, consume, h.Admission)
	api.POST("/execution-authorizations/:id/develop-file-source-accesses", runtime.Authentication, runtime.ServiceCredential, service, develop, consume, h.Source)
	api.POST("/execution-authorizations/:id/develop-geopackage-publications", runtime.Authentication, runtime.ServiceCredential, service, develop, consume, h.Publication)
	api.GET("/execution-authorizations/:id/develop-geopackage-publications/:operation_id", runtime.Authentication, runtime.ServiceCredential, service, develop, consume, h.PublicationHistory)
	api.POST("/execution-authorizations/:id/develop-geopackage-publications/:operation_id/recovery-accesses", runtime.Authentication, runtime.ServiceCredential, service, develop, consume, h.PublicationRecovery)
	return nil
}

// ReadCreateApprovalContext godoc
// @Summary 读取 工作流文件 单次保存审批上下文 | Read workflow file creation approval context
// @Description 同租户独立批准人，复核专用批准资格与目标管理范围。仅返回原执行和精确目标的最小审批信息，不返回配置、来源清单、连接、凭据或租约；不创建批准、Grant或运行体，不激活执行。 | Independent approver in the same tenant with the approval permission and target management scope. Returns only original execution and exact target context, excluding configuration, source lists, connections, credentials and leases. Creates no approval, Grant or runtime and does not activate execution.
// @Tags 执行授权 | Execution Authorization
// @Produce json
// @Security BearerAuth
// @Param execution_id path string true "原执行 UUID | Original execution UUID"
// @Success 200 {object} iam.DevelopFileCreateApprovalContext
// @Failure 400,401,403,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.develop_file_create_approval.create"]
// @Param target_index query int true "冻结清单的目标序号，从 0 开始 | Zero-based frozen target ordinal"
// @Router /execution-authorizations/develop-file-workflows/{execution_id}/create-approval-context [get]
func (h *IAMDevelopFileAuthorizationHandler) ReadCreateApprovalContext(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	value := c.Query("target_index")
	index, parseErr := strconv.Atoi(value)
	if parseErr != nil || index < 0 || c.Request.URL.RawQuery != "target_index="+strconv.Itoa(index) || c.Request.ContentLength != 0 {
		respondExecutionAuthorizationError(c, commonapi.ErrBadRequest)
		return
	}
	id, err := parseCanonicalExecutionUUID(c.Param("execution_id"))
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	result, err := h.service.ReadCreateApprovalContext(c.Request.Context(), iam.ReadDevelopFileCreateApprovalContextInput{UserAccessToken: sharedauth.CanonicalBearerToken(c.GetHeader("Authorization")), ExecutionID: id, TargetIndex: index})
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// PublicationHistory godoc
// @Summary 核清原 工作流文件 操作历史 | Read original workflow file operation history
// @Description 固定同租户 addp-develop Tenant Service，只返回原操作已提交的准入及放行历史，无连接、无正文、无查询参数。 | Fixed same-tenant addp-develop Tenant Service. Returns only committed admission and release history for the original operation, without a connection, request body or query parameters.
// @Tags 执行授权 | Execution Authorization
// @Produce json
// @Security BearerAuth
// @Param id path string true "原执行授权 ID | Original execution authorization ID"
// @Param operation_id path string true "原发布操作 UUID | Original publication operation UUID"
// @Success 200 {object} client.DevelopFilePublicationHistory
// @Failure 400,401,403,500 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.execution_authorization.execute"]
// @Router /execution-authorizations/{id}/develop-geopackage-publications/{operation_id} [get]
func (h *IAMDevelopFileAuthorizationHandler) PublicationHistory(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	operation, err := parseCanonicalExecutionUUID(c.Param("operation_id"))
	if err != nil || c.Request.URL.RawQuery != "" || c.Request.ContentLength != 0 {
		respondExecutionAuthorizationError(c, commonapi.ErrBadRequest)
		return
	}
	input, err := developFileServiceInput(c)
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	history, err := h.service.ReadPublicationHistory(c.Request.Context(), input, operation)
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	c.JSON(http.StatusOK, history)
}

// Publication godoc
// @Summary 授权原 工作流文件 操作的一个发布阶段 | Authorize one phase of the original workflow file operation
// @Description 仅固定 addp-develop Tenant Service。prepare 仅一次返回同版本目标暂存连接。release 只认同一操作的已确认回执，不返回连接。 | Fixed addp-develop Tenant Service only. Prepare returns the version-bound staging connection once. Release requires the same operation's confirmed receipt and returns no connection.
// @Tags 执行授权 | Execution Authorization
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "原执行授权 ID | Original execution authorization ID"
// @Param request body client.DevelopFilePublicationRequest true "原执行、租约、批准和操作绑定 | Original execution, lease, approval and operation binding"
// @Success 200 {object} client.DevelopFilePublicationObservation
// @Failure 400,401,403,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.execution_authorization.execute"]
// @Router /execution-authorizations/{id}/develop-geopackage-publications [post]
func (h *IAMDevelopFileAuthorizationHandler) Publication(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	request := client.DevelopFilePublicationRequest{TargetIndex: -1}
	if bindDevelopFileRequest(c, &request) != nil || request.Validate() != nil {
		respondExecutionAuthorizationError(c, commonapi.ErrBadRequest)
		return
	}
	input, err := developFileCheckInput(c, request.ExecutionID, request.Attempt, request.ScopeDigest)
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	input.LeaseToken, err = parseCanonicalExecutionUUID(request.LeaseToken)
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	observation, err := h.service.AuthorizePublication(c.Request.Context(), input, request)
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	c.JSON(http.StatusOK, observation)
}

// ApproveCreate godoc
// @Summary 批准本次执行新建 工作流文件 | Approve one workflow file creation for this execution
// @Description 同租户当前 User，须有专用权限及目标引擎管理范围，不得为原发起人。只登记原执行的单次批准，不返回连接或激活执行。 | Current User in the same tenant with the approval permission and target engine management scope. The requester cannot self-approve. This records one approval without returning a connection or activating execution.
// @Tags 执行授权 | Execution Authorization
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "原执行授权 ID | Original execution authorization ID"
// @Param request body IAMApproveDevelopFileCreateRequest true "预期范围摘要和绝对到期时间 | Expected scope digest and absolute expiry"
// @Success 201 {object} iam.DevelopFileCreateApprovalReceipt
// @Failure 400,401,403,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.develop_file_create_approval.create"]
// @Router /execution-authorizations/{id}/develop-geopackage-create-approvals [post]
func (h *IAMDevelopFileAuthorizationHandler) ApproveCreate(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id, err := parseIAMDecimalID(c.Param("id"))
	var request IAMApproveDevelopFileCreateRequest
	if err != nil || bindDevelopFileRequest(c, &request) != nil || request.TargetIndex == nil || *request.TargetIndex < 0 {
		respondExecutionAuthorizationError(c, commonapi.ErrBadRequest)
		return
	}
	result, err := h.service.ApproveCreate(c.Request.Context(), iam.ApproveDevelopFileCreateInput{
		UserAccessToken: sharedauth.CanonicalBearerToken(c.GetHeader("Authorization")), AuthorizationID: id,
		TargetIndex: *request.TargetIndex, ScopeDigest: request.ScopeDigest, ExpiresAt: request.ExpiresAt, Audit: iamAuditMetadataWithStatus(c, http.StatusCreated),
	})
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	c.JSON(http.StatusCreated, result)
}

// Issue godoc
// @Summary 签发 Develop 精确文件执行授权 | Issue Develop exact file execution authorization
// @Description 当前普通 API User；独立读取 Owner 冻结 Intent 和 Meta basic 身份与逻辑边界，保存用途另核当前写执行权限，核当前人员、精确源规则和原 pending，封存同一 EA；不新增源 Grant 或目标写权 | Ordinary API User; independently reads frozen Owner intent and basic Meta identity and logical boundaries, requires current write-execution permission for saves, checks current actor, exact source rules and original pending execution, and seals one EA without source Grants or target write access
// @Tags 执行授权 | Execution Authorization
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body IAMIssueDevelopFileRequest true "原执行 UUID 与预期 Intent 摘要；正文 512 KiB，无 query | Original execution UUID and expected Intent digest; 512 KiB body, no query"
// @Success 201 {object} client.IssuedDevelopFileAuthorization "封存的来源读取范围 | Sealed source read scope"
// @Failure 400,401,403,409,500,503 {object} IAMErrorResponse "拒绝或依赖不可用 | Rejected or dependency unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.execute","develop.data_read.execute"]
// @x-addp-conditional-permissions ["develop.data_write.execute"]
// @Router /auth/execution-authorizations/develop-file-workflows [post]
func (h *IAMDevelopFileAuthorizationHandler) Issue(c *gin.Context) { h.issue(c) }

// IssueFromParent godoc
// @Summary 从可信父执行签发 Develop 私有文件授权 | Issue Develop private file authorization from a trusted parent
// @Description 固定同租户 addp-develop Service；System 独立核 common 父子行、相同手动或定时触发、真实用户、当前权限、父租约与原冻结 Intent，仅允许只读。不以服务权限替代用户 read Grant。 | Fixed same-tenant addp-develop Service. System verifies authoritative parent-child executions with matching manual or scheduled triggers, actual user, current permissions, parent lease and original frozen intent. Read only; service permission does not replace the user read Grant.
// @Tags 执行授权 | Execution Authorization
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body IAMIssueDevelopFileRequest true "原子执行与 Intent 摘要 | Original child execution and intent digest"
// @Success 201 {object} client.IssuedDevelopFileAuthorization
// @Failure 400,401,403,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.execution_authorization.execute"]
// @Router /runtime/execution-authorizations/develop-file-workflows [post]
func (h *IAMDevelopFileAuthorizationHandler) IssueFromParent(c *gin.Context) { h.issue(c) }

func (h *IAMDevelopFileAuthorizationHandler) issue(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var request IAMIssueDevelopFileRequest
	if bindDevelopFileRequest(c, &request) != nil || len(request.IntentDigest) != 64 {
		respondExecutionAuthorizationError(c, commonapi.ErrBadRequest)
		return
	}
	id, err := parseCanonicalExecutionUUID(request.ExecutionID)
	if err != nil {
		respondExecutionAuthorizationError(c, commonapi.ErrBadRequest)
		return
	}
	result, err := h.service.Issue(c.Request.Context(), iam.IssueDevelopFileAuthorizationInput{SourceAccessToken: sharedauth.CanonicalBearerToken(c.GetHeader("Authorization")), ExecutionID: id, IntentDigest: request.IntentDigest, Audit: iamAuditMetadataWithStatus(c, http.StatusCreated)})
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	current, ok := middleware.IAMAuthContextFromGin(c)
	if !ok || current.Context.TenantID == nil || result.Validate() != nil || result.Authorization.ExecutionID != request.ExecutionID || result.Authorization.TenantID != *current.Context.TenantID {
		respondExecutionAuthorizationError(c, errors.New("invalid Develop file authorization response"))
		return
	}
	if current.Principal.Type == "user" && (current.Context.TenantMembershipID == nil || result.Authorization.ActorPrincipalID != current.Principal.ID || result.Authorization.TenantMembershipID != *current.Context.TenantMembershipID || result.Authorization.IssuedAuthorizationVersion != current.Authorization.AuthorizationVersion) {
		respondExecutionAuthorizationError(c, errors.New("invalid Develop file authorization actor"))
		return
	}
	c.JSON(http.StatusCreated, result)
}

// Admission godoc
// @Summary 观察 Develop 文件执行当前准入资格 | Observe current Develop file execution eligibility
// @Description 固定 addp-develop Tenant Service；复核原 EA、Scope、pending、主体和当前源规则。逐目标绑定目录新建权或原单次批准，待批返回已准数、待批下标和绝对截止。不返回连接或发布放行。 | Fixed addp-develop Tenant Service. Checks original EA, scope, pending execution, actor and current source rules. Binds each target to a directory create Grant or individual approval. Pending responses contain a count, pending indices and absolute deadline. This observation returns no connection or publication release.
// @Tags 执行授权 | Execution Authorization
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "规范正整数 EA ID | Canonical positive EA ID"
// @Param request body client.DevelopFileAdmissionRequest true "原执行、预期 attempt 与同一范围摘要；512 KiB，无 query | Original execution, expected attempt and identical scope digest; 512 KiB, no query"
// @Success 200 {object} client.DevelopFileAdmissionObservation "当次资格观察，非缓存许可 | Current eligibility observation, not cached permission"
// @Failure 400,401,403,409,500,503 {object} IAMErrorResponse "拒绝或依赖不可用 | Rejected or dependency unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.execution_authorization.execute"]
// @Router /execution-authorizations/{id}/develop-file-admission-checks [post]
func (h *IAMDevelopFileAuthorizationHandler) Admission(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var request client.DevelopFileAdmissionRequest
	if bindDevelopFileRequest(c, &request) != nil {
		respondExecutionAuthorizationError(c, commonapi.ErrBadRequest)
		return
	}
	input, err := developFileCheckInput(c, request.ExecutionID, request.ExpectedAttempt, request.ScopeDigest)
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	observation, access, err := h.service.Check(c.Request.Context(), input)
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	if observation == nil || access != nil {
		respondExecutionAuthorizationError(c, errors.New("invalid Develop admission observation"))
		return
	}
	c.JSON(http.StatusOK, observation)
}

// Source godoc
// @Summary 复核 Develop 原执行的精确文件读取 | Recheck exact file read for original Develop execution
// @Description 固定 addp-develop 当前机器凭据；核同一 Scope、当前 User、完整源规则、真实 running attempt/lease、原截止及同版本 NFS；保存范围继续核对原批准。只返回指定源连接及时间边界。 | Fixed current addp-develop machine credential. Checks scope, current User, source rules, running attempt and lease, original deadline and NFS version. Rechecks the original approval for save scopes. Returns only the selected source connection and time bounds.
// @Tags 执行授权 | Execution Authorization
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "规范正整数 EA ID | Canonical positive EA ID"
// @Param request body client.DevelopFileSourceAccessRequest true "同一执行租约、范围摘要与精确源；512 KiB，无 query | Identical execution lease, scope digest and exact source; 512 KiB, no query"
// @Success 200 {object} client.DevelopFileSourceAccessObservation "当次精确读取观察，非引擎级授权 | Current exact read observation, not engine-wide authorization"
// @Failure 400,401,403,409,500,503 {object} IAMErrorResponse "拒绝或依赖不可用 | Rejected or dependency unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.execution_authorization.execute"]
// @Router /execution-authorizations/{id}/develop-file-source-accesses [post]
func (h *IAMDevelopFileAuthorizationHandler) Source(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var request client.DevelopFileSourceAccessRequest
	if bindDevelopFileRequest(c, &request) != nil {
		respondExecutionAuthorizationError(c, commonapi.ErrBadRequest)
		return
	}
	input, err := developFileCheckInput(c, request.ExecutionID, request.Attempt, request.ScopeDigest)
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	lease, err := parseCanonicalExecutionUUID(request.LeaseToken)
	if err != nil {
		respondExecutionAuthorizationError(c, commonapi.ErrBadRequest)
		return
	}
	input.LeaseToken = lease
	input.Source = &request.Source
	admission, observation, err := h.service.Check(c.Request.Context(), input)
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	if observation == nil || admission != nil || observation.Engine == nil {
		respondExecutionAuthorizationError(c, errors.New("invalid Develop source observation"))
		return
	}
	c.JSON(http.StatusOK, observation)
}

func developFileCheckInput(c *gin.Context, executionID string, attempt int, digest string) (iam.CheckDevelopFileInput, error) {
	executionIDParsed, err := parseCanonicalExecutionUUID(executionID)
	if err != nil || attempt <= 0 || len(digest) != 64 {
		return iam.CheckDevelopFileInput{}, commonapi.ErrBadRequest
	}
	input, err := developFileServiceInput(c)
	if err != nil {
		return iam.CheckDevelopFileInput{}, err
	}
	input.ExecutionID, input.ExpectedAttempt, input.ScopeDigest = executionIDParsed, attempt, digest
	return input, nil
}

func developFileServiceInput(c *gin.Context) (iam.CheckDevelopFileInput, error) {
	id, err := parseCanonicalIAMInt64(c.Param("id"))
	if err != nil {
		return iam.CheckDevelopFileInput{}, commonapi.ErrBadRequest
	}
	_, tenant, kind, err := iamTenantActor(c)
	if err != nil || kind != string(iam.PrincipalTypeServicePrincipal) {
		return iam.CheckDevelopFileInput{}, commonapi.ErrForbidden
	}
	return iam.CheckDevelopFileInput{ServiceAccessToken: sharedauth.CanonicalBearerToken(c.GetHeader("Authorization")), AuthorizationID: id, TenantID: int64(tenant), Audit: iamAuditMetadataWithStatus(c, http.StatusOK)}, nil
}

// This purpose requires a single closed object with no duplicate keys at any
// depth; the general optional-JSON binder alone does not enforce uniqueness.
func bindDevelopFileRequest(c *gin.Context, dst any) error {
	if c.Request.URL.RawQuery != "" {
		return commonapi.ErrBadRequest
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 512<<10+1))
	if err != nil || len(body) > 512<<10 || !utf8.Valid(body) {
		return commonapi.ErrBadRequest
	}
	if _, err := jsonmap.DecodeObjectStrict(body, 512<<10, 64); err != nil {
		return commonapi.ErrBadRequest
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil {
		return commonapi.ErrBadRequest
	}
	return nil
}

// PublicationRecovery godoc
// @Summary 获取原文件操作恢复观察 | Observe recovery of the original file operation
// @Description 固定同租户 Develop Service，只核清原操作和清理其私有暂存。 | Fixed same-tenant Develop Service. Resolve the original operation and clean its private staging only.
// @Tags 执行授权 | Execution Authorization
// @Produce json
// @Security BearerAuth
// @Param id path string true "原 EA | Original EA"
// @Param operation_id path string true "原操作 | Original operation"
// @Success 200 {object} client.DevelopFilePublicationRecoveryAccess
// @Failure 400,401,403,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.execution_authorization.execute"]
// @Router /execution-authorizations/{id}/develop-geopackage-publications/{operation_id}/recovery-accesses [post]
func (h *IAMDevelopFileAuthorizationHandler) PublicationRecovery(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	op, err := parseCanonicalExecutionUUID(c.Param("operation_id"))
	if err != nil || c.Request.URL.RawQuery != "" || c.Request.ContentLength != 0 {
		respondExecutionAuthorizationError(c, commonapi.ErrBadRequest)
		return
	}
	input, err := developFileServiceInput(c)
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	result, err := h.service.PublicationRecoveryAccess(c.Request.Context(), input, op)
	if err != nil {
		respondExecutionAuthorizationError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}
