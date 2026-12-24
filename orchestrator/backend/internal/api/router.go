package api

import (
	"net/http"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/middleware/audit"
	commonAuth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/common/modulelifecycle"
	_ "github.com/addp/orchestrator/docs"
	orchestratorauthorization "github.com/addp/orchestrator/internal/authorization"
	"github.com/addp/orchestrator/internal/repository"
	"github.com/addp/orchestrator/internal/service"
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

// SetupRouter 设置路由
func SetupRouter(
	orchRepo *repository.OrchestrationRepository,
	executionService *service.ExecutionService,
	taskProviderResolver *service.TaskProviderResolver,
	systemURL string,
	systemClient *commonClient.SystemServiceClient,
	taskAuthorizationClient *commonClient.SystemExecutionAuthorizationClient,
	serviceTokens commonClient.ServiceTokenProvider,
	lifecycle *modulelifecycle.Controller,
) *gin.Engine {
	router := modulelifecycle.NewRouter()

	// Swagger 文档
	swaggerHandler := *swaggerFiles.Handler
	router.GET("/swagger/*any", ginSwagger.WrapHandler(&swaggerHandler, ginSwagger.InstanceName("orchestrator")))
	lifecycle.RegisterHealthRoutes(router)
	router.Use(lifecycle.RequireReady())

	// CORS 中间件
	router.Use(func(c *gin.Context) {
		c.Writer.Header().Set("Access-Control-Allow-Origin", "*")
		c.Writer.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Writer.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")

		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}

		c.Next()
	})

	// 创建 HTTP 客户端
	httpClient := &http.Client{Timeout: 30 * time.Second}

	handler := NewOrchestrationHandler(
		orchRepo, executionService, taskProviderResolver, httpClient,
		taskAuthorizationClient,
		serviceTokens,
	)

	api := router.Group("/api/v1/orchestrator")

	// i18n 中间件（解析 Accept-Language 请求头）
	api.Use(commoni18n.I18nMiddleware())

	api.Use(
		commonAuth.MustNewMiddleware(commonAuth.MiddlewareConfig{SystemURL: systemURL}),
		commonAuth.MustNewContextGuard("tenant"),
	)
	api.GET("/execution-read-scope", GetExecutionReadScope)
	permission := func(keys ...string) gin.HandlerFunc {
		return commonAuth.MustNewPermissionGuard(keys...)
	}
	// 审计日志中间件（记录到 System 模块）
	if systemClient != nil {
		api.Use(audit.ServiceAuditMiddleware("orchestrator", systemClient))
	}

	{
		// TaskProvider 仅允许 Orchestrator Runtime 使用专用最小权限访问。
		taskProvider := api.Group("/task-provider")
		taskProvider.Use(commonAuth.MustNewServiceClientGuard("addp-orchestrator"))
		{
			taskProvider.GET("/tasks", permission(orchestratorauthorization.PermissionOrchestratorTaskProviderRead), handler.ListProviderOrchestrationTasks)
			taskProvider.GET("/tasks/:task_type/:id", permission(orchestratorauthorization.PermissionOrchestratorTaskProviderRead), handler.GetProviderOrchestrationTask)
			taskProvider.POST("/tasks/:task_type/:id/execute", permission(orchestratorauthorization.PermissionOrchestratorTaskProviderExecute), handler.ExecuteProviderOrchestrationTask)
			taskProvider.GET("/executions/:execution_id", permission(orchestratorauthorization.PermissionOrchestratorTaskProviderRead), handler.GetTaskProviderExecution)
		}

		// 编排管理
		api.POST("/orchestrations", permission(
			orchestratorauthorization.PermissionOrchestratorWorkflowCreate,
			orchestratorauthorization.PermissionOrchestratorWorkflowExecute,
		), handler.Create)
		api.GET("/orchestrations", permission(orchestratorauthorization.PermissionOrchestratorWorkflowRead), handler.List)
		api.GET("/orchestrations/:id", permission(orchestratorauthorization.PermissionOrchestratorWorkflowRead), handler.Get)
		api.PUT("/orchestrations/:id", permission(
			orchestratorauthorization.PermissionOrchestratorWorkflowUpdate,
			orchestratorauthorization.PermissionOrchestratorWorkflowExecute,
		), handler.Update)
		api.DELETE("/orchestrations/:id", permission(orchestratorauthorization.PermissionOrchestratorWorkflowDelete), handler.Delete)

		api.GET("/production-dependencies/:module/:id", permission(orchestratorauthorization.PermissionOrchestratorWorkflowRead), handler.Impacts)
		api.GET("/orchestrations/:id/releases/:number/health", permission(orchestratorauthorization.PermissionOrchestratorWorkflowRead), handler.ReleaseHealth)
		api.GET("/orchestrations/:id/releases/:number/batches", permission(orchestratorauthorization.PermissionOrchestratorWorkflowRead), handler.BatchHistory)
		api.GET("/orchestrations/:id/versions", permission(orchestratorauthorization.PermissionOrchestratorWorkflowRead), handler.Versions)
		api.GET("/orchestrations/:id/versions/:number", permission(orchestratorauthorization.PermissionOrchestratorWorkflowRead), handler.Version)
		api.POST("/orchestrations/:id/release-upgrades", permission(
			orchestratorauthorization.PermissionOrchestratorWorkflowRead,
			orchestratorauthorization.PermissionOrchestratorWorkflowUpdate,
			orchestratorauthorization.PermissionOrchestratorWorkflowExecute,
		), handler.UpgradeRelease)
		api.POST("/orchestrations/:id/versions", permission(orchestratorauthorization.PermissionOrchestratorWorkflowUpdate, orchestratorauthorization.PermissionOrchestratorWorkflowExecute), handler.ChangeVersion)
		api.POST("/orchestrations/:id/production/:number", permission(orchestratorauthorization.PermissionOrchestratorWorkflowExecute), handler.RunProduction)

		// 执行管理
		api.POST("/orchestrations/:id/execute", permission(orchestratorauthorization.PermissionOrchestratorWorkflowExecute), handler.Execute)
		api.GET("/orchestrations/:id/executions", permission(orchestratorauthorization.PermissionOrchestratorWorkflowRead), handler.ListExecutions)
		api.GET("/executions", permission(orchestratorauthorization.PermissionOrchestratorWorkflowRead), handler.ListAllExecutions)
		api.GET("/executions/:execution_id", permission(orchestratorauthorization.PermissionOrchestratorWorkflowRead), handler.GetProviderExecution)
		api.GET("/orch-executions/:id", permission(orchestratorauthorization.PermissionOrchestratorWorkflowRead), handler.GetExecution)
		api.POST("/orch-executions/:id/recover", permission(orchestratorauthorization.PermissionOrchestratorWorkflowExecute), handler.RecoverExecution)

		// 任务提供者发现（动态从 System 获取）
		api.GET("/task-providers", permission(orchestratorauthorization.PermissionOrchestratorWorkflowRead), handler.ListTaskProviders)
		api.GET("/task-providers/:module_name/tasks/:task_type/:id", permission(orchestratorauthorization.PermissionOrchestratorWorkflowRead), handler.GetTaskProviderTaskDetail)

		// 模块任务列表 (用于拖拽复用，动态调用)
		api.GET("/tasks", permission(orchestratorauthorization.PermissionOrchestratorWorkflowRead), handler.ListModuleTasks)
	}

	return router
}
