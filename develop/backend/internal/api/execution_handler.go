package api

import (
	"context"
	"errors"
	"github.com/addp/develop/backend/internal/repository"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	commonAPI "github.com/addp/common/api"
	commonClient "github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/exportartifact"
	commonAuth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/common/taskprovider"
	developi18n "github.com/addp/develop/backend/i18n"
	developauthorization "github.com/addp/develop/backend/internal/authorization"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/protection"
	"github.com/addp/develop/backend/internal/service"
	"github.com/gin-gonic/gin"
)

// ExecutionHandler 执行记录API处理器
type ExecutionHandler struct {
	devExecutor     *service.DevExecutor
	approvalService *service.ToolApprovalService
	queryExports    *service.QueryExportService
}

type executeDevTaskRequest struct {
	Parameters map[string]interface{} `json:"parameters"`
}

// NewExecutionHandler 创建执行记录处理器
func NewExecutionHandler(devExecutor *service.DevExecutor, approvalService *service.ToolApprovalService, queryExports *service.QueryExportService) *ExecutionHandler {
	return &ExecutionHandler{
		devExecutor:     devExecutor,
		approvalService: approvalService,
		queryExports:    queryExports,
	}
}

// ResolveExportExecutionSource 核验查询导出会话的发起用户事实。
// @Summary 核验导出执行来源 | Verify export execution provenance
// @Description 仅 Transfer 服务可核验租户内待执行导出会话的 UUID、请求摘要与发起用户；该事实不授予执行或数据访问权。| Only Transfer may verify the UUID, request digest and initiator of a pending tenant export session; these facts grant no execution or data access.
// @Tags Execution
// @Accept json
// @Produce json
// @Param id path int true "导出会话 ID | Export session ID"
// @Param request body commonClient.ExportExecutionSourceRequest true "来源绑定 | Provenance binding"
// @Success 200 {object} commonClient.ExportExecutionSource
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.export_provenance.read"]
// @Router /runtime/export-sessions/{id}/execution-source [post]
// @Security BearerAuth
func (h *ExecutionHandler) ResolveExportExecutionSource(c *gin.Context) {
	if h == nil || h.queryExports == nil {
		exportartifact.ServeExecutionSource(c, nil)
		return
	}
	exportartifact.ServeExecutionSource(c, h.queryExports)
}

// CreateQueryExport 基于成功查询或完整当次工作流表格创建导出会话。
// @Summary 导出全部当次结果 | Export all current results
// @Description 使用成功查询快照或完整当次工作流表格创建一次性 Transfer 导出；工作流下载不得超过原明细截止且逐次核验来源与保护。| Export a successful query snapshot or complete current workflow table through one-off Transfer execution; workflow delivery rechecks source access and protection and ends at the original result deadline.
// @Tags Execution
// @Accept json
// @Produce json
// @Param execution_id path string true "本人查询或工作流执行 ID | Own query or workflow execution ID"
// @Param body body models.CreateQueryExportRequest true "导出格式与文件名 | Export format and file name"
// @Success 202 {object} models.CreateQueryExportResponse
// @Failure 409 {object} models.ErrorResponse "query_protection_roles_unavailable：角色资格不可用；query_protection_choice_invalid：脱敏方式失效；export_protection_changed：保护已变化，请重新导出 | Role eligibility unavailable, masking method invalid, or export protection changed; export again"
// @Failure 403 {object} models.ErrorResponse "缺少角色专用导出执行权限 | Missing role-specific export execution permissions"
// @Failure 400 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 422 {object} map[string]string "当前引擎不支持完整查询结果导出 | Engine does not support full query result export"
// @Failure 503 {object} map[string]string
// @Header all {string} Cache-Control "no-store；禁止缓存此响应 | no-store; do not cache this response"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read","develop.task.execute","develop.data_read.execute"]
// @x-addp-conditional-permissions ["system.execution_authorization.create","transfer.task.execute"]
// @Router /executions/{execution_id}/exports [post]
func (h *ExecutionHandler) CreateQueryExport(c *gin.Context) {
	commonAPI.NoStore(c)
	if h == nil || h.queryExports == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": commoni18n.T(c, developi18n.MsgQueryExportUnavailable), "error_code": "query_export_unavailable",
		})
		return
	}
	var req models.CreateQueryExportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": commoni18n.T(c, developi18n.MsgQueryExportInvalid), "error_code": "invalid_query_export", "details": err.Error(),
		})
		return
	}
	result, err := h.queryExports.Create(exportUserContext(c), c.Param("execution_id"), req, tenantIDValue(c), commonAuth.GetUserID(c))
	if err != nil {
		queryExportCreateError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, result)
}

func queryExportCreateError(c *gin.Context, err error) {
	if writeQueryExportProtectionError(c, err) {
		return
	}
	switch {
	case errors.Is(err, service.ErrQueryExportUnsupported):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": commoni18n.T(c, developi18n.MsgQueryExportUnsupported), "error_code": "query_export_unsupported"})
	case errors.Is(err, service.ErrQueryExportNotFound):
		c.JSON(http.StatusNotFound, gin.H{
			"error": commoni18n.T(c, developi18n.MsgQueryExportNotFound), "error_code": "query_export_source_not_found",
		})
	case errors.Is(err, service.ErrQueryExportInvalid):
		c.JSON(http.StatusBadRequest, gin.H{
			"error": commoni18n.T(c, developi18n.MsgQueryExportInvalid), "error_code": "invalid_query_export", "details": err.Error(),
		})
	default:
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": commoni18n.T(c, developi18n.MsgQueryExportUnavailable), "error_code": "query_export_unavailable", "details": err.Error(),
		})
	}
}

// GetQueryExport 获取当前用户的结果导出会话。
// @Summary 获取查询导出会话 | Get query export session
// @Description 复核原 execution 的当前本人专业读取权。| Recheck current professional read access to the original own execution.
// @Tags Execution
// @Produce json
// @Param id path int true "导出会话 ID | Export session ID"
// @Success 200 {object} models.CreateQueryExportResponse
// @Failure 409 {object} models.ErrorResponse "query_protection_roles_unavailable：角色资格不可用；query_protection_choice_invalid：脱敏方式失效；export_protection_changed：保护已变化，请重新导出 | Role eligibility unavailable, masking method invalid, or export protection changed; export again"
// @Failure 404 {object} map[string]string
// @Header all {string} Cache-Control "no-store；禁止缓存此响应 | no-store; do not cache this response"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @x-addp-conditional-permissions ["develop.data_read.execute","transfer.task.execute"]
// @Router /exports/{id} [get]
func (h *ExecutionHandler) GetQueryExport(c *gin.Context) {
	commonAPI.NoStore(c)
	id, ok := queryExportSessionID(c)
	if !ok {
		return
	}
	result, err := h.queryExports.Get(exportUserContext(c), id, tenantIDValue(c), commonAuth.GetUserID(c))
	if err != nil {
		queryExportError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// DownloadQueryExport 下载当前用户已完成的查询导出文件。
// @Summary 下载查询导出文件 | Download query export file
// @Description 路径绑定 Resource Ticket 验证后，仍复核原 execution 的当前本人专业读取权。| After route-bound Resource Ticket validation, recheck current professional read access to the original own execution.
// @Tags Execution
// @Produce octet-stream
// @Param id path int true "导出会话 ID | Export session ID"
// @Success 200 "下载内容流 | Download content stream"
// @Failure 404 {object} map[string]string
// @Failure 409 {object} models.ErrorResponse "query_protection_roles_unavailable：角色资格不可用；query_protection_choice_invalid：脱敏方式失效；query_export_not_ready：尚未完成；export_protection_changed：保护已变化，请重新导出 | Role eligibility unavailable, masking method invalid, export not ready, or protection changed; export again"
// @Header all {string} Cache-Control "no-store；禁止缓存此响应 | no-store; do not cache this response"
// @x-addp-auth-mode "resource_ticket"
// @x-addp-required-permissions ["develop.task.read","develop.data_read.execute"]
// @Description 所有文件交付前复核 Transfer 当前保护状态，失效返回409/export_protection_changed并要求重新导出。角色专用文件同时核验当前 User 资格。| All artifacts recheck current Transfer protection; invalid protection returns 409/export_protection_changed and requires a fresh export. Role-specific files also verify the current User.
// @Router /exports/{id}/file [get]
func (h *ExecutionHandler) DownloadQueryExport(c *gin.Context) {
	commonAPI.NoStore(c)
	id, ok := queryExportSessionID(c)
	if !ok {
		return
	}
	file, err := h.queryExports.Open(exportUserContext(c), id, tenantIDValue(c), commonAuth.GetUserID(c))
	if err != nil {
		queryExportError(c, err)
		return
	}
	defer file.Reader.Close()
	c.Header("Content-Type", file.ContentType)
	if disposition := mime.FormatMediaType("attachment", map[string]string{"filename": file.FileName}); disposition != "" {
		c.Header("Content-Disposition", disposition)
	}
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, file.Reader)
}

func queryExportSessionID(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(strings.TrimSpace(c.Param("id")), 10, 32)
	if err != nil || id == 0 {
		commonAPI.BadRequestError(c, "invalid export session id")
		return 0, false
	}
	return uint(id), true
}

func queryExportError(c *gin.Context, err error) {
	if exportartifact.WriteProtectionError(c, err) {
		return
	}
	if writeQueryExportProtectionError(c, err) {
		return
	}
	switch {
	case errors.Is(err, exportartifact.ErrSessionNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": commoni18n.T(c, developi18n.MsgQueryExportNotFound), "error_code": "query_export_not_found"})
	case errors.Is(err, exportartifact.ErrNotReady):
		c.JSON(http.StatusConflict, gin.H{"error": commoni18n.T(c, developi18n.MsgQueryExportUnavailable), "error_code": "query_export_not_ready"})
	default:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": commoni18n.T(c, developi18n.MsgQueryExportUnavailable), "error_code": "query_export_unavailable"})
	}
}

// ExecuteDevTask 执行开发任务（支持参数化）
// @Summary 执行开发任务 | Execute development task
// @Description GeoPackage 文件工作流按可信 Meta 完整来源进入精确执行，可含唯一 mode=fail 的文件保存目标；保存等待原单次批准，混合来源与其他写入拒绝。 | GeoPackage workflows require complete trusted Meta sources and may include one exact mode=fail file save. Saves await the original single-use approval; mixed sources and other writes are rejected.
// @Tags Execution
// @Param Accept-Language header string false "提交时冻结的执行显示语言 | Execution language frozen at submission"
// @Accept json
// @Produce json
// @Param id path int true "开发任务 ID | Development task ID"
// @Param body body executeDevTaskRequest false "本次执行参数覆盖（可选）| Execution parameter overrides (optional)"
// @Success 202 {object} map[string]string "执行已启动 | Execution started"
// @Failure 400 {object} map[string]interface{} "请求或执行参数无效 | Invalid request or execution parameters"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.execute"]
// @x-addp-conditional-permissions ["develop.data_read.execute","develop.data_write.execute","develop.data_ddl.execute","develop.data_external_effect.execute","develop.notebook.execute"]
// @Router /task-definitions/{id}/execute [post]
func (h *ExecutionHandler) ExecuteDevTask(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, developi18n.MsgInvalidTaskID)})
		return
	}

	tenantID := tenantIDValue(c)
	userID := userIDValue(c)
	taskType, err := h.devExecutor.GetDevTaskType(uint(id), tenantID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	if !requireNotebookExecutionPermission(c, taskType) {
		return
	}
	userAccessToken, err := requestUserAccessToken(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": commoni18n.T(c, developi18n.MsgAuthenticationRequired), "error_code": "authentication_required"})
		return
	}

	var req executeDevTaskRequest
	if err := commonAPI.BindOptionalJSONStrict(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionParametersInvalid), "error_code": "invalid_execution_parameters"})
		return
	}
	executionID, err := h.devExecutor.ExecuteWithParams(
		c.Request.Context(),
		uint(id),
		req.Parameters,
		tenantID,
		userID,
		userAccessToken,
	)

	if err != nil {
		if writeExecutionAuthorizationError(c, err) || writeSourceReferenceError(c, err) {
			return
		}
		var parameterDefinitionsError *service.QueryParameterDefinitionsError
		if errors.As(err, &parameterDefinitionsError) {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, developi18n.MsgQueryParameterDefinitionsInvalid), "error_code": "invalid_query_parameter_definitions"})
			return
		}
		var parameterError *service.ExecutionParametersError
		if errors.As(err, &parameterError) {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionParametersInvalid), "error_code": "invalid_execution_parameters"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionStartFailed), "error_code": "execution_start_failed"})
		return
	}

	c.JSON(http.StatusAccepted, gin.H{
		"message":      commoni18n.T(c, developi18n.MsgExecutionStarted),
		"execution_id": executionID,
	})
}

// ExecuteContent 执行临时内容（不创建开发任务）
// @Summary 执行临时内容 | Execute temporary content
// @Description 第一方或 OAuth 用户提交 dev_type、trigger_type、content 和 execution_config 后直接执行。委托 workflow.run 首次提交相同执行内容并返回审批；批准后恢复请求只提交 approval_id 和 request_fingerprint。GeoPackage 文件工作流仅接收完整组成的来源，可含唯一 mode=fail 精确保存目标，并等待原单次批准；不支持委托执行。 | First-party or OAuth users submit dev_type, trigger_type, content, and execution_config for direct execution. A delegated workflow.run first submits the same execution content and receives an approval; after approval, the resume request contains only approval_id and request_fingerprint. GeoPackage workflows require complete sources, optionally one exact mode=fail save awaiting the original single-use approval, and do not support delegation.
// @Tags Execution
// @Param Accept-Language header string false "首次提交时冻结；审批消费沿用最初语言 | Frozen at initial submission, retained through approval"
// @Accept json
// @Produce json
// @Param body body models.CreateExecutionSwaggerRequest true "执行请求 | Execution request"
// @Success 200 {object} models.ExecutionStartedResponse "执行已启动 | Execution started"
// @Success 202 {object} models.ApprovalRequiredResponse "需要在 Develop 完成审批 | Develop approval required"
// @Failure 400 {object} WorkflowParametersErrorResponse "请求或公开参数无效，联邦来源别名不匹配返回 source_reference_unavailable，委托审批请求错误使用 ToolApprovalErrorResponse | Invalid request or public parameters, unavailable federated SQL alias (source_reference_unavailable), or delegated approval error (ToolApprovalErrorResponse)"
// @Failure 403 {object} models.ToolApprovalErrorResponse "审批身份无效 | Invalid approval identity"
// @Failure 409 {object} models.ToolApprovalErrorResponse "审批状态冲突 | Approval state conflict"
// @Failure 410 {object} models.ToolApprovalErrorResponse "审批已过期 | Approval expired"
// @Failure 422 {object} models.ErrorResponse "来源关系不支持或类型不匹配，或 Iceberg 语法不支持 (iceberg_query_unsupported)、字段元数据不完整 (iceberg_metadata_incomplete) | Unsupported source relation or type mismatch, unsupported Iceberg syntax (iceberg_query_unsupported) or incomplete field metadata (iceberg_metadata_incomplete)"
// @Failure 502 {object} models.ErrorResponse "来源连接或读取失败 | Source connection or read failed"
// @Failure 503 {object} models.ErrorResponse "trino_no_available_worker：Trino 暂无可用 Worker | No Trino workers are currently available"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.execute"]
// @x-addp-conditional-permissions ["develop.data_read.execute","develop.data_write.execute","develop.data_ddl.execute","develop.data_external_effect.execute","develop.notebook.execute"]
// @Router /executions [post]
func (h *ExecutionHandler) ExecuteContent(c *gin.Context) {
	var req models.CreateExecutionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	authContext, ok := commonAuth.AuthContextFromGin(c)
	if !ok {
		writeToolApprovalError(c, serviceError("approval_forbidden", "缺少认证上下文"))
		return
	}
	if authContext.Token.Type == "delegated_access_token" {
		if h.approvalService == nil {
			writeToolApprovalError(c, serviceError("approval_unavailable", "审批服务不可用"))
			return
		}
		if req.ApprovalID == "" {
			approval, err := h.approvalService.CreateWorkflowRunApproval(c.Request.Context(), authContext, req)
			if err != nil {
				writeToolApprovalError(c, err)
				return
			}
			c.JSON(http.StatusAccepted, models.ApprovalRequiredResponse{
				Status:             "approval_required",
				InteractionID:      approval.ID.String(),
				OpenURL:            "/develop/approvals/" + approval.ID.String(),
				RequestFingerprint: approval.RequestFingerprint,
				RequestSummary:     approval.RequestSummary,
				ExpiresAt:          approval.ExpiresAt,
			})
			return
		}
		if req.DevType != "" || req.TriggerType != "" || req.Content != nil || req.ExecutionConfig != nil || req.Parameters != nil || req.Timeout != 0 {
			writeToolApprovalError(c, serviceError("approval_invalid_request", "恢复 workflow.run 只允许 approval_id 和 request_fingerprint"))
			return
		}
		executionID, err := h.approvalService.ConsumeWorkflowRunApproval(
			c.Request.Context(),
			authContext,
			req.ApprovalID,
			req.RequestFingerprint,
		)
		if err != nil {
			writeToolApprovalError(c, err)
			return
		}
		c.JSON(http.StatusOK, models.ExecutionStartedResponse{
			Message:     commoni18n.T(c, developi18n.MsgExecutionStarted),
			ExecutionID: executionID,
		})
		return
	}
	if req.ApprovalID != "" || req.RequestFingerprint != "" {
		writeToolApprovalError(c, serviceError("approval_invalid_request", "approval_id 只用于受委托 workflow.run 恢复"))
		return
	}
	if req.DevType == "" || req.TriggerType == "" || req.ExecutionConfig == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "dev_type、trigger_type 和 execution_config 为必填字段"})
		return
	}
	if !requireNotebookExecutionPermission(c, req.DevType) {
		return
	}

	tenantID := tenantIDValue(c)
	userID := userIDValue(c)
	userAccessToken, err := requestUserAccessToken(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": commoni18n.T(c, developi18n.MsgAuthenticationRequired), "error_code": "authentication_required"})
		return
	}

	executionID, err := h.devExecutor.ExecuteContent(
		c.Request.Context(),
		req.DevType,
		req.Content,
		req.ExecutionConfig,
		req.Parameters,
		tenantID,
		userID,
		userAccessToken,
		req.TriggerType,
		req.Timeout,
		req.QueryConfirmationToken,
	)
	if err != nil {
		if writeExecutionAuthorizationError(c, err) || writeSourceReferenceError(c, err) {
			return
		}
		if writeWorkflowParametersError(c, err) {
			return
		}
		var parameterDefinitionsError *service.QueryParameterDefinitionsError
		if errors.As(err, &parameterDefinitionsError) {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, developi18n.MsgQueryParameterDefinitionsInvalid), "error_code": "invalid_query_parameter_definitions"})
			return
		}
		var parameterError *service.ExecutionParametersError
		if errors.As(err, &parameterError) {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionParametersInvalid), "error_code": "invalid_execution_parameters"})
			return
		}
		var confirmationError *service.QueryConfirmationError
		if errors.As(err, &confirmationError) {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, developi18n.MsgQueryConfirmationRequired), "error_code": "query_confirmation_required"})
			return
		}
		if writeTrinoQueryError(c, err) || writeIcebergQueryError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, models.ExecutionStartedResponse{
		Message:     commoni18n.T(c, developi18n.MsgExecutionStarted),
		ExecutionID: executionID,
	})
}

func serviceError(code, message string) error {
	return &service.ToolApprovalError{Code: code, Message: message}
}

func writeToolApprovalError(c *gin.Context, err error) {
	var approvalErr *service.ToolApprovalError
	if !errors.As(err, &approvalErr) {
		c.JSON(http.StatusInternalServerError, models.ToolApprovalErrorResponse{
			Error: models.ToolApprovalErrorBody{Code: "approval_internal_error", Message: err.Error()},
		})
		return
	}
	statusCode := http.StatusConflict
	switch approvalErr.Code {
	case "approval_invalid_request", "approval_invalid_decision":
		statusCode = http.StatusBadRequest
	case "approval_forbidden":
		statusCode = http.StatusForbidden
	case "approval_not_found":
		statusCode = http.StatusNotFound
	case "approval_expired":
		statusCode = http.StatusGone
	case "approval_unavailable":
		statusCode = http.StatusServiceUnavailable
	}
	message := approvalErr.Message
	if messageID := developi18n.ToolApprovalErrorMessageID(approvalErr.Code); messageID != "" {
		message = commoni18n.T(c, messageID)
	}
	c.JSON(statusCode, models.ToolApprovalErrorResponse{
		Error: models.ToolApprovalErrorBody{Code: approvalErr.Code, Message: message},
	})
}

// GetExecution 获取执行详情
// @Summary 获取执行详情 | Get execution details
// @Description Iceberg 查询的历史预览按当前用户复核表身份、读取授权和保护状态。无法交付时保留执行记录并省略 metadata.result。| Iceberg history previews recheck table identity, current user access and protection. The execution record remains visible without metadata.result if delivery is denied.
// @Description 专业读取仅本人执行，当前租户成员身份和授权版本须匹配；query/workflow 要求 data_read.execute，script 要求 notebook.read。| Professional reads require own execution, matching current membership and authorization version; query/workflow require data_read.execute and script require notebook.read.
// @Description 查询失败的 error_details.diagnostic 使用 schema_version=addp.execution-failure/v3、stage 和 reason 闭合码；可选 sql.object(kind/name) 与 sql.position(line/column) 仅含 Provider 确认的对象名及原查询位置，不返回原始错误正文。| Query failure error_details.diagnostic uses schema_version=addp.execution-failure/v3 and closed stage/reason codes; optional sql.object(kind/name) and sql.position(line/column) contain only provider-confirmed identifiers and original-source positions, without raw error text.
// @Description 工作流类型化参数错误使用同一受控诊断及operator上下文，仅含经冻结定义确认的节点序号、登记算子/参数和固定冲突字段；不回显原始Runtime错误。| Typed workflow input failures use the same controlled diagnostic with an operator context containing only a frozen-definition node index, registered operator/parameter and fixed conflicting field, without raw runtime errors.
// @Description 工作流详情的 workflow_process 分别返回冻结端口引用及有证据的节点状态；无快照时省略。| Workflow details may include workflow_process with separate frozen port references and observed node states. Omitted when the snapshot is unavailable.
// @Description 工作流详情仅向原发起人返回有效的 file_approval_pending，包含已准数、待批节点和绝对审批截止。| Workflow details expose current file_approval_pending only to the original actor, with an approved count, pending nodes and absolute approval deadline.
// @Tags Execution
// @Produce json
// @Param execution_id path string true "执行ID（UUID）| Execution ID (UUID)"
// @Success 200 {object} models.ExecutionDetailSwagger "执行详情 | Execution details"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @Router /executions/{execution_id} [get]
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @x-addp-conditional-permissions ["develop.data_read.execute","develop.notebook.read"]
func (h *ExecutionHandler) GetExecution(c *gin.Context) {
	commonAPI.NoStore(c)
	h.getExecution(c, tenantIDValue(c))
}

// GetQueryResult 获取当次查询结果
// @Summary 获取本人当次查询或工作流结果 | Get own current query or workflow result
// @Description Iceberg 查询每次复核表身份、当前读取授权和保护状态。无法交付已完成结果时返回 403。| Iceberg queries recheck table identity, current read access and protection on each delivery. A blocked completed result returns 403.
// @Description 仅本人查询；原值仅从有界进程内暂存按当前授权返回。历史详情始终脱敏；暂存失效后需重新查询。| Own queries only. Plaintext is reauthorized from bounded process memory; history stays protected and expired delivery requires a new query.
// @Description 共享 SQL Runtime 的结果含真实输出 fields；bigint/decimal 单元格以精确字符串表示。| Shared SQL Runtime results include native output fields; bigint/decimal cells use exact strings.
// @Description MySQL/PostGIS 几何单元格统一为 {wkt,srid}，保留原坐标、EMPTY 与 SQL NULL；脱敏文本不恢复几何。| MySQL/PostGIS geometry cells use {wkt,srid}, preserving coordinates, EMPTY and SQL NULL; masked text is never restored as geometry.
// @Description 只读私有工作流表格仅从有界进程内暂存交付，逐次检查本人权限、实际来源 read Grant 与数据保护；过期返回409，历史和编排只保留摘要。| Read-only private workflow tables are delivered from bounded process memory with current owner permissions, actual source read grants and data protection rechecked; expired delivery returns 409 and history/orchestration keep summaries.
// @Tags Execution
// @Produce json
// @Param execution_id path string true "执行ID（UUID）| Execution ID (UUID)"
// @Success 200 {object} models.ExecutionWithDevTaskSwagger "当次结果 | Current result"
// @Failure 403 {object} map[string]string
// @Failure 409 {object} models.ErrorResponse "脱敏方式失效或当次查询/工作流结果不可用 | Masking choice unavailable or current query/workflow result unavailable"
// @Failure 404 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @x-addp-conditional-permissions ["develop.data_read.execute"]
// @Router /executions/{execution_id}/result [get]
func (h *ExecutionHandler) GetQueryResult(c *gin.Context) {
	commonAPI.NoStore(c)
	bearer, _ := requestUserAccessToken(c)
	execution, err := h.devExecutor.GetQueryResult(c.Request.Context(), c.Param("execution_id"), tenantIDValue(c), bearer)
	if err != nil {
		if errors.Is(err, service.ErrWorkflowResultUnavailable) {
			c.JSON(http.StatusConflict, gin.H{"error": commoni18n.T(c, "develop.workflow.result_unavailable"), "error_code": "workflow_result_unavailable"})
			return
		}
		if writeQueryProtectionError(c, err) {
			return
		}
		if errors.Is(err, protection.ErrRequired) {
			c.JSON(http.StatusForbidden, gin.H{"error": commoni18n.T(c, developi18n.MsgQueryResultProtectionRequired), "error_code": "data_protection_required"})
			return
		}
		c.JSON(http.StatusNotFound, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionNotFound), "error_code": "execution_not_found"})
		return
	}
	c.JSON(http.StatusOK, execution)
}

// ProviderGetExecution 返回 TaskProvider 内部调用的执行状态。
// @Summary 获取 TaskProvider 执行状态 | Get TaskProvider execution status
// @Description 仅 Orchestrator Service 可读取同租户、来源为 orchestrator 且父执行属于 Orchestrator 的子执行；只返回安全状态和稳定 outputs。| Orchestrator Service only; read same-tenant orchestrator-origin child executions with an Orchestrator parent; return safe status and stable outputs only.
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Tags Execution
// @Produce json
// @Param execution_id path string true "执行ID（UUID）| Execution ID (UUID)"
// @Success 200 {object} taskprovider.ExecutionStatusResponse "TaskProvider 执行状态 | TaskProvider execution status"
// @Security BearerAuth
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task_provider.read"]
// @Router /task-provider/executions/{execution_id} [get]
func (h *ExecutionHandler) ProviderGetExecution(c *gin.Context) {
	facts, ok := commonAuth.AuthContextFromGin(c)
	if !ok || facts.Principal.Type != "service_principal" || facts.Client.ClientID == nil || *facts.Client.ClientID != "addp-orchestrator" {
		c.JSON(http.StatusForbidden, gin.H{"error": commoni18n.T(c, commoni18n.MsgForbidden), "error_code": "permission_denied"})
		return
	}
	execution, err := h.devExecutor.GetTaskProviderExecution(c.Request.Context(), c.Param("execution_id"), tenantIDValue(c))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionNotFound), "error_code": "execution_not_found"})
		return
	}
	c.JSON(http.StatusOK, taskprovider.NewExecutionStatusResponse(execution))
}

func (h *ExecutionHandler) getExecution(c *gin.Context, tenantID uint) {
	executionID := c.Param("execution_id")

	bearer, _ := requestUserAccessToken(c)
	execution, err := h.devExecutor.GetExecution(c.Request.Context(), executionID, tenantID, bearer)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionNotFound), "error_code": "execution_not_found"})
		return
	}

	c.JSON(http.StatusOK, execution)
}

// ListExecutions 查询执行列表
// @Summary 查询执行列表 | List executions
// @Description Iceberg 查询列表仅保留执行记录。请通过详情读取经复核的预览。| Iceberg query entries omit result data. Use the detail endpoint for an authorized preview.
// @Description 专业读取仅本人执行，当前租户成员身份和授权版本须匹配；query/workflow 要求 data_read.execute，script 要求 notebook.read。| Professional reads require own execution, matching current membership and authorization version; query/workflow require data_read.execute and script require notebook.read.
// @Tags Execution
// @Produce json
// @Param page query int false "页码 | Page number"
// @Param page_size query int false "每页数量 | Page size"
// @Param source_task_id query string false "任务定义 ID 过滤 | Filter by source task ID"
// @Param dev_type query string false "Develop 内部类型过滤：query/workflow/script | Develop internal type filter: query/workflow/script"
// @Param status query string false "状态过滤 | Filter by status"
// @Param trigger_type query string false "触发类型过滤 | Filter by trigger type"
// @Param start_date query string false "开始日期 YYYY-MM-DD | Start date YYYY-MM-DD"
// @Param end_date query string false "结束日期 YYYY-MM-DD | End date YYYY-MM-DD"
// @Success 200 {object} models.ListExecutionsSwaggerResponse "执行列表 | Execution list"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @Router /executions [get]
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @x-addp-conditional-permissions ["develop.data_read.execute","develop.notebook.read"]
func (h *ExecutionHandler) ListExecutions(c *gin.Context) {
	commonAPI.NoStore(c)
	req := models.ListExecutionsRequest{Page: 1, PageSize: 20}
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, commoni18n.MsgInvalidParams), "error_code": "invalid_params"})
		return
	}

	tenantID := tenantIDValue(c)

	executions, total, err := h.devExecutor.ListExecutions(c.Request.Context(), &req, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionReadFailed), "error_code": "execution_read_failed"})
		return
	}

	// 设置默认分页参数
	if req.Page == 0 {
		req.Page = 1
	}
	if req.PageSize == 0 {
		req.PageSize = 20
	}

	c.JSON(http.StatusOK, models.ListExecutionsResponse{
		Executions: executions,
		Total:      total,
		Page:       req.Page,
		PageSize:   req.PageSize,
	})
}

func writeExecutionAuthorizationError(c *gin.Context, err error) bool {
	status, ok := commonClient.SystemAPIStatusCode(err)
	if !ok {
		return false
	}
	switch status {
	case http.StatusUnauthorized:
		c.JSON(status, gin.H{"error": commoni18n.T(c, developi18n.MsgAuthenticationRequired), "error_code": "authentication_required"})
	case http.StatusForbidden:
		c.JSON(status, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionEffectForbidden), "error_code": "execution_effect_permission_denied"})
	case http.StatusConflict:
		c.JSON(status, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionConflict), "error_code": "execution_authorization_conflict"})
	default:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionAuthorizationUnavailable), "error_code": "execution_authorization_unavailable"})
	}
	return true
}

// RetryExecution 重试执行
// @Summary 重试执行 | Retry execution
// @Description 必须先具有本人原执行的专业读取权，再以当前执行授权重试。| Requires professional read access to own original execution before retrying with current execution authorization.
// @Tags Execution
// @Param execution_id path string true "执行ID（UUID）| Execution ID (UUID)"
// @Success 200 {object} map[string]string "重试已启动 | Retry started"
// @Failure 400 {object} models.ErrorResponse "联邦来源别名不匹配 | Unavailable federated SQL alias"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.execute"]
// @x-addp-conditional-permissions ["develop.data_read.execute","develop.data_write.execute","develop.data_ddl.execute","develop.data_external_effect.execute","develop.notebook.execute"]
// @Failure 409 {object} models.ErrorResponse "生产执行需从当前发布重新发起 | Use the current release for production runs"
// @Router /executions/{execution_id}/retry [post]
func (h *ExecutionHandler) RetryExecution(c *gin.Context) {
	executionID := c.Param("execution_id")
	tenantID := tenantIDValue(c)
	userID := userIDValue(c)
	taskType, err := h.devExecutor.GetExecutionTaskType(c.Request.Context(), executionID, tenantID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	if !requireNotebookExecutionPermission(c, taskType) {
		return
	}
	userAccessToken, err := requestUserAccessToken(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": commoni18n.T(c, developi18n.MsgAuthenticationRequired), "error_code": "authentication_required"})
		return
	}

	newExecutionID, err := h.devExecutor.RetryExecution(c.Request.Context(), executionID, tenantID, userID, userAccessToken)
	if err != nil {
		if errors.Is(err, repository.ErrReleaseConflict) {
			releaseError(c, err)
			return
		}
		if writeExecutionAuthorizationError(c, err) || writeSourceReferenceError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":      commoni18n.T(c, developi18n.MsgRetryStarted),
		"execution_id": newExecutionID,
	})
}

func requireNotebookExecutionPermission(c *gin.Context, taskType string) bool {
	if taskType != commonExecution.TaskTypeScript {
		return true
	}
	if commonAuth.HasRolePermission(c, developauthorization.PermissionDevelopNotebookExecute) {
		return true
	}
	c.JSON(http.StatusForbidden, gin.H{
		"error":      commoni18n.T(c, developi18n.MsgNotebookExecutionForbidden),
		"error_code": "notebook_execution_permission_denied",
	})
	return false
}

// GetExecutionStatistics 获取执行统计
// @Summary 获取执行统计 | Get execution statistics
// @Description 专业读取仅本人执行，当前租户成员身份和授权版本须匹配；query/workflow 要求 data_read.execute，script 要求 notebook.read。| Professional reads require own execution, matching current membership and authorization version; query/workflow require data_read.execute and script require notebook.read.
// @Tags Execution
// @Produce json
// @Param source_task_id query string false "任务定义 ID | Source task ID"
// @Param start_date query string false "开始日期 YYYY-MM-DD | Start date YYYY-MM-DD"
// @Param end_date query string false "结束日期 YYYY-MM-DD | End date YYYY-MM-DD"
// @Success 200 {object} models.ExecutionStatistics "执行统计 | Execution statistics"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @Router /executions/statistics [get]
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @x-addp-conditional-permissions ["develop.data_read.execute","develop.notebook.read"]
func (h *ExecutionHandler) GetExecutionStatistics(c *gin.Context) {
	tenantID := tenantIDValue(c)

	sourceTaskID := c.Query("source_task_id")
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")

	stats, err := h.devExecutor.GetStatistics(c.Request.Context(), tenantID, sourceTaskID, startDate, endDate)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionReadFailed), "error_code": "execution_read_failed"})
		return
	}

	c.JSON(http.StatusOK, stats)
}

type ExecutionLogsResponse struct {
	ExecutionID string                        `json:"execution_id"`
	Logs        []plugin.WorkflowExecutionLog `json:"logs"`
}

// GetExecutionLogs 读取本次执行已保存的结构化日志。
// @Summary 获取执行日志 | Get execution logs
// @Description 专业读取仅本人执行，当前租户成员身份和授权版本须匹配；query/workflow 要求 data_read.execute，script 要求 notebook.read。| Professional reads require own execution, matching current membership and authorization version; query/workflow require data_read.execute and script require notebook.read.
// @Tags Execution
// @Produce json
// @Param execution_id path string true "执行ID（UUID）| Execution ID (UUID)"
// @Success 200 {object} ExecutionLogsResponse "执行日志；无记录为空数组 | Recorded logs; empty array when none were recorded"
// @Failure 503 {object} map[string]string "日志不可用 | Logs unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @Router /executions/{execution_id}/logs [get]
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @x-addp-conditional-permissions ["develop.data_read.execute","develop.notebook.read"]
func (h *ExecutionHandler) GetExecutionLogs(c *gin.Context) {
	executionID := c.Param("execution_id")

	execution, err := h.devExecutor.GetExecution(c.Request.Context(), executionID, tenantIDValue(c), "")
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionNotFound), "error_code": "execution_not_found"})
		return
	}

	c.Header("Cache-Control", "no-store")
	var raw interface{}
	if result, ok := execution.Metadata["result"].(map[string]interface{}); ok {
		raw = result["logs"]
	}
	logs, err := plugin.DecodeWorkflowExecutionLogs(raw)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": commoni18n.T(c, developi18n.MsgLogsUnavailable), "error_code": "execution_logs_unavailable"})
		return
	}
	c.JSON(http.StatusOK, ExecutionLogsResponse{ExecutionID: executionID, Logs: logs})
}

type providerExecuteDevRequest struct {
	TriggerType       string                 `json:"trigger_type"`
	Source            string                 `json:"source"`
	ParentExecutionID string                 `json:"parent_execution_id"`
	Parameters        map[string]interface{} `json:"parameters"`
}

type providerExecuteDevResponse struct {
	Status      string `json:"status"`
	ExecutionID string `json:"execution_id"`
}

// ProviderExecuteDevTask 按 TaskProvider 标准协议执行开发任务。
// @Summary 执行 TaskProvider 开发任务 | Execute TaskProvider development task
// @Description 按标准 TaskProvider 协议执行开发任务；task_type 是对外任务类型契约，映射到 Develop 内部 dev_type，parameters 会传入本次执行。| Execute a development task through the standard TaskProvider protocol; task_type is the external task contract mapped to Develop internal dev_type, and parameters are passed to this execution.
// @Tags Execution
// @Accept json
// @Produce json
// @Param task_type path string true "TaskProvider 任务类型：query/workflow/script | TaskProvider task type: query/workflow/script"
// @Param id path int true "开发任务ID | Development task ID"
// @Param request body providerExecuteDevRequest true "TaskProvider 执行请求 | TaskProvider execution request"
// @Success 202 {object} providerExecuteDevResponse "执行已启动 | Execution started"
// @Failure 400 {object} map[string]interface{} "参数错误 | Bad request"
// @Failure 500 {object} map[string]interface{} "服务器错误 | Server error"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task_provider.execute"]
// @Router /task-provider/tasks/{task_type}/{id}/execute [post]
// @Security BearerAuth
func (h *ExecutionHandler) ProviderExecuteDevTask(c *gin.Context) {
	taskType := c.Param("task_type")
	if !isDevelopTaskType(taskType) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported task_type: " + taskType})
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid ID"})
		return
	}

	var req providerExecuteDevRequest
	if err := commonAPI.BindOptionalJSONStrict(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	triggerType, err := commonExecution.NormalizeTriggerType(req.TriggerType)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	source := strings.TrimSpace(req.Source)
	if source != commonExecution.ModuleOrchestrator || strings.TrimSpace(req.ParentExecutionID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "orchestrator source and parent_execution_id are required"})
		return
	}

	tenantID := tenantIDValue(c)

	executionID, err := h.devExecutor.ExecuteWithParamsFromParentExecution(
		c.Request.Context(),
		uint(id),
		req.Parameters,
		tenantID,
		triggerType,
		source,
		req.ParentExecutionID,
		taskType,
	)
	if err != nil {
		if writeSourceReferenceError(c, err) {
			return
		}
		var parameterError *service.ExecutionParametersError
		if errors.As(err, &parameterError) {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionParametersInvalid), "error_code": "invalid_execution_parameters"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusAccepted, providerExecuteDevResponse{
		Status:      commonExecution.ExecutionStatusPending,
		ExecutionID: executionID,
	})
}

func exportUserContext(c *gin.Context) context.Context {
	bearer, _ := requestUserAccessToken(c)
	return service.WithExportUserToken(c.Request.Context(), bearer)
}
