package api

import (
	"strings"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/middleware/audit"
	authMiddleware "github.com/addp/common/middleware/auth"
	i18nmiddleware "github.com/addp/common/middleware/i18n"
	"github.com/addp/common/modulelifecycle"
	_ "github.com/addp/service/docs"
	_ "github.com/addp/service/i18n"
	serviceauthorization "github.com/addp/service/internal/authorization"
	"github.com/addp/service/internal/config"
	"github.com/addp/service/internal/service"
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	"gorm.io/gorm"
)

func SetupRouter(
	cfg *config.Config,
	db *gorm.DB,
	dataServiceHandler *DataServiceHandler,
	queryServiceHandler *QueryServiceHandler,
	ogcFeaturesHandler *OGCFeaturesHandler,
	registeredServiceHandler *RegisteredServiceHandler,
	tileServiceHandler *TileServiceHandler,
	tileEndpointHandler *TileEndpointHandler,
	wmtsHandler *WMTSHandler,
	ogcTilesHandler *OGCTilesHandler,
	resourceCapabilityHandler *ResourceCapabilityHandler,
	consumerCatalogHandler *ConsumerCatalogHandler,
	catalogResourceHandler *CatalogResourceHandler,
	graphQueryHandler *GraphQueryHandler,
	systemClient *commonClient.SystemClient,
	systemServiceClient *commonClient.SystemServiceClient,
	runtimePolicyService *service.RuntimePolicyService,
	servingEngines *service.ServingEngineCatalog,
	mapServices *service.MapService,
	lifecycle *modulelifecycle.Controller,
) *gin.Engine {
	router := modulelifecycle.NewRouter()

	// i18n 中间件（解析 Accept-Language 请求头）
	router.Use(i18nmiddleware.I18nMiddleware())

	// Swagger 文档
	swaggerHandler := *swaggerFiles.Handler
	router.GET("/swagger/*any", ginSwagger.WrapHandler(&swaggerHandler, ginSwagger.InstanceName("service")))

	// 注意：CORS 由 Gateway 统一处理，此处无需设置 CORS 中间件

	lifecycle.RegisterHealthRoutes(router)
	router.Use(lifecycle.RequireReady())

	// 查询服务端点（支持公开访问，handler内部会检查权限）
	// 可选认证：有 Bearer Header 就解析 AuthContext，没有就按公开访问处理。
	optionalAuth := optionalSystemAuth(cfg.SystemServiceURL)
	router.POST(
		"/api/query/:serviceName/query",
		optionalAuth,
		optionalAPIConsumerAuth(systemServiceClient),
		queryServiceHandler.QueryData,
	)

	// 图查询服务执行端点（支持公开访问）
	router.POST("/api/gquery/:serviceName", optionalAuth, graphQueryHandler.ExecuteQuery)

	// OGC API Features 端点（支持公开访问，handler内部会检查权限）
	router.GET("/ogc/features/:serviceName", optionalAuth, optionalAPIConsumerAuth(systemServiceClient), ogcFeaturesHandler.GetLandingPage)
	router.GET("/ogc/features/:serviceName/conformance", optionalAuth, optionalAPIConsumerAuth(systemServiceClient), ogcFeaturesHandler.GetConformance)
	router.GET("/ogc/features/:serviceName/collections", optionalAuth, optionalAPIConsumerAuth(systemServiceClient), ogcFeaturesHandler.GetCollections)
	router.GET("/ogc/features/:serviceName/collections/:collectionId/items", optionalAuth, optionalAPIConsumerAuth(systemServiceClient), ogcFeaturesHandler.GetItems)
	router.GET("/ogc/features/:serviceName/collections/:collectionId/items/:featureId", optionalAuth, optionalAPIConsumerAuth(systemServiceClient), ogcFeaturesHandler.GetItem)

	requiredAuth := authMiddleware.MustNewMiddleware(authMiddleware.MiddlewareConfig{SystemURL: cfg.SystemServiceURL})
	router.Any("/api/service/registered/proxy/:id/*path", requiredAuth, registeredServiceHandler.ProxyService)

	if mapServices != nil {
		router.GET("/wms/:serviceName", optionalAPIConsumerAuth(systemServiceClient), optionalAuth, mapServiceHandler{mapServices}.WMS)
	}

	// XYZ Tiles 端点
	// 注意：使用通配符捕获 y.format，在 handler 中解析
	router.GET("/tiles/:serviceName/:layerName/:z/:x/*yformat", requiredAuth, tileEndpointHandler.GetXYZTile)

	// WMTS 端点
	router.GET("/wmts/:serviceName", requiredAuth, wmtsHandler.GetCapabilities)

	// OGC Tiles API 端点
	router.GET("/ogc/tiles/:serviceName", requiredAuth, ogcTilesHandler.GetLandingPage)
	router.GET("/ogc/tiles/:serviceName/conformance", requiredAuth, ogcTilesHandler.GetConformance)
	router.GET("/ogc/tiles/:serviceName/tileMatrixSets", requiredAuth, ogcTilesHandler.GetTileMatrixSets)
	router.GET("/ogc/tiles/:serviceName/tileMatrixSets/:tileMatrixSetId", requiredAuth, ogcTilesHandler.GetTileMatrixSet)
	router.GET("/ogc/tiles/:serviceName/tiles", requiredAuth, ogcTilesHandler.GetTilesets)
	router.GET("/ogc/tiles/:serviceName/tiles/:layer/:tileMatrixSetId/:tileMatrix/:tileRow/:tileCol", requiredAuth, ogcTilesHandler.GetTile)

	// 管理 API 只接受 canonical Bearer Tenant AuthContext。
	api := router.Group("/api/v1/service")
	platform := api.Group("")
	platform.Use(
		requiredAuth,
		authMiddleware.MustNewContextGuard("platform"),
	)
	if runtimePolicyService != nil {
		handler := NewRuntimePolicyHandler(runtimePolicyService)
		platform.GET("/settings/runtime-policy", authMiddleware.MustNewPermissionGuard(serviceauthorization.PermissionServiceConfigurationRead), handler.Get)
		platform.PUT("/settings/runtime-policy", authMiddleware.MustNewPermissionGuard(serviceauthorization.PermissionServiceConfigurationUpdate), handler.Update)
	}
	api.Use(
		authMiddleware.MustNewMiddleware(authMiddleware.MiddlewareConfig{SystemURL: cfg.SystemServiceURL}),
		authMiddleware.MustNewContextGuard("tenant"), bindServiceActor,
	)
	api.GET("/execution-read-scope", GetExecutionReadScope)
	api.GET("/cleanup-executions/:execution_id/result", authMiddleware.MustNewPermissionGuard("service.cleanup_result.read", "system.cleanup.read"), NewCleanupResultHandler(db).Get)
	permission := func(keys ...string) gin.HandlerFunc {
		return authMiddleware.MustNewPermissionGuard(keys...)
	}
	if mapServices != nil {
		maps := mapServiceHandler{mapServices}
		api.GET("/maps", permission(serviceauthorization.PermissionServiceDefinitionRead), maps.List)
		api.POST("/maps", permission(serviceauthorization.PermissionServiceDefinitionCreate), maps.Create)
		api.PUT("/maps/:id/title", permission(serviceauthorization.PermissionServiceDefinitionUpdate), maps.UpdateTitle)
		api.POST("/maps/:id/publish", permission(serviceauthorization.PermissionServiceDefinitionPublish), maps.Publish)
		api.POST("/maps/:id/offline", permission(serviceauthorization.PermissionServiceDefinitionOffline), maps.Offline)
		api.POST("/maps/:id/access-grants/member-search", permission(serviceauthorization.PermissionServiceMapAccessUpdate), maps.SearchMembers)
		api.GET("/maps/:id/access-grants", permission(serviceauthorization.PermissionServiceMapAccessUpdate), maps.ListAccessGrants)
		api.PUT("/maps/:id/access-grants/:membership_id", permission(serviceauthorization.PermissionServiceMapAccessUpdate), maps.GrantAccess)
		api.DELETE("/maps/:id/access-grants/:membership_id", permission(serviceauthorization.PermissionServiceMapAccessUpdate), maps.RevokeAccess)
	}

	if systemServiceClient != nil {
		facts := ontologyRuleFactsHandler{query: queryServiceHandler, system: systemServiceClient}
		api.POST("/runtime/ontology-facts/:service_name", authMiddleware.MustNewServiceClientGuard("addp-ontology"), permission(serviceauthorization.PermissionServiceOntologyFactRead), facts.ReadOntologyRuleFacts)
	}
	{
		// 审计日志中间件（记录到 System 模块）
		if systemClient != nil {
			api.Use(audit.ServiceAuditMiddleware("service", systemServiceClient))
		}

		// Service Consumer Catalog 只返回当前调用者可执行的只读消费投影。
		if consumerCatalogHandler != nil {
			consumerAPI := api.Group("/consumer/services")
			consumerAPI.Use(
				permission(serviceauthorization.PermissionServiceDataReadExecute),
				RequireTenantQueryExecutionPermission,
			)
			consumerAPI.GET("", consumerCatalogHandler.ListServices)
			consumerAPI.GET("/:service_type/:service_id", consumerCatalogHandler.GetService)
		}

		if catalogResourceHandler != nil {
			catalogResources := api.Group("")
			catalogResources.Use(authMiddleware.MustNewServiceClientGuard("addp-catalog"))
			catalogResources.GET("/catalog-resources/changes", permission(serviceauthorization.PermissionServiceCatalogRead), catalogResourceHandler.ListChanges)
			catalogResources.POST("/runtime/catalog-references/resolve", permission(serviceauthorization.PermissionServiceCatalogRead), catalogResourceHandler.ResolveReferences)
		}

		if systemServiceClient != nil && db != nil {
			management := managementHandler{service.Management{DB: db, System: systemServiceClient}}
			managers := api.Group("/management/:kind/:id")
			managers.GET("", permission(serviceauthorization.PermissionServiceDefinitionRead), management.List)
			managers.POST("/member-search", permission(serviceauthorization.PermissionServiceDefinitionUpdate), management.Search)
			managers.PUT("/:target/:membership_id", permission(serviceauthorization.PermissionServiceDefinitionUpdate), management.Assign)
			managers.DELETE("/managers/:membership_id", permission(serviceauthorization.PermissionServiceDefinitionUpdate), management.Remove)
			handler := applicationAccessHandler{access: service.NewApplicationAccess(db, systemServiceClient)}
			access := api.Group("/application-access/:kind/:id")
			access.Use(permission(serviceauthorization.PermissionServiceApplicationAccessUpdate))
			access.GET("", handler.List)
			access.POST("/member-search", handler.SearchMembers)
			access.PUT("/:target/:target_id", handler.Grant)
			access.DELETE("/:target/:target_id", handler.Revoke)
		}
		if db != nil && systemServiceClient != nil {
			grantGuard := authMiddleware.MustNewServiceClientGuard("addp-asset")
			grantAPI := api.Group("/runtime/resource-grants/query")
			grantAPI.Use(grantGuard)
			grantHandler := NewQueryAssetGrantHandler(service.NewQueryAssetGrantService(db, systemServiceClient))
			grantAPI.PUT("/:source_identity", permission(serviceauthorization.PermissionServiceResourceGrantCreate), grantHandler.FulfillAssetGrant)
			grantAPI.DELETE("/:source_identity", permission(serviceauthorization.PermissionServiceResourceGrantRevoke), grantHandler.RevokeAssetGrant)
			tileGrantAPI := api.Group("/runtime/resource-grants/tile")
			tileGrantAPI.Use(grantGuard)
			tileGrantHandler := NewTileAssetGrantHandler(service.NewTileAssetGrantService(db, systemServiceClient))
			tileGrantAPI.PUT("/:source_identity", permission(serviceauthorization.PermissionServiceResourceGrantCreate), tileGrantHandler.FulfillAssetGrant)
			tileGrantAPI.DELETE("/:source_identity", permission(serviceauthorization.PermissionServiceResourceGrantRevoke), tileGrantHandler.RevokeAssetGrant)
		}

		// 查询服务管理 API
		api.POST("/query-protection-options", permission(serviceauthorization.PermissionServiceDefinitionRead), queryServiceHandler.QueryProtectionOptions)
		queryAPI := api.Group("/query")
		{
			queryAPI.POST("", permission(serviceauthorization.PermissionServiceDefinitionCreate), queryServiceHandler.CreateService)
			queryAPI.GET("", permission(serviceauthorization.PermissionServiceDefinitionRead), queryServiceHandler.ListServices)
			queryAPI.GET("/:id", permission(serviceauthorization.PermissionServiceDefinitionRead), queryManagement(db, true), queryServiceHandler.GetService)
			queryAPI.POST("/:id/execution-query", permission(serviceauthorization.PermissionServiceDefinitionRead), queryManagement(db, false), queryServiceHandler.PreviewExecutionQuery)
			queryAPI.PUT("/:id", permission(serviceauthorization.PermissionServiceDefinitionUpdate), queryManagement(db, false), queryServiceHandler.UpdateService)
			queryAPI.PUT("/:id/draft", permission(serviceauthorization.PermissionServiceDefinitionUpdate), queryManagement(db, false), queryServiceHandler.SaveDraft)
			queryAPI.POST("/:id/draft/discard", permission(serviceauthorization.PermissionServiceDefinitionUpdate), queryManagement(db, false), queryServiceHandler.DiscardDraft)
			queryAPI.POST("/:id/draft/review", permission(serviceauthorization.PermissionServiceDefinitionUpdate), permission(serviceauthorization.PermissionServiceDefinitionPublish), queryManagement(db, false), queryServiceHandler.ReviewDraft)
			queryAPI.POST("/:id/draft/publish", permission(serviceauthorization.PermissionServiceDefinitionUpdate), permission(serviceauthorization.PermissionServiceDefinitionPublish), queryManagement(db, false), queryServiceHandler.PublishDraft)
			queryAPI.POST("/:id/source-grant/reissue", permission(serviceauthorization.PermissionServiceDefinitionUpdate), queryManagement(db, false), queryServiceHandler.ReissueSource)
			queryAPI.PUT("/:id/metric-source", permission(serviceauthorization.PermissionServiceDefinitionUpdate), queryManagement(db, false), queryServiceHandler.RebindMetricSource)
			queryAPI.DELETE("/:id", permission(serviceauthorization.PermissionServiceDefinitionDelete), queryManagement(db, false), queryServiceHandler.DeleteService)
			queryAPI.GET("/:id/source-snapshot-diff", permission(serviceauthorization.PermissionServiceDefinitionRead), queryManagement(db, false), queryServiceHandler.CheckSourceSnapshot)
			queryAPI.POST("/:id/refresh-source-snapshot", permission(serviceauthorization.PermissionServiceDefinitionUpdate), queryManagement(db, false), queryServiceHandler.RefreshSourceSnapshot)
			queryAPI.POST("/:id/access-grants/member-search", permission(serviceauthorization.PermissionServiceQueryAccessUpdate), queryServiceHandler.SearchAccessMembers)
			queryAPI.GET("/:id/access-grants", permission(serviceauthorization.PermissionServiceQueryAccessUpdate), queryServiceHandler.ListAccessGrants)
			queryAPI.PUT("/:id/access-grants/:membership_id", permission(serviceauthorization.PermissionServiceQueryAccessUpdate), queryServiceHandler.GrantAccess)
			queryAPI.DELETE("/:id/access-grants/:membership_id", permission(serviceauthorization.PermissionServiceQueryAccessUpdate), queryServiceHandler.RevokeAccess)
		}

		// 图查询服务管理 API
		graphAPI := api.Group("/graph")
		{
			graphAPI.POST("", permission(serviceauthorization.PermissionServiceDefinitionCreate), graphQueryHandler.CreateService)
			graphAPI.GET("", permission(serviceauthorization.PermissionServiceDefinitionRead), graphQueryHandler.ListServices)
			graphAPI.GET("/:id", permission(serviceauthorization.PermissionServiceDefinitionRead), graphQueryHandler.GetService)
			graphAPI.PUT("/:id", permission(serviceauthorization.PermissionServiceDefinitionUpdate), graphQueryHandler.UpdateService)
			graphAPI.DELETE("/:id", permission(serviceauthorization.PermissionServiceDefinitionDelete), graphQueryHandler.DeleteService)
		}

		// 注册服务管理 API
		registeredAPI := api.Group("/registered")
		{
			registeredAPI.POST("", permission(serviceauthorization.PermissionServiceExternalRegistrationCreate), registeredServiceHandler.CreateService)
			registeredAPI.GET("", permission(serviceauthorization.PermissionServiceExternalRegistrationRead), registeredServiceHandler.ListServices)
			registeredAPI.GET("/:id", permission(serviceauthorization.PermissionServiceExternalRegistrationRead), registeredServiceHandler.GetService)
			registeredAPI.PUT("/:id", permission(serviceauthorization.PermissionServiceExternalRegistrationUpdate), registeredServiceHandler.UpdateService)
			registeredAPI.DELETE("/:id", permission(serviceauthorization.PermissionServiceExternalRegistrationDelete), registeredServiceHandler.DeleteService)
			registeredAPI.POST("/:id/refresh", permission(serviceauthorization.PermissionServiceExternalRegistrationUpdate), registeredServiceHandler.RefreshMetadata)
			registeredAPI.POST("/:id/health", permission(serviceauthorization.PermissionServiceExternalRegistrationRead), registeredServiceHandler.HealthCheck)
		}

		api.GET("/serving-engines", permission(serviceauthorization.PermissionServiceDefinitionCreate), servingEngineHandler{servingEngines}.List)

		// 瓦片服务管理 API
		tileAPI := api.Group("/tile")
		{
			tileAPI.POST("", permission(serviceauthorization.PermissionServiceDefinitionCreate), tileServiceHandler.CreateTileService)
			tileAPI.GET("", permission(serviceauthorization.PermissionServiceDefinitionRead), tileServiceHandler.ListTileServices)
			tileAPI.GET("/search", permission(serviceauthorization.PermissionServiceDefinitionRead), tileServiceHandler.SearchTileServices)
			tileAPI.GET("/by-name/:serviceName", permission(serviceauthorization.PermissionServiceDefinitionRead), tileServiceHandler.GetTileServiceByName)
			tileAPI.GET("/:id", permission(serviceauthorization.PermissionServiceDefinitionRead), tileServiceHandler.GetTileService)
			tileAPI.PUT("/:id", permission(serviceauthorization.PermissionServiceDefinitionUpdate), tileServiceHandler.UpdateTileService)
			tileAPI.DELETE("/:id", permission(serviceauthorization.PermissionServiceDefinitionDelete), tileServiceHandler.DeleteTileService)
		}

		// 瓦片服务图层管理 API (单独的路由组避免冲突)
		tileLayerAPI := api.Group("/tile-layers")
		{
			tileLayerAPI.POST("/:serviceId", permission(serviceauthorization.PermissionServiceDefinitionUpdate), tileServiceHandler.AddLayer)
			tileLayerAPI.GET("/:serviceId", permission(serviceauthorization.PermissionServiceDefinitionRead), tileServiceHandler.ListLayers)
			tileLayerAPI.GET("/:serviceId/:layerId", permission(serviceauthorization.PermissionServiceDefinitionRead), tileServiceHandler.GetLayer)
			tileLayerAPI.PUT("/:serviceId/:layerId", permission(serviceauthorization.PermissionServiceDefinitionUpdate), tileServiceHandler.UpdateLayer)
			tileLayerAPI.DELETE("/:serviceId/:layerId", permission(serviceauthorization.PermissionServiceDefinitionUpdate), tileServiceHandler.DeleteLayer)
		}

		// 数据查询服务 API
		data := api.Group("/data")
		{
			data.POST("/query", permission(serviceauthorization.PermissionServiceDefinitionRead), dataServiceHandler.Query)
			data.POST("/aggregate", permission(serviceauthorization.PermissionServiceDefinitionRead), dataServiceHandler.Aggregate)
			data.GET("/structure", permission(serviceauthorization.PermissionServiceDefinitionRead), dataServiceHandler.GetTableStructure)
		}

		// 资源能力辅助 API。资源选择统一走 Meta resource-tree，Service 仅保留业务能力接口。
		api.GET("/graphs/node-shapes", permission(serviceauthorization.PermissionServiceDefinitionRead), resourceCapabilityHandler.GetGraphNodeShapes)
		api.POST("/sql/output-contract", permission(serviceauthorization.PermissionServiceDefinitionRead), resourceCapabilityHandler.GetSQLOutputContract)
		api.GET("/query-engines/:id/sample-query",
			permission(serviceauthorization.PermissionServiceDefinitionCreate, serviceauthorization.PermissionServiceDataReadExecute),
			resourceCapabilityHandler.GetQuerySample,
		)
	}

	return router
}

func optionalSystemAuth(systemURL string) gin.HandlerFunc {
	systemAuth := authMiddleware.MustNewMiddleware(authMiddleware.MiddlewareConfig{SystemURL: systemURL})
	return func(c *gin.Context) {
		if strings.TrimSpace(c.GetHeader("Authorization")) == "" {
			c.Next()
			return
		}
		systemAuth(c)
	}
}
