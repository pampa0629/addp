package app

import (
	"context"
	"fmt"
	"log"
	"net"

	commonClient "github.com/addp/common/client"
	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/events"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/common/schema"
	_ "github.com/addp/quality/i18n"
	"github.com/addp/quality/internal/api"
	"github.com/addp/quality/internal/config"
	"github.com/addp/quality/internal/migration"
	"github.com/addp/quality/internal/repository"
	"github.com/addp/quality/internal/service"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// Run serves the module until cancellation or startup failure.
func Run(parent context.Context) error {
	runtimeContext, stopRuntime := context.WithCancel(parent)
	defer stopRuntime()
	cfg, err := config.LoadConfig()
	if err != nil {
		return fmt.Errorf("Failed to load config: %w", err)
	}

	db, err := bootstrap.OpenPlatformRuntime(cfg.PlatformDatabase(), "quality", &gorm.Config{TranslateError: true})
	if err != nil {
		return fmt.Errorf("Failed to connect to database: %w", err)
	}

	if err := schema.Require(db, "common", schema.CommonVersion); err != nil {
		return fmt.Errorf("Failed to ensure execution store: %w", err)
	}

	if err := schema.Require(db, "quality", migration.SchemaVersion); err != nil {
		return err
	}

	var redisClient *redis.Client
	if cfg.RedisHost != "" {
		redisClient = redis.NewClient(&redis.Options{
			Addr:     fmt.Sprintf("%s:%s", cfg.RedisHost, cfg.RedisPort),
			Password: cfg.RedisPassword,
			DB:       cfg.RedisDB,
		})
	}

	serviceTokenSource, err := commonClient.NewOAuthServiceTokenSource(cfg.SystemURL, "addp-quality", cfg.ServiceClientSecret, nil)
	if err != nil {
		return fmt.Errorf("Service Token Source 初始化失败: %w", err)
	}
	systemServiceClient := commonClient.NewSystemServiceClient(cfg.SystemURL, serviceTokenSource, nil)
	standardClient := commonClient.NewStandardClient(cfg.StandardURL, serviceTokenSource, nil)
	executionAuthorizationClient := commonClient.NewSystemExecutionAuthorizationClient(cfg.SystemURL, nil)

	// Repositories
	planRepo := repository.NewPlanRepository(db)
	issueRepo := repository.NewIssueRepository(db)
	catalogSummaryRepo := repository.NewCatalogSummaryRepository(db)

	// Services
	planSvc := service.NewPlanService(planRepo, cfg.CheckTimeout).WithClients(systemServiceClient, executionAuthorizationClient)
	planSvc.WithStandardClient(standardClient)
	ruleSvc := service.NewRuleService(repository.NewRuleRepository(db), standardClient)
	issueSvc := service.NewIssueService(issueRepo)
	catalogSummarySvc := service.NewCatalogSummaryService(catalogSummaryRepo)
	standardReferenceGuardSvc := service.NewStandardReferenceGuardService(repository.NewStandardReferenceGuardRepository(db))
	cleanupService := service.NewCleanupService(db, systemServiceClient)
	if err := cleanupService.Start(runtimeContext); err != nil {
		log.Printf("Quality 资源回收服务启动失败: %v", err)
	}
	defer cleanupService.Stop()

	lifecycleController := modulelifecycle.NewBusiness("quality", commonClient.ModuleRuntimeRoleBackend)
	router := api.SetupRouter(
		planSvc,
		ruleSvc,
		issueSvc,
		catalogSummarySvc,
		db,
		cfg.SystemURL,
		redisClient,
		lifecycleController,
		standardReferenceGuardSvc,
	)

	addr := ":" + cfg.Port
	log.Printf("Quality service starting on %s", addr)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("Failed to bind Quality listener: %w", err)
	}

	shutdownHTTP := modulelifecycle.StartHTTP(listener, router, stopRuntime)

	serviceHost := commonConfig.GetServiceHost()
	serviceURL := commonConfig.BuildServiceURL(serviceHost, cfg.Port)
	registration := systemServiceClient.RegisterAndHeartbeat(runtimeContext, &commonClient.ModuleRegistrationRequest{
		ModuleName: "quality", ModuleURL: serviceURL, HealthCheckURL: serviceURL + "/health/ready",
		Metadata: map[string]interface{}{
			"module": "quality",
			"capabilities": map[string]interface{}{
				"cleanup_executor": map[string]interface{}{
					"enabled": true,
					"causes":  []string{events.CleanupCauseEngineDeleting, events.CleanupCauseTenantDeleted},
				},
			},
		},
	})
	lifecycleController.AttachRegistration(registration)
	modulelifecycle.CancelRuntimeOnFatal(registration, stopRuntime)

	<-runtimeContext.Done()
	shutdownErr := shutdownHTTP()
	<-registration.Done()
	return shutdownErr
}
