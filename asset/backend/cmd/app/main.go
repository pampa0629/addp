package app

import (
	"context"
	"fmt"
	"log"
	"net"
	"time"

	_ "github.com/addp/asset/docs"
	_ "github.com/addp/asset/i18n"
	"github.com/addp/asset/internal/api"
	"github.com/addp/asset/internal/config"
	"github.com/addp/asset/internal/repository"
	"github.com/addp/asset/internal/search"
	"github.com/addp/asset/internal/service"
	commonClient "github.com/addp/common/client"
	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/events"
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
		return fmt.Errorf("Failed to load config: %w", err)
	}

	db, err := bootstrap.OpenPlatformRuntime(cfg.PlatformDatabase(), "asset", &gorm.Config{})
	if err != nil {
		return fmt.Errorf("Failed to connect to database: %w", err)
	}

	if err := CheckDatabaseVersion(db); err != nil {
		return err
	}
	// Catalog 只是创建、编辑和发布时的运行时软依赖，不进入 Asset Ready。
	serviceTokenSource, err := commonClient.NewOAuthServiceTokenSource(
		cfg.SystemURL, "addp-asset", cfg.ServiceClientSecret, nil,
	)
	if err != nil {
		return fmt.Errorf("Asset Service Token Source 初始化失败: %w", err)
	}
	systemClient := commonClient.NewSystemServiceClient(cfg.SystemURL, serviceTokenSource, nil)
	catalogClient := commonClient.NewCatalogClient(cfg.CatalogURL, serviceTokenSource, nil)
	workbenchGrantClient := commonClient.NewWorkbenchResourceGrantClient(cfg.WorkbenchURL, serviceTokenSource, nil)
	serviceQueryGrantClient := commonClient.NewServiceQueryResourceGrantClient(cfg.ServiceURL, serviceTokenSource, nil)
	serviceTileGrantClient := commonClient.NewServiceTileResourceGrantClient(cfg.ServiceURL, serviceTokenSource, nil)
	indexer, err := search.OpenAssetSearchIndex(cfg.SearchIndex)
	if err != nil {
		log.Printf("⚠️  全文检索客户端初始化失败，资产关键词搜索不可用: %v", err)
		indexer = nil
	}
	assetSvc := service.NewAssetService(db, catalogClient, indexer)
	if err := assetSvc.RebuildPublishedIndex(); err != nil {
		log.Printf("⚠️  已上架资产搜索投影重建失败，资产关键词搜索暂不可用: %v", err)
		indexer = nil
		assetSvc = service.NewAssetService(db, catalogClient, nil)
	} else if indexer != nil && indexer.Enabled() {
		log.Printf("✅ 已上架资产搜索投影已重建")
	}

	authSvc := service.NewAuthorizationService(db)
	grantFulfillmentSvc := service.NewGrantFulfillmentService(db, catalogClient, workbenchGrantClient)
	grantFulfillmentSvc.SetQueryGrantOwner(serviceQueryGrantClient)
	grantFulfillmentSvc.SetTileGrantOwner(serviceTileGrantClient)
	grantFulfillmentSvc.Start(runtimeContext)
	cleanupSvc := service.NewCleanupService(db, systemClient)
	if err := cleanupSvc.Start(runtimeContext); err != nil {
		log.Printf("Asset 资源回收执行方启动失败: %v", err)
	}
	defer cleanupSvc.Stop()

	lifecycleController := modulelifecycle.NewBusiness("asset", commonClient.ModuleRuntimeRoleBackend)
	router := api.SetupRouter(db, cfg.SystemURL, assetSvc, lifecycleController)

	addr := ":" + cfg.Port
	log.Printf("Asset service starting on %s", addr)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("Failed to bind Asset listener: %w", err)
	}

	shutdownHTTP := modulelifecycle.StartHTTP(listener, router, stopRuntime)

	// 授权有效期定时扫描：每小时检查并标记过期授权
	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		// 启动时立即执行一次
		if n, err := authSvc.ExpireOverdue(); err != nil {
			log.Printf("⚠️  授权过期扫描失败: %v", err)
		} else if n > 0 {
			log.Printf("✅ 授权过期扫描：标记 %d 条授权为已过期", n)
		}
		for {
			select {
			case <-runtimeContext.Done():
				return
			case <-ticker.C:
				if n, err := authSvc.ExpireOverdue(); err != nil {
					log.Printf("⚠️  授权过期扫描失败: %v", err)
				} else if n > 0 {
					log.Printf("✅ 授权过期扫描：标记 %d 条授权为已过期", n)
				}
			}
		}
	}()

	// 模块注册 + 心跳
	serviceHost := commonConfig.GetServiceHost()
	serviceURL := commonConfig.BuildServiceURL(serviceHost, cfg.Port)
	registration := systemClient.RegisterAndHeartbeatWithMetadata(runtimeContext, "asset", serviceURL, map[string]interface{}{
		"module": "asset",
		"capabilities": map[string]interface{}{
			"cleanup_executor": map[string]interface{}{
				"enabled": true,
				"causes":  []string{events.CleanupCauseTenantDeleted},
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

// CheckDatabaseVersion checks the same schema revisions before and after a reload.
func CheckDatabaseVersion(db *gorm.DB) error {
	if err := schema.Require(db, "common", schema.CommonVersion); err != nil {
		return fmt.Errorf("Failed to ensure execution store: %w", err)
	}
	return schema.Require(db, "asset", repository.SchemaVersion)
}
