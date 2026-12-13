package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	commonClient "github.com/addp/common/client"
	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/common/schema"
	_ "github.com/addp/orchestrator/i18n"
	"github.com/addp/orchestrator/internal/api"
	"github.com/addp/orchestrator/internal/config"
	"github.com/addp/orchestrator/internal/repository"
	"github.com/addp/orchestrator/internal/service"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// @title           ADDP Orchestrator API
// @version         1.0
// @host      localhost:8084
// @BasePath  /api/v1/orchestrator
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) != 2 || os.Args[1] != "prepare-database" {
			fmt.Fprintln(os.Stderr, "expected prepare-database")
			os.Exit(2)
		}
		db, err := bootstrap.OpenPlatformInstallation(config.PlatformDatabase(), "orchestrator")
		if err != nil {
			log.Fatal(err)
		}
		if err := service.PrepareSchema(db); err != nil {
			log.Fatal(err)
		}
		return
	}

	// 加载配置
	cfg := config.LoadConfig()
	signalContext, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	runtimeContext, stopRuntime := context.WithCancel(signalContext)
	defer stopRuntime()

	// 检查端口是否可用
	if err := commonConfig.CheckPortAvailable(cfg.ServerPort); err != nil {
		log.Fatalf("❌ 端口检查失败: %v", err)
	}
	log.Printf("✅ 端口检查通过: %s", cfg.ServerPort)

	// 连接数据库
	db, err := bootstrap.OpenPlatformRuntime(config.PlatformDatabase(), "orchestrator", &gorm.Config{})
	if err != nil {
		log.Fatalf("数据库连接失败: %v", err)
	}

	if err := schema.Require(db, "common", schema.CommonVersion); err != nil {
		log.Fatal(err)
	}
	if err := schema.Require(db, "orchestrator", repository.StartupSchemaVersion); err != nil {
		log.Fatal(err)
	}

	log.Println("✅ 数据库连接成功")

	// 初始化 Redis 客户端
	redisAddr := fmt.Sprintf("%s:%s", cfg.RedisHost, cfg.RedisPort)
	redisClient := redis.NewClient(&redis.Options{
		Addr:     redisAddr,
		Password: cfg.RedisPassword,
		DB:       0,
	})
	log.Printf("✅ Redis 客户端已初始化: %s", redisAddr)

	// 初始化 Repository
	orchRepo := repository.NewOrchestrationRepository(db)

	// 初始化 ExecutionService（使用统一执行表）
	executionService := service.NewExecutionService(db)
	serviceTokenSource, err := commonClient.NewOAuthServiceTokenSource(
		cfg.SystemServiceURL, "addp-orchestrator", cfg.ServiceClientSecret, nil,
	)
	if err != nil {
		log.Fatalf("Service Token Source 初始化失败: %v", err)
	}
	systemServiceClient := commonClient.NewSystemServiceClient(cfg.SystemServiceURL, serviceTokenSource, nil)
	taskAuthorizationClient := commonClient.NewSystemExecutionAuthorizationClient(cfg.SystemServiceURL, nil)

	// 初始化 TaskProviderResolver（每次使用前从 System 动态解析任务提供者）
	taskProviderResolver := service.NewTaskProviderResolver(systemServiceClient)

	// 初始化 Executor（通过 TaskProvider 引用任务）
	executor := service.NewExecutor(executionService, taskProviderResolver, serviceTokenSource)

	// 初始化 Scheduler（使用统一执行服务）
	var registration *commonClient.ModuleRegistrationLifecycle
	scheduler := service.NewScheduler(orchRepo, executionService, systemServiceClient)
	log.Println("✅ TaskProvider 动态解析器已初始化")

	// 设置路由（传递 taskProviderResolver、systemURL、redisClient 和 systemClient）
	lifecycleController := newRuntimeLifecycle(runtimeContext)
	router := api.SetupRouter(
		orchRepo, executionService, taskProviderResolver,
		cfg.SystemServiceURL, redisClient, systemServiceClient, taskAuthorizationClient, serviceTokenSource, lifecycleController,
	)
	addr := fmt.Sprintf(":%s", cfg.ServerPort)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("Orchestrator 监听绑定失败: %v", err)
	}

	serviceHost := commonConfig.GetServiceHost()
	serviceURL := commonConfig.BuildServiceURL(serviceHost, cfg.ServerPort)
	// ========== 模块定义、运行实例与 TaskProvider 声明发布 ==========
	if cfg.SystemServiceURL != "" {
		registration = systemServiceClient.RegisterAndHeartbeat(runtimeContext, &commonClient.ModuleRegistrationRequest{
			ModuleName: "orchestrator", ModuleURL: serviceURL, HealthCheckURL: serviceURL + "/health/ready", Metadata: map[string]interface{}{"module": "orchestrator"},
		})
		lifecycleController.AttachRegistration(registration)
		modulelifecycle.CancelRuntimeOnFatal(registration, stopRuntime)
	}
	canClaim := func() bool { return registration != nil && registration.IsRegistered() }
	scheduler.SetClaimGate(canClaim)
	if err := scheduler.Start(runtimeContext); err != nil {
		log.Fatalf("调度器启动失败: %v", err)
	}
	log.Println("✅ 调度器启动成功")
	supervisor, err := service.NewExecutionSupervisor(executionService, executor, service.DefaultExecutionSupervisorConfig())
	if err != nil {
		log.Fatalf("执行监管器配置无效: %v", err)
	}
	supervisorDone := make(chan struct{})
	go func() {
		defer close(supervisorDone)
		supervisor.Run(runtimeContext, stopRuntime, canClaim)
	}()

	// 启动服务器
	log.Printf("🚀 Orchestrator 服务启动: %s", addr)
	server := &http.Server{Handler: router, ReadHeaderTimeout: 10 * time.Second}
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("服务器启动失败: %v", err)
			stopRuntime()
		}
	}()
	<-runtimeContext.Done()
	if signalContext.Err() != nil {
		log.Println("收到停止信号，Orchestrator 正在退出")
	}
	shutdownContext, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	if err := server.Shutdown(shutdownContext); err != nil {
		_ = server.Close()
	}
	cancelShutdown()
	scheduler.Wait()
	<-supervisorDone
	<-serverDone
	if registration != nil {
		<-registration.Done()
	}
}

// Close admission immediately, including requests arriving before Server.Shutdown closes the listener.
func newRuntimeLifecycle(runtimeContext context.Context) *modulelifecycle.Controller {
	return modulelifecycle.NewBusiness("orchestrator", commonClient.ModuleRuntimeRoleBackend, func(context.Context) modulelifecycle.CheckResult {
		if runtimeContext.Err() != nil {
			return modulelifecycle.CheckResult{Name: "local_dependencies", Status: modulelifecycle.CheckNotReady, ErrorCode: "module_stopping"}
		}
		return modulelifecycle.CheckResult{Name: "local_dependencies", Status: modulelifecycle.CheckReady}
	})
}
