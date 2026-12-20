package main

import (
	"context"
	"fmt"
	"github.com/addp/common/buildinfo"
	"github.com/addp/transfer/internal/models"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dataprotection/projectionstore"
	_ "github.com/addp/common/engine/plugins/builtin/general"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/logger"
	"github.com/addp/common/modulelifecycle"
	commonRuntimeHealth "github.com/addp/common/runtimehealth"
	"github.com/addp/transfer/internal/config"
	"github.com/addp/transfer/internal/continuous"
	"github.com/addp/transfer/internal/deadletter"
	"github.com/addp/transfer/internal/planner"
	transferprotection "github.com/addp/transfer/internal/protection"
	"github.com/addp/transfer/internal/repository"
	"github.com/addp/transfer/internal/service"
	"github.com/google/uuid"
)

func main() {

	cfg := config.Load()
	logger.Init(logger.Options{Level: envOr("LOG_LEVEL", "info"), AddSource: true, RedirectStdLog: true})
	db, err := repository.OpenDatabase(cfg.PlatformDatabase())
	if err != nil {
		log.Fatalf("continuous worker 连接 Infra PostgreSQL 失败: %v", err)
	}

	continuousPolicyService := service.NewContinuousPolicyService(repository.NewContinuousPolicyRepository(db))
	if err := continuousPolicyService.Apply(context.Background(), cfg); err != nil {
		log.Fatalf("continuous worker 加载持续同步策略失败: %v", err)
	}
	if err := cfg.ValidateContinuousRuntime(); err != nil {
		log.Fatalf("continuous worker 配置无效: %v", err)
	}
	if cfg.SystemServiceURL == "" {
		log.Fatal("continuous worker 需要 SYSTEM_URL 解析业务 Kafka/PostgreSQL Engine")
	}
	owner := cfg.ContinuousWorkerInstanceID
	if owner == "" {
		hostname, _ := os.Hostname()
		owner = fmt.Sprintf("%s-%d-%s", hostname, os.Getpid(), uuid.NewString())
	}
	leaseRepo := repository.NewRuntimeLeaseRepository(db, repository.ContinuousRecoveryPolicy{
		InitialBackoff: cfg.ContinuousRecoveryInitialBackoff, MaxBackoff: cfg.ContinuousRecoveryMaxBackoff,
		MaxFailures: cfg.ContinuousRecoveryMaxFailures, CircuitOpenTime: cfg.ContinuousRecoveryCircuitOpenTime,
		StabilityWindow: cfg.ContinuousRecoveryStabilityWindow,
	})
	infraKafkaConnection, err := cfg.InfraKafkaTransferConnectionInfo()
	if err != nil {
		log.Fatalf("continuous worker Infra Kafka 配置无效: %v", err)
	}
	deadLetterWriter, err := deadletter.NewKafkaPayloadWriter(deadletter.KafkaWriterConfig{
		ConnectionInfo:    infraKafkaConnection,
		RetentionMillis:   int64(cfg.DeadLetterTopicRetention / time.Millisecond),
		RetentionBytes:    cfg.DeadLetterTopicRetentionBytes,
		ReplicationFactor: int16(cfg.DeadLetterTopicReplicationFactor),
	})
	if err != nil {
		log.Fatalf("continuous worker DLQ Kafka writer 配置无效: %v", err)
	}
	defer deadLetterWriter.Close()
	deadLetterRepo := repository.NewDeadLetterRepository(db)
	deadLetterRecorder, err := deadletter.NewRecorder(deadLetterWriter, deadLetterRepo)
	if err != nil {
		log.Fatalf("continuous worker DLQ recorder 配置无效: %v", err)
	}
	deadLetterProbe, err := deadletter.NewKafkaPayloadAvailabilityProbe(deadletter.KafkaPayloadProbeConfig{
		ConnectionInfo: infraKafkaConnection,
		FetchMaxBytes:  cfg.DeadLetterReconcileFetchMaxBytes,
	})
	if err != nil {
		log.Fatalf("continuous worker DLQ availability probe 配置无效: %v", err)
	}
	deadLetterReconciler, err := deadletter.NewPayloadAvailabilityReconciler(
		deadLetterRepo,
		deadLetterProbe,
		deadletter.PayloadAvailabilityReconcilerConfig{
			Interval: cfg.DeadLetterReconcileInterval, BatchSize: cfg.DeadLetterReconcileBatchSize,
			Timeout: cfg.DeadLetterReconcileTimeout,
		},
		logger.With("component", "dead_letter_availability_reconciler"),
	)
	if err != nil {
		log.Fatalf("continuous worker DLQ availability reconciler 配置无效: %v", err)
	}
	if cfg.MetaServiceURL == "" || cfg.ServiceClientSecret == "" {
		log.Fatal("continuous worker 需要 META_URL 和 TRANSFER_SERVICE_CLIENT_SECRET 提交目标元数据扫描")
	}
	tokenSource, err := commonClient.NewOAuthServiceTokenSource(cfg.SystemServiceURL, "addp-transfer", cfg.ServiceClientSecret, nil)
	if err != nil {
		log.Fatalf("continuous worker Service Token Source 初始化失败: %v", err)
	}
	cdcTargetTokens, err := commonClient.NewOAuthServiceTokenSource(cfg.SystemServiceURL, "addp-transfer-continuous-worker", os.Getenv("TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET"), nil)
	if err != nil {
		log.Fatalf("continuous worker 需要有效的 TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET: %v", err)
	}
	cdcTargetClient := commonClient.NewSystemServiceClient(cfg.SystemServiceURL, cdcTargetTokens, nil)
	metaClient := commonClient.NewMetaClient(cfg.MetaServiceURL, tokenSource)
	systemClient := commonClient.NewSystemClient(cfg.SystemServiceURL, tokenSource)
	systemRuntimeClient := commonClient.NewSystemServiceClient(cfg.SystemServiceURL, tokenSource, nil)
	protectionStore, err := projectionstore.Open(db, cfg.DBSchema, "transfer", nil)
	if err != nil {
		log.Fatalf("初始化 Transfer 保护投影存储失败: %v", err)
	}
	protectionGate := transferprotection.NewGate(protectionStore, transferprotection.EngineDescriptorLookup(systemRuntimeClient))
	metadataScanner := &continuous.TargetMetadataScanner{
		Store: leaseRepo, Client: metaClient, ClaimTTL: cfg.MetaScanClaimTTL,
		Logger: logger.With("component", "continuous_target_metadata_scan"),
	}
	taskRepository := repository.NewTaskRepository(db)
	lookupTarget := transferprotection.EngineDescriptorLookup(systemRuntimeClient)
	runner := &continuous.DataSessionRunner{
		ReadCDCTargetConnection: func(ctx context.Context, claim repository.RuntimeLeaseClaim) (*commonClient.CDCTargetConnection, error) {
			return cdcTargetClient.WithTenantID(claim.Task.TenantID).ReadCDCTargetConnection(ctx, claim.Task.ID,
				commonClient.CDCApplyClaim{ExecutionID: claim.Execution.ExecutionID, ClaimProof: claim.CDCClaimProof})
		},
		WithCDCTargetWrite: func(ctx context.Context, task *models.TransferTask, engineID uint, operation func(context.Context, int64) error) error {
			return taskRepository.WithCDCTargetWrite(ctx, task, engineID, func(writeCtx context.Context, approvedVersion int64) error {
				engine, err := lookupTarget(writeCtx, task.TenantID, engineID)
				if err != nil {
					return fmt.Errorf("%w: %w", continuous.ErrTargetUnverified, err)
				}
				if engine == nil || engine.ID != engineID || engine.Version != approvedVersion {
					return continuous.ErrTargetChanged
				}
				return operation(writeCtx, approvedVersion)
			})
		},
		CheckTopicRead: func(ctx context.Context, claim repository.RuntimeLeaseClaim, source planner.ContinuousSourcePlan) error {
			return systemRuntimeClient.WithTenantID(claim.Task.TenantID).CheckTransferTopicExecution(ctx, commonClient.TransferTopicReadRequest{Target: source.Path, EngineVersion: source.EngineVersion, ExecutionID: claim.Execution.ExecutionID, OwnerInstanceID: claim.Lease.OwnerInstanceID, FencingToken: claim.Lease.FencingToken})
		},
		CheckCDCSource: func(ctx context.Context, tenant, engine uint, expected commonClient.CDCSourceCheck) error {
			return systemRuntimeClient.WithTenantID(tenant).CheckCDCSource(ctx, engine, expected)
		},
		Resolver: planner.NewSystemEngineResolver(systemClient),
		States:   repository.NewSyncStateRepository(db), Progress: leaseRepo,
		Captures: repository.NewCaptureRepository(db), InfraKafkaConnection: infraKafkaConnection,
		DeadLetters: deadLetterRecorder,
		PollTimeout: cfg.ContinuousPollTimeout, MaxBytes: cfg.ContinuousFetchMaxBytes,
		DiagnosticsInterval:      cfg.ContinuousDiagnosticsInterval,
		RetentionDegradedHorizon: cfg.ContinuousRetentionDegradedHorizon,
		RetentionCriticalHorizon: cfg.ContinuousRetentionCriticalHorizon,
		CheckpointStaleAfter:     cfg.ContinuousCheckpointStaleAfter,
		MetadataScanner:          metadataScanner,
		ProtectionGate:           protectionGate,
	}
	supervisor, err := continuous.NewSupervisor(
		leaseRepo,
		runner,
		continuous.Config{
			CheckCDCWorker: func(ctx context.Context, tenant uint) (time.Time, error) {
				return cdcTargetClient.WithTenantID(tenant).CheckCDCWorker(ctx)
			},
			OwnerInstanceID:   owner,
			Capacity:          cfg.ContinuousWorkerCapacity,
			LeaseDuration:     cfg.ContinuousLeaseDuration,
			HeartbeatInterval: cfg.ContinuousHeartbeatInterval,
			ClaimInterval:     cfg.ContinuousClaimInterval,
		},
		logger.With("component", "continuous_supervisor"),
	)
	if err != nil {
		log.Fatalf("continuous worker 配置无效: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	registrationDone := systemRuntimeClient.RegisterAndHeartbeat(ctx, &commonClient.ModuleRegistrationRequest{
		ModuleName: commonExecution.ModuleTransfer, InstanceID: buildinfo.ProcessInstanceID(),
		Role: commonClient.ModuleRuntimeRoleWorker, Metadata: map[string]interface{}{
			"runtime_name": "continuous_sync",
			"capacity":     cfg.ContinuousWorkerCapacity,
		},
	})
	modulelifecycle.CancelRuntimeOnFatal(registrationDone, stop)
	supervisor.SetClaimGate(modulelifecycle.WorkerClaimGate(registrationDone.IsRegistered))
	reporter, err := commonRuntimeHealth.NewReporter(commonRuntimeHealth.NewRepository(db), commonRuntimeHealth.ReporterConfig{
		InstanceID: owner, Module: commonExecution.ModuleTransfer, Role: commonRuntimeHealth.RoleContinuousWorker,
		RuntimeName: "continuous_sync", Capacity: cfg.ContinuousWorkerCapacity,
		Interval: commonRuntimeHealth.DefaultInterval, TTL: commonRuntimeHealth.DefaultTTL,
		ActiveCount: supervisor.ActiveCount, Logger: logger.With("component", "runtime_health"),
	})
	if err != nil {
		log.Fatalf("Transfer continuous worker 心跳配置无效: %v", err)
	}
	go reporter.Run(ctx)
	go func() {
		if err := deadLetterReconciler.Run(ctx); err != nil && err != context.Canceled {
			logger.L().Error("DLQ payload availability reconciler 已退出", "error", err)
		}
	}()
	logger.L().Info("transfer continuous worker starting", "owner_instance_id", owner, "capacity", cfg.ContinuousWorkerCapacity, "data_plane", "kafka_or_postgresql_cdc_to_postgresql")
	runErr := supervisor.Run(ctx)
	stop()
	<-registrationDone.Done()
	if runErr != nil && runErr != context.Canceled {
		log.Fatalf("continuous supervisor 退出: %v", runErr)
	}
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
