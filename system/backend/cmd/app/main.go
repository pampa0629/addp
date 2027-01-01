package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/addp/common/buildinfo"
	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/dbbridge"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/starrocks"
	"github.com/addp/common/engine/plugins/trino"
	"github.com/addp/common/httptrace"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/logger"
	"github.com/addp/common/processmetrics"
	"github.com/addp/common/schema"
	"github.com/addp/system/internal/api"
	"github.com/addp/system/internal/config"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/kubernetesdiscovery"
	"github.com/addp/system/internal/migration"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"github.com/addp/system/internal/service"
	"gorm.io/gorm"
)

// Run serves the module until the process owner cancels parent or startup fails.
func Run(parent context.Context, listening func()) error {
	// 加载配置
	cfg := config.Load()
	if err := starrocks.ValidateDeploymentTLS(); err != nil {
		return err
	}
	if cfg.TrinoProbeCAFile != "" {
		trinoPlugin, err := trino.NewWithProbeCA(cfg.TrinoProbeCAFile)
		if err != nil {
			logger.L().Error("加载 System Trino 探测 CA 失败", "error", err)
			return err
		}
		engineplugin.Register(trinoPlugin)
	}

	// 检查端口是否可用
	if err := commonConfig.CheckPortAvailable(cfg.ServerAddr); err != nil {
		logger.L().Error("端口检查失败", "error", err, "addr", cfg.ServerAddr)
		return err
	}
	logger.L().Info("端口检查通过", "addr", cfg.ServerAddr)

	redisClient, err := bootstrap.OpenRequiredRedis(context.Background(), commonConfig.RedisConfig{
		Host: cfg.RedisHost, Port: cfg.RedisPort, Password: cfg.RedisPassword, DB: cfg.RedisDB,
	})
	if err != nil {
		logger.L().Error("system_redis_unavailable")
		return err
	}
	defer redisClient.Close()

	// 初始化数据库
	db, err := repository.InitDB(cfg)
	if err != nil {
		logger.L().Error("数据库初始化失败", "error", err)
		return err
	}
	if err := checkDatabaseVersion(db); err != nil {
		logger.L().Error("数据库初始化失败", "error", err)
		return err
	}
	adminMode, err := iam.LoadPlatformAdministratorMode()
	if err == nil {
		modeContext, cancelModeCheck := context.WithTimeout(context.Background(), 10*time.Second)
		err = iam.NewRepository(db).VerifyPlatformAdministratorMode(modeContext, adminMode)
		cancelModeCheck()
	}
	if err != nil {
		logger.L().Error("平台管理员模式校验失败", "error", err)
		return err
	}
	serviceCredentialProvisioner, err := iam.NewServiceCredentialProvisioner(iam.NewRepository(db), nil)
	if err != nil {
		logger.L().Error("初始化 Service Principal Credential Provisioner 失败", "error", err)
		return err
	}
	credentialContext, cancelCredentials := context.WithTimeout(context.Background(), 30*time.Second)
	if err := serviceCredentialProvisioner.Apply(credentialContext, cfg.ServiceClientSecrets); err != nil {
		cancelCredentials()
		logger.L().Error("同步内置 Service Principal Credential 失败", "error", err)
		return err
	}
	cancelCredentials()

	// 注释：MigrateExistingEnginesDisplayName 已删除（display_name 字段已移除）

	// 创建路由
	runtimeContext, stopRuntime := context.WithCancel(parent)
	defer stopRuntime()
	moduleRegistryService := service.NewModuleRegistryService(repository.NewModuleRegistryRepository(db))
	if _, retired := os.LookupEnv("ADDP_CATALOG_DISCOVERY_BINDING"); retired {
		return errors.New("Replace ADDP_CATALOG_DISCOVERY_BINDING with ADDP_KUBERNETES_DISCOVERY_BINDINGS before starting System")
	}
	if path := os.Getenv("ADDP_KUBERNETES_DISCOVERY_BINDINGS"); path != "" {
		sources, err := kubernetesdiscovery.Open(path)
		if err != nil {
			logger.L().Error("Kubernetes discovery bindings failed", "error", err)
			return err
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

	listener, err := net.Listen("tcp", cfg.ServerAddr)
	if err != nil {
		return err
	}
	serverDone := make(chan error, 1)
	go func() {
		logger.L().Info("系统服务启动", "addr", cfg.ServerAddr)
		serverDone <- srv.Serve(listener)
		stopRuntime()
	}()
	if listening != nil {
		listening()
	}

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
	if err := <-serverDone; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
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

// CheckDatabase checks startup compatibility using only the runtime account.
func CheckDatabase() error {
	db, err := repository.InitDB(config.Load())
	if err != nil {
		return err
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	return checkDatabaseVersion(db)
}

func checkDatabaseVersion(db *gorm.DB) error {
	if db.Dialector.Name() == "mysql" {
		return migration.CheckMySQLSystemStartup(db)
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := migration.CheckPostgresSystemStartup(ctx, pool); err != nil {
		return err
	}
	return schema.Require(db, "common", schema.CommonVersion)
}
