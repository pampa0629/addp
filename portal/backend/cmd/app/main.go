package app

import (
	"context"
	"fmt"
	"log"
	"net"

	commonClient "github.com/addp/common/client"
	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/portal/internal/api"
	"github.com/addp/portal/internal/config"
	"github.com/redis/go-redis/v9"
)

// Run serves the module until cancellation or startup failure.
func Run(parent context.Context) error {
	runtimeContext, stopRuntime := context.WithCancel(parent)
	defer stopRuntime()
	cfg := config.LoadConfig()
	tokenSource, err := commonClient.NewOAuthServiceTokenSource(
		cfg.SystemURL, "addp-portal", cfg.ServiceClientSecret, nil,
	)
	if err != nil {
		return fmt.Errorf("Portal Service Token Source 初始化失败: %w", err)
	}
	assetClient := commonClient.NewAssetClient(cfg.AssetURL)
	systemClient := commonClient.NewSystemServiceClient(cfg.SystemURL, tokenSource, nil)

	var redisClient *redis.Client
	if cfg.RedisHost != "" {
		redisClient = redis.NewClient(&redis.Options{
			Addr:     fmt.Sprintf("%s:%s", cfg.RedisHost, cfg.RedisPort),
			Password: cfg.RedisPassword,
			DB:       cfg.RedisDB,
		})
	}

	lifecycleController := modulelifecycle.NewBusiness("portal", commonClient.ModuleRuntimeRoleBackend)
	router := api.SetupRouter(cfg, redisClient, assetClient, lifecycleController)

	addr := ":" + cfg.Port
	log.Printf("Portal BFF service starting on %s", addr)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("Failed to bind Portal listener: %w", err)
	}

	shutdownHTTP := modulelifecycle.StartHTTP(listener, router, stopRuntime)

	serviceURL := commonConfig.BuildServiceURL(commonConfig.GetServiceHost(), cfg.Port)
	registration := systemClient.RegisterAndHeartbeatWithMetadata(runtimeContext, "portal", serviceURL, nil)
	lifecycleController.AttachRegistration(registration)
	modulelifecycle.CancelRuntimeOnFatal(registration, stopRuntime)
	<-runtimeContext.Done()
	shutdownErr := shutdownHTTP()
	<-registration.Done()
	return shutdownErr
}
