package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/addp/common/schema"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/addp/common/buildinfo"
	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/dbbridge"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/trino"
	"github.com/addp/common/httptrace"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/logger"
	"github.com/addp/common/processmetrics"
	"github.com/addp/system/internal/api"
	"github.com/addp/system/internal/config"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/kubernetesdiscovery"
	"github.com/addp/system/internal/migration"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
)

// @title           ADDP System API
// @version         1.0

// @host      localhost:8180
// @BasePath  /api/v1/system

// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Type "Bearer" followed by a space and an ADDP opaque access token.
func main() {
	if len(os.Args) > 1 && os.Args[1] == "prepare-database" {
		strictHistory := len(os.Args) == 4 && os.Args[2] == "system" && os.Args[3] == "--require-complete-history"
		if len(os.Args) != 3 && !strictHistory {
			fmt.Fprintln(os.Stderr, "expected prepare-database common or prepare-database system [--require-complete-history]")
			os.Exit(2)
		}
		err := prepareDatabase(os.Args[2], os.Stdout, strictHistory)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			var pending *schema.PendingMySQLTriggers
			if errors.As(err, &pending) {
				os.Exit(3)
			}
			os.Exit(1)
		}
		return
	}

	if len(os.Args) > 1 && (os.Args[1] == "provision-log-observer" || os.Args[1] == "provision-module-publisher" || os.Args[1] == "publish-module-declaration") {
		if err := runModuleDeployment(os.Args[1:], os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "unknown System command")
		os.Exit(2)
	}
	// 加载根目录统一的环境变量
	commonConfig.LoadEnv()
	commonConfig.InitLogger(nil)

	// 加载配置
	cfg := config.Load()
	if cfg.TrinoProbeCAFile != "" {
		trinoPlugin, err := trino.NewWithProbeCA(cfg.TrinoProbeCAFile)
		if err != nil {
			logger.L().Error("加载 System Trino 探测 CA 失败", "error", err)
			os.Exit(1)
		}
		engineplugin.Register(trinoPlugin)
	}

	// 检查端口是否可用
	if err := commonConfig.CheckPortAvailable(cfg.ServerAddr); err != nil {
		logger.L().Error("端口检查失败", "error", err, "addr", cfg.ServerAddr)
		os.Exit(1)
	}
	logger.L().Info("端口检查通过", "addr", cfg.ServerAddr)

	redisClient, err := bootstrap.OpenRequiredRedis(context.Background(), commonConfig.RedisConfig{
		Host: cfg.RedisHost, Port: cfg.RedisPort, Password: cfg.RedisPassword, DB: cfg.RedisDB,
	})
	if err != nil {
		logger.L().Error("system_redis_unavailable")
		os.Exit(1)
	}
	defer redisClient.Close()

	// 初始化数据库
	db, err := repository.InitDB(cfg)
	if err != nil {
		logger.L().Error("数据库初始化失败", "error", err)
		os.Exit(1)
	}
	if db.Dialector.Name() == "mysql" {
		if err := migration.CheckMySQLSystemStartup(db); err != nil {
			logger.L().Error("数据库初始化失败", "error", err)
			os.Exit(1)
		}
	} else {
		pool, err := db.DB()
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			err = migration.CheckPostgresSystemStartup(ctx, pool)
			cancel()
		}
		if err == nil {
			err = schema.Require(db, "common", schema.CommonVersion)
		}
		if err != nil {
			logger.L().Error("数据库初始化失败", "error", err)
			os.Exit(1)
		}
	}
	adminMode, err := iam.LoadPlatformAdministratorMode()
	if err == nil {
		modeContext, cancelModeCheck := context.WithTimeout(context.Background(), 10*time.Second)
		err = iam.NewRepository(db).VerifyPlatformAdministratorMode(modeContext, adminMode)
		cancelModeCheck()
	}
	if err != nil {
		logger.L().Error("平台管理员模式校验失败", "error", err)
		os.Exit(1)
	}
	serviceCredentialProvisioner, err := iam.NewServiceCredentialProvisioner(iam.NewRepository(db), nil)
	if err != nil {
		logger.L().Error("初始化 Service Principal Credential Provisioner 失败", "error", err)
		os.Exit(1)
	}
	credentialContext, cancelCredentials := context.WithTimeout(context.Background(), 30*time.Second)
	if err := serviceCredentialProvisioner.Apply(credentialContext, cfg.ServiceClientSecrets); err != nil {
		cancelCredentials()
		logger.L().Error("同步内置 Service Principal Credential 失败", "error", err)
		os.Exit(1)
	}
	cancelCredentials()

	// 注释：MigrateExistingEnginesDisplayName 已删除（display_name 字段已移除）

	// 设置 Gin 模式
	if cfg.Env == "production" {
		gin.SetMode(gin.ReleaseMode)
	}

	// 创建路由
	runtimeContext, stopRuntime := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopRuntime()
	moduleRegistryService := service.NewModuleRegistryService(repository.NewModuleRegistryRepository(db))
	if _, retired := os.LookupEnv("ADDP_CATALOG_DISCOVERY_BINDING"); retired {
		logger.L().Error("Replace ADDP_CATALOG_DISCOVERY_BINDING with ADDP_KUBERNETES_DISCOVERY_BINDINGS before starting System")
		os.Exit(1)
	}
	if path := os.Getenv("ADDP_KUBERNETES_DISCOVERY_BINDINGS"); path != "" {
		sources, err := kubernetesdiscovery.Open(path)
		if err != nil {
			logger.L().Error("Kubernetes discovery bindings failed", "error", err)
			os.Exit(1)
		}
		moduleRegistryService.StartKubernetesDiscovery(runtimeContext, sources)
	}
	router := api.SetupRouter(db, cfg, redisClient, moduleRegistryService)

	// 创建 HTTP 服务器
	srv := &http.Server{
		Addr:    cfg.ServerAddr,
		Handler: router,
	}

	executionMaintenanceDone := make(chan struct{})
	go func() {
		defer close(executionMaintenanceDone)
		service.RunExecutionEventMaintenance(runtimeContext, db, logger.L())
	}()

	// 在 goroutine 中启动服务器
	go func() {
		logger.L().Info("系统服务启动", "addr", cfg.ServerAddr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.L().Error("服务器启动失败", "error", err)
			os.Exit(1)
		}
	}()

	// System 直接使用本地注册服务，退出前等待注销完成。
	serviceURL := commonConfig.BuildServiceURL(commonConfig.GetServiceHost(), cfg.ServerAddr)
	registrationDone, registrationErr := startSystemRegistration(runtimeContext, moduleRegistryService,
		newSystemRegistrationRequest(serviceURL, buildinfo.ProcessInstanceID()))
	if registrationErr != nil {
		logger.L().Error("System 模块注册失败", "error", registrationErr)
	}
	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		moduleRegistryService.StartCleanupTask(runtimeContext)
	}()

	cleanupCoordinator := service.NewCleanupOrchestratorService(db, moduleRegistryService)
	engineService := service.NewEngineService(repository.NewEngineRepository(db), cfg.EncryptionKey, redisClient).WithCleanupOrchestrator(cleanupCoordinator)
	cleanupCoordinatorDone := make(chan struct{})
	go func() { defer close(cleanupCoordinatorDone); cleanupCoordinator.Run(runtimeContext) }()
	deletionSupervisorDone := make(chan struct{})
	go func() {
		defer close(deletionSupervisorDone)
		engineService.RunDeletionSupervisor(runtimeContext)
	}()

	// 启动健康检查（在后台 goroutine 中持续更新最近连接状态）
	go func() {
		// 创建并运行健康检查器
		healthChecker := service.NewHealthChecker(engineService)
		healthChecker.Run(runtimeContext, service.DefaultHealthCheckInterval)
	}()

	<-runtimeContext.Done()
	logger.L().Info("正在关闭 System 服务器...")
	if registrationDone != nil {
		<-registrationDone
	}
	<-cleanupDone
	<-executionMaintenanceDone
	<-cleanupCoordinatorDone
	<-deletionSupervisorDone

	// 关闭 HTTP 服务器，设置 5 秒超时
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		logger.L().Error("服务器强制关闭", "error", err)
	}

	// 先结束 HTTP 在途请求，再关闭它们使用的数据库连接池。
	dbbridge.CloseAllPools()
	logger.L().Info("已关闭所有数据库连接池")
	logger.L().Info("System 服务器已关闭")
}

func startSystemRegistration(ctx context.Context, registry *service.ModuleRegistryService, request *models.ModuleRegistrationRequest) (<-chan struct{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stopTrace := httptrace.StartOptional(request.ModuleName, request.Role)
	request.ProcessMetrics = nil
	source := processmetrics.StartOptional(processmetrics.Identity{ModuleName: request.ModuleName, Role: request.Role, InstanceID: request.InstanceID, StartedAt: request.ProcessStartedAt})
	if source != nil {
		request.ProcessMetrics = source.Declaration()
	}
	registrationErr := registry.Register(request)
	if registrationErr != nil && !errors.Is(registrationErr, service.ErrModuleDeclarationNotPublished) {
		stopTrace()
		if source != nil {
			_ = source.Close()
		}
		return nil, registrationErr
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer stopTrace()
		if source != nil {
			defer source.Close()
		}
		delay := time.Second
		for errors.Is(registrationErr, service.ErrModuleDeclarationNotPublished) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			registrationErr = registry.Register(request)
			delay = min(2*delay, 10*time.Second)
		}
		if registrationErr != nil {
			logger.L().Error("System 自登记失败", "error", registrationErr)
			return
		}
		logger.L().Info("System 模块注册成功", "url", request.ModuleURL)
		defer func() {
			if err := registry.Deregister(request.ModuleName, request.InstanceID); err != nil {
				logger.L().Error("System 模块注销失败", "error", err)
			}
		}()
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := registry.SendHeartbeat(request.ModuleName, request.InstanceID); err != nil {
					logger.L().Error("System 心跳失败", "error", err)
				}
			}
		}
	}()
	return done, nil
}

func newSystemRegistrationRequest(serviceURL, instanceID string) *models.ModuleRegistrationRequest {
	hostNodeName, runtimeHostname := commonConfig.RuntimeNodeIdentity()
	return &models.ModuleRegistrationRequest{
		HostNodeName: hostNodeName, RuntimeHostname: runtimeHostname,
		NodeID: commonConfig.RuntimeHostNodeID(), RegistrationClientID: "addp-system",
		HostNodeIPs:      commonConfig.RuntimeHostNodeIPs(),
		ModuleName:       "system",
		InstanceID:       instanceID,
		Role:             models.ModuleRuntimeRoleBackend,
		ModuleURL:        serviceURL,
		HealthCheckURL:   serviceURL + "/health/ready",
		ProcessStartedAt: buildinfo.ProcessStartedAt(),
		Metadata: map[string]interface{}{
			"module": "system",
		},
	}
}
