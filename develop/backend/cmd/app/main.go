package app

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"net"
	"os"
	"time"

	commonClient "github.com/addp/common/client"
	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/events"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/exportartifact"
	"github.com/addp/common/infra/objectstore"
	objectbootstrap "github.com/addp/common/infra/objectstore/bootstrap"
	"github.com/addp/common/modulelifecycle"
	commonRuntimeHealth "github.com/addp/common/runtimehealth"
	"github.com/addp/develop/backend/internal/api"
	"github.com/addp/develop/backend/internal/config"
	developprotection "github.com/addp/develop/backend/internal/protection"
	"github.com/addp/develop/backend/internal/repository"
	"github.com/addp/develop/backend/internal/service"
	"github.com/addp/develop/backend/internal/trino"
	"github.com/addp/develop/backend/internal/worker"
	"github.com/google/uuid"
)

// Run serves the module until cancellation or startup failure.
func Run(parent context.Context) error {
	runtimeContext, stopRuntime := context.WithCancel(parent)
	defer stopRuntime()
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// 检查端口是否可用
	if err := commonConfig.CheckPortAvailable(cfg.ServerAddr); err != nil {
		return fmt.Errorf("❌ 端口检查失败: %w", err)
	}

	log.Printf("🚀 Starting Develop Service on %s", cfg.ServerAddr)
	log.Printf("📦 Environment: %s", cfg.Env)
	log.Printf("🔗 System Service: %s", cfg.SystemServiceURL)

	// 初始化数据库
	db, err := repository.InitDatabase(cfg)
	if err != nil {
		return fmt.Errorf("❌ Failed to initialize database: %w", err)
	}
	log.Printf("✅ Database initialized successfully")

	// ========== Repository 层 ==========
	devTaskRepo := repository.NewDevTaskRepository(db)
	executionPolicyRepo := repository.NewExecutionPolicyRepository(db)
	executionPolicyService := service.NewExecutionPolicyService(executionPolicyRepo)
	taskExecutionRepo := commonExecution.NewTaskExecutionRepository(db) // 统一执行记录仓库
	log.Printf("✅ Repository 层初始化完成（使用统一执行表）")

	// ========== 创建 System Service Client ==========
	serviceTokenSource, err := commonClient.NewOAuthServiceTokenSource(
		cfg.SystemServiceURL, "addp-develop", cfg.ServiceClientSecret, nil,
	)
	if err != nil {
		return fmt.Errorf("Service Token Source 初始化失败: %w", err)
	}
	systemServiceClient := commonClient.NewSystemServiceClient(cfg.SystemServiceURL, serviceTokenSource, nil)
	securityClient := commonClient.NewSecurityClient(cfg.SecurityServiceURL, serviceTokenSource, nil)
	protectionStore, err := projectionstore.Open(db, cfg.DBSchema, "develop", nil)
	if err != nil {
		return fmt.Errorf("Develop 保护投影存储初始化失败: %w", err)
	}
	protectionGate := developprotection.NewGate(protectionStore)
	executionAuthorizationClient := commonClient.NewSystemExecutionAuthorizationClient(cfg.SystemServiceURL, nil)
	notebookSessionAuthorizationIssuer := commonClient.NewSystemNotebookSessionAuthorizationClient(cfg.SystemServiceURL, nil)
	notebookSessionControlPlane, err := service.NewNotebookSessionControlPlane(
		notebookSessionAuthorizationIssuer, systemServiceClient,
	)
	if err != nil {
		return fmt.Errorf("Notebook Catalog Control Plane 初始化失败: %w", err)
	}

	// ========== Service 层 ==========
	// 1. 工作流引擎服务（从 System 动态获取引擎配置）
	workflowEngine := service.NewWorkflowEngineService(systemServiceClient)
	workflowEngine.SetProtectionGate(protectionGate)
	profileClient, err := commonClient.NewInferenceClient(cfg.SystemServiceURL, serviceTokenSource, nil)
	if err != nil {
		return err
	}
	log.Printf("✅ WorkflowEngineService 初始化完成")

	// 2. SQL引擎服务
	sqlEngine := service.NewSQLEngineService(cfg, systemServiceClient, executionAuthorizationClient, executionPolicyService)
	sqlEngine.SetProtectionGate(protectionGate)
	log.Printf("✅ SQLEngineService 初始化完成")

	// 3. Jupyter引擎服务
	jupyterService := service.NewJupyterService(systemServiceClient, serviceTokenSource)
	log.Printf("✅ JupyterService 初始化完成")

	// 3.6 NotebookExecutionService（Notebook 完整执行服务）
	areaCtx, cancelArea := context.WithTimeout(context.Background(), 30*time.Second)
	notebookStore, err := objectbootstrap.OpenObjectArea(areaCtx, objectstore.Develop)
	if err != nil {
		return fmt.Errorf("Notebook object binding: %w", err)
	}
	notebookExecutionService, err := service.NewNotebookExecutionService(jupyterService, notebookStore)
	if err != nil {
		return fmt.Errorf("NotebookExecutionService 初始化失败: %w", err)
	}
	log.Printf("✅ NotebookExecutionService 初始化完成")

	// 4. DevTask业务逻辑服务
	devTaskService := service.NewDevTaskService(devTaskRepo, systemServiceClient)
	devTaskService.SetQueryProtection(sqlEngine)
	catalogResourceService := service.NewCatalogResourceService(repository.NewCatalogResourceRepository(db))
	catalogResourceHandler := api.NewCatalogResourceHandler(catalogResourceService)
	log.Printf("✅ DevTaskService 初始化完成")

	// 6. 联邦查询 Runtime 编排服务
	metaClient := commonClient.NewMetaClient(cfg.MetaServiceURL, serviceTokenSource)
	workflowEngine.SetMetaClient(metaClient)
	federatedQueryService := service.NewFederatedQueryService(systemServiceClient, metaClient)
	federatedQueryService.SetProtectionGate(protectionGate)
	trinoCallbacks := &trino.Callbacks{}
	trinoDirectory := os.Getenv("DEVELOP_TRINO_CALLBACK_TLS_DIR")
	if os.Getenv("DEVELOP_TRINO_CALLBACK_LISTEN") != "" {
		federatedQueryService.SetTrinoCoordinator(trinoCallbacks, trinoDirectory)
	}
	log.Printf("✅ FederatedQueryService 初始化完成")

	// 7. 算子发现与工作流校验服务（动态发现工作流引擎）
	operatorDiscovery := service.NewOperatorDiscoveryService(systemServiceClient)
	devTaskService.SetOperatorDiscovery(operatorDiscovery)
	log.Printf("✅ OperatorDiscoveryService 初始化完成")

	// 8. DevExecutor 统一执行器（执行前复用正式工作流校验）
	devExecutor := service.NewDevExecutor(devTaskRepo, taskExecutionRepo, workflowEngine, operatorDiscovery, metaClient, sqlEngine, federatedQueryService, notebookExecutionService)
	log.Printf("✅ DevExecutor 初始化完成（使用统一执行表）")
	executionQueue := repository.NewExecutionRepository(db)
	workflowEngine.SetSemanticExecutions(executionQueue, profileClient)
	hostname, _ := os.Hostname()
	executionSupervisorInstanceID := fmt.Sprintf("%s-%d-%s", hostname, os.Getpid(), uuid.NewString())
	executionService, err := service.NewExecutionService(devExecutor, executionQueue, repository.NewFileExecutionRepository(db), executionSupervisorInstanceID)
	if err != nil {
		return fmt.Errorf("Execution Service 初始化失败: %w", err)
	}
	toolApprovalService := service.NewToolApprovalService(db, devExecutor)
	transferClient := commonClient.NewTransferClient(cfg.TransferServiceURL, serviceTokenSource)
	area, err := objectbootstrap.OpenContentArea(areaCtx, objectstore.Manager)
	cancelArea()
	if err != nil {
		return fmt.Errorf("bind Develop export area: %w", err)
	}
	managerContent := area
	exportStore := exportartifact.NewGormStore(db, "develop.export_sessions")
	exportService := exportartifact.NewService(transferClient, exportStore, managerContent, "manager", "develop", "/api/v1/develop/exports")
	queryExportService := service.NewQueryExportService(devExecutor, exportService)

	cleanupService := service.NewCleanupService(db, systemServiceClient)
	cleanupService.SetExportArtifacts(exportStore, managerContent, "manager", exportartifact.CleanupOptions{})
	if err := cleanupService.Start(context.Background()); err != nil {
		log.Printf("Develop 资源回收服务启动失败: %v", err)
	}
	defer cleanupService.Stop()

	// ========== Handler 层 ==========
	devTaskHandler := api.NewDevTaskHandler(devTaskService, operatorDiscovery)
	executionHandler := api.NewExecutionHandler(devExecutor, toolApprovalService, queryExportService)
	toolApprovalHandler := api.NewToolApprovalHandler(toolApprovalService)
	operatorHandler := api.NewOperatorHandler(operatorDiscovery)
	engineHandler := api.NewEngineHandler(systemServiceClient, federatedQueryService)
	queryHandler := api.NewQueryHandler(sqlEngine, federatedQueryService)
	notebookHandler := api.NewNotebookHandler(jupyterService, notebookExecutionService, devTaskService, notebookSessionControlPlane, cfg.DevelopServiceURL, cfg.CopilotServiceURL)
	notebookHandler.SetProtectionGate(protectionGate)

	log.Printf("✅ Handler 层初始化完成")

	// ========== 设置路由 ==========
	executionPolicyHandler := api.NewExecutionPolicyHandler(executionPolicyService)
	lifecycleController := modulelifecycle.NewBusiness("develop", commonClient.ModuleRuntimeRoleBackend)
	router := api.SetupRouter(cfg, db, devTaskHandler, executionHandler, toolApprovalHandler, operatorHandler, engineHandler, queryHandler, notebookHandler, devTaskService, catalogResourceHandler, systemServiceClient, lifecycleController, executionPolicyHandler)
	log.Printf("✅ 路由设置完成")
	addr := cfg.ServerAddr
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("Develop 监听绑定失败: %w", err)
	}
	defer listener.Close()

	serviceHost := commonConfig.GetServiceHost()
	serviceURL := commonConfig.BuildServiceURL(serviceHost, cfg.ServerAddr)
	go func() {
		if err := trinoCallbacks.Serve(runtimeContext, os.Getenv("DEVELOP_TRINO_CALLBACK_LISTEN"), trinoDirectory); err != nil {
			log.Printf("Trino callback listener unavailable: %v", err)
			stopRuntime()
		}
	}()

	executionSupervisor, err := worker.NewExecutionSupervisor(
		executionQueue,
		executionService,
		worker.ExecutionSupervisorConfig{
			InstanceID:         executionSupervisorInstanceID,
			ResolveConcurrency: executionPolicyService.ResolveConcurrency,
			LeaseDuration:      cfg.ExecutionLeaseDuration,
			HeartbeatInterval:  cfg.ExecutionHeartbeatInterval, ClaimInterval: cfg.ExecutionClaimInterval,
		},
		nil,
	)
	if err != nil {
		return fmt.Errorf("Execution Supervisor 配置无效: %w", err)
	}
	var executionReporters []*commonRuntimeHealth.Reporter
	for _, taskType := range []string{"query", "workflow", "script"} {
		reporter, err := commonRuntimeHealth.NewReporter(commonRuntimeHealth.NewRepository(db), commonRuntimeHealth.ReporterConfig{
			InstanceID: executionSupervisorInstanceID + "-" + taskType, Module: commonExecution.ModuleDevelop,
			Role: commonRuntimeHealth.RoleExecutionSupervisor, RuntimeName: taskType,
			CurrentCapacity: func() int { return executionSupervisor.Capacity(taskType) },
			ActiveCount:     func() int { return executionSupervisor.ActiveCount(taskType) },
			Interval:        commonRuntimeHealth.DefaultInterval, TTL: commonRuntimeHealth.DefaultTTL, Logger: slog.Default(),
		})
		if err != nil {
			return fmt.Errorf("Execution Supervisor 心跳配置无效: %w", err)
		}
		executionReporters = append(executionReporters, reporter)
	}
	devExecutor.SetExecutionNotifier(executionSupervisor.Notify)
	executionPolicyService.SetOnChange(executionSupervisor.Notify)
	projectionstore.NewRunner(
		protectionStore, securityClient, systemServiceClient, 30*time.Second,
		developprotection.NewExecutionBarrier(db, protectionGate, notebookHandler),
	).Start(runtimeContext)
	var registration *commonClient.ModuleRegistrationLifecycle

	// ========== 模块定义、运行实例与 TaskProvider 声明发布 ==========
	if cfg.SystemServiceURL != "" {
		registration = systemServiceClient.RegisterAndHeartbeat(runtimeContext, &commonClient.ModuleRegistrationRequest{
			ModuleName: "develop", ModuleURL: serviceURL, HealthCheckURL: serviceURL + "/health/ready",
			Metadata: map[string]interface{}{"capabilities": map[string]interface{}{"cleanup_executor": map[string]interface{}{"enabled": true, "causes": []string{events.CleanupCauseEngineDeleting, events.CleanupCauseTenantDeleted}}}},
		})
		lifecycleController.AttachRegistration(registration)
		modulelifecycle.CancelRuntimeOnFatal(registration, stopRuntime)
	}
	canClaim := func() bool { return registration != nil && registration.IsRegistered() }
	admissionWatcherDone := make(chan struct{})
	go func() {
		defer close(admissionWatcherDone)
		events.WatchDevelopFileAdmissions(runtimeContext, fmt.Sprintf("%s:%s", cfg.RedisHost, cfg.RedisPort), cfg.AdmissionRedisPassword, func(hint events.DevelopFileAdmissionHint) {
			if !canClaim() {
				return
			}
			ready, err := executionService.RefreshPrivateFileAdmissions(runtimeContext, &hint)
			if err != nil && runtimeContext.Err() == nil {
				slog.Warn("refresh approved Develop file execution failed", "execution_id", hint.ExecutionID, "error", err)
			}
			if ready {
				executionSupervisor.NotifyClaim()
			}
		})
	}()
	executionSupervisorDone := make(chan struct{})
	for _, reporter := range executionReporters {
		go reporter.Run(runtimeContext)
	}
	go func() {
		defer close(executionSupervisorDone)
		executionSupervisor.Run(runtimeContext, canClaim)
	}()

	// 启动服务器（非阻塞）
	log.Printf("🎉 Develop Service is running on %s", addr)
	log.Printf("📋 就绪检查: http://localhost%s/health/ready", addr)

	shutdownHTTP := modulelifecycle.StartHTTP(listener, router, stopRuntime)

	// 等待终止信号
	<-runtimeContext.Done()
	shutdownErr := shutdownHTTP()
	log.Println("🛑 Shutting down Develop Service...")
	if registration != nil {
		<-registration.Done()
	}
	<-executionSupervisorDone
	<-admissionWatcherDone
	sessionShutdownContext, cancelSessionShutdown := context.WithTimeout(context.Background(), 20*time.Second)
	notebookHandler.ShutdownSessions(sessionShutdownContext)
	cancelSessionShutdown()

	return shutdownErr
}
