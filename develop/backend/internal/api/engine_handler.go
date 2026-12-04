package api

import (
	"net/http"

	commonClient "github.com/addp/common/client"
	engineselection "github.com/addp/common/engine/selection"
	commoni18n "github.com/addp/common/middleware/i18n"
	commonModels "github.com/addp/common/models"
	developi18n "github.com/addp/develop/backend/i18n"
	"github.com/addp/develop/backend/internal/service"
	"github.com/gin-gonic/gin"
)

// EngineHandler 引擎管理 API 处理器
type EngineHandler struct {
	systemClient *commonClient.SystemServiceClient
	federated    *service.FederatedQueryService
}

// NewEngineHandler 创建引擎处理器
func NewEngineHandler(systemClient *commonClient.SystemServiceClient, federated *service.FederatedQueryService) *EngineHandler {
	return &EngineHandler{systemClient: systemClient, federated: federated}
}

// ListEngines 获取查询工作台相关引擎及其当前连接状态。
// @Summary 获取查询工作台引擎选择项 | List engine options for the query workbench
// @Description 返回 active 查询引擎；存储引擎须有当前用户有效元数据或读取来源，纯计算 Runtime 保持原能力规则；获权非 online 项禁选 | Return active query engines; storage engines require current User metadata or read sources, pure compute runtimes retain capability rules, and authorized non-online options are disabled
// @Tags Engines
// @Produce json
// @Success 200 {array} models.EngineRuntimeDescriptor "引擎运行时描述列表 | Engine runtime descriptor list"
// @Failure 401,403,503 {object} map[string]string "核验失败 | Visibility check failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @Router /engines [get]
func (h *EngineHandler) ListEngines(c *gin.Context) {
	tenantID := tenantIDValue(c)

	// 从 System 模块获取所有声明 compute.query 能力的引擎。
	engines, err := h.systemClient.WithTenantID(tenantID).ListEngineRuntimeDescriptors(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error":   commoni18n.TWithDetail(c, developi18n.MsgEngineListFailed, err.Error()),
			"details": err.Error(),
		})
		return
	}

	queryEngines := service.FilterQueryEngineDescriptors(engines)
	approved := queryEngines[:0]
	for _, target := range queryEngines {
		if h.federated.IsApprovedQueryTarget(c.Request.Context(), tenantID, &target) {
			approved = append(approved, target)
		}
	}
	visible, err := h.filterVisibleStorageEngines(c, approved)
	if err != nil {
		writeEngineVisibilityError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, visible)
}

// ListWorkflowEngines 获取工作流引擎列表
// @Summary 获取支持 workflow 的计算引擎列表 | List workflow-capable compute engines
// @Description 返回 active 且声明 compute.workflow 能力的注册引擎；非 online 项由前端展示并禁选 | Return active registered engines declaring compute.workflow capability; clients must show but disable non-online options
// @Tags Engines
// @Produce json
// @Success 200 {array} models.EngineRuntimeDescriptor "工作流引擎运行时描述列表 | Workflow engine runtime descriptor list"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @Router /workflow-engines [get]
func (h *EngineHandler) ListWorkflowEngines(c *gin.Context) {
	tenantID := tenantIDValue(c)

	// 从 System 模块获取所有工作流引擎
	engines, err := h.systemClient.WithTenantID(tenantID).ListEngineRuntimeDescriptors(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error":   commoni18n.TWithDetail(c, developi18n.MsgWorkflowListFailed, err.Error()),
			"details": err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, filterDevelopEngineDescriptors(engines, func(engine *commonModels.Engine) bool {
		return engineselection.SupportsComputeEntrypoint(engine, "workflow")
	}))
}

// ListSparkRuntimes 获取 Apache Spark 通用引擎资源列表
// @Summary 获取所有 Apache Spark 通用引擎资源列表 | List all Apache Spark general engine resources
// @Description 返回 active 的 Spark 注册引擎及其连接状态；非 online 项由前端展示并禁选 | Return active registered Spark engines with connection status; clients must show but disable non-online options
// @Tags Engines
// @Produce json
// @Success 200 {array} models.EngineRuntimeDescriptor "Spark通用引擎描述列表 | Spark general engine descriptor list"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @Router /spark-runtimes [get]
func (h *EngineHandler) ListSparkRuntimes(c *gin.Context) {
	tenantID := tenantIDValue(c)

	// 从 System 模块获取所有 Spark 通用引擎资源
	runtimes, err := h.systemClient.WithTenantID(tenantID).ListEngineRuntimeDescriptors(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error":   commoni18n.TWithDetail(c, developi18n.MsgSparkListFailed, err.Error()),
			"details": err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, filterDevelopEngineDescriptors(runtimes, func(engine *commonModels.Engine) bool {
		return engine.EngineType == "spark"
	}))
}

func filterDevelopEngineDescriptors(
	descriptors []commonModels.EngineRuntimeDescriptor,
	include func(*commonModels.Engine) bool,
) []commonModels.EngineRuntimeDescriptor {
	filtered := make([]commonModels.EngineRuntimeDescriptor, 0, len(descriptors))
	for index := range descriptors {
		descriptor := &descriptors[index]
		engine := descriptor.AsEngine()
		if engineselection.IsSelectionOption(engine) && include(engine) {
			filtered = append(filtered, *descriptor)
		}
	}
	return filtered
}
