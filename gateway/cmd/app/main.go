package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	commonClient "github.com/addp/common/client"
	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/logger"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/gateway/internal/config"
	"github.com/addp/gateway/internal/metricscontrol"
	"github.com/addp/gateway/internal/router"
)

// Run serves the module until the process owner cancels parent or startup fails.
func Run(parent context.Context) error {
	// 加载配置
	cfg := config.Load()

	// 检查端口是否可用
	if err := commonConfig.CheckPortAvailable(cfg.Port); err != nil {
		logger.L().Error("端口检查失败", "error", err, "port", cfg.Port)
		return err
	}
	logger.L().Info("端口检查通过", "port", cfg.Port)

	redisClient, err := bootstrap.OpenRequiredRedis(context.Background(), commonConfig.RedisConfig{
		Host: cfg.RedisHost, Port: cfg.RedisPort, Password: cfg.RedisPassword, DB: cfg.RedisDB,
	})
	if err != nil {
		logger.L().Error("gateway_redis_unavailable")
		return err
	}
	defer redisClient.Close()

	runtimeContext, cancel := context.WithCancel(parent)
	defer cancel()
	listener, err := net.Listen("tcp", cfg.Port)
	if err != nil {
		logger.L().Error("Gateway 监听失败", "error", err)
		return err
	}
	publishedListener, err := net.Listen("tcp", cfg.PublishedListen)
	if err != nil {
		listener.Close()
		logger.L().Error("Gateway 服务调用入口监听失败", "error", err)
		return err
	}

	r, publishedRouter, systemClient := router.SetupRouter(cfg, redisClient)
	server := &http.Server{Handler: r}
	publishedServer := &http.Server{Handler: publishedRouter}
	serverDone := make(chan error, 2)
	go func() { serverDone <- publishedServer.Serve(publishedListener) }()
	go func() { serverDone <- server.Serve(listener) }()
	control, controlErr := metricscontrol.Start(cfg, r)
	if controlErr != nil {
		logger.L().Error("gateway_metrics_control_unavailable")
	} else if control != nil {
		logger.L().Info("gateway_metrics_control_started")
	}

	serviceURL := commonConfig.BuildServiceURL(commonConfig.GetServiceHost(), cfg.Port)
	registration := systemClient.RegisterAndHeartbeat(runtimeContext, &commonClient.ModuleRegistrationRequest{
		ModuleName: "gateway", Role: commonClient.ModuleRuntimeRoleIngress,
		ModuleURL: serviceURL, HealthCheckURL: serviceURL + "/health/ready",
	})
	modulelifecycle.CancelRuntimeOnFatal(registration, cancel)
	logger.L().Info("Gateway 服务启动", "addr", cfg.Port)
	var serveErr error
	select {
	case <-runtimeContext.Done():
	case err := <-serverDone:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr = err
		}
		cancel()
	}
	shutdownContext, stopShutdown := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopShutdown()
	if control != nil {
		if err := control.Shutdown(shutdownContext); err != nil {
			logger.L().Error("gateway_metrics_control_shutdown_failed")
		}
	}
	if err := server.Shutdown(shutdownContext); err != nil {
		logger.L().Error("Gateway 服务关闭失败", "error", err)
	}
	if err := publishedServer.Shutdown(shutdownContext); err != nil {
		logger.L().Error("Gateway 服务调用入口关闭失败", "error", err)
	}
	<-registration.Done()
	return serveErr
}
