package api

import (
	"errors"
	commonapi "github.com/addp/common/api"
	commonclient "github.com/addp/common/client"
	"net/http"
	"strconv"

	commoni18n "github.com/addp/common/middleware/i18n"
	moni18n "github.com/addp/monitor/i18n"
	"github.com/addp/monitor/internal/service"
	"github.com/gin-gonic/gin"
)

// ExecutionHandler 执行记录 Handler
type ExecutionHandler struct {
	queryService *service.ExecutionQueryService
	traceService *service.TraceService
}

// NewExecutionHandler 创建 Handler
func NewExecutionHandler(queryService *service.ExecutionQueryService, traceService *service.TraceService) *ExecutionHandler {
	return &ExecutionHandler{
		queryService: queryService,
		traceService: traceService,
	}
}

// ListExecutions 分页查询执行记录
// @Summary 查询执行记录列表 | List execution records
// @Tags Monitor
// @Produce json
// @Param module query string false "模块名 | Module"
// @Param task_type query string false "任务类型 | Task type"
// @Param execution_id query string false "执行 UUID | Execution UUID"
// @Param task_name query string false "任务名称（包含匹配） | Task name (contains)"
// @Param source_task_id query string false "任务定义 ID，字符串软引用 | Source task ID as string soft reference"
// @Param source query string false "触发来源模块 | Source module"
// @Param status query string false "执行状态 | Status"
// @Param trigger_type query string false "触发类型 | Trigger type"
// @Param page query int false "页码 | Page" default(1)
// @Param page_size query int false "每页数量 | Page size" default(20) minimum(1) maximum(100)
// @Failure 400 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Success 200 {object} service.ListExecutionsResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["monitor.execution.read"]
// @Router /executions [get]
// @Security BearerAuth
func (h *ExecutionHandler) ListExecutions(c *gin.Context) {
	tenantID, ok := requireTenantID(c)
	if !ok {
		return
	}

	// 解析查询参数
	page, pageErr := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, sizeErr := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if pageErr != nil || sizeErr != nil || page < 1 || pageSize < 1 || pageSize > 100 {
		c.JSON(http.StatusBadRequest, gin.H{"error_code": "invalid_params", "error": commoni18n.T(c, commoni18n.MsgInvalidParams)})
		return
	}

	req := &service.ListExecutionsRequest{
		TenantID:     tenantID,
		Module:       c.Query("module"),
		TaskType:     c.Query("task_type"),
		ExecutionID:  c.Query("execution_id"),
		TaskName:     c.Query("task_name"),
		SourceTaskID: stringPtrFromQuery(c.Query("source_task_id")),
		Source:       c.Query("source"),
		Status:       c.Query("status"),
		TriggerType:  c.Query("trigger_type"),
		Page:         page,
		PageSize:     pageSize,
	}
	if req.SourceTaskID != nil && (req.Module == "" || req.TaskType == "") {
		c.JSON(http.StatusBadRequest, gin.H{"error_code": "invalid_params", "error": commoni18n.T(c, commoni18n.MsgInvalidParams)})
		return
	}

	// 查询执行记录
	resp, err := h.queryService.ListExecutions(c.Request.Context(), req)
	if err != nil {
		respondExecutionReadError(c, err)
		return
	}

	c.JSON(http.StatusOK, resp)
}

func stringPtrFromQuery(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// GetExecution 获取单条执行记录
// @Summary 获取执行记录详情 | Get execution record detail
// @Tags Monitor
// @Produce json
// @Param id path int true "执行ID | Execution ID"
// @Success 200 {object} service.ExecutionObservation
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["monitor.execution.read"]
// @Router /executions/{id} [get]
// @Security BearerAuth
func (h *ExecutionHandler) GetExecution(c *gin.Context) {
	tenantID, ok := requireTenantID(c)
	if !ok {
		return
	}

	// 解析 ID
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, moni18n.MsgInvalidExecutionID)})
		return
	}

	// 查询执行记录
	execution, err := h.queryService.GetExecution(c.Request.Context(), id, tenantID)
	if err != nil {
		respondExecutionReadError(c, err)
		return
	}

	c.JSON(http.StatusOK, execution)
}

// GetExecutionByExecutionID 获取单条执行记录
// @Summary 按 execution_id 获取执行记录详情 | Get execution record detail by execution_id
// @Tags Monitor
// @Produce json
// @Param execution_id path string true "执行 UUID | Execution UUID"
// @Success 200 {object} service.ExecutionObservation
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["monitor.execution.read"]
// @Router /executions/by-execution-id/{execution_id} [get]
// @Security BearerAuth
func (h *ExecutionHandler) GetExecutionByExecutionID(c *gin.Context) {
	tenantID, ok := requireTenantID(c)
	if !ok {
		return
	}

	executionID := c.Param("execution_id")
	if executionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, moni18n.MsgInvalidExecutionID)})
		return
	}

	execution, err := h.queryService.GetExecutionByExecutionID(c.Request.Context(), executionID, tenantID)
	if err != nil {
		respondExecutionReadError(c, err)
		return
	}

	c.JSON(http.StatusOK, execution)
}

// GetExecutionTree 获取执行记录树
// @Summary 获取执行记录树 | Get execution tree
// @Tags Monitor
// @Produce json
// @Param id path int true "执行ID | Execution ID"
// @Success 200 {object} service.ExecutionTreeNode
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["monitor.execution.read"]
// @Router /executions/{id}/tree [get]
// @Security BearerAuth
func (h *ExecutionHandler) GetExecutionTree(c *gin.Context) {
	tenantID, ok := requireTenantID(c)
	if !ok {
		return
	}

	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, moni18n.MsgInvalidExecutionID)})
		return
	}

	tree, err := h.queryService.GetExecutionTree(c.Request.Context(), id, tenantID)
	if err != nil {
		respondExecutionReadError(c, err)
		return
	}

	c.JSON(http.StatusOK, tree)
}

// GetExecutionTreeByExecutionID 获取执行记录树
// @Summary 按 execution_id 获取执行记录树 | Get execution tree by execution_id
// @Description 表写入可附带 write.column_index（1 起始写入列序号）、declared_type 和 target_change_possible=true；风险缺失不表示没有副作用，不包含列值或原始驱动正文。| Table writes may include write.column_index (1-based write column), declared_type and target_change_possible=true; absent risk does not prove no effects. Column values and raw driver text are excluded.
// @Description 失败诊断 error_details.diagnostic 使用 schema_version=addp.execution-failure/v3、stage 和 reason 闭合码；可选 sql.object(kind/name) 与 sql.position(line/column) 仅含 Provider 确认的对象名及原查询位置；历史未记录当前契约时省略。| Failure error_details.diagnostic uses schema_version=addp.execution-failure/v3 and closed stage/reason codes; optional sql.object(kind/name) and sql.position(line/column) contain only provider-confirmed identifiers and original-source positions; omitted when the current contract was not recorded.
// @Tags Monitor
// @Produce json
// @Param execution_id path string true "执行 UUID | Execution UUID"
// @Success 200 {object} service.ExecutionTreeNode
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["monitor.execution.read"]
// @Router /executions/by-execution-id/{execution_id}/tree [get]
// @Security BearerAuth
func (h *ExecutionHandler) GetExecutionTreeByExecutionID(c *gin.Context) {
	tenantID, ok := requireTenantID(c)
	if !ok {
		return
	}

	executionID := c.Param("execution_id")
	if executionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, moni18n.MsgInvalidExecutionID)})
		return
	}

	tree, err := h.queryService.GetExecutionTreeByExecutionID(c.Request.Context(), executionID, tenantID)
	if err != nil {
		respondExecutionReadError(c, err)
		return
	}

	c.JSON(http.StatusOK, tree)
}

func respondExecutionReadError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, commonclient.ErrExecutionOwnerUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error_code": "execution_owner_unavailable", "error": commoni18n.T(c, moni18n.MsgExecutionOwnerUnavailable)})
	case errors.Is(err, commonapi.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": commoni18n.T(c, moni18n.MsgExecutionNotFound)})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error_code": "internal_error", "error": commoni18n.T(c, moni18n.MsgDiagnosticQueryFailed)})
	}
}
