package api

import (
	commonClient "github.com/addp/common/client"
	"github.com/addp/common/middleware/audit"
	commonAuth "github.com/addp/common/middleware/auth"
	commonCors "github.com/addp/common/middleware/cors"
	i18nmiddleware "github.com/addp/common/middleware/i18n"

	"github.com/addp/common/modulelifecycle"
	_ "github.com/addp/transfer/docs"
	_ "github.com/addp/transfer/i18n"
	transferauthorization "github.com/addp/transfer/internal/authorization"
	"github.com/addp/transfer/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

// SetupRouter 设置路由
func SetupRouter(
	cleanupResults *CleanupResultHandler,
	taskService *service.TaskService,
	executionService *service.ExecutionService,
	continuousPolicyService *service.ContinuousPolicyService,
	fieldDefinitionRecommendationService *service.FieldDefinitionRecommendationService,
	systemURL string,
	metaURL string,
	redisClient *redis.Client,
	systemClient *commonClient.SystemClient,
	systemServiceClient *commonClient.SystemServiceClient,
	lifecycle *modulelifecycle.Controller,
) *gin.Engine {
	router := modulelifecycle.NewRouter()

	// Swagger 文档
	swaggerHandler := *swaggerFiles.Handler
	router.GET("/swagger/*any", ginSwagger.WrapHandler(&swaggerHandler, ginSwagger.InstanceName("transfer")))

	// 全局中间件
	router.Use(commonCors.CORS())
	router.Use(i18nmiddleware.I18nMiddleware()) // 国际化中间件

	lifecycle.RegisterHealthRoutes(router)
	router.Use(lifecycle.RequireReady())

	// API 路由组
	api := router.Group("/api/v1/transfer")
	platform := api.Group("")
	platform.Use(
		commonAuth.MustNewMiddleware(commonAuth.MiddlewareConfig{SystemURL: systemURL}),
		commonAuth.MustNewContextGuard("platform"),
		commonAuth.MustNewDelegatedPolicyGuard("transfer", transferDelegatedToolPolicies()),
	)
	if systemClient != nil {
		platform.Use(audit.ServiceAuditMiddleware("transfer", systemServiceClient))
	}
	platform.GET("/runtime/cdc-risk-observations", commonAuth.MustNewServiceClientGuard("addp-monitor"), commonAuth.MustNewPermissionGuard(transferauthorization.PermissionTransferCdcRiskObservationRead), NewTaskHandler(taskService).ReadCDCRisks)
	if continuousPolicyService != nil {
		handler := NewContinuousPolicyHandler(continuousPolicyService)
		platform.GET("/settings/continuous-policy", commonAuth.MustNewPermissionGuard(transferauthorization.PermissionTransferConfigurationRead), handler.Get)
		platform.PUT("/settings/continuous-policy", commonAuth.MustNewPermissionGuard(transferauthorization.PermissionTransferConfigurationUpdate), handler.Update)
	}

	// 公开接口（无需认证）
	public := api.Group("")
	{
		public.GET("/ping", ping)
	}

	// 受保护接口（需要 JWT 认证）
	protected := api.Group("")
	protected.Use(
		commonAuth.MustNewMiddleware(commonAuth.MiddlewareConfig{SystemURL: systemURL}),
		commonAuth.MustNewContextGuard("tenant"),
		commonAuth.MustNewDelegatedPolicyGuard("transfer", transferDelegatedToolPolicies()),
	)
	protected.GET("/execution-read-scope", GetExecutionReadScope)
	protected.GET("/cleanup-executions/:execution_id/result", commonAuth.MustNewPermissionGuard("transfer.cleanup_result.read", "system.cleanup.read"), cleanupResults.Get)
	permission := func(keys ...string) gin.HandlerFunc {
		return commonAuth.MustNewPermissionGuard(keys...)
	}
	// 审计日志中间件（记录到 System 模块）
	if systemClient != nil {
		protected.Use(audit.ServiceAuditMiddleware("transfer", systemServiceClient))
	}

	// 创建 Handlers
	taskHandler := NewTaskHandler(taskService)
	protected.GET("/run-approvals/:id", permission(transferauthorization.PermissionTransferTaskRead), taskHandler.GetRunApproval)
	protected.POST("/run-approvals/:id/decision", permission(transferauthorization.PermissionTransferTaskExecute), taskHandler.DecideRunApproval)
	protected.GET("/runtime/tasks/:id/cdc-target", commonAuth.MustNewServiceClientGuard("addp-system"), permission(transferauthorization.PermissionTransferCdcTargetRead), taskHandler.ReadApprovedCDCTarget)
	protected.POST("/runtime/tasks/:id/cdc-target/apply-claim-check", commonAuth.MustNewServiceClientGuard("addp-system"), permission(transferauthorization.PermissionTransferCdcTargetRead), taskHandler.ReadClaimedCDCTarget)
	protected.GET("/runtime/tasks/:id/cdc-source", commonAuth.MustNewServiceClientGuard("addp-system"), permission(transferauthorization.PermissionTransferCdcSourceRead), taskHandler.ReadRunningCDCSource)
	executionHandler := NewExecutionHandler(executionService, taskService)
	protected.GET("/runtime/executions/:execution_id/production-receipt", commonAuth.MustNewServiceClientGuard("addp-system", "addp-meta"), permission(transferauthorization.PermissionTransferProductionReceiptRead), executionHandler.ReadProductionReceipt)
	capabilityHandler := NewTransferCapabilityHandler()
	fieldDefinitionRecommendationHandler := NewFieldDefinitionRecommendationHandler(fieldDefinitionRecommendationService)

	protected.GET("/source-protection-options", permission(transferauthorization.PermissionTransferTaskExecute), taskHandler.SourceProtectionOptions)
	protected.POST("/source-protection-checks", permission(transferauthorization.PermissionTransferTaskExecute), taskHandler.CheckSourceProtection)
	protected.GET("/capabilities", capabilityHandler.Get)
	protected.POST("/task-config-drafts", permission(transferauthorization.PermissionTransferTaskCreate, "meta.catalog.read", "system.engine.read", "manager.data_item.read"), taskHandler.BuildTaskConfigDraft)
	protected.POST("/task-config-checks", permission(transferauthorization.PermissionTransferTaskCreate, "meta.catalog.read", "system.engine.read"), taskHandler.CheckTaskConfig)
	protected.POST("/field-definition-recommendations", permission(transferauthorization.PermissionTransferTaskCreate), fieldDefinitionRecommendationHandler.Create)
	// TaskProvider 只允许 Orchestrator Runtime 使用专用最小权限访问。
	taskProvider := protected.Group("/task-provider")
	taskProvider.Use(commonAuth.MustNewServiceClientGuard("addp-orchestrator"))
	{
		taskProvider.GET("/tasks", permission(transferauthorization.PermissionTransferTaskProviderRead), taskHandler.ProviderListTasks)
		taskProvider.GET("/tasks/:task_type/:id", permission(transferauthorization.PermissionTransferTaskProviderRead), taskHandler.ProviderGetTask)
		taskProvider.POST("/tasks/:task_type/:id/execute", permission(transferauthorization.PermissionTransferTaskProviderExecute), taskHandler.ProviderExecuteTask)
		taskProvider.GET("/executions/:execution_id", permission(transferauthorization.PermissionTransferTaskProviderRead), executionHandler.ProviderGetExecution)
	}

	taskDefinitions := protected.Group("/task-definitions")
	{
		taskDefinitions.GET("", permission(transferauthorization.PermissionTransferTaskRead), taskHandler.ListTasks)                    // 获取任务列表
		taskDefinitions.POST("", permission(transferauthorization.PermissionTransferTaskCreate), taskHandler.CreateTask)                // 创建任务
		taskDefinitions.GET("/statistics", permission(transferauthorization.PermissionTransferTaskRead), taskHandler.GetTaskStatistics) // 获取任务统计
		taskDefinitions.GET("/:id", permission(transferauthorization.PermissionTransferTaskRead), taskHandler.GetTask)                  // 获取任务详情
		taskDefinitions.GET("/:id/cdc-metric-history", permission(transferauthorization.PermissionTransferTaskRead), taskHandler.GetCaptureMetricHistory)
		taskDefinitions.PUT("/:id", permission(transferauthorization.PermissionTransferTaskUpdate), taskHandler.UpdateTask)        // 更新任务
		taskDefinitions.DELETE("/:id", permission(transferauthorization.PermissionTransferTaskDelete), taskHandler.DeleteTask)     // 删除任务
		taskDefinitions.POST("/:id/start", permission(transferauthorization.PermissionTransferTaskExecute), taskHandler.StartTask) // 启动任务
		taskDefinitions.PUT("/:id/cdc-source-authorization", permission(transferauthorization.PermissionTransferTaskExecute), taskHandler.ReauthorizeCDCSource)
		taskDefinitions.POST("/:id/replay", permission(transferauthorization.PermissionTransferTaskExecute), taskHandler.ReplayTask)                        // 创建 bounded replay execution
		taskDefinitions.GET("/:id/schema-change", permission(transferauthorization.PermissionTransferTaskRead), taskHandler.GetSchemaChange)                // 查询当前 CDC schema change request
		taskDefinitions.POST("/:id/schema-change/approve", permission(transferauthorization.PermissionTransferTaskUpdate), taskHandler.ApproveSchemaChange) // 审批 additive schema migration
		taskDefinitions.GET("/:id/dead-letters", permission(transferauthorization.PermissionTransferTaskRead), taskHandler.ListDeadLetters)                 // 查询 DLQ 控制索引
		taskDefinitions.GET("/:id/dead-letters/:identity", permission(transferauthorization.PermissionTransferTaskRead), taskHandler.GetDeadLetter)         // 查询单条 DLQ 控制索引
		taskDefinitions.POST("/:id/pause", permission(transferauthorization.PermissionTransferTaskUpdate), taskHandler.PauseTask)                           // 暂停任务
		taskDefinitions.POST("/:id/resume", permission(transferauthorization.PermissionTransferTaskUpdate), taskHandler.ResumeTask)                         // 恢复任务
		taskDefinitions.POST("/:id/stop", permission(transferauthorization.PermissionTransferTaskUpdate), taskHandler.StopTask)                             // 停止 continuous runtime
		taskDefinitions.GET("/:id/cdc-target-approval", permission(transferauthorization.PermissionTransferCdcTargetApprove), taskHandler.ReviewCDCTarget)
		taskDefinitions.POST("/:id/cdc-target-approval", permission(transferauthorization.PermissionTransferCdcTargetApprove), taskHandler.DecideCDCTarget)
		taskDefinitions.GET("/:id/executions", permission(transferauthorization.PermissionTransferTaskRead), executionHandler.GetTaskExecutions) // 获取任务的执行记录
	}

	// 执行记录路由
	executions := protected.Group("/executions")
	{
		executions.POST("", permission(transferauthorization.PermissionTransferExecutionCreate), executionHandler.CreateExecution) // 创建一次性同步执行
		executions.PUT("/:execution_id/filegdb-source-authorization", commonAuth.MustNewContextGuard("tenant"), commonAuth.MustNewServiceClientGuard("addp-manager"), permission(transferauthorization.PermissionTransferExecutionCreate), executionHandler.BindFileGDBExportAuthorization)
		executions.GET("/:execution_id/result", permission(transferauthorization.PermissionTransferExecutionRead), executionHandler.GetOwnedExecutionResult) // 回查当前模块自己创建的一次性执行
		executions.GET("", permission(transferauthorization.PermissionTransferTaskRead), executionHandler.ListExecutions)                                    // 获取执行记录列表
		executions.GET("/statistics", permission(transferauthorization.PermissionTransferTaskRead), executionHandler.GetExecutionStatistics)                 // 获取执行统计
		executions.GET("/:execution_id", permission(transferauthorization.PermissionTransferTaskRead), executionHandler.GetExecution)                        // 获取执行详情
		executions.POST("/:execution_id/retry", permission(transferauthorization.PermissionTransferTaskExecute), executionHandler.RetryExecution)            // 重试执行
		executions.GET("/:execution_id/progress", permission(transferauthorization.PermissionTransferTaskRead), executionHandler.GetExecutionProgress)       // 获取执行进度
		executions.GET("/:execution_id/events", permission(transferauthorization.PermissionTransferTaskRead), executionHandler.GetExecutionEvents)           // 获取安全过程事件
	}

	return router
}

func transferDelegatedToolPolicies() map[string]commonAuth.DelegatedRoutePolicyEntry {
	return map[string]commonAuth.DelegatedRoutePolicyEntry{
		"POST /api/v1/transfer/task-config-drafts": {RequiredScopes: []string{"transfer.task.draft.build"}, RequiredPermissions: []string{transferauthorization.PermissionTransferTaskCreate, "meta.catalog.read", "system.engine.read", "manager.data_item.read"}},
		"POST /api/v1/transfer/task-config-checks": {
			RequiredScopes:      []string{"transfer.task.config.check"},
			RequiredPermissions: []string{transferauthorization.PermissionTransferTaskCreate, "meta.catalog.read", "system.engine.read"},
		},
		"POST /api/v1/transfer/task-definitions": {
			RequiredScopes:      []string{"transfer.task.create"},
			RequiredPermissions: []string{transferauthorization.PermissionTransferTaskCreate},
		},
		"POST /api/v1/transfer/task-definitions/:id/start": {
			RequiredScopes:      []string{"transfer.task.start"},
			RequiredPermissions: []string{transferauthorization.PermissionTransferTaskExecute, transferauthorization.PermissionTransferTaskRead},
		},
		"GET /api/v1/transfer/executions/:execution_id": {
			RequiredScopes:      []string{"transfer.execution.get"},
			RequiredPermissions: []string{transferauthorization.PermissionTransferTaskRead},
		},
	}
}

// ping 服务连通性检查
// @Summary Ping
// @Tags Transfer
// @Produce json
// @Success 200 {object} map[string]string
// @x-addp-auth-mode "public"
// @Router /ping [get]
func ping(c *gin.Context) {
	c.JSON(200, gin.H{"message": "pong"})
}
