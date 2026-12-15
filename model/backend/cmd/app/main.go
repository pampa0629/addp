package app

import (
	"context"
	"fmt"
	"log"
	"net"

	"github.com/addp/common/infra/database"

	commonClient "github.com/addp/common/client"
	commonConfig "github.com/addp/common/config"
	_ "github.com/addp/common/engine/plugins/builtin/general"
	"github.com/addp/common/events"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/common/schema"
	_ "github.com/addp/model/i18n"
	"github.com/addp/model/internal/api"
	"github.com/addp/model/internal/config"
	modelmigration "github.com/addp/model/internal/migration"
	"github.com/addp/model/internal/repository"
	"github.com/addp/model/internal/service"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// Run serves the module until cancellation or startup failure.
func Run(parent context.Context) error {
	runtimeContext, stopRuntime := context.WithCancel(parent)
	defer stopRuntime()

	// 加载配置
	cfg, err := config.LoadConfig()
	if err != nil {
		return fmt.Errorf("Failed to load config: %w", err)
	}

	// 连接数据库
	db, err := OpenDatabase()
	if err != nil {
		return fmt.Errorf("Failed to connect to database: %w", err)
	}

	if err := schema.Require(db, "common", schema.CommonVersion); err != nil {
		return fmt.Errorf("Failed to ensure execution store: %w", err)
	}
	if err := schema.Require(db, "model", modelmigration.SchemaVersion); err != nil {
		return fmt.Errorf("Failed to verify Model database: %w", err)
	}

	// 连接 Redis
	var redisClient *redis.Client
	if cfg.RedisHost != "" {
		redisClient = redis.NewClient(&redis.Options{
			Addr:     fmt.Sprintf("%s:%s", cfg.RedisHost, cfg.RedisPort),
			Password: cfg.RedisPassword,
			DB:       cfg.RedisDB,
		})
		defer redisClient.Close()
	}

	serviceTokenSource, err := commonClient.NewOAuthServiceTokenSource(
		cfg.SystemURL, "addp-model", cfg.ServiceClientSecret, nil,
	)
	if err != nil {
		return fmt.Errorf("Service Token Source 初始化失败: %w", err)
	}
	systemClient := commonClient.NewSystemServiceClient(cfg.SystemURL, serviceTokenSource, nil)
	standardClient := commonClient.NewStandardClient(cfg.StandardURL, serviceTokenSource, nil)

	// 创建 Repositories（仅 Model 相关）
	entityRepo := repository.NewEntityRepository(db)
	entityRelationRepo := repository.NewEntityRelationRepository(db)
	logicalTableRepo := repository.NewLogicalTableRepository(db)
	conceptMappingRepo := repository.NewConceptMappingRepository(db)
	dwLayerRepo := repository.NewDWLayerRepository(db)
	metricImplementationRepo := repository.NewMetricImplementationRepository(db)
	tableRelationRepo := repository.NewTableRelationRepository(db)
	dimensionHierarchyRepo := repository.NewDimensionHierarchyRepository(db)
	standardReferenceGuardRepo := repository.NewStandardReferenceGuardRepository(db)
	catalogResourceRepo := repository.NewCatalogResourceRepository(db)

	// 创建 Services（仅 Model 相关，传入 standardURL 用于验证 element_id）
	entitySvc := service.NewEntityService(entityRepo, entityRelationRepo)
	entitySvc.SetStandardClient(standardClient)
	entitySvc.SetConceptMappingRepository(conceptMappingRepo)
	entityRelationSvc := service.NewEntityRelationService(entityRelationRepo, entityRepo)
	entityRelationSvc.SetConceptMappingRepository(conceptMappingRepo)
	logicalTableSvc := service.NewLogicalTableService(logicalTableRepo, dwLayerRepo)
	logicalTableSvc.SetStandardClient(standardClient)
	logicalTableSvc.SetSystemClient(systemClient)
	logicalTableSvc.SetConceptMappingRepository(conceptMappingRepo)
	conceptMappingSvc := service.NewConceptMappingService(conceptMappingRepo, logicalTableRepo)
	dwLayerSvc := service.NewDWLayerService(dwLayerRepo)
	metricImplementationSvc := service.NewMetricImplementationService(metricImplementationRepo, logicalTableRepo)
	metricImplementationSvc.SetStandardClient(standardClient)
	metricImplementationSvc.SetSystemClient(systemClient)
	metricImplementationSvc.SetMetaClient(commonClient.NewMetaClient(cfg.MetaURL, serviceTokenSource))
	tableRelationSvc := service.NewTableRelationService(tableRelationRepo, logicalTableRepo)
	tableRelationSvc.SetProfessionalRelationSources(entityRepo, conceptMappingRepo, metricImplementationRepo)
	dimensionHierarchySvc := service.NewDimensionHierarchyService(dimensionHierarchyRepo, logicalTableRepo)
	standardReferenceGuardSvc := service.NewStandardReferenceGuardService(standardReferenceGuardRepo)
	taskExecutionRepo := commonExecution.NewTaskExecutionRepository(db)
	materializationSvc := service.NewMaterializationService(systemClient, logicalTableRepo, logicalTableSvc)
	materializationSvc.SetExecutionAuthorizationIssuer(commonClient.NewSystemExecutionAuthorizationClient(cfg.SystemURL, nil))
	catalogResourceSvc := service.NewCatalogResourceService(catalogResourceRepo)
	cleanupSvc := service.NewCleanupService(db, systemClient)
	if err := cleanupSvc.Start(runtimeContext); err != nil {
		log.Printf("Model 资源回收执行方启动失败: %v", err)
	}
	defer cleanupSvc.Stop()

	// 设置路由
	lifecycleController := modulelifecycle.NewBusiness("model", commonClient.ModuleRuntimeRoleBackend)
	router := api.SetupRouter(api.NewCleanupResultHandler(db),
		entitySvc,
		entityRelationSvc,
		logicalTableSvc,
		conceptMappingSvc,
		dwLayerSvc,
		metricImplementationSvc,
		tableRelationSvc,
		dimensionHierarchySvc,
		standardReferenceGuardSvc,
		materializationSvc,
		catalogResourceSvc,
		taskExecutionRepo,
		cfg.SystemURL,
		redisClient,
		lifecycleController,
	)

	// 启动服务
	addr := ":" + cfg.Port
	log.Printf("Model service starting on %s", addr)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("Failed to bind Model listener: %w", err)
	}

	// 后台启动服务器
	shutdownHTTP := modulelifecycle.StartHTTP(listener, router, stopRuntime)

	// 启动模块注册和心跳
	serviceHost := commonConfig.GetServiceHost()
	serviceURL := commonConfig.BuildServiceURL(serviceHost, cfg.Port)

	registration := systemClient.RegisterAndHeartbeat(runtimeContext, &commonClient.ModuleRegistrationRequest{
		ModuleName: "model", ModuleURL: serviceURL, HealthCheckURL: serviceURL + "/health/ready",
		Metadata: map[string]interface{}{
			"module": "model",
			"capabilities": map[string]interface{}{
				"cleanup_executor": map[string]interface{}{
					"enabled": true,
					"causes":  []string{events.CleanupCauseTenantDeleted},
				},
			},
		},
	})
	lifecycleController.AttachRegistration(registration)
	modulelifecycle.CancelRuntimeOnFatal(registration, stopRuntime)

	materializationDone := materializationSvc.StartMaterializationRunner(runtimeContext, registration.IsRegistered)
	defer func() { stopRuntime(); <-materializationDone }()

	// 阻塞主 goroutine
	<-runtimeContext.Done()
	shutdownErr := shutdownHTTP()
	<-registration.Done()
	return shutdownErr
}

func PlatformDatabase() database.Config {
	return database.Config{Host: commonConfig.GetEnv("POSTGRES_HOST", "localhost"), Port: commonConfig.GetEnv("POSTGRES_PORT", "15432"), DBName: commonConfig.GetEnv("POSTGRES_DB", "addp"), Schema: "model"}
}

func OpenDatabase() (*gorm.DB, error) {
	return bootstrap.OpenPlatformRuntime(PlatformDatabase(), "model", &gorm.Config{TranslateError: true})
}
