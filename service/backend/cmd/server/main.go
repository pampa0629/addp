package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	commonClient "github.com/addp/common/client"
	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/dataprotection/projectionstore"
	_ "github.com/addp/common/engine/plugins/builtin/general"
	nativeserving "github.com/addp/common/engine/plugins/native_serving"
	"github.com/addp/common/events"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/logger"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/common/modulelifecycle"
	commonScheduler "github.com/addp/common/scheduler"
	"github.com/addp/common/schema"
	"github.com/addp/service/internal/api"
	"github.com/addp/service/internal/config"
	"github.com/addp/service/internal/postgis"
	serviceprotection "github.com/addp/service/internal/protection"
	"github.com/addp/service/internal/repository"
	serviceInternal "github.com/addp/service/internal/service"
	"github.com/addp/service/internal/service/data"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// @title           ADDP Service API
// @version         1.0
// @host      localhost:8086
// @BasePath  /api/v1/service
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) != 2 || os.Args[1] != "prepare-database" {
			fmt.Fprintln(os.Stderr, "expected prepare-database")
			os.Exit(2)
		}
		db, err := bootstrap.OpenPlatformInstallation(platformDatabase(), "service")
		if err != nil {
			log.Fatal(err)
		}
		if err := repository.PrepareDatabase(db, serviceInternal.ValidateQueryConsumerContract); err != nil {
			var pending *schema.PendingMySQLTriggers
			if errors.As(err, &pending) {
				if err := pending.WriteSQL(os.Stdout, "service"); err != nil {
					log.Fatal(err)
				}
				os.Exit(3)
			}
			log.Fatal(err)
		}
		return
	}

	// 加载配置
	cfg := config.Load()
	publishedOrigin, err := config.NormalizePublishedServiceOrigin(cfg.PublishedServiceOrigin)
	if err != nil {
		log.Fatal(err)
	}
	commonConfig.InitLogger(&commonConfig.LoggerOptions{
		Level:     cfg.LogLevel,
		AddSource: &cfg.LogAddSource,
	})

	// 检查端口是否可用
	if err := commonConfig.CheckPortAvailable(cfg.Port); err != nil {
		logger.L().Error("端口检查失败", "error", err, "port", cfg.Port)
		os.Exit(1)
	}
	logger.L().Info("端口检查通过", "port", cfg.Port)

	// 初始化数据库
	db, err := bootstrap.OpenPlatformRuntime(platformDatabase(), "service", &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Info)})
	if err != nil {
		logger.L().Error("数据库初始化失败", "error", err)
		os.Exit(1)
	}

	if err := schema.Require(db, "common", schema.CommonVersion); err != nil {
		log.Fatal(err)
	}
	if err := schema.Require(db, "service", repository.SchemaVersion); err != nil {
		log.Fatal(err)
	}
	// 初始化 repositories
	queryServiceRepo := repository.NewQueryServiceRepository(db)
	registeredServiceRepo := repository.NewRegisteredServiceRepository(db)
	tileServiceRepo := repository.NewTileServiceRepository(db)
	graphQueryServiceRepo := repository.NewGraphQueryServiceRepository(db)
	runtimePolicyService := serviceInternal.NewRuntimePolicyService(repository.NewRuntimePolicyRepository(db))
	if err := runtimePolicyService.Apply(context.Background(), cfg); err != nil {
		logger.L().Error("服务运行策略加载失败", "error", err)
		os.Exit(1)
	}

	logger.L().Info("Service 配置加载完成")

	redisClient := redis.NewClient(&redis.Options{
		Addr:     fmt.Sprintf("%s:%s", cfg.RedisHost, cfg.RedisPort),
		Password: cfg.RedisPassword,
		DB:       cfg.RedisDB,
	})
	defer redisClient.Close()

	// 初始化 System 客户端
	// 初始化 Meta 客户端
	if cfg.ServiceClientSecret == "" || cfg.MetaServiceURL == "" || cfg.SystemServiceURL == "" {
		logger.L().Error("Service Client Credential、Meta URL 和 System URL 必须配置")
		os.Exit(1)
	}
	tokenSource, err := commonClient.NewOAuthServiceTokenSource(cfg.SystemServiceURL, "addp-service", cfg.ServiceClientSecret, nil)
	if err != nil {
		logger.L().Error("Service Token Source 初始化失败", "error", err)
		os.Exit(1)
	}
	systemServiceClient := commonClient.NewSystemServiceClient(cfg.SystemServiceURL, tokenSource, nil)
	systemClient := commonClient.NewSystemClient(cfg.SystemServiceURL, tokenSource)
	metaClient := commonClient.NewMetaClient(cfg.MetaServiceURL, tokenSource)
	securityClient := commonClient.NewSecurityClient(cfg.SecurityServiceURL, tokenSource, nil)
	protectionStore, err := projectionstore.Open(db, "service", "service", nil)
	if err != nil {
		logger.L().Error("Service 保护投影存储初始化失败", "error", err)
		os.Exit(1)
	}
	protectionGate := serviceprotection.NewGate(protectionStore)
	logger.L().Info("MetaClient 已初始化", "meta_url", cfg.MetaServiceURL)

	// 各类发布端点统一使用服务调用入口。
	queryServiceService := serviceInternal.NewQueryServiceService(queryServiceRepo, systemClient, metaClient, publishedOrigin)
	queryExecutorService := serviceInternal.NewQueryExecutorService(systemClient, systemServiceClient, cfg.EncryptionKey)
	queryExecutorService.SetProtectionGate(protectionGate)
	queryServiceService.SetRoleProtection(queryExecutorService)
	modelClient := commonClient.NewModelClient(cfg.ModelServiceURL, tokenSource, nil)
	queryServiceService.SetModelClient(modelClient)
	queryExecutorService.SetModelClient(modelClient)
	querySampleService := serviceInternal.NewQuerySampleService(
		systemServiceClient,
		commonClient.NewSystemExecutionAuthorizationClient(cfg.SystemServiceURL, nil),
		metaClient,
	)
	querySampleService.SetProtectionGate(protectionGate)

	// 图查询服务
	graphQueryServiceService := serviceInternal.NewGraphQueryServiceService(graphQueryServiceRepo, publishedOrigin)
	graphQueryExecutor := data.NewGraphQueryExecutor(graphQueryServiceRepo, systemClient)
	graphQueryExecutor.SetProtectionGate(protectionGate)

	// 注册服务代理
	registeredServiceService := serviceInternal.NewRegisteredServiceService(registeredServiceRepo, publishedOrigin)

	// 瓦片服务
	mapServerConfig := serviceInternal.MapServerConfig{Directory: cfg.MapServerDirectory, LoopbackHost: cfg.MapServerLoopbackHost}
	mapServices := serviceInternal.NewMapService(db, systemServiceClient, metaClient, protectionGate, publishedOrigin, postgis.EnsureTableRead, mapServerConfig)
	servingEngines := serviceInternal.NewServingEngineCatalog(systemServiceClient, mapServerConfig)
	tileServiceService := serviceInternal.NewTileServiceService(tileServiceRepo, metaClient, publishedOrigin, servingEngines)

	// 初始化 MinIO 客户端（用于瓦片存储）
	minioClient, err := minio.New(cfg.MinioEndpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.MinioAccessKey, cfg.MinioSecretKey, ""),
		Secure: cfg.MinioUseSSL,
	})
	if err != nil {
		logger.L().Error("MinIO 客户端初始化失败", "error", err)
		os.Exit(1)
	}
	logger.L().Info("MinIO 客户端已初始化", "endpoint", cfg.MinioEndpoint)

	// MinIO Bucket 名称（Service 模块专用）
	minioBucket := "service"

	// 初始化瓦片相关服务
	staticTileService := serviceInternal.NewStaticTileService(systemClient)
	staticTileService.SetProtectionGate(protectionGate)
	dynamicTileService := serviceInternal.NewDynamicTileService(systemClient)
	dynamicTileService.SetProtectionGate(protectionGate)
	tileCacheService := serviceInternal.NewTileCacheService(minioClient, minioBucket, "tiles")
	cleanupService := serviceInternal.NewCleanupService(db, systemServiceClient)
	if err := cleanupService.Start(context.Background()); err != nil {
		logger.L().Warn("Service 资源回收服务启动失败", "error", err)
	}
	defer cleanupService.Stop()

	queryService := data.NewQueryService(systemClient, metaClient)
	queryService.SetProtectionGate(protectionGate)

	// 初始化 handlers
	queryServiceHandler := api.NewQueryServiceHandler(queryServiceService, queryExecutorService)
	queryServiceHandler.SetExecutionAuditWriter(api.NewQueryExecutionAuditWriter(systemServiceClient))
	ogcFeaturesHandler := api.NewOGCFeaturesHandler(queryServiceService, queryExecutorService, publishedOrigin)
	registeredServiceHandler := api.NewRegisteredServiceHandler(registeredServiceService)
	tileServiceHandler := api.NewTileServiceHandler(tileServiceService)
	tileEndpointHandler := api.NewTileEndpointHandler(tileServiceService, staticTileService, dynamicTileService, tileCacheService)
	wmtsHandler := api.NewWMTSHandler(tileServiceService, publishedOrigin)
	ogcTilesHandler := api.NewOGCTilesHandler(tileServiceService, tileEndpointHandler, publishedOrigin)
	dataServiceHandler := api.NewDataServiceHandler(queryService)
	resourceCapabilityHandler := api.NewResourceCapabilityHandler(systemClient, metaClient)
	resourceCapabilityHandler.SetQuerySampleService(querySampleService)
	consumerCatalogService := serviceInternal.NewConsumerCatalogService(queryServiceRepo, systemClient, publishedOrigin)
	consumerCatalogHandler := api.NewConsumerCatalogHandler(consumerCatalogService)
	catalogResourceService := serviceInternal.NewCatalogResourceService(repository.NewCatalogResourceRepository(db))
	catalogResourceHandler := api.NewCatalogResourceHandler(catalogResourceService)
	graphQueryHandler := api.NewGraphQueryHandler(graphQueryServiceService, graphQueryExecutor)

	// 设置路由（传递 systemClient 用于审计日志）
	lifecycleController := modulelifecycle.NewBusiness("service", commonClient.ModuleRuntimeRoleBackend)
	router := api.SetupRouter(cfg, db, dataServiceHandler, queryServiceHandler, ogcFeaturesHandler, registeredServiceHandler, tileServiceHandler, tileEndpointHandler, wmtsHandler, ogcTilesHandler, resourceCapabilityHandler, consumerCatalogHandler, catalogResourceHandler, graphQueryHandler, systemClient, systemServiceClient, runtimePolicyService, servingEngines, mapServices, lifecycleController)
	addr := ":" + cfg.Port
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		logger.L().Error("Service 监听绑定失败", "error", err, "addr", addr)
		return
	}

	// ========== 模块注册（注册到 System service_registry）==========
	runtimeContext, stopRuntime := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopRuntime()
	go queryServiceService.RunLineagePublisher(runtimeContext, time.Minute)
	projectionstore.NewRunner(
		protectionStore, securityClient, systemServiceClient, 30*time.Second,
		serviceprotection.NewAcknowledgementBarrier(
			protectionGate,
			serviceInternal.NewProtectionDerivedDataPurger(db, tileCacheService),
		),
	).Start(runtimeContext)
	var registration *commonClient.ModuleRegistrationLifecycle
	if cfg.SystemServiceURL != "" {
		serviceHost := commonConfig.GetServiceHost()
		serviceURL := commonConfig.BuildServiceURL(serviceHost, cfg.Port)
		registration = systemServiceClient.RegisterAndHeartbeat(runtimeContext, &commonClient.ModuleRegistrationRequest{ModuleName: "service", ModuleURL: serviceURL, HealthCheckURL: serviceURL + "/health/ready",

			Metadata: map[string]interface{}{
				"module": "service",
				"capabilities": map[string]interface{}{
					"cleanup_executor": map[string]interface{}{
						"enabled": true,
						"causes":  []string{events.CleanupCauseEngineDeleting, events.CleanupCauseTenantDeleted},
					},
				},
			},
		})
		if port, err := strconv.Atoi(cfg.Port); err == nil {
			registeredEngine := systemServiceClient.RegisterRuntimeEngineWithRetry(runtimeContext, &commonmodels.CapabilityRegistrationRequest{
				Name: "ADDP Native Serving", EngineType: nativeserving.Type, IsBuiltin: true,
				ConnectionInfo: map[string]interface{}{"protocol": "http", "host": serviceHost, "port": port},
			}, time.Second, 30*time.Second)
			go func() {
				if id, ok := <-registeredEngine; ok {
					if err := tileServiceService.AttachNativeServingEngine(runtimeContext, id); err != nil {
						log.Printf("native serving binding initialization failed: %v", err)
					}
				}
			}()
		}

		lifecycleController.AttachRegistration(registration)
		modulelifecycle.CancelRuntimeOnFatal(registration, stopRuntime)
	}

	// 初始化调度器
	ctx := context.Background()
	scheduler, err := commonScheduler.NewScheduler(commonScheduler.Options{
		Name: "service-scheduler",
	})
	if err != nil {
		logger.L().Error("调度器初始化失败", "error", err)
		os.Exit(1)
	}

	// 启动调度器
	if err := scheduler.Start(ctx); err != nil {
		logger.L().Error("调度器启动失败", "error", err)
		os.Exit(1)
	}
	logger.L().Info("调度器已启动")

	// 注册定时任务
	// 1. 每小时自动健康检查所有活跃服务
	healthCheckHandler := func(ctx context.Context, taskID string) error {
		if registration == nil || !registration.IsRegistered() {
			return nil
		}
		logger.L().Info("开始执行定时健康检查")

		// 获取所有租户列表
		var tenants []struct {
			ID uint
		}

		// 如果有 System 客户端，则从 System 服务获取租户列表
		// 否则，从数据库中查询所有不同的租户ID
		if systemClient != nil {
			// TODO: 调用 System API 获取租户列表
			// 暂时使用数据库查询
			logger.L().Debug("从数据库查询租户列表")
		}

		// 从注册服务表中查询所有唯一的租户ID
		if err := db.Raw("SELECT DISTINCT tenant_id AS id FROM service.registered_services WHERE status = 'active'").Scan(&tenants).Error; err != nil {
			logger.L().Error("查询租户列表失败", "error", err)
			return err
		}

		logger.L().Info("找到活跃租户", "count", len(tenants))

		// 遍历每个租户
		totalChecked := 0
		totalSuccess := 0
		totalFailed := 0

		for _, tenant := range tenants {
			// 获取该租户下所有活跃的注册服务
			services, err := registeredServiceRepo.GetByTenant(tenant.ID, map[string]interface{}{
				"status": "active",
			})
			if err != nil {
				logger.L().Error("获取租户服务失败", "tenant_id", tenant.ID, "error", err)
				continue
			}

			logger.L().Debug("租户服务数量", "tenant_id", tenant.ID, "count", len(services))

			// 对每个服务执行健康检查
			for _, service := range services {
				totalChecked++
				result, err := registeredServiceService.HealthCheck(service.ID, tenant.ID)
				if err != nil {
					logger.L().Error("健康检查失败", "service_id", service.ID, "service_name", service.ServiceName, "error", err)
					totalFailed++
				} else {
					if result.Status == "healthy" {
						totalSuccess++
					} else {
						totalFailed++
					}
					logger.L().Debug("健康检查完成",
						"service_id", service.ID,
						"service_name", service.ServiceName,
						"status", result.Status,
						"response_time", result.ResponseTime)
				}
			}
		}

		logger.L().Info("定时健康检查完成",
			"total", totalChecked,
			"success", totalSuccess,
			"failed", totalFailed)

		return nil
	}
	if err := scheduler.Schedule(ctx, "health-check", cfg.HealthCheckCron, healthCheckHandler); err != nil {
		logger.L().Warn("健康检查任务调度失败", "error", err)
	} else {
		logger.L().Info("健康检查任务已调度", "cron", cfg.HealthCheckCron)
	}

	// 2. 每天凌晨刷新所有服务元数据
	metadataRefreshHandler := func(ctx context.Context, taskID string) error {
		if registration == nil || !registration.IsRegistered() {
			return nil
		}
		logger.L().Info("开始执行定时元数据刷新")

		// 获取所有租户的租户ID
		var tenants []struct {
			ID uint
		}

		// 从注册服务表中查询所有唯一的租户ID（仅OGC服务需要刷新）
		if err := db.Raw(`SELECT DISTINCT tenant_id AS id
			FROM service.registered_services
			WHERE service_type IN ('wms', 'wfs', 'wmts', 'ogc_api')
			AND status = 'active'`).Scan(&tenants).Error; err != nil {
			logger.L().Error("查询租户列表失败", "error", err)
			return err
		}

		logger.L().Info("找到有OGC服务的租户", "count", len(tenants))

		// 遍历每个租户
		totalRefreshed := 0
		totalSuccess := 0
		totalFailed := 0

		for _, tenant := range tenants {
			// 获取该租户下所有OGC服务
			services, err := registeredServiceRepo.GetByTenant(tenant.ID, map[string]interface{}{
				"status": "active",
			})
			if err != nil {
				logger.L().Error("获取租户服务失败", "tenant_id", tenant.ID, "error", err)
				continue
			}

			// 仅处理 OGC 服务
			for _, service := range services {
				if service.ServiceType == "wms" || service.ServiceType == "wfs" ||
					service.ServiceType == "wmts" || service.ServiceType == "ogc_api" {

					totalRefreshed++
					err := registeredServiceService.RefreshMetadata(service.ID, tenant.ID, false)
					if err != nil {
						logger.L().Error("元数据刷新失败",
							"service_id", service.ID,
							"service_name", service.ServiceName,
							"type", service.ServiceType,
							"error", err)
						totalFailed++
					} else {
						totalSuccess++
						logger.L().Debug("元数据刷新成功",
							"service_id", service.ID,
							"service_name", service.ServiceName,
							"type", service.ServiceType)
					}
				}
			}
		}

		logger.L().Info("定时元数据刷新完成",
			"total", totalRefreshed,
			"success", totalSuccess,
			"failed", totalFailed)

		return nil
	}
	if err := scheduler.Schedule(ctx, "metadata-refresh", cfg.MetadataRefreshCron, metadataRefreshHandler); err != nil {
		logger.L().Warn("元数据刷新任务调度失败", "error", err)
	} else {
		logger.L().Info("元数据刷新任务已调度", "cron", cfg.MetadataRefreshCron)
	}

	// 启动 HTTP 服务（在 goroutine 中运行）
	logger.L().Info("Service 模块启动", "addr", addr, "schema", "service")

	go func() {
		if err := router.RunListener(listener); err != nil {
			logger.L().Error("Service 模块启动失败", "error", err)
			stopRuntime()
		}
	}()

	// 等待中断信号以优雅关闭
	<-runtimeContext.Done()

	logger.L().Info("收到关闭信号，开始优雅关闭...")
	if registration != nil {
		<-registration.Done()
	}

	// 停止调度器（等待正在执行的任务完成）
	stopCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := scheduler.Stop(stopCtx); err != nil {
		logger.L().Error("调度器关闭失败", "error", err)
	} else {
		logger.L().Info("调度器已停止")
	}

	// 关闭动态瓦片服务的数据库连接
	if err := dynamicTileService.Close(); err != nil {
		logger.L().Error("动态瓦片服务关闭失败", "error", err)
	} else {
		logger.L().Info("动态瓦片服务已关闭")
	}

	logger.L().Info("Service 模块已优雅关闭")
}

func platformDatabase() database.Config {
	return database.Config{Host: commonConfig.GetEnv("POSTGRES_HOST", "localhost"), Port: commonConfig.GetEnv("POSTGRES_PORT", "15432"), DBName: commonConfig.GetEnv("POSTGRES_DB", "addp"), Schema: "service"}
}
