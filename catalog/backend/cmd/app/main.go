package app

import (
	"context"
	"fmt"
	"net"

	"github.com/addp/catalog/internal/api"
	"github.com/addp/catalog/internal/config"
	"github.com/addp/catalog/internal/repository"
	"github.com/addp/catalog/internal/service"
	commonClient "github.com/addp/common/client"
	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/common/schema"
	"gorm.io/gorm"
)

// Run serves the module until cancellation or startup failure.
func Run(parent context.Context) error {
	runtimeContext, stopRuntime := context.WithCancel(parent)
	defer stopRuntime()
	cfg, err := config.LoadConfig()
	if err != nil {
		return fmt.Errorf("Failed to load Catalog config: %w", err)
	}

	db, err := bootstrap.OpenPlatformRuntime(cfg.PlatformDatabase(), "catalog", &gorm.Config{TranslateError: true})
	if err != nil {
		return fmt.Errorf("Failed to connect Catalog database: %w", err)
	}
	if err := schema.Require(db, "common", schema.CommonVersion); err != nil {
		return err
	}
	if err := schema.Require(db, "catalog", repository.SchemaVersion); err != nil {
		return fmt.Errorf("Failed to migrate Catalog database: %w", err)
	}

	tokenSource, err := commonClient.NewOAuthServiceTokenSource(cfg.SystemURL, "addp-catalog", cfg.ServiceClientSecret, nil)
	if err != nil {
		return fmt.Errorf("Failed to initialize Catalog service token source: %w", err)
	}
	systemClient := commonClient.NewSystemServiceClient(cfg.SystemURL, tokenSource, nil)
	metaClient := commonClient.NewMetaClient(cfg.MetaURL, tokenSource)
	modelClient := commonClient.NewModelClient(cfg.ModelURL, tokenSource, nil)
	standardClient := commonClient.NewStandardClient(cfg.StandardURL, tokenSource, nil)
	serviceClient := commonClient.NewServiceClient(cfg.ServiceURL, tokenSource, nil)
	developClient := commonClient.NewDevelopClient(cfg.DevelopURL, tokenSource, nil)
	workbenchClient := commonClient.NewWorkbenchClient(cfg.WorkbenchURL, tokenSource, nil)
	qualityClient := commonClient.NewQualityClient(cfg.QualityURL, tokenSource, nil)
	systemReferenceResolver := service.NewSystemClientReferenceResolver(systemClient)
	metaSyncService := service.NewSourceSyncService(db, service.NewTenantMetaChangeSource(metaClient))
	modelSyncService := service.NewProfessionalSourceSyncService(db, service.NewTenantModelChangeSource(modelClient))
	standardSyncService := service.NewProfessionalSourceSyncService(db, service.NewTenantStandardChangeSource(standardClient))
	serviceSyncService := service.NewProfessionalSourceSyncService(db, service.NewTenantServiceChangeSource(serviceClient))
	developSyncService := service.NewProfessionalSourceSyncService(db, service.NewTenantDevelopChangeSource(developClient))
	workbenchSyncService := service.NewProfessionalSourceSyncService(db, service.NewTenantWorkbenchChangeSource(workbenchClient))
	syncRunner := service.NewSourceSyncRunner(db, cfg.SourceSyncInterval, systemClient, metaSyncService, modelSyncService, standardSyncService, serviceSyncService, developSyncService, workbenchSyncService)
	syncRunner.Start(runtimeContext)
	fulfillmentClient := commonClient.NewSystemFulfillmentClient(cfg.SystemURL, tokenSource, nil)
	service.NewSharingFulfillmentReconciliationRunner(db, syncRunner, fulfillmentClient, cfg.SourceSyncInterval).Start(runtimeContext)
	searchIndex, err := service.OpenCatalogSearchIndex(cfg.SearchIndex)
	if err != nil {
		return fmt.Errorf("Failed to initialize Catalog search projection: %w", err)
	}
	projectionWorker := service.NewProjectionWorker(db, searchIndex, cfg.ProjectionInterval)
	projectionWorker.Start(runtimeContext)

	lifecycle := modulelifecycle.NewBusiness(
		"catalog", commonClient.ModuleRuntimeRoleBackend,
		databaseReadyCheck(db), searchReadyCheck(searchIndex),
	)
	if cfg.KubernetesDiscovery {
		lifecycle.UseExternalDiscovery()
	}
	entryService := service.NewEntryService(
		db,
		service.NewStandardClientReferenceResolver(standardClient),
		systemReferenceResolver,
	).WithReferenceCandidateResolvers(
		service.NewStandardClientCandidateResolver(standardClient),
		service.NewSystemClientCandidateResolver(systemClient),
	).WithEngineReferenceResolver(service.NewSystemClientEngineReferenceResolver(systemClient)).WithSearch(searchIndex).WithProfessionalSourceResolvers(
		service.NewModelClientSourceResolver(modelClient),
		service.NewStandardClientSourceResolver(standardClient),
		service.NewServiceClientSourceResolver(serviceClient),
		service.NewDevelopClientSourceResolver(developClient),
		service.NewWorkbenchClientSourceResolver(workbenchClient),
	).WithSharingFulfillmentClient(fulfillmentClient).WithSharingHandlingScopeReader(systemClient).WithSharingTargetResolver(service.NewSharingTargetResolver(metaClient, systemClient)).WithQualitySummaryResolver(service.NewQualityClientSummaryResolver(qualityClient)).WithDataDictionaryResolvers(
		service.NewMetaClientFieldResolver(metaClient),
		service.NewStandardClientElementRevisionResolver(standardClient),
	)
	personalCatalogService := service.NewPersonalCatalogService(db, entryService)
	governanceTaskService := service.NewGovernanceTaskService(db, entryService, systemReferenceResolver)
	responsibilityRunner := service.NewResponsibilityReconciliationRunner(
		governanceTaskService, syncRunner, cfg.ResponsibilityReconciliationInterval,
	)
	responsibilityRunner.Start(runtimeContext)
	collectionService := service.NewCollectionService(db, entryService).WithSystemReferenceResolver(systemReferenceResolver)
	router := api.SetupRouter(cfg.SystemURL, lifecycle, entryService, governanceTaskService, personalCatalogService, collectionService, syncRunner, service.NewStandardDomainOverviewReader(standardClient))
	listener, err := net.Listen("tcp", ":"+cfg.Port)
	if err != nil {
		return fmt.Errorf("Failed to bind Catalog listener: %w", err)
	}
	shutdownHTTP := modulelifecycle.StartHTTP(listener, router, stopRuntime)

	if cfg.KubernetesDiscovery {
		<-runtimeContext.Done()
		return shutdownHTTP()
	}
	serviceURL := commonConfig.BuildServiceURL(commonConfig.GetServiceHost(), cfg.Port)
	registration := systemClient.RegisterAndHeartbeatWithMetadata(runtimeContext, "catalog", serviceURL, map[string]interface{}{
		"module": "catalog",
	})
	lifecycle.AttachRegistration(registration)
	modulelifecycle.CancelRuntimeOnFatal(registration, stopRuntime)

	<-runtimeContext.Done()
	shutdownErr := shutdownHTTP()
	<-registration.Done()
	return shutdownErr
}

func searchReadyCheck(index service.CatalogSearchIndex) modulelifecycle.CheckFunc {
	return func(ctx context.Context) modulelifecycle.CheckResult {
		if err := index.Health(ctx); err != nil {
			return modulelifecycle.CheckResult{Name: "catalog_search", Status: modulelifecycle.CheckNotReady, ErrorCode: "catalog_search_unavailable"}
		}
		return modulelifecycle.CheckResult{Name: "catalog_search", Status: modulelifecycle.CheckReady}
	}
}

func databaseReadyCheck(db *gorm.DB) modulelifecycle.CheckFunc {
	return func(ctx context.Context) modulelifecycle.CheckResult {
		sqlDB, err := db.DB()
		if err == nil {
			err = sqlDB.PingContext(ctx)
		}
		if err != nil {
			return modulelifecycle.CheckResult{Name: "catalog_database", Status: modulelifecycle.CheckNotReady, ErrorCode: "catalog_database_unavailable"}
		}
		return modulelifecycle.CheckResult{Name: "catalog_database", Status: modulelifecycle.CheckReady}
	}
}
