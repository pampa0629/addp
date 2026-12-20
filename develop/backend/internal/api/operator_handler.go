package api

import (
	"errors"
	"net/http"
	"strconv"

	commoni18n "github.com/addp/common/middleware/i18n"
	developi18n "github.com/addp/develop/backend/i18n"
	"github.com/addp/develop/backend/internal/service"
	"github.com/gin-gonic/gin"
)

// OperatorHandler 算子发现API处理器
type OperatorHandler struct {
	operatorDiscovery *service.OperatorDiscoveryService
}

// WorkflowParametersErrorResponse reports rejected workflow definition parameters.
type WorkflowParametersErrorResponse struct {
	Error     string                            `json:"error"`
	ErrorCode string                            `json:"error_code"`
	Errors    []service.WorkflowValidationIssue `json:"errors,omitempty"`
}

type OperatorListResponse struct {
	Status           string                             `json:"status"`
	WorkflowEngineID uint64                             `json:"workflow_engine_id"`
	Operators        []service.PublicOperatorDescriptor `json:"operators"`
	Count            int                                `json:"count"`
}

type WorkflowValidationRequest struct {
	WorkflowEngineID   uint                   `json:"workflow_engine_id" binding:"required"`
	WorkflowDefinition map[string]interface{} `json:"workflow_definition" binding:"required"`
}

// NewOperatorHandler 创建算子处理器
func NewOperatorHandler(operatorDiscovery *service.OperatorDiscoveryService) *OperatorHandler {
	return &OperatorHandler{
		operatorDiscovery: operatorDiscovery,
	}
}

// ListOperatorsByWorkflowEngine 获取指定工作流引擎实例的算子
// @Summary 根据工作流引擎实例获取算子列表 | List operators by workflow engine instance
// @Tags Operator
// @Produce json
// @Param Accept-Language header string false "语言偏好（zh-cn 或 en） | Preferred language (zh-cn or en)"
// @Security BearerAuth
// @Param id path int true "工作流引擎实例ID | Workflow engine instance ID"
// @Success 200 {object} OperatorListResponse "算子列表 | Operator list"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @Router /workflow-engines/{id}/operators [get]
func (h *OperatorHandler) ListOperatorsByWorkflowEngine(c *gin.Context) {
	workflowEngineID64, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || workflowEngineID64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "workflow_engine_id 必须是正整数"})
		return
	}

	operators, err := h.operatorDiscovery.GetOperatorsByWorkflowEngineIDForTenant(
		c.Request.Context(),
		uint(workflowEngineID64),
		tenantIDValue(c),
	)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	for index := range operators {
		operators[index].LocalizeAdapterParameters(operators[index].EngineType, commoni18n.GetLang(c))
	}

	c.JSON(http.StatusOK, OperatorListResponse{
		Status:           "success",
		WorkflowEngineID: workflowEngineID64,
		Operators:        operators,
		Count:            len(operators),
	})
}

// ValidateWorkflow 校验候选工作流，不创建 execution。
// @Summary 校验工作流定义 | Validate workflow definition
// @Description 按 addp.workflow/v1 基础结构和目标运行时 Public Operator Spec 校验候选工作流，不创建 execution | Validate a workflow candidate against addp.workflow/v1 and the target runtime Public Operator Spec without creating an execution
// @Tags Operator
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body WorkflowValidationRequest true "工作流校验请求 | Workflow validation request"
// @Success 200 {object} service.WorkflowValidationResult "校验结果 | Validation result"
// @Failure 400 {object} map[string]interface{} "请求或工作流引擎错误 | Invalid request or workflow engine"
// @Failure 401 {object} map[string]interface{} "未授权 | Unauthorized"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @Router /workflow-validations [post]
func (h *OperatorHandler) ValidateWorkflow(c *gin.Context) {
	var request WorkflowValidationRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "workflow_engine_id 和 workflow_definition 为必填字段"})
		return
	}
	if request.WorkflowEngineID == 0 || len(request.WorkflowDefinition) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "workflow_engine_id 必须为正整数，workflow_definition 不能为空"})
		return
	}

	result, err := h.operatorDiscovery.ValidateWorkflowForTenant(
		c.Request.Context(),
		request.WorkflowEngineID,
		request.WorkflowDefinition,
		tenantIDValue(c),
	)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	localizeWorkflowTypeIssues(c, result.Errors)
	c.JSON(http.StatusOK, result)
}

func writeWorkflowParametersError(c *gin.Context, err error) bool {
	var validation *service.WorkflowParametersError
	if !errors.As(err, &validation) {
		return false
	}
	issues := append([]service.WorkflowValidationIssue(nil), validation.Issues...)
	localizeWorkflowTypeIssues(c, issues)
	c.JSON(http.StatusBadRequest, WorkflowParametersErrorResponse{
		Error:     commoni18n.T(c, developi18n.MsgWorkflowParametersInvalid),
		ErrorCode: "invalid_workflow_parameters",
		Errors:    issues,
	})
	return true
}

func localizeWorkflowTypeIssues(c *gin.Context, issues []service.WorkflowValidationIssue) {
	for index := range issues {
		switch issues[index].Code {
		case "semantic_workflow_invalid":
			issues[index].Message = commoni18n.T(c, developi18n.MsgSemanticWorkflowInvalid)
		case "parameter_type_invalid":
			issues[index].Message = commoni18n.TWithData(c, developi18n.MsgWorkflowParameterTypeInvalid, map[string]interface{}{"Path": issues[index].Path})
		}
	}
}
