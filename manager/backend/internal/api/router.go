package api

import (
	"github.com/addp/common/opaquetoken"
	"strings"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/exportartifact"
	"github.com/addp/common/middleware/audit"
	"github.com/addp/common/middleware/auth"
	i18nmiddleware "github.com/addp/common/middleware/i18n"
	"github.com/addp/common/modulelifecycle"
	_ "github.com/addp/manager/docs"
	_ "github.com/addp/manager/i18n"
	managerauthorization "github.com/addp/manager/internal/authorization"
	"github.com/addp/manager/internal/config"
	"github.com/addp/manager/internal/preview"
	managerprotection "github.com/addp/manager/internal/protection"
	"github.com/addp/manager/internal/repository"
	"github.com/addp/manager/internal/service"
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

func SetupRouter(
	cleanupResults *CleanupResultHandler,
	cfg *config.Config,
	metadataService *service.MetadataService,
	searchService *service.HybridSearchService,
	historyService *service.SearchHistoryService,
	unifiedMVTService *service.UnifiedMVTService,
	quickViewService *service.QuickViewService,
	metadataRepo *repository.MetadataRepository,
	systemClient *commonClient.SystemClient,
	systemServiceClient *commonClient.SystemServiceClient,
	metaClient *commonClient.MetaClient,
	cacheManager *service.CacheManager,
	embeddingService *service.EmbeddingService,
	embeddingConfigurationService *service.EmbeddingConfigurationService,
	inferenceScenarioBindingService *service.InferenceScenarioBindingService,
	quickViewPolicyService *service.QuickViewPolicyService,
	baseMapProviderService *service.BaseMapProviderService,
	spatialPreviewService *service.SpatialPreviewService,
	rasterCOGRepo *repository.RasterCOGRepository,
	taskProviderHandler *TaskProviderHandler,
	importHandler *ImportHandler,
	uploadHandler *UploadHandler,
	resourceActionHandler *ResourceActionHandler,
	exportHandler *ExportHandler,
	rasterMosaicTileHandler *RasterMosaicTileHandler,
	model3DGLBHandler *Model3DGLBHandler,
	gaussianSplatKSplatHandler *GaussianSplatKSplatHandler,
	pointCloudCOPCHandler *PointCloudCOPCHandler,
	model3DTilesHandler *Model3DTilesHandler,
	dataProfileHandler *DataProfileHandler,
	protectionStore *projectionstore.Store,
	readBoundary *managerprotection.ReadBoundary,
	lifecycle *modulelifecycle.Controller,
	pptxPDFHandler *PPTXPDFHandler,
	segment *ImageSegmentationHandler,
	notifyExecutionEnqueued func(),
) *gin.Engine {
	router := modulelifecycle.NewRouter()

	// i18n 中间件（解析 Accept-Language 请求头）
	router.Use(i18nmiddleware.I18nMiddleware())

	// Swagger 文档
	// gin-swagger writes Prefix on first use. Each router owns its handler.
	swaggerHandler := *swaggerFiles.Handler
	router.GET("/swagger/*any", ginSwagger.WrapHandler(&swaggerHandler, ginSwagger.InstanceName("manager")))

	// 注意：CORS 由 Gateway 统一处理，此处无需设置 CORS 中间件

	lifecycle.RegisterHealthRoutes(router)
	router.Use(lifecycle.RequireReady())

	// 根路由
	router.GET("/", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"message": "Manager 数据管理服务",
			"version": "1.0.0",
		})
	})

	platform := router.Group("/api/v1/manager")
	platform.Use(
		auth.MustNewMiddleware(auth.MiddlewareConfig{SystemURL: cfg.SystemServiceURL}),
		auth.MustNewContextGuard("platform"),
	)
	if systemClient != nil {
		platform.Use(audit.ServiceAuditMiddleware("manager", systemServiceClient))
	}
	if embeddingConfigurationService != nil {
		handler := NewEmbeddingConfigurationHandler(embeddingConfigurationService)
		platform.GET("/settings/embedding", auth.MustNewPermissionGuard(managerauthorization.PermissionManagerConfigurationRead), handler.Get)
		platform.PUT("/settings/embedding", auth.MustNewPermissionGuard(managerauthorization.PermissionManagerConfigurationUpdate), handler.Update)
	}
	if quickViewPolicyService != nil {
		handler := NewQuickViewPolicyHandler(quickViewPolicyService)
		platform.GET("/settings/quick-view-policy", auth.MustNewPermissionGuard(managerauthorization.PermissionManagerConfigurationRead), handler.Get)
		platform.PUT("/settings/quick-view-policy", auth.MustNewPermissionGuard(managerauthorization.PermissionManagerConfigurationUpdate), handler.Update)
	}
	if inferenceScenarioBindingService != nil {
		bindingHandler := NewInferenceScenarioBindingHandler(inferenceScenarioBindingService)
		settings := router.Group("/api/v1/manager")
		settings.Use(auth.MustNewMiddleware(auth.MiddlewareConfig{SystemURL: cfg.SystemServiceURL}))
		settings.GET("/settings/inference-bindings/:scenario", auth.MustNewPermissionGuard(managerauthorization.PermissionManagerConfigurationRead), bindingHandler.Get)
		settings.PUT("/settings/inference-bindings/:scenario", auth.MustNewPermissionGuard(managerauthorization.PermissionManagerConfigurationUpdate), bindingHandler.Update)
	}
	if baseMapProviderService != nil {
		handler := NewBaseMapProviderHandler(baseMapProviderService)
		settings := router.Group("/api/v1/manager")
		settings.Use(auth.MustNewMiddleware(auth.MiddlewareConfig{SystemURL: cfg.SystemServiceURL}))
		settings.GET("/settings/base-map/providers", auth.MustNewPermissionGuard(managerauthorization.PermissionManagerConfigurationRead), handler.List)
		settings.PUT("/settings/base-map/providers", auth.MustNewPermissionGuard(managerauthorization.PermissionManagerConfigurationUpdate), handler.Update)
	}

	runtime := router.Group("/api/v1/manager/runtime")
	runtime.Use(
		auth.MustNewMiddleware(auth.MiddlewareConfig{SystemURL: cfg.SystemServiceURL}),
		auth.MustNewContextGuard("tenant"),
		auth.MustNewServiceClientGuard("addp-meta"),
		auth.MustNewPermissionGuard(managerauthorization.PermissionManagerContentIndexUpdate),
		protectionReadBoundary(readBoundary),
	)
	contentIndexHandler := NewContentIndexHandler(searchService)
	runtime.POST("/content-documents/batch_update", contentIndexHandler.UpsertDocuments)
	runtime.DELETE("/content-documents", contentIndexHandler.DeleteEngineDocuments)

	// API 路由组
	api := router.Group("/api/v1/manager")
	api.Use(
		auth.MustNewOptionalResourceTicketMiddleware(auth.ResourceTicketMiddlewareConfig{
			SystemURL: cfg.SystemServiceURL, Owner: "manager",
			RequiredPermissions: []string{managerauthorization.PermissionManagerContentRead},
		}, isManagerContentResourceRequest),
		auth.MustNewOptionalResourceTicketMiddleware(auth.ResourceTicketMiddlewareConfig{
			SystemURL: cfg.SystemServiceURL, Owner: "manager",
			RequiredPermissions: []string{managerauthorization.PermissionManagerDerivedArtifactRead},
		}, isManagerDerivedResourceRequest),
		auth.MustNewMiddleware(auth.MiddlewareConfig{SystemURL: cfg.SystemServiceURL}),
		auth.MustNewContextGuard("tenant"),
		auth.MustNewDelegatedPolicyGuard("manager", managerDelegatedToolPolicies()),
		protectionReadBoundary(readBoundary),
	)
	api.GET("/execution-read-scope", GetExecutionReadScope)
	api.GET("/cleanup-executions/:execution_id/result", auth.MustNewPermissionGuard("manager.cleanup_result.read", "system.cleanup.read"), cleanupResults.Get)
	permission := func(keys ...string) gin.HandlerFunc {
		return auth.MustNewPermissionGuard(keys...)
	}
	// 审计日志中间件（记录到 System 模块）
	if systemClient != nil {
		api.Use(audit.ServiceAuditMiddleware("manager", systemServiceClient))
	}
	{
		importSource := api.Group("/runtime/import-sources")
		importSource.Use(auth.MustNewContextGuard("tenant"), auth.MustNewServiceClientGuard("addp-transfer"), permission(managerauthorization.PermissionManagerImportProvenanceRead))
		importSource.POST("/verify", importHandler.VerifyImportSource)
		exportSource := api.Group("/runtime/export-sessions")
		exportSource.Use(exportartifact.ExecutionSourceGuards(managerauthorization.PermissionManagerExportProvenanceRead)...)
		exportSource.POST("/:id/execution-source", exportHandler.ResolveExecutionSource)
		// TaskProvider 仅允许 Orchestrator Runtime 使用专用最小权限访问。
		taskProvider := api.Group("/task-provider")
		taskProvider.Use(auth.MustNewServiceClientGuard("addp-orchestrator"))
		{
			taskProvider.GET("/tasks", permission(managerauthorization.PermissionManagerTaskProviderRead), taskProviderHandler.ProviderListTasks)
			taskProvider.GET("/tasks/:task_type/:id", permission(managerauthorization.PermissionManagerTaskProviderRead), taskProviderHandler.ProviderTaskDetail)
			taskProvider.POST("/tasks/:task_type/:id/execute", permission(managerauthorization.PermissionManagerTaskProviderExecute), taskProviderHandler.ProviderTaskExecute)
			taskProvider.GET("/executions/:execution_id", permission(managerauthorization.PermissionManagerTaskProviderRead), taskProviderHandler.ProviderExecutionStatus)
		}

		if taskProviderHandler != nil {
			taskProviderHandler.SetExecutionEnqueueNotifier(notifyExecutionEnqueued)
			api.POST("/executions/:execution_id/events", permission(managerauthorization.PermissionManagerDerivedArtifactCreate), taskProviderHandler.RecordManagerExecutionProgressEvent)
		}
		if dataProfileHandler != nil {
			dataProfileHandler.SetExecutionEnqueueNotifier(notifyExecutionEnqueued)
			api.GET("/data-profiles/current", permission(managerauthorization.PermissionManagerDataItemRead), dataProfileHandler.GetCurrent)
			api.POST("/data-profile-executions", permission(managerauthorization.PermissionManagerDataProfileExecute), dataProfileHandler.CreateExecution)
		}

		// 向量化 API：结果 artifact state 与一次性 execution
		embeddingHandler := NewEmbeddingHandler(embeddingService)
		embeddingHandler.SetExecutionEnqueueNotifier(notifyExecutionEnqueued)
		api.POST("/embedding_executions", permission(managerauthorization.PermissionManagerDerivedArtifactCreate), embeddingHandler.CreateEmbeddingExecution)
		api.GET("/embeddings", permission(managerauthorization.PermissionManagerDerivedArtifactRead), embeddingHandler.ListEmbeddings)
		api.DELETE("/embeddings/:id", permission(managerauthorization.PermissionManagerDerivedArtifactDelete), embeddingHandler.DeleteEmbedding)
		api.GET("/items/:item_id/embedding", permission(managerauthorization.PermissionManagerDerivedArtifactRead), embeddingHandler.GetItemEmbedding)

		// ===== 用户任务管理 API =====
		// GET|POST /api/v1/manager/tasks[/:task_type]         → 统一派生任务列表与创建
		// GET|PUT|DELETE /api/v1/manager/tasks/:task_type/:id → 统一派生任务详情与维护
		// POST   /api/v1/manager/tasks/:task_type/:id/execute → 触发执行
		// GET    /api/v1/manager/executions/:execution_id    → 执行状态
		api.GET("/tasks", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.ListTasks)
		api.POST("/tasks/:task_type", permission(managerauthorization.PermissionManagerDerivedArtifactCreate), taskProviderHandler.CreateDerivedTask)
		api.GET("/tasks/:task_type/:id", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.TaskDetail)
		api.PUT("/tasks/:task_type/:id", permission(managerauthorization.PermissionManagerDerivedArtifactUpdate), taskProviderHandler.UpdateDerivedTask)
		api.DELETE("/tasks/:task_type/:id", permission(managerauthorization.PermissionManagerDerivedArtifactDelete), taskProviderHandler.DeleteDerivedTask)
		api.POST("/tasks/:task_type/:id/execute", managedArtifactExecutionPermissionGuard, taskProviderHandler.TaskExecute)
		api.GET("/executions/:execution_id", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.ExecutionStatus)

		tileCacheGroup := api.Group("/vector_tile_cache")
		{
			tileCacheGroup.GET("", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.ListTileCaches)
			tileCacheGroup.GET("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.GetTileCache)
			tileCacheGroup.DELETE("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactDelete), taskProviderHandler.DeleteTileCache)
		}
		rasterCOGHandler := NewRasterCOGHandler(rasterCOGRepo, spatialPreviewService)
		rasterCOGHandler.SetSourceService(taskProviderHandler.rasterCOGTaskSvc)
		model3DTilesAssets := api.Group("/model3d_tiles")
		{
			model3DTilesAssets.GET("", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.ListModel3DTilesResults)
			model3DTilesAssets.DELETE("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactDelete), taskProviderHandler.DeleteModel3DTilesResult)
			model3DTilesAssets.GET("/:id/assets/*asset_path", permission(managerauthorization.PermissionManagerDerivedArtifactRead), model3DTilesHandler.GetAsset)
		}
		if rasterMosaicTileHandler != nil {
			rasterMosaicTilesGroup := api.Group("/raster_mosaic/tiles")
			{
				rasterMosaicTilesGroup.GET("/:z/:x/:y", permission(managerauthorization.PermissionManagerDerivedArtifactRead), rasterMosaicTileHandler.GetRasterMosaicTile)
			}
		}
		rasterCOGsGroup := api.Group("/raster_cog")
		{
			rasterCOGsGroup.GET("", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.ListRasterCOGs)
			rasterCOGsGroup.GET("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.GetRasterCOG)
			rasterCOGsGroup.DELETE("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactDelete), taskProviderHandler.DeleteRasterCOG)
			rasterCOGsGroup.GET("/:id/content", permission(managerauthorization.PermissionManagerDerivedArtifactRead), rasterCOGHandler.GetRasterCOGContent)
		}
		model3DGLBsGroup := api.Group("/model_3d_glb")
		{
			model3DGLBsGroup.GET("", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.ListModel3DGLBs)
			model3DGLBsGroup.GET("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.GetModel3DGLB)
			model3DGLBsGroup.DELETE("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactDelete), taskProviderHandler.DeleteModel3DGLB)
			if model3DGLBHandler != nil {
				model3DGLBsGroup.GET("/:id/content", permission(managerauthorization.PermissionManagerDerivedArtifactRead), model3DGLBHandler.GetModel3DGLBContent)
			}
		}
		gaussianSplatKSplatsGroup := api.Group("/gaussian_splat_ksplat")
		{
			gaussianSplatKSplatsGroup.GET("", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.ListGaussianSplatKSplats)
			gaussianSplatKSplatsGroup.GET("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.GetGaussianSplatKSplat)
			gaussianSplatKSplatsGroup.DELETE("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactDelete), taskProviderHandler.DeleteGaussianSplatKSplat)
			if gaussianSplatKSplatHandler != nil {
				gaussianSplatKSplatsGroup.GET("/:id/inspect", permission(managerauthorization.PermissionManagerDerivedArtifactRead), gaussianSplatKSplatHandler.InspectGaussianSplatKSplat)
				gaussianSplatKSplatsGroup.GET("/:id/content", permission(managerauthorization.PermissionManagerDerivedArtifactRead), gaussianSplatKSplatHandler.GetGaussianSplatKSplatContent)
			}
		}
		pointCloudCOPCsGroup := api.Group("/point_cloud_copc")
		{
			pointCloudCOPCsGroup.GET("", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.ListPointCloudCOPCs)
			pointCloudCOPCsGroup.GET("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.GetPointCloudCOPC)
			pointCloudCOPCsGroup.DELETE("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactDelete), taskProviderHandler.DeletePointCloudCOPC)
			if pointCloudCOPCHandler != nil {
				pointCloudCOPCsGroup.GET("/:id/content", permission(managerauthorization.PermissionManagerDerivedArtifactRead), pointCloudCOPCHandler.GetPointCloudCOPCContent)
			}
		}
		if pptxPDFHandler != nil {
			pptxPDFGroup := api.Group("/pptx_pdf")
			{
				pptxPDFGroup.DELETE("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactDelete), pptxPDFHandler.DeleteResult)
				pptxPDFGroup.GET("/:id/content", permission(managerauthorization.PermissionManagerDerivedArtifactRead), pptxPDFHandler.GetContent)
			}
		}
		vectorMaterializedViewGroup := api.Group("/vector_materialized_view")
		{
			vectorMaterializedViewGroup.GET("", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.ListVectorMaterializedViews)
			vectorMaterializedViewGroup.GET("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.GetVectorMaterializedView)
			vectorMaterializedViewGroup.DELETE("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactDelete), taskProviderHandler.DeleteVectorMaterializedView)
		}

		// EmbeddingTask CRUD
		embeddingTaskDefGroup := api.Group("/embedding_tasks")
		{
			embeddingTaskDefGroup.GET("", permission(managerauthorization.PermissionManagerDerivedArtifactRead), taskProviderHandler.ListEmbeddingTasks)
			embeddingTaskDefGroup.POST("", permission(managerauthorization.PermissionManagerDerivedArtifactCreate), taskProviderHandler.CreateEmbeddingTask)
			embeddingTaskDefGroup.GET("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactRead), func(c *gin.Context) {
				c.Params = append(c.Params, gin.Param{Key: "task_type", Value: "embedding"})
				taskProviderHandler.TaskDetail(c)
			})
			embeddingTaskDefGroup.PUT("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactUpdate), taskProviderHandler.UpdateEmbeddingTask)
			embeddingTaskDefGroup.DELETE("/:id", permission(managerauthorization.PermissionManagerDerivedArtifactDelete), taskProviderHandler.DeleteEmbeddingTask)
		}

		configGroup := api.Group("/config")
		{
			configHandler := NewConfigHandler(baseMapProviderService)
			configGroup.GET("/map", configHandler.GetMapConfig)
		}

		// Manager 用户动作 API
		api.GET("/resource-actions", permission(managerauthorization.PermissionManagerDataItemRead), resourceActionHandler.GetResourceActions)
		api.POST("/uploads", permission(managerauthorization.PermissionManagerDataItemCreate), uploadHandler.UploadFiles)
		api.GET("/uploads/:upload_id", permission(managerauthorization.PermissionManagerDataItemCreate), uploadHandler.GetUpload)
		api.GET("/runtime/uploads/:upload_id/receipt", auth.MustNewServiceClientGuard("addp-meta", "addp-system"), permission(managerauthorization.PermissionManagerUploadReceiptRead), uploadHandler.ReadReceipt)
		api.POST("/imports", permission(managerauthorization.PermissionManagerDataItemCreate, "transfer.task.create", "transfer.task.execute"), importHandler.ImportData)
		api.POST("/exports", permission(managerauthorization.PermissionManagerDerivedArtifactCreate), exportHandler.CreateExport)
		api.GET("/exports/:id", permission(managerauthorization.PermissionManagerDerivedArtifactRead), exportHandler.GetExport)
		api.GET("/exports/:id/file", permission(managerauthorization.PermissionManagerDerivedArtifactRead), exportHandler.DownloadExportFile)

		// 数据探查 API（Manager 核心功能，直接挂在 /api/v1/manager 下）
		previewRegistry := metadataService.PreviewRegistry()
		previewResolver := preview.NewPreviewResolver(previewRegistry, systemClient, metaClient, systemServiceClient)
		explorerService := service.NewExplorerService(systemClient, metaClient, previewResolver)
		explorerHandler := NewExplorerHandler(explorerService, previewResolver, metadataService, protectionStore, systemServiceClient)
		explorerHandler.SetTableReadSystem(systemServiceClient)
		if len(cfg.TableCursorKey) != 0 {
			explorerHandler.tableCursors = opaquetoken.New(cfg.TableCursorKey, "manager.table-preview.v1")
		}
		explorerHandler.SetObjectPreviewChecker(systemServiceClient)
		explorerHandler.navigationChecker = systemServiceClient
		metadataHandler := NewMetadataHandler(metadataService)
		downloadHandler := NewDownloadHandler(metadataService, protectionStore)

		api.GET("/engines", permission(managerauthorization.PermissionManagerDataItemRead), explorerHandler.ListEngines) // 获取存储引擎选择项（只读）
		api.POST("/engines/:id/items/refresh", permission(managerauthorization.PermissionManagerDataItemUpdate, "meta.scan_task.execute"), metadataHandler.RefreshItem)
		api.POST("/image-segmentation", permission(managerauthorization.PermissionManagerContentRead, managerauthorization.PermissionManagerDataItemRead), segment.Run)
		api.GET("/preview", permission(managerauthorization.PermissionManagerDataItemRead), explorerHandler.Preview)
		api.GET("/resource-facts", permission(managerauthorization.PermissionManagerDataItemRead), explorerHandler.ResourceFacts)
		api.GET("/downloads/file", permission(managerauthorization.PermissionManagerContentRead), downloadHandler.DownloadFile)
		api.GET("/git-history", permission(managerauthorization.PermissionManagerContentRead, managerauthorization.PermissionManagerDataItemRead), explorerHandler.GitHistory)
		api.GET("/git-history/content", permission(managerauthorization.PermissionManagerContentRead, managerauthorization.PermissionManagerDataItemRead), explorerHandler.GitHistoryContent)
		api.GET("/storage-stream", permission(managerauthorization.PermissionManagerContentRead), explorerHandler.StorageStream)
		api.GET("/storage-assets/:engine_id/items/:item_id/*storage_ref", permission(managerauthorization.PermissionManagerContentRead), explorerHandler.StorageAsset)

		// ============================================================
		// 空间数据服务路由组
		// 注意：Manager 不负责引擎管理（创建、更新、删除），仅提供数据访问服务
		// 引擎管理由 System 模块负责，Manager 通过 SystemClient 查询引擎信息
		// ============================================================
		engines := api.Group("/engines")
		{
			// 要素查询（用于表格与地图关联）
			featureHandler := NewFeatureHandler(systemClient, metadataRepo, quickViewService)
			engines.GET("/:id/spatial/features/:feature_id/centroid", permission(managerauthorization.PermissionManagerContentRead), featureHandler.GetFeatureCentroid)
			engines.GET("/:id/spatial/features/:feature_id/geometry", permission(managerauthorization.PermissionManagerContentRead), featureHandler.GetFeatureGeometry)
		}

		searchGroup := api.Group("/search")
		{
			handler := NewSearchHandler(searchService, historyService, systemServiceClient)
			searchGroup.GET("", permission(managerauthorization.PermissionManagerSearchExecute), handler.Search) // 混合检索（全文 + 向量）
			searchGroup.GET("/history", handler.ListHistory)
			searchGroup.DELETE("/history/:id", handler.DeleteHistoryItem)
			searchGroup.DELETE("/history", handler.ClearHistory)
		}

		// Quick View API：统一 ResourceLocator 入口
		quickViewHandler := NewQuickViewHandler(quickViewService, previewResolver, unifiedMVTService)
		quickViewHandler.SetObjectPreviewChecker(systemServiceClient)
		quickViewHandler.parquetContentChecker = systemServiceClient
		quickViewHandler.protectionStore = protectionStore
		quickViewHandler.SetExecutionEnqueueNotifier(notifyExecutionEnqueued)
		if taskProviderHandler != nil {
			quickViewHandler.SetTileCacheTaskService(taskProviderHandler.tileCacheTaskSvc)
			quickViewHandler.SetVectorMaterializedViewTaskService(taskProviderHandler.vectorMaterializedViewTaskSvc)
			quickViewHandler.SetArtifactTaskServices(taskProviderHandler.rasterCOGTaskSvc, taskProviderHandler.model3DGLBTaskSvc, taskProviderHandler.gaussianSplatKSplatTaskSvc, taskProviderHandler.pointCloudCOPCTaskSvc, taskProviderHandler.model3DTilesTaskSvc)
			quickViewHandler.SetPPTXPDFTaskService(taskProviderHandler.pptxPDFTaskSvc)
			quickViewHandler.SetTaskDefinitionRepository(taskProviderHandler.taskDefinitionRepo)
		}
		api.GET("/quick-view/capability", permission(managerauthorization.PermissionManagerDataItemRead), quickViewHandler.GetQuickViewCapabilityByLocator)
		api.POST("/quick-view/actions", permission(managerauthorization.PermissionManagerDerivedArtifactCreate), quickViewHandler.ExecuteQuickViewAction)
		api.POST("/tasks/:task_type/:id/rebind", permission(managerauthorization.PermissionManagerDataItemRead, managerauthorization.PermissionManagerDerivedArtifactUpdate), quickViewHandler.RebindManagedQuickViewTask)
		api.GET("/quick-view/flatgeobuf", permission(managerauthorization.PermissionManagerContentRead), quickViewHandler.GetQuickViewFlatGeobufByLocator)
		api.GET("/quick-view/geojson", permission(managerauthorization.PermissionManagerContentRead), quickViewHandler.GetQuickViewGeoJSONByLocator)
		api.GET("/quick-view/tiles/:z/:x/:y.mvt", permission(managerauthorization.PermissionManagerDerivedArtifactRead), quickViewHandler.GetQuickViewTileByLocator)
		api.GET("/preview-state", permission(managerauthorization.PermissionManagerDataItemRead), quickViewHandler.GetPreviewStateByLocator)
		api.PATCH("/preview-state/preferred-mode", quickViewHandler.UpdatePreferredModeByLocator)
		api.PATCH("/preview-state/view-state", quickViewHandler.UpdateViewStateByLocator)
	}

	return router
}

func managerDelegatedToolPolicies() map[string]auth.DelegatedRoutePolicyEntry {
	return map[string]auth.DelegatedRoutePolicyEntry{
		"GET /api/v1/manager/search": {
			RequiredScopes:      []string{"data.search"},
			RequiredPermissions: []string{managerauthorization.PermissionManagerSearchExecute},
		},
		"GET /api/v1/manager/preview": {
			RequiredScopes:      []string{"data.preview"},
			RequiredPermissions: []string{managerauthorization.PermissionManagerDataItemRead},
		},
		"GET /api/v1/manager/resource-facts": {
			RequiredScopes:      []string{"resource.facts.get"},
			RequiredPermissions: []string{managerauthorization.PermissionManagerDataItemRead},
		},
	}
}

func isManagerContentResourceRequest(c *gin.Context) bool {
	path := strings.TrimPrefix(c.Request.URL.Path, "/api/v1/manager")
	if path == "/storage-stream" || path == "/downloads/file" ||
		path == "/quick-view/flatgeobuf" || path == "/quick-view/geojson" {
		return true
	}
	return strings.HasPrefix(path, "/storage-assets/")
}

func isManagerDerivedResourceRequest(c *gin.Context) bool {
	path := strings.TrimPrefix(c.Request.URL.Path, "/api/v1/manager")
	segments := strings.Split(strings.Trim(path, "/"), "/")
	if len(segments) == 3 && segments[0] == "exports" && segments[2] == "file" {
		return true
	}
	if len(segments) >= 4 && segments[0] == "model3d_tiles" && segments[2] == "assets" {
		return true
	}
	if len(segments) == 5 && segments[0] == "raster_mosaic" && segments[1] == "tiles" {
		return true
	}
	if len(segments) == 3 && segments[2] == "content" {
		switch segments[0] {
		case "raster_cog", "model_3d_glb", "gaussian_splat_ksplat", "point_cloud_copc":
			return true
		}
	}
	return len(segments) == 5 && segments[0] == "quick-view" && segments[1] == "tiles"
}
