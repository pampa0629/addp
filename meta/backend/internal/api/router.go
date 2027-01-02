package api

import (
	"context"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/middleware/audit"
	auth "github.com/addp/common/middleware/auth"
	i18nmiddleware "github.com/addp/common/middleware/i18n"
	"github.com/addp/common/modulelifecycle"
	_ "github.com/addp/meta/docs"
	_ "github.com/addp/meta/i18n"
	metaauthorization "github.com/addp/meta/internal/authorization"
	"github.com/addp/meta/internal/config"
	"github.com/addp/meta/internal/service"
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	"gorm.io/gorm"
)

func SetupRouter(cfg *config.Config, db *gorm.DB, engineService *service.EngineService, scanService *service.ScanService, taskService *service.ScanTaskService, executionService *service.ScanExecutionService, systemClient *commonClient.SystemServiceClient, lifecycle *modulelifecycle.Controller, inspectService *service.InspectService, lineageServices ...*service.LineageService) *gin.Engine {
	router := modulelifecycle.NewRouter()
	router.Use(i18nmiddleware.I18nMiddleware())

	// Swagger 文档
	// gin-swagger writes Prefix on first use. Each router owns its handler.
	swaggerHandler := *swaggerFiles.Handler
	router.GET("/swagger/*any", ginSwagger.WrapHandler(&swaggerHandler, ginSwagger.InstanceName("meta")))

	// 注意：CORS 由 Gateway 统一处理，此处无需设置 CORS 中间件

	if engineService == nil || scanService == nil {
		panic("engineService and scanService must be provided to SetupRouter")
	}

	metadataQueryService := service.NewMetadataQueryService(db)
	if systemClient != nil {
		metadataQueryService.WithEngineTypeResolver(func(ctx context.Context, tenantID, engineID uint) (string, error) {
			engine, err := systemClient.WithTenantID(tenantID).GetEngine(ctx, engineID)
			if err != nil {
				return "", err
			}
			return engine.EngineType, nil
		})
	}
	lineageService := service.NewLineageService(db, engineService)
	if len(lineageServices) > 0 && lineageServices[0] != nil {
		lineageService = lineageServices[0]
	}

	// 创建Handler
	handler := NewHandler(engineService, scanService, taskService, executionService, metadataQueryService, inspectService, lineageService)
	handler.scanManagementScope = systemClient
	if executionService != nil {
		executionService.SetMetadataRefreshScopeClient(systemClient)
	}
	handler.metadataVisibility = systemClient
	handler.lineageVisibility = systemClient
	handler.dataItemChangeService = service.NewDataItemChangeService(db)

	lifecycle.RegisterHealthRoutes(router)
	router.Use(lifecycle.RequireReady())

	// API路由组（需要认证）
	api := router.Group("/api/v1/meta")
	api.Use(
		auth.MustNewMiddleware(auth.MiddlewareConfig{SystemURL: cfg.SystemServiceURL}),
		auth.MustNewContextGuard("tenant"),
		auth.MustNewDelegatedPolicyGuard("meta", metaDelegatedToolPolicies()),
	)
	api.GET("/execution-read-scope", GetExecutionReadScope)
	api.GET("/cleanup-executions/:execution_id/result", auth.MustNewPermissionGuard("meta.cleanup_result.read", "system.cleanup.read"), NewCleanupResultHandler(db).Get)
	permission := func(keys ...string) gin.HandlerFunc {
		return auth.MustNewPermissionGuard(keys...)
	}
	// 审计日志中间件（记录到 System 模块）
	if systemClient != nil {
		api.Use(audit.ServiceAuditMiddleware("meta", systemClient))
	}
	{
		// TaskProvider 仅允许 Orchestrator Runtime 使用专用最小权限访问。
		taskProvider := api.Group("/task-provider")
		taskProvider.Use(auth.MustNewServiceClientGuard("addp-orchestrator"))
		{
			taskProvider.GET("/tasks", permission(metaauthorization.PermissionMetaTaskProviderRead), handler.ListProviderScanTasks)
			taskProvider.GET("/tasks/:task_type/:id", permission(metaauthorization.PermissionMetaTaskProviderRead), handler.ProviderGetScanTask)
			taskProvider.POST("/tasks/:task_type/:id/execute", permission(metaauthorization.PermissionMetaTaskProviderExecute), handler.ProviderExecuteScanTask)
			taskProvider.GET("/executions/:execution_id", permission(metaauthorization.PermissionMetaTaskProviderRead), handler.ProviderGetExecution)
		}

		// 资源相关
		api.GET("/engines", permission(metaauthorization.PermissionMetaCatalogRead), handler.GetEngines)

		// 扫描相关
		api.POST("/scan/run/unscanned", permission(metaauthorization.PermissionMetaScanTaskExecute), handler.CreateUnscannedScanRuns)
		api.POST("/scan/run/manual", permission(metaauthorization.PermissionMetaScanTaskExecute), handler.CreateManualScanRun)
		api.POST("/inspect", auth.MustNewServiceClientGuard("addp-transfer"), permission(metaauthorization.PermissionMetaInspectExecute), handler.InspectAttributes)
		api.GET("/scan/runs", permission(metaauthorization.PermissionMetaScanTaskRead), handler.ListScanRuns)
		api.POST("/executions/:execution_id/cancel-own", permission(metaauthorization.PermissionMetaScanTaskExecute), handler.CancelOwnNodeScan)
		api.POST("/executions/:execution_id/cancel", permission(metaauthorization.PermissionMetaScanTaskCancel), handler.CancelScanExecution)
		api.GET("/executions/:execution_id", permission(metaauthorization.PermissionMetaScanTaskRead), handler.GetExecution)
		api.GET("/runtime/mosaic-scans/:execution_id/result", auth.MustNewServiceClientGuard("addp-manager"), permission(metaauthorization.PermissionMetaScanTaskExecute), handler.GetMosaicScanResult)
		api.POST("/runtime/manager-uploads/:upload_id/basic-scan", auth.MustNewServiceClientGuard("addp-manager"), permission(metaauthorization.PermissionMetaScanTaskExecute), handler.EnsureUploadBasicScan)
		api.GET("/runtime/manager-uploads/:upload_id/basic-scan", auth.MustNewServiceClientGuard("addp-system"), permission(metaauthorization.PermissionMetaTaskProviderRead), handler.ReadUploadIdentification)
		api.POST("/runtime/productions/:producer_owner/:execution_id/:result_id/basic-scan", permission(metaauthorization.PermissionMetaScanTaskExecute), handler.EnsureProductionBasicScan)
		api.POST("/runtime/productions/:producer_owner/:execution_id/:result_id/deep-scan", permission(metaauthorization.PermissionMetaScanTaskExecute), handler.EnsureProductionDeepScan)
		api.GET("/runtime/productions/:producer_owner/:execution_id/:result_id/basic-scan", auth.MustNewServiceClientGuard("addp-system"), permission(metaauthorization.PermissionMetaTaskProviderRead), handler.ReadProductionIdentification)
		api.GET("/scan/tasks", permission(metaauthorization.PermissionMetaScanTaskRead), handler.ListScanTasks)
		api.POST("/scan/tasks", permission(metaauthorization.PermissionMetaScanTaskCreate), handler.CreateScanTask)
		api.PUT("/scan/tasks/engines/:engine_id", permission(metaauthorization.PermissionMetaScanTaskUpdate), handler.UpsertEngineScanTask)
		api.DELETE("/scan/tasks/engines/:engine_id", permission(metaauthorization.PermissionMetaScanTaskDelete), handler.DeleteEngineScanTask)
		api.PUT("/scan/tasks/:task_id", permission(metaauthorization.PermissionMetaScanTaskUpdate), handler.UpdateScanTask)
		api.DELETE("/scan/tasks/:task_id", permission(metaauthorization.PermissionMetaScanTaskDelete), handler.DeleteScanTask)
		api.POST("/scan/tasks/:task_id/trigger", permission(metaauthorization.PermissionMetaScanTaskExecute), handler.TriggerScanTask)

		// 元数据相关
		api.GET("/engines/:engine_id/items", permission(metaauthorization.PermissionMetaCatalogRead), handler.ListEngineItems)
		api.GET("/data-items/changes", auth.MustNewServiceClientGuard("addp-catalog"), permission(metaauthorization.PermissionMetaCatalogRead), handler.ListDataItemChanges)
		api.POST("/runtime/data-items/security-identity", auth.MustNewServiceClientGuard("addp-security"), permission(metaauthorization.PermissionMetaSecurityFactsRead), handler.ResolveProtectionItem)
		api.GET("/runtime/data-items/:fingerprint/security-facts", auth.MustNewServiceClientGuard("addp-security"), permission(metaauthorization.PermissionMetaSecurityFactsRead), handler.GetDataItemSecurityFacts)
		api.GET("/runtime/data-items/:fingerprint/security-sample", auth.MustNewServiceClientGuard("addp-security"), permission(metaauthorization.PermissionMetaSecurityFactsRead), handler.GetDataItemSecuritySample)
		registerDataItemAuthorizationFactsRoute(api, handler)
		registerScanPlanFactsRoute(api, handler)

		// 新增：用于 Manager 模块的元数据查询接口
		api.GET("/engines/:engine_id/tree", permission(metaauthorization.PermissionMetaCatalogRead), handler.GetMetadataTree)
		api.GET("/resource-tree/:engine_id", permission(metaauthorization.PermissionMetaCatalogRead), handler.GetResourceTree)
		api.GET("/resource-tree/:engine_id/node", permission(metaauthorization.PermissionMetaCatalogRead), handler.GetResourceTreeNode)
		api.GET("/resource-tree/:engine_id/ancestors", permission(metaauthorization.PermissionMetaCatalogRead), handler.GetResourceTreeAncestors)
		api.GET("/resource-tree/:engine_id/search", permission(metaauthorization.PermissionMetaCatalogRead), handler.SearchResourceTree)
		api.POST("/resource-tree/:engine_id/refresh", permission(metaauthorization.PermissionMetaScanTaskExecute), handler.RefreshResourceTreeNode)
		api.GET("/nodes/:node_id", permission(metaauthorization.PermissionMetaCatalogRead), handler.GetMetaNodeByID)
		api.GET("/nodes/:node_id/ancestors", permission(metaauthorization.PermissionMetaCatalogRead), handler.GetNodeAncestors)
		api.GET("/nodes/:node_id/children", permission(metaauthorization.PermissionMetaCatalogRead), handler.GetNodeChildren)
		api.GET("/nodes/:node_id/items", permission(metaauthorization.PermissionMetaCatalogRead), handler.GetNodeItems)
		api.GET("/nodes/by-catalog-path", permission(metaauthorization.PermissionMetaCatalogRead), handler.QueryNodeByCatalogPath)
		api.GET("/items/by-catalog-path", permission(metaauthorization.PermissionMetaCatalogRead), handler.QueryItemByCatalogPath)
		api.GET("/items/:item_id/fields", permission(metaauthorization.PermissionMetaCatalogRead), handler.GetItemFieldsByID)
		api.GET("/items/:item_id/spatial", permission(metaauthorization.PermissionMetaCatalogRead), handler.GetItemSpatialMetadataByID)
		api.GET("/items/:item_id/ancestors", permission(metaauthorization.PermissionMetaCatalogRead), handler.GetItemAncestors)
		api.POST("/items/batch", permission(metaauthorization.PermissionMetaCatalogRead), handler.GetItemsByIDs)
		api.POST("/items/:item_id/refresh", permission(metaauthorization.PermissionMetaScanTaskExecute), handler.RefreshItem)
		api.GET("/items/:item_id", permission(metaauthorization.PermissionMetaCatalogRead), handler.GetItemByID)

		// 统计接口
		api.GET("/stats", permission(metaauthorization.PermissionMetaCatalogRead), handler.GetStats)
		api.GET("/lineage/graph", permission(metaauthorization.PermissionMetaLineageRead), handler.GetLineageGraph)
		api.POST("/lineage/executions/:execution_id/collect", auth.MustNewServiceClientGuard("addp-develop"), permission(metaauthorization.PermissionMetaLineageCreate), handler.CollectExecutionLineage)
		api.POST("/lineage/services", auth.MustNewServiceClientGuard("addp-service"), permission(metaauthorization.PermissionMetaLineageCreate), handler.RecordServicePublication)
	}

	return router
}

func metaDelegatedToolPolicies() map[string]auth.DelegatedRoutePolicyEntry {
	return map[string]auth.DelegatedRoutePolicyEntry{
		"GET /api/v1/meta/resource-tree/:engine_id": {
			RequiredScopes:      []string{"resource.children.list"},
			RequiredPermissions: []string{metaauthorization.PermissionMetaCatalogRead},
		},
		"GET /api/v1/meta/resource-tree/:engine_id/node": {
			RequiredScopes:      []string{"resource.children.list"},
			RequiredPermissions: []string{metaauthorization.PermissionMetaCatalogRead},
		},
		"GET /api/v1/meta/resource-tree/:engine_id/ancestors": {
			RequiredScopes:      []string{"resource.ancestors.get"},
			RequiredPermissions: []string{metaauthorization.PermissionMetaCatalogRead},
		},
	}
}
