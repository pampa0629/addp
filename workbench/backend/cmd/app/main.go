package app

import (
	"context"
	"fmt"
	"net"

	commonClient "github.com/addp/common/client"
	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/common/schema"
	"github.com/addp/workbench/internal/api"
	"github.com/addp/workbench/internal/config"
	"github.com/addp/workbench/internal/repository"
	"github.com/addp/workbench/internal/service"
	"gorm.io/gorm"
)

// Run serves the module until cancellation or startup failure.
func Run(parent context.Context) error {
	runtimeContext, stopRuntime := context.WithCancel(parent)
	defer stopRuntime()

	cfg, err := config.LoadConfig()
	if err != nil {
		return fmt.Errorf("Failed to load Workbench config: %w", err)
	}

	db, err := bootstrap.OpenPlatformRuntime(config.PlatformDatabase(), "workbench", &gorm.Config{TranslateError: true})
	if err != nil {
		return fmt.Errorf("Failed to connect Workbench database: %w", err)
	}
	if err := schema.Require(db, "workbench", repository.SchemaVersion); err != nil {
		return fmt.Errorf("Workbench database version check failed: %w", err)
	}
	descriptorReader, err := service.NewHTTPDescriptorReader(cfg.ServiceURL, nil)
	if err != nil {
		return fmt.Errorf("Failed to initialize Service Consumer Descriptor client: %w", err)
	}
	resourceAccessRepository := repository.NewResourceAccessRuleRepository(db)
	dataApplicationService := service.NewDataApplicationService(repository.NewDataApplicationRepository(db), descriptorReader, resourceAccessRepository)
	authoringService := service.NewApplicationAuthoringService(repository.NewApplicationAuthoringWorkspaceRepository(db), dataApplicationService, db)
	catalogResourceService := service.NewCatalogResourceService(repository.NewCatalogResourceRepository(db))
	resourceGrantService := service.NewResourceGrantService(resourceAccessRepository)

	tokenSource, err := commonClient.NewOAuthServiceTokenSource(cfg.SystemURL, "addp-workbench", cfg.ServiceClientSecret, nil)
	if err != nil {
		return fmt.Errorf("Failed to initialize Workbench service token source: %w", err)
	}
	systemClient := commonClient.NewSystemServiceClient(cfg.SystemURL, tokenSource, nil)
	lifecycle := modulelifecycle.NewBusiness("workbench", commonClient.ModuleRuntimeRoleBackend, databaseReadyCheck(db))
	router := api.SetupRouter(cfg.SystemURL, lifecycle, dataApplicationService, authoringService, catalogResourceService, resourceGrantService)
	listener, err := net.Listen("tcp", ":"+cfg.Port)
	if err != nil {
		return fmt.Errorf("Failed to bind Workbench listener: %w", err)
	}
	shutdownHTTP := modulelifecycle.StartHTTP(listener, router, stopRuntime)

	serviceURL := commonConfig.BuildServiceURL(commonConfig.GetServiceHost(), cfg.Port)
	registration := systemClient.RegisterAndHeartbeatWithMetadata(runtimeContext, "workbench", serviceURL, map[string]interface{}{"module": "workbench"})
	lifecycle.AttachRegistration(registration)
	modulelifecycle.CancelRuntimeOnFatal(registration, stopRuntime)
	<-runtimeContext.Done()
	shutdownErr := shutdownHTTP()
	<-registration.Done()
	return shutdownErr
}

func databaseReadyCheck(db *gorm.DB) modulelifecycle.CheckFunc {
	return func(ctx context.Context) modulelifecycle.CheckResult {
		sqlDB, err := db.DB()
		if err == nil {
			err = sqlDB.PingContext(ctx)
		}
		if err != nil {
			return modulelifecycle.CheckResult{Name: "workbench_database", Status: modulelifecycle.CheckNotReady, ErrorCode: "workbench_database_unavailable"}
		}
		return modulelifecycle.CheckResult{Name: "workbench_database", Status: modulelifecycle.CheckReady}
	}
}
