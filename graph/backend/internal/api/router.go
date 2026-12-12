package api

import (
	commonAuth "github.com/addp/common/middleware/auth"
	i18nmiddleware "github.com/addp/common/middleware/i18n"
	"github.com/addp/common/modulelifecycle"
	graphauthorization "github.com/addp/graph/internal/authorization"
	"github.com/addp/graph/internal/config"
	"github.com/addp/graph/internal/service"
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	_ "github.com/addp/graph/docs"
	_ "github.com/addp/graph/i18n"
)

func SetupRouter(
	cleanupResults *CleanupResultHandler,
	cfg *config.Config,
	ontologyHandler *OntologyHandler,
	graphHandler *KnowledgeGraphHandler,
	browseHandler *BrowseHandler,
	buildHandler *BuildHandler,
	taskProviderHandler *TaskProviderHandler,
	analysisHandler *AnalysisHandler,
	serviceHandler *ServiceHandler,
	lifecycle *modulelifecycle.Controller,
) *gin.Engine {
	router := modulelifecycle.NewRouter()

	// i18n 中间件（解析 Accept-Language 请求头）
	router.Use(i18nmiddleware.I18nMiddleware())
	router.Use(func(c *gin.Context) {
		ctx, end := service.WithGraphProtectionResponse(c.Request.Context())
		defer end()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})

	// Swagger 文档
	swaggerHandler := *swaggerFiles.Handler
	router.GET("/swagger/*any", ginSwagger.WrapHandler(&swaggerHandler, ginSwagger.InstanceName("graph")))
	lifecycle.RegisterHealthRoutes(router)
	router.Use(lifecycle.RequireReady())

	// 需要认证的路由
	auth := router.Group("/api/v1/graph")
	auth.Use(
		commonAuth.MustNewMiddleware(commonAuth.MiddlewareConfig{SystemURL: cfg.SystemServiceURL}),
		commonAuth.MustNewContextGuard("tenant"),
	)
	auth.GET("/execution-read-scope", GetExecutionReadScope)
	auth.GET("/cleanup-executions/:execution_id/result", commonAuth.MustNewPermissionGuard("graph.cleanup_result.read", "system.cleanup.read"), cleanupResults.Get)
	permission := func(keys ...string) gin.HandlerFunc {
		return commonAuth.MustNewPermissionGuard(keys...)
	}
	{
		// 本体管理
		ontologies := auth.Group("/ontologies")
		{
			ontologies.GET("", permission(graphauthorization.PermissionGraphOntologyRead), ontologyHandler.List)
			ontologies.POST("", permission(graphauthorization.PermissionGraphOntologyCreate), ontologyHandler.Create)
			ontologies.GET("/import-preview/from-model", permission(graphauthorization.PermissionGraphOntologyRead), ontologyHandler.ImportPreviewFromModel)
			ontologies.POST("/infer-schema/from-engine", permission(graphauthorization.PermissionGraphOntologyRead, "system.engine_catalog.read"), ontologyHandler.InferSchemaFromEngine)

			ontology := ontologies.Group("/:id")
			{
				ontology.GET("", permission(graphauthorization.PermissionGraphOntologyRead), ontologyHandler.Get)
				ontology.PUT("", permission(graphauthorization.PermissionGraphOntologyUpdate), ontologyHandler.Update)
				ontology.DELETE("", permission(graphauthorization.PermissionGraphOntologyDelete), ontologyHandler.Delete)
				ontology.POST("/import-from-model", permission(graphauthorization.PermissionGraphOntologyUpdate), ontologyHandler.ImportFromModel)
				ontology.POST("/infer-schema/from-engine/apply", permission(graphauthorization.PermissionGraphOntologyUpdate, "system.engine_catalog.read"), ontologyHandler.ApplyInferredSchemaFromEngine)

				// 实体类型（:eid 为实体类型ID）
				ontology.GET("/entity-types", permission(graphauthorization.PermissionGraphOntologyRead), ontologyHandler.ListEntityTypes)
				ontology.POST("/entity-types", permission(graphauthorization.PermissionGraphOntologyCreate), ontologyHandler.CreateEntityType)
				ontology.PUT("/entity-types/:eid", permission(graphauthorization.PermissionGraphOntologyUpdate), ontologyHandler.UpdateEntityType)
				ontology.DELETE("/entity-types/:eid", permission(graphauthorization.PermissionGraphOntologyDelete), ontologyHandler.DeleteEntityType)
				ontology.POST("/entity-types/:eid/sync-constraints", permission(graphauthorization.PermissionGraphOntologyUpdate), ontologyHandler.SyncEntityTypeConstraints)
				ontology.PUT("/entity-types/:eid/sync-spatial-layer", permission(graphauthorization.PermissionGraphOntologyUpdate), ontologyHandler.SyncEntityTypeSpatialLayer)

				// 关系类型（:rid 为关系类型ID）
				ontology.GET("/relation-types", permission(graphauthorization.PermissionGraphOntologyRead), ontologyHandler.ListRelationTypes)
				ontology.POST("/relation-types", permission(graphauthorization.PermissionGraphOntologyCreate), ontologyHandler.CreateRelationType)
				ontology.PUT("/relation-types/:rid", permission(graphauthorization.PermissionGraphOntologyUpdate), ontologyHandler.UpdateRelationType)
				ontology.DELETE("/relation-types/:rid", permission(graphauthorization.PermissionGraphOntologyDelete), ontologyHandler.DeleteRelationType)

				// 版本管理
				ontology.GET("/versions", permission(graphauthorization.PermissionGraphOntologyRead), ontologyHandler.ListVersions)
				ontology.POST("/versions", permission(graphauthorization.PermissionGraphOntologyCreate), ontologyHandler.CreateVersion)
			}
		}

		// 知识图谱实例管理
		graphs := auth.Group("/graphs")
		{
			graphs.GET("", permission(graphauthorization.PermissionGraphGraphRead), graphHandler.List)
			graphs.POST("", permission(graphauthorization.PermissionGraphGraphCreate), graphHandler.Create)
			graphs.GET("/:id", permission(graphauthorization.PermissionGraphGraphRead), graphHandler.Get)
			graphs.PUT("/:id", permission(graphauthorization.PermissionGraphGraphUpdate), graphHandler.Update)
			graphs.DELETE("/:id", permission(graphauthorization.PermissionGraphGraphDelete), graphHandler.Delete)
			graphs.POST("/:id/reconcile", permission(graphauthorization.PermissionGraphGraphReconcile), graphHandler.Reconcile)
			graphs.POST("/:id/reopen", permission(graphauthorization.PermissionGraphGraphUpdate), permission(graphauthorization.PermissionGraphGraphReconcile), graphHandler.Reopen)

			// 图谱浏览 API
			graph := graphs.Group("/:id")
			{
				graph.GET("/browse-snapshot", permission(graphauthorization.PermissionGraphGraphRead), browseHandler.GetBrowseSnapshot)
				graph.GET("/constraints", permission(graphauthorization.PermissionGraphGraphRead), browseHandler.GetConstraints)
				graph.GET("/infer-schema", permission(graphauthorization.PermissionGraphGraphRead), browseHandler.InferSchema)
				graph.POST("/infer-schema/apply", permission(graphauthorization.PermissionGraphGraphRead, graphauthorization.PermissionGraphOntologyUpdate), browseHandler.ApplyInferredSchema)
				graph.POST("/search", permission(graphauthorization.PermissionGraphGraphRead), browseHandler.SearchNodes)
				graph.POST("/expand", permission(graphauthorization.PermissionGraphGraphRead), browseHandler.ExpandTarget)
				graph.POST("/path", permission(graphauthorization.PermissionGraphGraphRead), browseHandler.FindPath)

				// 图谱构建 API
				build := graph.Group("/build")
				{
					tasks := build.Group("/tasks")
					{
						tasks.GET("", permission(graphauthorization.PermissionGraphBuildTaskRead), buildHandler.ListTasks)
						tasks.POST("", permission(graphauthorization.PermissionGraphBuildTaskCreate), buildHandler.CreateTask)
						task := tasks.Group("/:tid")
						{
							task.GET("", permission(graphauthorization.PermissionGraphBuildTaskRead), buildHandler.GetTask)
							task.DELETE("", permission(graphauthorization.PermissionGraphBuildTaskDelete), buildHandler.DeleteTask)
							task.POST("/run", permission(graphauthorization.PermissionGraphBuildTaskExecute), buildHandler.RunTask)
							task.POST("/cancel", permission(graphauthorization.PermissionGraphBuildTaskCancel), buildHandler.CancelTask)
							task.POST("/rerun", permission(graphauthorization.PermissionGraphBuildTaskExecute), buildHandler.RerunTask)
							task.GET("/materials", permission(graphauthorization.PermissionGraphBuildTaskRead), buildHandler.ListMaterials)
							task.POST("/materials", permission(graphauthorization.PermissionGraphBuildTaskUpdate), buildHandler.UploadMaterial)
							task.DELETE("/materials/:mid", permission(graphauthorization.PermissionGraphBuildTaskUpdate), buildHandler.DeleteMaterial)
						}
					}
				}

				// 图算法分析 API
				analysis := graph.Group("/analysis")
				{
					analysis.GET("/capabilities", permission(graphauthorization.PermissionGraphAnalysisRead), analysisHandler.GetCapabilities)
					analysis.POST("/run", permission(graphauthorization.PermissionGraphAnalysisExecute), analysisHandler.RunAlgorithm)
					analysis.POST("/sync-spatial", permission(graphauthorization.PermissionGraphAnalysisExecute), analysisHandler.SyncSpatialLayers)
				}

				// 审核队列 API
				review := graph.Group("/review")
				{
					review.GET("", permission(graphauthorization.PermissionGraphReviewRead), buildHandler.ListReviewItems)
					review.GET("/pending-count", permission(graphauthorization.PermissionGraphReviewRead), buildHandler.PendingReviewCount)
					review.POST("/batch/approve", permission(graphauthorization.PermissionGraphReviewApprove), buildHandler.BatchApproveReviewItems)
					review.POST("/batch/reject", permission(graphauthorization.PermissionGraphReviewReject), buildHandler.BatchRejectReviewItems)
					review.POST("/:iid/approve", permission(graphauthorization.PermissionGraphReviewApprove), buildHandler.ApproveReviewItem)
					review.POST("/:iid/reject", permission(graphauthorization.PermissionGraphReviewReject), buildHandler.RejectReviewItem)
					review.PUT("/:iid", permission(graphauthorization.PermissionGraphReviewUpdate), buildHandler.ModifyReviewItem)
				}
			}
		}

		// TaskProvider 仅允许 Orchestrator Runtime 使用专用最小权限访问。
		taskProvider := auth.Group("/task-provider")
		taskProvider.Use(commonAuth.MustNewServiceClientGuard("addp-orchestrator"))
		{
			taskProvider.GET("/tasks", permission(graphauthorization.PermissionGraphTaskProviderRead), taskProviderHandler.ListProviderTasks)
			taskProvider.GET("/tasks/:task_type/:id", permission(graphauthorization.PermissionGraphTaskProviderRead), taskProviderHandler.GetProviderTask)
			taskProvider.POST("/tasks/:task_type/:id/execute", permission(graphauthorization.PermissionGraphTaskProviderExecute), taskProviderHandler.ExecuteProviderTask)
			taskProvider.GET("/executions/:execution_id", permission(graphauthorization.PermissionGraphTaskProviderRead), taskProviderHandler.GetProviderExecution)
		}
		auth.GET("/executions/:execution_id", permission(graphauthorization.PermissionGraphBuildTaskRead), taskProviderHandler.GetExecution)
	}

	// 知识服务 API（可选 JWT，handler 内部判断 is_public）
	kg := router.Group("/api/v1/graph/kg/:graphId")
	kg.Use(optionalAuthMiddleware(cfg.SystemServiceURL))
	{
		kg.GET("/entities/:type", serviceHandler.ListEntities)
		kg.GET("/entities/:type/:nodeId", serviceHandler.GetEntity)
		kg.GET("/nodes/:nodeId/neighbors", serviceHandler.GetNeighbors)
		kg.POST("/paths", serviceHandler.FindPaths)
		kg.POST("/subgraph", serviceHandler.GetSubgraph)
		kg.GET("/search", serviceHandler.SearchEntities)
		kg.GET("/ontology", serviceHandler.GetOntology)
		kg.GET("/stats", serviceHandler.GetStats)
	}

	return router
}
