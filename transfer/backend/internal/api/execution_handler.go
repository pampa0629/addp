package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	commonAPI "github.com/addp/common/api"
	commonAuthorization "github.com/addp/common/authorization"
	commonClient "github.com/addp/common/client"
	commonExecution "github.com/addp/common/execution"
	commonAuth "github.com/addp/common/middleware/auth"
	i18nmiddleware "github.com/addp/common/middleware/i18n"
	"github.com/addp/common/taskprovider"
	transferi18n "github.com/addp/transfer/i18n"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/repository"
	"github.com/addp/transfer/internal/service"
	"github.com/gin-gonic/gin"
)

// ExecutionHandler 执行记录管理 API Handler
type ExecutionHandler struct {
	executionService *service.ExecutionService
	taskService      *service.TaskService
}

// BindFileGDBExportAuthorization 绑定 Manager 取得的精确源表授权。
// @Summary 绑定 FileGDB 导出源表授权 | Bind FileGDB export source authorization
// @Description 仅 Manager 租户服务可以绑定自己的待执行导出。Transfer 核对冻结配置与授权范围，执行时由 System 按实际租约重新验证。| Only the Manager tenant service may bind its pending export. Transfer checks the frozen config and scope. System checks the actual lease at execution time.
// @Tags 执行管理 | Execution Management
// @Accept json
// @Param execution_id path string true "执行 UUID | Execution UUID"
// @Param request body commonClient.IssuedFileGDBExportAuthorization true "System 签发的源表授权 | System-issued source authorization"
// @Success 204
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.execution.create"]
// @Router /executions/{execution_id}/filegdb-source-authorization [put]
// @Security BearerAuth
func (h *ExecutionHandler) BindFileGDBExportAuthorization(c *gin.Context) {
	if h == nil || h.taskService == nil {
		commonAPI.InternalServerError(c, i18nmiddleware.T(c, i18nmiddleware.MsgExportSourceUnavailable))
		return
	}
	var issued commonClient.IssuedFileGDBExportAuthorization
	if err := commonAPI.BindOptionalJSONStrict(c, &issued); err != nil {
		commonAPI.BadRequestError(c, i18nmiddleware.T(c, i18nmiddleware.MsgInvalidParams))
		return
	}
	err := h.taskService.BindFileGDBExportAuthorization(c.Request.Context(), commonAuth.GetTenantID(c), c.Param("execution_id"), &issued)
	switch {
	case err == nil:
		c.Status(http.StatusNoContent)
	case errors.Is(err, commonAPI.ErrForbidden):
		commonAPI.ForbiddenError(c, i18nmiddleware.T(c, i18nmiddleware.MsgForbidden))
	case errors.Is(err, commonAPI.ErrConflict):
		commonAPI.ErrorResponse(c, http.StatusConflict, i18nmiddleware.T(c, i18nmiddleware.MsgExportSourceUnavailable))
	default:
		respondExecutionReadError(c, err)
	}
}

// NewExecutionHandler 创建 ExecutionHandler
func NewExecutionHandler(executionService *service.ExecutionService, taskService *service.TaskService) *ExecutionHandler {
	return &ExecutionHandler{
		executionService: executionService,
		taskService:      taskService,
	}
}

// CreateExecution 创建一次性 bounded sync execution。
// @Summary 创建一次性同步执行 | Create one-off sync execution
// @Description 模块服务创建无任务定义的 bounded sync execution；来源由认证 Client ID 推导。导出会话必须核验 owner 保存的 UUID、请求摘要及用户事实；无会话的机器执行不声明人类发起用户。| A module service creates a bounded sync execution without a task definition; its source is derived from the authenticated Client ID. An export session must verify the owner's UUID, request digest and initiator facts; a machine execution without a session has no human initiator.
// @Tags 执行管理 | Execution Management
// @Accept json
// @Produce json
// @Param request body models.CreateAdHocExecutionRequest true "一次性同步执行 | One-off sync execution"
// @Success 202 {object} models.CreateAdHocExecutionResponse
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.execution.create"]
// @Router /executions [post]
// @Security BearerAuth
func (h *ExecutionHandler) CreateExecution(c *gin.Context) {
	if h == nil || h.taskService == nil {
		commonAPI.InternalServerError(c, "transfer execution service is unavailable")
		return
	}
	var req models.CreateAdHocExecutionRequest
	if err := commonAPI.BindOptionalJSONStrict(c, &req); err != nil {
		commonAPI.BadRequestError(c, i18nmiddleware.T(c, i18nmiddleware.MsgInvalidParams))
		return
	}
	sourceModule, ok := transferExecutionSourceModule(c)
	if !ok {
		commonAPI.ForbiddenError(c, "one-off transfer execution requires a module service client")
		return
	}
	result, err := h.taskService.CreateAdHocExecution(
		c.Request.Context(), &req, sourceModule, commonAuth.GetTenantID(c),
	)
	if err != nil {
		if errors.Is(err, commonAPI.ErrForbidden) {
			commonAPI.ForbiddenError(c, i18nmiddleware.T(c, i18nmiddleware.MsgForbidden))
			return
		}
		if errors.Is(err, service.ErrExportSourceUnavailable) {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": i18nmiddleware.T(c, i18nmiddleware.MsgExportSourceUnavailable)})
			return
		}
		if errors.Is(err, service.ErrInvalidTaskConfig) {
			commonAPI.BadRequestError(c, i18nmiddleware.T(c, i18nmiddleware.MsgInvalidParams))
			return
		}
		respondExecutionReadError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, result)
}

func transferExecutionSourceModule(c *gin.Context) (string, bool) {
	authContext, exists := commonAuth.AuthContextFromGin(c)
	clientID := strings.TrimSpace(commonAuth.GetClientID(c))
	if !exists || authContext.Principal.Type != "service_principal" || !strings.HasPrefix(clientID, "addp-") {
		return "", false
	}
	module := strings.TrimPrefix(clientID, "addp-")
	if commonAuthorization.ValidateOwnerModuleName(module) != nil {
		return "", false
	}
	return module, true
}

// GetExecution 获取执行记录详情
// @Summary 获取执行详情 | Get execution detail
// @Description CSV／TSV 表头无效返回 code=delimited_header_invalid 和 diagnostic.delimited_header.column（从 1 起算），重名时附 first_column。 | Invalid CSV or TSV headers return code=delimited_header_invalid and diagnostic.delimited_header.column (one-based), with first_column for duplicates.
// @Description 写入失败沿 error_details.diagnostic v3 返回受控原因；可确定时含 write.column_index（本次写入列的 1 起始序号）和 declared_type。target_change_possible=true 提示目标数据或表结构可能已改变；缺失该字段不证明无副作用。不返回原始错误或业务值。| Write failures use controlled diagnostic v3 reasons, with write.column_index (1-based actual write column) and declared_type when proven. target_change_possible=true warns that target data or structure may have changed; omission is not proof of no effects. Raw errors and business values are excluded.
// @Description 第一方、普通 OAuth User 或精确 transfer.execution.get 委托；当前租户 transfer/sync 的任务历史（含已删除定义），无定义执行仅发起人可读。返回声明的专业诊断事实，不包含原始配置、checkpoint 或任意 metadata。| First-party or ordinary OAuth Users and exact transfer.execution.get delegation may read tenant transfer/sync task history, including deleted definitions, and their own ad-hoc executions. Only declared professional diagnostic facts are returned; raw configuration, checkpoints and arbitrary metadata are excluded.
// @Tags 执行管理 | Execution Management
// @Produce json
// @Param execution_id path string true "执行ID | Execution ID"
// @Success 200 {object} ExecutionResponse
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.task.read"]
// @Router /executions/{execution_id} [get]
// @Security BearerAuth
func (h *ExecutionHandler) GetExecution(c *gin.Context) {
	h.getExecution(c)
}

// GetOwnedExecutionResult 获取当前模块自己创建的一次性执行结果。
// @Summary 获取模块一次性执行结果 | Get module-owned one-off execution result
// @Description 导出成功后返回 export_protection_current；按当前 Transfer 本地投影和私有执行记录核验，不返回保护记录。缺失或 false 不能交付文件。| Successful exports include export_protection_current, checked against current local Transfer protection and the private receipt. Missing or false forbids artifact delivery.
// @Description 仅返回 source 与当前模块 Service Client 一致、且没有 Transfer 任务定义的一次性 execution。| Returns only a one-off execution whose source matches the authenticated module Service Client and which has no Transfer task definition.
// @Tags 执行管理 | Execution Management
// @Produce json
// @Param execution_id path string true "执行ID | Execution ID"
// @Success 200 {object} ModuleExecutionResult
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Failure 503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.execution.read"]
// @Router /executions/{execution_id}/result [get]
// @Security BearerAuth
func (h *ExecutionHandler) GetOwnedExecutionResult(c *gin.Context) {
	if h == nil || h.executionService == nil {
		commonAPI.InternalServerError(c, "transfer execution service is unavailable")
		return
	}
	sourceModule, ok := transferExecutionSourceModule(c)
	if !ok {
		commonAPI.ForbiddenError(c, "one-off transfer execution result requires a module service client")
		return
	}
	execution, err := h.executionService.GetOwnedExecutionByExecutionID(
		c.Request.Context(), c.Param("execution_id"), commonAuth.GetTenantID(c), sourceModule,
	)
	if err != nil {
		respondExecutionReadError(c, err)
		return
	}
	result, err := projectModuleExecution(c, execution)
	if err != nil {
		respondExecutionReadError(c, err)
		return
	}
	if execution.Status == models.ExecutionStatusSuccess && execution.Metadata[models.ExportProtectionMetadataKey] != nil {
		valid, err := h.executionService.ExportArtifactCurrent(c.Request.Context(), int64(commonAuth.GetTenantID(c)), execution.ExecutionID)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error_code": "transfer_export_protection_unavailable", "error": i18nmiddleware.T(c, transferi18n.MsgExportProtectionUnavailable)})
			return
		}
		result.ExportProtectionCurrent = &valid
	}
	c.JSON(http.StatusOK, result)
}

// ProviderGetExecution 获取 TaskProvider 执行状态。
// @Summary 获取 TaskProvider 执行状态 | Get TaskProvider execution status
// @Tags TaskProvider
// @Produce json
// @Param execution_id path string true "执行ID | Execution ID"
// @Success 200 {object} taskprovider.ExecutionStatusResponse
// @Failure 404 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.task_provider.read"]
// @Router /task-provider/executions/{execution_id} [get]
// @Security BearerAuth
func (h *ExecutionHandler) ProviderGetExecution(c *gin.Context) {
	tenantID := commonAuth.GetTenantID(c)
	executionID := c.Param("execution_id")

	execution, err := h.executionService.GetTaskProviderExecutionByExecutionID(c.Request.Context(), executionID, tenantID)
	if err != nil {
		respondExecutionReadError(c, err)
		return
	}

	c.JSON(http.StatusOK, taskprovider.NewExecutionStatusResponse(execution))
}

func (h *ExecutionHandler) getExecution(c *gin.Context) {
	if !installTransferUserReadScope(c) {
		return
	}
	tenantID := commonAuth.GetTenantID(c)
	executionID := c.Param("execution_id")

	execution, err := h.executionService.GetExecutionByExecutionID(c.Request.Context(), executionID, tenantID)
	if err != nil {
		respondExecutionReadError(c, err)
		return
	}

	respondExecution(c, http.StatusOK, execution)
}

// ListExecutions 获取执行记录列表
// @Summary 获取执行列表 | List executions
// @Tags 执行管理 | Execution Management
// @Produce json
// @Param task_id query int false "任务ID | Task ID"
// @Param status query string false "执行状态 | Status"
// @Param page query int false "页码 | Page" default(1)
// @Param page_size query int false "每页数量 | Page size" default(20)
// @Success 200 {object} ExecutionListResponse
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.task.read"]
// @Router /executions [get]
// @Security BearerAuth
func (h *ExecutionHandler) ListExecutions(c *gin.Context) {
	if !installTransferUserReadScope(c) {
		return
	}
	tenantID := commonAuth.GetTenantID(c)

	// 分页参数
	page, pageSize := commonAPI.GetPaginationParams(c)

	// 如果指定了 task_id，调用单任务执行记录查询
	if taskIDStr := c.Query("task_id"); taskIDStr != "" {
		if taskID, err := strconv.ParseUint(taskIDStr, 10, 32); err == nil && taskID > 0 {
			executions, total, err := h.executionService.ListExecutions(c.Request.Context(), uint(taskID), tenantID, page, pageSize)
			if err != nil {
				respondExecutionReadError(c, err)
				return
			}

			respondExecutions(c, executions, total, page, pageSize)
			return
		}
		commonAPI.BadRequestError(c, i18nmiddleware.T(c, i18nmiddleware.MsgInvalidParams))
		return
	}

	// 全局执行列表（所有任务的执行记录）
	filters := make(map[string]interface{})
	if status := c.Query("status"); status != "" {
		filters["status"] = status
	}

	executions, total, err := h.executionService.ListAllExecutions(c.Request.Context(), tenantID, filters, page, pageSize)
	if err != nil {
		respondExecutionReadError(c, err)
		return
	}

	respondExecutions(c, executions, total, page, pageSize)
}

// GetTaskExecutions 获取指定任务的执行记录
// @Summary 获取任务执行列表 | List task executions
// @Tags 执行管理 | Execution Management
// @Produce json
// @Param id path int true "任务ID | Task ID"
// @Param page query int false "页码 | Page" default(1)
// @Param page_size query int false "每页数量 | Page size" default(20)
// @Success 200 {object} ExecutionListResponse
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.task.read"]
// @Router /task-definitions/{id}/executions [get]
// @Security BearerAuth
func (h *ExecutionHandler) GetTaskExecutions(c *gin.Context) {
	if !installTransferUserReadScope(c) {
		return
	}
	taskID, ok := commonAPI.ParseUintParam(c, "id")
	if !ok {
		return
	}

	tenantID := commonAuth.GetTenantID(c)

	// 分页参数
	page, pageSize := commonAPI.GetPaginationParams(c)

	// 使用 ListExecutions 方法
	executions, total, err := h.executionService.ListExecutions(c.Request.Context(), taskID, tenantID, page, pageSize)
	if err != nil {
		respondExecutionReadError(c, err)
		return
	}

	respondExecutions(c, executions, total, page, pageSize)
}

// RetryExecution 重试失败的执行
// @Summary 重试执行 | Retry execution
// @Description 为允许重试的失败 bounded execution 创建 restartable retry；continuous execution 和 schema drift blocked CDC 不支持 retry。| Create a restartable retry for an eligible failed bounded execution. Continuous executions and schema-drift-blocked CDC do not support retry.
// @Tags 执行管理 | Execution Management
// @Produce json
// @Param execution_id path string true "执行ID | Execution ID"
// @Success 200 {object} ExecutionResponse
// @Failure 409 {object} map[string]string "CDC 被结构变化或 Kafka 位点丢失阻塞 | CDC blocked by schema change or Kafka position loss (transfer_cdc_buffer_position_lost)"
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.task.execute"]
// @Router /executions/{execution_id}/retry [post]
// @Security BearerAuth
func (h *ExecutionHandler) RetryExecution(c *gin.Context) {
	tenantID := commonAuth.GetTenantID(c)
	userID := commonAuth.GetUserID(c)
	execution, ok := h.getExecutionByExecutionID(c, tenantID)
	if !ok {
		return
	}

	newExecution, err := h.executionService.RetryExecution(transferTaskAuthorizationContext(c), execution.ID, tenantID, userID)
	if err != nil {
		if errors.Is(err, service.ErrCDCSchemaChangeBlocked) || errors.Is(err, repository.ErrCDCBufferPositionLost) {
			respondTaskServiceError(c, err)
			return
		}
		respondExecutionReadError(c, err)
		return
	}

	respondExecution(c, http.StatusOK, newExecution)
}

// GetExecutionProgress 获取执行进度
// @Summary 获取执行进度 | Get execution progress
// @Tags 执行管理 | Execution Management
// @Produce json
// @Param execution_id path string true "执行ID | Execution ID"
// @Success 200 {object} ExecutionProgressResponse
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.task.read"]
// @Router /executions/{execution_id}/progress [get]
// @Security BearerAuth
func (h *ExecutionHandler) GetExecutionProgress(c *gin.Context) {
	if !installTransferUserReadScope(c) {
		return
	}
	tenantID := commonAuth.GetTenantID(c)
	execution, ok := h.getExecutionByExecutionID(c, tenantID)
	if !ok {
		return
	}

	progress := ExecutionProgressResponse{
		ExecutionID: execution.ExecutionID, TaskID: execution.TaskID, Status: execution.Status,
		StartTime: execution.StartTime, EndTime: execution.EndTime,
		RecordsRead: execution.RecordsRead, RecordsWritten: execution.RecordsWritten,
		BytesRead: execution.BytesRead, BytesWritten: execution.BytesWritten, ErrorDetails: execution.ErrorDetails,
	}
	if !execution.StartTime.IsZero() {
		if duration := execution.Duration().Seconds(); duration > 0 {
			progress.Duration = duration
			progress.QPS = float64(execution.RecordsWritten) / duration
		}
	}

	c.JSON(http.StatusOK, progress)
}

// ExecutionEventPage is the shared safe event response.
type ExecutionEventPage = commonExecution.EventPage

// GetExecutionEvents 获取安全过程事件
// @Summary 获取执行过程事件 | Get execution process events
// @Description 按 ID 游标读取最近 30 天结构化事件，每页最多 100 条。| Read safe structured events retained for 30 days with an ID cursor, up to 100 per page.
// @Tags 执行管理 | Execution Management
// @Produce json
// @Param execution_id path string true "执行ID | Execution ID"
// @Param after query int false "上一页末尾事件 ID | Last event ID" minimum(0)
// @Param limit query int false "每页事件数 | Page size" default(100) minimum(1) maximum(100)
// @Success 200 {object} ExecutionEventPage
// @Failure 400 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.task.read"]
// @Router /executions/{execution_id}/events [get]
// @Security BearerAuth
func (h *ExecutionHandler) GetExecutionEvents(c *gin.Context) {
	if !installTransferUserReadScope(c) {
		return
	}

	tenantID := commonAuth.GetTenantID(c)
	execution, ok := h.getExecutionByExecutionID(c, tenantID)
	if !ok {
		return
	}
	after, afterErr := strconv.ParseInt(c.DefaultQuery("after", "0"), 10, 64)
	limit, limitErr := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if afterErr != nil || limitErr != nil || after < 0 || limit < 1 || limit > 100 {
		commonAPI.BadRequestError(c, i18nmiddleware.T(c, i18nmiddleware.MsgInvalidParams))
		return
	}
	page, err := h.executionService.GetExecutionEvents(c.Request.Context(), execution.ExecutionID, tenantID, after, limit)
	if err != nil {
		commonAPI.InternalServerError(c, i18nmiddleware.T(c, transferi18n.MsgExecutionEventsUnavailable))
		return
	}
	c.JSON(http.StatusOK, page)
}

func (h *ExecutionHandler) getExecutionByExecutionID(c *gin.Context, tenantID uint) (*models.TaskExecution, bool) {
	executionID := c.Param("execution_id")
	execution, err := h.executionService.GetExecutionByExecutionID(c.Request.Context(), executionID, tenantID)
	if err != nil {
		respondExecutionReadError(c, err)
		return nil, false
	}
	return execution, true
}

// GetExecutionStatistics 获取执行统计
// @Summary 获取执行统计 | Get execution statistics
// @Tags 执行管理 | Execution Management
// @Produce json
// @Param task_id query int false "任务ID | Task ID"
// @Param start_time query string false "开始时间 | Start time"
// @Param end_time query string false "结束时间 | End time"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.task.read"]
// @Router /executions/statistics [get]
// @Security BearerAuth
func (h *ExecutionHandler) GetExecutionStatistics(c *gin.Context) {
	if !installTransferUserReadScope(c) {
		return
	}
	tenantID := commonAuth.GetTenantID(c)

	filters := make(map[string]interface{})
	if taskID := c.Query("task_id"); taskID != "" {
		id, err := strconv.ParseUint(taskID, 10, 32)
		if err != nil || id == 0 {
			commonAPI.BadRequestError(c, i18nmiddleware.T(c, i18nmiddleware.MsgInvalidParams))
			return
		}
		filters["task_id"] = uint(id)
	}
	for _, key := range []string{"start_time", "end_time"} {
		if value := c.Query(key); value != "" {
			parsed, err := time.Parse(time.RFC3339Nano, value)
			if err != nil {
				commonAPI.BadRequestError(c, i18nmiddleware.T(c, i18nmiddleware.MsgInvalidParams))
				return
			}
			filters[key] = parsed
		}
	}
	if start, ok := filters["start_time"].(time.Time); ok {
		if end, ok := filters["end_time"].(time.Time); ok && start.After(end) {
			commonAPI.BadRequestError(c, i18nmiddleware.T(c, i18nmiddleware.MsgInvalidParams))
			return
		}
	}

	stats, err := h.executionService.GetExecutionStatistics(c.Request.Context(), tenantID, filters)
	if err != nil {
		respondExecutionReadError(c, err)
		return
	}

	c.JSON(http.StatusOK, stats)
}
