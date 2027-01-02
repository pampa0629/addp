package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/contentio"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/instanceprovider"
	engineplugin "github.com/addp/common/engine/plugin"
	supermapworkflow "github.com/addp/common/engine/plugins/supermap_workflow"
	engineselection "github.com/addp/common/engine/selection"
	"github.com/addp/common/engine/workflowaccess"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/format"
	externalformat "github.com/addp/common/format/external"
	"github.com/addp/common/infra/objectstore"
	commonJSON "github.com/addp/common/jsonmap"
	"github.com/addp/common/logger"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/production"
	"github.com/addp/common/resourcetree"
	"github.com/addp/transfer/internal/config"
	"github.com/addp/transfer/internal/executor"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/planner"
	transferprotection "github.com/addp/transfer/internal/protection"
	"github.com/addp/transfer/internal/repository"
)

// ExecutionEngineService executes Transfer tasks through common engine/format.
type ExecutionEngineService struct {
	objectArea           objectstore.ContentArea
	taskRepo             *repository.TaskRepository
	syncStateRepo        *repository.SyncStateRepository
	executionService     *ExecutionService
	systemClient         *commonClient.SystemClient
	systemRuntime        *commonClient.SystemServiceClient
	metaClient           *commonClient.MetaClient
	replayRuntime        BoundedReplayRuntime
	cfg                  *config.Config
	logger               *slog.Logger
	protectionGate       sourceProtectionGate
	importSourceVerifier importSourceVerifier
}

type sourceProtectionGate interface {
	RequireSourceConfig(context.Context, uint, map[string]interface{}) error
	PrepareBoundedTableProtection(context.Context, uint, map[string]interface{}, func(context.Context) (*dataprotection.QueryRoleSelection, error)) (executor.TableSourceProtector, error)
	PrepareBoundedEncodedRecordProtection(context.Context, uint, map[string]interface{}, []datatype.FieldInfo) (engineplugin.EncodedRecordTransform, error)
}

func NewExecutionEngineService(
	taskRepo *repository.TaskRepository,
	syncStateRepo *repository.SyncStateRepository,
	executionService *ExecutionService,
	systemClient *commonClient.SystemClient,
	systemRuntime *commonClient.SystemServiceClient,
	metaClient *commonClient.MetaClient,
) *ExecutionEngineService {
	return &ExecutionEngineService{
		taskRepo:         taskRepo,
		syncStateRepo:    syncStateRepo,
		executionService: executionService,
		systemClient:     systemClient,
		systemRuntime:    systemRuntime,
		metaClient:       metaClient,
		logger:           logger.With("component", "execution_engine_service"),
	}
}

type importSourceVerifier interface {
	VerifyImportSource(context.Context, uint, commonClient.ManagerImportSourceRequest) (*commonClient.ManagerImportSource, error)
}

func (s *ExecutionEngineService) SetImportSourceVerifier(verifier importSourceVerifier) {
	s.importSourceVerifier = verifier
}

func (s *ExecutionEngineService) SetConfig(cfg *config.Config) {
	s.cfg = cfg
}

func (s *ExecutionEngineService) SetReplayRuntime(runtime BoundedReplayRuntime) {
	s.replayRuntime = runtime
}

func (s *ExecutionEngineService) SetProtectionGate(gate sourceProtectionGate) {
	s.protectionGate = gate
}

// ExecuteExecution executes the frozen config owned by a claimed bounded
// execution. A source task is optional for ad-hoc sync executions.
func (s *ExecutionEngineService) ExecuteExecution(ctx context.Context, executionID uint) error {
	execution, err := s.executionService.taskExecutionRepo.GetByID(ctx, int64(executionID), 0)
	if err != nil {
		return fmt.Errorf("failed to get execution: %w", err)
	}
	if execution.Module != commonExecution.ModuleTransfer || execution.TaskType != commonExecution.TaskTypeSync {
		return fmt.Errorf("execution is not a transfer sync execution")
	}
	task, err := s.runtimeTaskForExecution(execution)
	if err != nil {
		return err
	}
	s.logger.Info("executing sync", "task_id", task.ID, "execution_id", executionID, "ad_hoc", execution.SourceTaskID == nil)
	if isReplayExecutionConfig(execution.ExecutionConfig) {
		if s.protectionGate == nil {
			return fmt.Errorf("transfer source protection gate is not configured")
		}
		if err := s.protectionGate.RequireSourceConfig(ctx, task.TenantID, task.Config); err != nil {
			return err
		}
		return s.executeBoundedReplay(ctx, task, executionID, execution.ExecutionConfig)
	}
	if _, err := models.SourceProtectionChoices(execution.ExecutionConfig); err != nil {
		return fmt.Errorf("%w: %w", executor.ErrProtectionPreparation, err)
	}
	ctx = transferprotection.WithExportExecution(ctx, execution)
	runtimeTask := *task
	runtimeTask.Config = execution.ExecutionConfig
	return s.executeCommonTransferTask(ctx, &runtimeTask, execution, executionID)
}

func (s *ExecutionEngineService) runtimeTaskForExecution(execution *commonExecution.TaskExecution) (*models.TransferTask, error) {
	if execution == nil || execution.TenantID <= 0 {
		return nil, fmt.Errorf("transfer execution context is invalid")
	}
	if execution.SourceTaskID != nil {
		taskID, err := commonExecution.ParseSourceTaskIDUint(execution.SourceTaskID)
		if err != nil {
			return nil, fmt.Errorf("transfer execution has invalid source task: %w", err)
		}
		task, err := s.taskRepo.GetByID(taskID)
		if err != nil {
			return nil, fmt.Errorf("failed to get task: %w", err)
		}
		if int(task.TenantID) != execution.TenantID {
			return nil, fmt.Errorf("execution does not belong to transfer task %d", task.ID)
		}
		return task, nil
	}
	batchSize := 1000
	autoScanMetadata := false
	name := "ad-hoc sync"
	if adHoc, ok := execution.Metadata["ad_hoc"].(map[string]interface{}); ok {
		if value, ok := adHoc["batch_size"].(float64); ok && value > 0 {
			batchSize = int(value)
		} else if value, ok := adHoc["batch_size"].(int); ok && value > 0 {
			batchSize = value
		}
		if value, ok := adHoc["auto_scan_metadata"].(bool); ok {
			autoScanMetadata = value
		}
		if value, ok := adHoc["name"].(string); ok && strings.TrimSpace(value) != "" {
			name = strings.TrimSpace(value)
		}
	}
	return &models.TransferTask{
		TenantID: uint(execution.TenantID), Name: name, TaskType: commonExecution.TaskTypeSync,
		Config: execution.ExecutionConfig, BatchSize: batchSize, AutoScanMetadata: autoScanMetadata,
	}, nil
}

func (s *ExecutionEngineService) executeCommonTransferTask(ctx context.Context, task *models.TransferTask, execution *commonExecution.TaskExecution, executionID uint) error {
	if s.systemClient == nil {
		err := fmt.Errorf("system client is required for common engine/format transfer task")
		s.updateExecutionError(ctx, task, executionID, err)
		return err
	}

	if err := s.executionService.ValidateClaim(ctx, executionID); err != nil {
		return fmt.Errorf("assert bounded execution ownership: %w", err)
	}

	if task.Config["workflow_result"] != nil {
		defer s.cleanupWorkflowResultInput(ctx, execution)
	}
	rawSpec, rawErr := planner.ParseRawCopyTaskSpec(task.Config)
	if rawErr == nil {
		if s.protectionGate == nil {
			return fmt.Errorf("transfer source protection gate is not configured")
		}
		if err := s.protectionGate.RequireSourceConfig(ctx, task.TenantID, task.Config); err != nil {
			return err
		}
		if err := s.attachRawCopySourceMetaAttributes(ctx, task, &rawSpec); err != nil {
			wrapped := fmt.Errorf("load source meta item attributes: %w", err)
			s.updateExecutionError(ctx, task, executionID, wrapped)
			return wrapped
		}
		var resolver planner.EngineResolver = planner.NewHybridEngineResolver(planner.BindEngineResolver(planner.NewSystemEngineResolver(s.systemClient), task.TenantID), s.infraEngineResolver())
		return s.executeCommonRawCopyTask(ctx, task, executionID, rawSpec, resolver)
	}

	recordSpec, recordErr := planner.ParseEncodedRecordExportTaskSpec(task.Config, task.BatchSize)
	if recordErr == nil {
		if err := s.attachEncodedRecordSourceMetaAttributes(ctx, task, &recordSpec); err != nil {
			wrapped := fmt.Errorf("load encoded record source meta item attributes: %w", err)
			s.updateExecutionError(ctx, task, executionID, wrapped)
			return wrapped
		}
		var resolver planner.EngineResolver = planner.NewHybridEngineResolver(planner.BindEngineResolver(planner.NewSystemEngineResolver(s.systemClient), task.TenantID), s.infraEngineResolver())
		return s.executeCommonEncodedRecordExportTask(ctx, task, executionID, recordSpec, resolver)
	}

	spec, err := planner.ParseTableExportTaskSpec(task.Config, task.BatchSize)
	if err != nil {
		wrapped := fmt.Errorf("parse common transfer task config: table=%v; encoded_record_export=%v; raw_copy=%v", err, recordErr, rawErr)
		s.updateExecutionError(ctx, task, executionID, wrapped)
		return wrapped
	}
	ctx, stopWrite, err := s.authorizeBoundedTarget(ctx, execution, spec)
	if err != nil {
		return err
	}
	defer stopWrite()
	if _, err := s.verifyInfraImportSource(ctx, execution, spec.Source.Locator); err != nil {
		s.updateExecutionError(ctx, task, executionID, err)
		return err
	}
	if spec.WorkflowResult == nil {
		if err := s.attachSourceMetaAttributes(ctx, task, &spec); err != nil {
			wrapped := fmt.Errorf("load source meta item attributes: %w", err)
			s.updateExecutionError(ctx, task, executionID, wrapped)
			return wrapped
		}
	}
	targetOverride, scoped, overrideErr := orchestratedTableTarget(ctx, execution, spec)
	if overrideErr != nil {
		wrapped := fmt.Errorf("resolve target override: %w", overrideErr)
		s.updateExecutionError(ctx, task, executionID, wrapped)
		return wrapped
	}
	if scoped {
		return s.executeOrchestratedTableTransferTask(ctx, task, execution, executionID, spec, targetOverride)
	}

	var resolver planner.EngineResolver = planner.NewHybridEngineResolver(planner.BindEngineResolver(planner.NewSystemEngineResolver(s.systemClient), task.TenantID), s.infraEngineResolver())
	if planner.IsWatermarkIncrementalSpec(spec) {
		if s.protectionGate == nil {
			return fmt.Errorf("transfer source protection gate is not configured")
		}
		if err := s.protectionGate.RequireSourceConfig(ctx, task.TenantID, task.Config); err != nil {
			return err
		}
		return s.executeWatermarkIncrementalTask(ctx, task, executionID, spec, resolver)
	}
	if choices, err := models.SourceProtectionChoices(task.Config); err != nil {
		return err
	} else if len(choices) > 0 {
		resolver, err = s.roleEngineResolver(ctx, execution, spec)
		if err != nil {
			return fmt.Errorf("%w: %w", executor.ErrProtectionPreparation, err)
		}
	}
	return s.executeCommonTableTransferTask(ctx, task, execution, executionID, spec, resolver)
}

func (s *ExecutionEngineService) executeWatermarkIncrementalTask(ctx context.Context, task *models.TransferTask, executionID uint, spec planner.TableExportTaskSpec, resolver planner.EngineResolver) error {
	if s.syncStateRepo == nil {
		err := fmt.Errorf("sync state repository is required for watermark incremental task")
		s.updateExecutionError(ctx, task, executionID, err)
		return err
	}
	execution, err := s.executionService.taskExecutionRepo.GetByID(ctx, int64(executionID), 0)
	if err != nil {
		return err
	}
	stateID := uint(metadataUint64(execution.Metadata, "sync_state_id"))
	fencingToken := metadataUint64(execution.Metadata, "fencing_token")
	if stateID == 0 || fencingToken == 0 {
		err := fmt.Errorf("watermark execution is missing sync state fencing metadata")
		s.updateExecutionError(ctx, task, executionID, err)
		return err
	}
	state, err := s.syncStateRepo.GetByID(ctx, stateID)
	if err != nil {
		s.updateExecutionError(ctx, task, executionID, err)
		return err
	}
	if state.TaskID != task.ID || state.FencingToken != fencingToken {
		return repository.ErrSyncStateFenced
	}
	start, err := watermarkCursorFromPosition(state.Position)
	if err != nil {
		s.updateExecutionError(ctx, task, executionID, err)
		return err
	}
	build, err := planner.BuildWatermarkIncrementalPlan(spec, resolver)
	if err != nil {
		wrapped := fmt.Errorf("build watermark incremental plan: %w", err)
		s.updateExecutionError(ctx, task, executionID, wrapped)
		return wrapped
	}
	if err := matchWritePlan(ctx, build.TargetEngineType, build.Plan.Target, true); err != nil {
		return err
	}
	if build.SourceEngineType == "rustfs" {
		return fmt.Errorf("%w: RustFS does not admit incremental reads", executor.ErrProtectionPreparation)
	}
	build.Plan.Start = start
	build.Plan.BeforeApply = func(ctx context.Context) error {
		return s.syncStateRepo.AssertFence(ctx, state.ID, fencingToken)
	}
	build.Plan.AfterApply = func(ctx context.Context, cursor *engineplugin.WatermarkCursor, recordsRead, recordsWritten int64) error {
		return s.executionService.confirmWatermarkBatch(ctx, executionID, state, cursor, recordsRead, recordsWritten)
	}
	incrementalExecutor, err := executor.NewWatermarkIncrementalExecutor(build.SourceEngineType, build.TargetEngineType)
	if err != nil {
		s.updateExecutionError(ctx, task, executionID, err)
		return err
	}
	metrics, err := incrementalExecutor.Execute(ctx, build.Plan)
	if err != nil {
		wrapped := fmt.Errorf("execute watermark incremental plan: %w", err)
		if metrics != nil {
			s.updateTableTransferMetrics(context.WithoutCancel(ctx), executionID, metrics.RecordsRead, metrics.RecordsWritten)
		}
		s.updateExecutionError(ctx, task, executionID, wrapped)
		return wrapped
	}
	s.updateTableTransferMetrics(ctx, executionID, metrics.RecordsRead, metrics.RecordsWritten)
	if err := s.executionService.UpdateExecution(ctx, executionID, map[string]interface{}{"metadata": map[string]interface{}{"execution_upper_bound": metrics.UpperBound}}); err != nil {
		s.logger.Warn("failed to persist watermark upper bound", "error", err, "execution_id", executionID)
	}
	if spec.WorkflowResult != nil {
		gate, ok := s.protectionGate.(workflowExportGate)
		if !ok || !time.Now().Before(spec.WorkflowResult.ExpiresAt) {
			return fmt.Errorf("%w: workflow result expired", executor.ErrProtectionPreparation)
		}
		current, err := gate.ExportArtifactCurrent(ctx, int64(task.TenantID), execution.ExecutionID)
		if err != nil || !current {
			return fmt.Errorf("%w: workflow export protection changed", executor.ErrProtectionPreparation)
		}
	}
	if err := s.writeBoundedExecutionOutputs(ctx, executionID, spec.Target.Locator, spec.Target.ParentLocator, spec.Target.Name, metrics.RecordsWritten); err != nil {
		s.updateExecutionError(ctx, task, executionID, err)
		return err
	}
	if task.AutoScanMetadata && metrics.RecordsWritten > 0 {
		s.triggerMetadataScan(ctx, task, executionID, spec, build.Plan.Target, nil)
	}
	lineageMetadata := s.transferLineageMetadata(ctx, task, executionID, spec.Source, spec.Target.Locator, spec.Target.ParentLocator, spec.Target.Name, spec.Target.Policy, nil)

	if err := s.executionService.FinishExecution(ctx, executionID, models.ExecutionStatusSuccess, nil, lineageMetadata); err != nil {
		return err
	}
	return nil
}

func metadataUint64(metadata map[string]interface{}, key string) uint64 {
	switch value := metadata[key].(type) {
	case uint64:
		return value
	case uint:
		return uint64(value)
	case int64:
		return uint64(value)
	case float64:
		return uint64(value)
	default:
		return 0
	}
}

func watermarkCursorFromPosition(position models.JSONMap) (*engineplugin.WatermarkCursor, error) {
	if len(position) == 0 {
		return nil, nil
	}
	if position["type"] != "watermark" || position["version"] != "v1" {
		return nil, fmt.Errorf("unsupported sync position type/version")
	}
	cursor, ok := position["cursor"].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("watermark sync position cursor is invalid")
	}
	rawValues, ok := cursor["values"].([]interface{})
	if !ok {
		if values, ok := cursor["values"].([]string); ok {
			return &engineplugin.WatermarkCursor{Values: values}, nil
		}
		return nil, fmt.Errorf("watermark sync position values are invalid")
	}
	values := make([]string, 0, len(rawValues))
	for _, value := range rawValues {
		values = append(values, fmt.Sprint(value))
	}
	return &engineplugin.WatermarkCursor{Values: values}, nil
}

func (s *ExecutionEngineService) infraEngineResolver() *planner.InfraEngineResolver {
	if s == nil || s.cfg == nil {
		return nil
	}
	return planner.NewInfraEngineResolver(planner.InfraEngineConfig{ObjectArea: s.objectArea})
}

func (s *ExecutionEngineService) attachRawCopySourceMetaAttributes(ctx context.Context, task *models.TransferTask, spec *planner.RawCopyTaskSpec) error {
	if spec == nil {
		return nil
	}
	return s.attachEndpointSourceMetaAttributes(ctx, task, &spec.Source)
}

func (s *ExecutionEngineService) attachEncodedRecordSourceMetaAttributes(ctx context.Context, task *models.TransferTask, spec *planner.EncodedRecordExportTaskSpec) error {
	if spec == nil {
		return nil
	}
	return s.attachEndpointSourceMetaAttributes(ctx, task, &spec.Source)
}

func (s *ExecutionEngineService) attachEndpointSourceMetaAttributes(ctx context.Context, task *models.TransferTask, endpoint *planner.EndpointSpec) error {
	if task == nil || endpoint == nil || endpoint.LocatorItemID() == 0 {
		return nil
	}
	if s.metaClient == nil {
		return fmt.Errorf("meta client is required when source locator item_id is set")
	}
	item, err := s.metaClient.WithTenantID(task.TenantID).GetItemByID(ctx, endpoint.LocatorItemID())
	if err != nil {
		return err
	}
	if item.EngineID != endpoint.LocatorEngineID() {
		return fmt.Errorf("source meta item engine_id %d does not match source locator engine id %d", item.EngineID, endpoint.LocatorEngineID())
	}
	endpoint.Attributes = item.Attributes
	return nil
}

func (s *ExecutionEngineService) attachSourceMetaAttributes(ctx context.Context, task *models.TransferTask, spec *planner.TableExportTaskSpec) error {
	if task == nil || spec == nil || spec.Source.LocatorItemID() == 0 {
		return s.attachSourceInspectAttributes(ctx, task, spec)
	}
	if s.metaClient == nil {
		return fmt.Errorf("meta client is required when source locator item_id is set")
	}
	item, err := s.metaClient.WithTenantID(task.TenantID).GetItemByID(ctx, spec.Source.LocatorItemID())
	if err != nil {
		return err
	}
	if item.EngineID != spec.Source.LocatorEngineID() {
		return fmt.Errorf("source meta item engine_id %d does not match source locator engine id %d", item.EngineID, spec.Source.LocatorEngineID())
	}
	if planner.IsFileGDBArchiveTarget(string(spec.Target.Format), spec.Target.Locator, spec.Target.ParentLocator) {
		loc, err := spec.Source.ResourceLocator()
		if err != nil || item.ItemType != "table" || item.Fingerprint != commonModels.GenerateItemFingerprint(loc.EngineID, loc.FullName()) {
			return fmt.Errorf("%w: FileGDB source metadata does not match the selected table", executor.ErrProtectionPreparation)
		}
	}
	if spec.ObjectSource != nil {
		p := spec.ObjectSource.Binding.NativeTarget
		section, _ := item.Attributes["item"].(map[string]interface{})
		if item.ID != spec.Source.LocatorItemID() || item.ItemType != "object" || item.FullName != p.StringPath() || item.Fingerprint != spec.ObjectSource.Binding.ItemFingerprint || section["layout"] != "single" || section["data_type"] != "table" || section["format"] != "parquet" {
			return fmt.Errorf("%w: object metadata differs from frozen source", executor.ErrProtectionPreparation)
		}
	}
	spec.Source.Attributes = item.Attributes
	return nil
}

func (s *ExecutionEngineService) attachSourceInspectAttributes(ctx context.Context, task *models.TransferTask, spec *planner.TableExportTaskSpec) error {
	if task == nil || spec == nil || !planner.IsInfraLocatorURI(spec.Source.Locator) {
		return nil
	}
	if s.metaClient == nil {
		return fmt.Errorf("meta client is required when source locator is infra")
	}
	result, err := s.metaClient.WithTenantID(task.TenantID).InspectAttributes(ctx, commonClient.MetaInspectRequest{
		Locator:   spec.Source.Locator,
		ScanDepth: "deep",
	})
	if err != nil {
		return err
	}
	if result == nil || len(result.Attributes) == 0 {
		return fmt.Errorf("meta inspect returned empty attributes")
	}
	spec.Source.Attributes = result.Attributes
	return nil
}

func (s *ExecutionEngineService) executeCommonTableTransferTask(ctx context.Context, task *models.TransferTask, execution *commonExecution.TaskExecution, executionID uint, spec planner.TableExportTaskSpec, resolver planner.EngineResolver) error {
	buildResult, metrics, err := s.runCommonTableTransferData(ctx, task, execution, executionID, spec, resolver)
	if err != nil {
		s.updateExecutionError(ctx, task, executionID, err)
		return err
	}

	if err := s.writeBoundedExecutionOutputs(ctx, executionID, spec.Target.Locator, spec.Target.ParentLocator, spec.Target.Name, metrics.RecordsWritten); err != nil {
		s.updateExecutionError(ctx, task, executionID, err)
		return err
	}
	if task.AutoScanMetadata {
		if buildResult.Plan.Target.Kind == executor.TableEndpointNative && !buildResult.Plan.Target.ManagedExisting && metrics.TargetCreatedAndCommitted && execution.Attempt == 1 && execution.RetryOfExecutionID == nil {
			s.submitProductionDeepScan(ctx, task, execution, spec.Target)
		} else {
			s.triggerMetadataScan(ctx, task, executionID, spec, buildResult.Plan.Target, metrics.TargetRefs)
		}
	}
	lineageMetadata := s.transferLineageMetadata(ctx, task, executionID, spec.Source, spec.Target.Locator, spec.Target.ParentLocator, spec.Target.Name, spec.Target.Policy, metrics.FieldLineage)

	if err := s.executionService.FinishExecution(ctx, executionID, models.ExecutionStatusSuccess, nil, lineageMetadata); err != nil {
		return err
	}
	return nil
}

func (s *ExecutionEngineService) runCommonTableTransferData(
	ctx context.Context,
	task *models.TransferTask,
	execution *commonExecution.TaskExecution,
	executionID uint,
	spec planner.TableExportTaskSpec,
	resolver planner.EngineResolver,
) (*planner.TableTransferBuildResult, *executor.TablePipelineMetrics, error) {
	var authorizeObject executor.ObjectSourceAuthorizer
	if spec.ObjectSource != nil {
		var err error
		resolver, authorizeObject, err = s.objectImportSource(ctx, execution, resolver)
		if err != nil {
			return nil, nil, err
		}
	}
	var authorizeNative engineplugin.GuardedTableReadAuthorizer
	if planner.IsFileGDBArchiveTarget(string(spec.Target.Format), spec.Target.Locator, spec.Target.ParentLocator) {
		var err error
		resolver, authorizeNative, err = s.fileGDBExportSource(ctx, execution)
		if err != nil {
			return nil, nil, err
		}
	}
	buildResult, err := planner.BuildTableTransferPlan(spec, resolver)
	if err != nil {
		return nil, nil, fmt.Errorf("build common table transfer plan: %w", err)
	}
	if err := matchWritePlan(ctx, buildResult.TargetEngineType, buildResult.Plan.Target, false); err != nil {
		return nil, nil, err
	}
	if buildResult.SourceEngine.Type == "rustfs" && authorizeObject == nil {
		return nil, nil, fmt.Errorf("%w: RustFS requires exact object authorization", executor.ErrProtectionPreparation)
	}
	if buildResult.Plan.Target.IsFileGDBArchive() {
		if authorizeNative == nil || buildResult.Plan.Source.Kind != executor.TableEndpointNative {
			return nil, nil, fmt.Errorf("%w: FileGDB archive requires an exact source authorization", executor.ErrProtectionPreparation)
		}
	}
	buildResult.Plan.ProgressCallback = s.tableProgressCallback(task, executionID)

	sourceProvider, err := buildResult.SourceEngine.Provider()
	if err != nil {
		return nil, nil, err
	}
	targetProvider, err := buildResult.TargetEngine.Provider()
	if err != nil {
		return nil, nil, err
	}
	tableExecutor, err := executor.NewTableTransferExecutorWithProviders(sourceProvider, targetProvider, buildResult.Plan.Source.Format, buildResult.Plan.Target.Format)
	if err != nil {
		return nil, nil, fmt.Errorf("create common table transfer executor: %w", err)
	}
	tableExecutor.AuthorizeNativeSource = authorizeNative
	tableExecutor.AuthorizeObjectSource = authorizeObject
	if err := s.configureInstanceTableProviders(ctx, task.TenantID, spec, buildResult, tableExecutor); err != nil {
		return nil, nil, fmt.Errorf("configure instance table providers: %w", err)
	}
	if spec.WorkflowResult != nil {
		err = s.configureWorkflowResultExport(ctx, task, execution, spec, buildResult, tableExecutor)
	} else if planner.IsInfraLocatorURI(spec.Source.Locator) {
		if buildResult.Plan.Source.Kind != executor.TableEndpointEncoded {
			return nil, nil, fmt.Errorf("%w: invalid private source kind", executor.ErrProtectionPreparation)
		}
		tableExecutor.PrivateImportSource, err = s.verifyInfraImportSource(ctx, execution, spec.Source.Locator)
	} else {
		tableExecutor.SourceProtector, err = prepareBoundedTableSourceProtection(
			ctx, s.protectionGate, task.TenantID, task.Config, buildResult.Plan.Source.Kind, s.executionRoleResolver(execution, task.Config),
		)
	}
	if err != nil {
		return nil, nil, err
	}
	if hasSpatialReprojectTransform(buildResult.Plan.Transforms) {
		workflowEngine, workflowOperator, err := s.selectDirectWorkflowRuntime(ctx, task.TenantID, "vector_reproject")
		if err != nil {
			return nil, nil, fmt.Errorf("resolve vector_reproject workflow runtime: %w", err)
		}
		tableExecutor.GeometryBatchReprojecter = newWorkflowGeometryBatchReprojectProvider(workflowEngine, workflowOperator.Name)
	}
	if tableExecutor.TargetCRSRequirements != nil {
		tableExecutor.CRSDefinitionConverter = newWorkflowCRSDefinitionConverter(func(resolveCtx context.Context) (commonModels.Engine, commonModels.OperatorDescriptor, error) {
			return s.selectDirectWorkflowRuntime(resolveCtx, task.TenantID, "crs_to_projjson")
		})
	}

	productionLocator, productionLease, err := s.beginTableTargetProduction(ctx, task, execution, executionID, buildResult.Plan.Target, tableExecutor)
	if err != nil {
		return buildResult, nil, err
	}
	if productionLocator != "" {
		buildResult.Plan.TargetPreparedCallback = func(ctx context.Context, preparation engineplugin.TableTargetPreparation) error {
			return s.executionService.taskRepo.RecordTargetPreparation(ctx, productionLease, productionLocator, preparation)
		}
	}
	metrics, err := tableExecutor.Execute(ctx, buildResult.Plan)
	if err != nil {
		wrapped := fmt.Errorf("execute common table transfer plan: %w", err)
		if metrics != nil {
			s.updateTableTransferMetrics(context.WithoutCancel(ctx), executionID, metrics.RecordsRead, metrics.RecordsWritten)
		}
		return buildResult, metrics, wrapped
	}
	if productionLocator != "" {
		if err := s.executionService.taskRepo.RecordTargetCommit(ctx, productionLease, productionLocator, metrics.SourceReadSet, metrics.TargetCreatedAndCommitted, metrics.TargetTableDigest, metrics.PrivateImport, metrics.SourceEngineVersions); err != nil {
			return buildResult, metrics, fmt.Errorf("persist target commit: %w", err)
		}
	}
	s.updateTableTransferMetrics(ctx, executionID, metrics.RecordsRead, metrics.RecordsWritten)
	s.updateTableTargetRefs(ctx, executionID, metrics.TargetRefs)

	return buildResult, metrics, nil
}

func (s *ExecutionEngineService) fileGDBExportSource(ctx context.Context, record *commonExecution.TaskExecution) (planner.EngineResolver, engineplugin.GuardedTableReadAuthorizer, error) {
	denied := fmt.Errorf("%w: FileGDB export source authorization unavailable", executor.ErrProtectionPreparation)
	if record == nil || record.Source != commonExecution.ModuleManager || record.SourceTaskID != nil ||
		record.TenantID <= 0 || record.Metadata[models.ExportProtectionMetadataKey] == nil ||
		record.ExecutionAuthorizationID == nil || *record.ExecutionAuthorizationID <= 0 ||
		record.AuthorizationExpiresAt == nil || s.systemRuntime == nil {
		return nil, nil, denied
	}
	lease, ok := commonExecution.LeaseFromContext(ctx)
	if !ok || lease.ExecutionID != record.ExecutionID || lease.TenantID != record.TenantID || lease.Attempt != record.Attempt {
		return nil, nil, denied
	}
	raw, err := json.Marshal(record.ExecutionConfig)
	if err != nil {
		return nil, nil, denied
	}
	scope, err := commonExecution.NewFileGDBExportReadScope(raw)
	if err != nil {
		return nil, nil, denied
	}
	client := s.systemRuntime.WithTenantID(uint(record.TenantID))
	id := strconv.FormatInt(*record.ExecutionAuthorizationID, 10)
	request := commonClient.FileGDBExportAccessRequest{
		ExecutionID: lease.ExecutionID, Attempt: lease.Attempt, LeaseToken: lease.Token, SourceReadScope: *scope,
	}
	observed, err := client.CheckFileGDBExportAccess(ctx, id, request)
	if err != nil {
		return nil, nil, denied
	}
	binding, err := planner.EngineBindingFromEngine(observed.Engine)
	if err != nil {
		return nil, nil, denied
	}
	target := scope.FileGDBSource.Binding.NativeTarget
	resolver := planner.NewHybridEngineResolver(planner.StaticEngineResolver{target.EngineID: binding}, s.infraEngineResolver())
	authorize := func(ctx context.Context, readSet *engineplugin.QueryReadSet, _ []datatype.FieldInfo) error {
		if readSet == nil || len(readSet.Paths) != 1 || !reflect.DeepEqual(readSet.Paths[0], target) {
			return denied
		}
		if _, err := client.CheckFileGDBExportAccess(ctx, id, request); err != nil {
			return denied
		}
		return nil
	}
	return resolver, authorize, nil
}

func prepareBoundedTableSourceProtection(
	ctx context.Context,
	gate sourceProtectionGate,
	tenantID uint,
	config map[string]interface{},
	sourceKind executor.TableEndpointKind,
	roles func(context.Context) (*dataprotection.QueryRoleSelection, error),
) (executor.TableSourceProtector, error) {
	if gate == nil {
		return nil, fmt.Errorf("transfer source protection gate is not configured")
	}
	switch sourceKind {
	case executor.TableEndpointEncoded:
		if err := gate.RequireSourceConfig(ctx, tenantID, config); err != nil {
			return nil, err
		}
		return nil, nil
	case executor.TableEndpointNative, executor.TableEndpointQuery:
		protector, err := gate.PrepareBoundedTableProtection(ctx, tenantID, config, roles)
		if err != nil {
			return nil, fmt.Errorf("prepare bounded table source protection: %w", err)
		}
		return protector, nil
	default:
		return nil, fmt.Errorf("unsupported protected table source kind %q", sourceKind)
	}
}

// For managed native appends, the frozen plan selects the engine scopes.
// An explicit locator only confirms the selection and controls output metadata.
func orchestratedTableTarget(ctx context.Context, run *commonExecution.TaskExecution, spec planner.TableExportTaskSpec) (string, bool, error) {
	explicit, supplied, err := executionTargetOverrideLocator(run.Metadata)
	if err != nil {
		return "", false, err
	}
	if !supplied {
		w := engineplugin.CurrentBoundedWrite(ctx)
		if run.Source != commonExecution.ModuleOrchestrator || w == nil || w.Mode != "existing" || spec.Source.Representation != "native" {
			return "", false, nil
		}
	}
	if run.Source != commonExecution.ModuleOrchestrator || run.ParentExecutionID == nil || strings.TrimSpace(*run.ParentExecutionID) == "" || !spec.Target.ManagedExisting {
		return "", false, fmt.Errorf("managed table append requires an orchestration parent and an existing target")
	}
	if supplied {
		effective, err := planner.NativeTableTargetLocator(spec)
		if err != nil || effective != explicit {
			return "", false, fmt.Errorf("frozen target override does not match execution input")
		}
	}
	return explicit, true, nil
}

func (s *ExecutionEngineService) executeOrchestratedTableTransferTask(
	ctx context.Context,
	task *models.TransferTask,
	execution *commonExecution.TaskExecution,
	executionID uint,
	spec planner.TableExportTaskSpec,
	targetLocator string,
) error {
	lease, ok := commonExecution.LeaseFromContext(ctx)
	if !ok || lease.ExecutionID != execution.ExecutionID || lease.TenantID != execution.TenantID || lease.Attempt != execution.Attempt || s.systemRuntime == nil {
		return s.failTargetOverrideTransfer(ctx, task, executionID, fmt.Errorf("managed table append requires a current bounded lease and System runtime"))
	}
	accesses, err := roleTransferAccesses(spec)
	if err != nil {
		return s.failTargetOverrideTransfer(ctx, task, executionID, err)
	}
	issued, err := s.systemRuntime.WithTenantID(task.TenantID).IssueExecutionAuthorizationFromExecution(ctx, commonClient.IssueExecutionAuthorizationFromExecutionRequest{
		ParentExecutionID: *execution.ParentExecutionID,
		Audience:          commonExecution.AudienceTransfer,
		ExecutionID:       execution.ExecutionID,
		Attempt:           lease.Attempt,
		LeaseToken:        lease.Token,
		Accesses:          accesses,
		ExpiresIn:         int64(time.Hour / time.Second),
	})
	if err != nil {
		return s.failTargetOverrideTransfer(ctx, task, executionID, err)
	}
	authorizationFields, err := commonClient.TaskExecutionAuthorizationFields(issued)
	if err != nil {
		return s.failTargetOverrideTransfer(ctx, task, executionID, err)
	}
	if err := s.taskRepo.AttachBoundedExecutionAuthorization(ctx, lease, authorizationFields); err != nil {
		return s.failTargetOverrideTransfer(ctx, task, executionID, err)
	}

	resolver := planner.StaticEngineResolver{}
	for _, scope := range accesses {
		access, err := s.systemRuntime.WithTenantID(task.TenantID).GetExecutionEngineAccess(ctx, issued.ID, commonClient.ExecutionEngineAccessRequest{
			ExecutionID: execution.ExecutionID, EngineID: scope.EngineID, RequiredEffects: scope.Effects,
		})
		if err != nil {
			return s.failTargetOverrideTransfer(ctx, task, executionID, err)
		}
		binding, err := planner.EngineBindingFromEngine(access.Engine)
		if err != nil {
			return s.failTargetOverrideTransfer(ctx, task, executionID, err)
		}
		resolver[access.Engine.ID] = binding
	}
	if targetLocator == "" {
		return s.executeCommonTableTransferTask(ctx, task, execution, executionID, spec, resolver)
	}
	_, metrics, err := s.runCommonTableTransferData(ctx, task, execution, executionID, spec, resolver)
	if err != nil {
		return s.failTargetOverrideTransfer(ctx, task, executionID, err)
	}
	lineageMetadata := s.transferLineageMetadata(ctx, task, executionID, spec.Source, spec.Target.Locator, spec.Target.ParentLocator, spec.Target.Name, spec.Target.Policy, metrics.FieldLineage)
	if err := s.writeBoundedExecutionOutputs(ctx, executionID, targetLocator, "", "", metrics.RecordsWritten); err != nil {
		return s.failTargetOverrideTransfer(ctx, task, executionID, err)
	}
	if err := s.executionService.FinishExecution(ctx, executionID, models.ExecutionStatusSuccess, nil, lineageMetadata); err != nil {
		return err
	}
	return nil
}

func executionTargetOverrideLocator(metadata commonModels.JSONMap) (string, bool, error) {
	inputs, ok := metadata["execution_inputs"].(map[string]interface{})
	if !ok {
		if typed, typedOK := metadata["execution_inputs"].(commonModels.JSONMap); typedOK {
			inputs = map[string]interface{}(typed)
			ok = true
		}
	}
	if !ok {
		return "", false, nil
	}
	raw, exists := inputs["target_locator"]
	if !exists {
		return "", false, nil
	}
	value, valueOK := raw.(string)
	locator, err := resourcetree.ParseURI(strings.TrimSpace(value))
	if !valueOK || err != nil || locator.Type != resourcetree.TypeTable {
		return "", false, fmt.Errorf("target_locator must identify a table")
	}
	return locator.ToURI(), true, nil
}

func (s *ExecutionEngineService) failTargetOverrideTransfer(
	ctx context.Context,
	task *models.TransferTask,
	executionID uint,
	err error,
) error {
	wrapped := fmt.Errorf("execute target override transfer: %w", err)
	s.updateExecutionError(ctx, task, executionID, wrapped)
	return wrapped
}

func (s *ExecutionEngineService) configureInstanceTableProviders(
	ctx context.Context,
	tenantID uint,
	spec planner.TableExportTaskSpec,
	build *planner.TableTransferBuildResult,
	tableExecutor *executor.TableTransferExecutor,
) error {
	if build == nil || tableExecutor == nil {
		return fmt.Errorf("table transfer build result and executor are required")
	}
	sourceProvider, err := s.superMapSDXPostgreSQLTableProvider(ctx, tenantID, build.SourceEngine)
	if err != nil {
		return fmt.Errorf("resolve source SuperMap table provider: %w", err)
	}
	if sourceProvider != nil {
		tableExecutor.SourceNativeReader = nil
		tableExecutor.SourceTableSessionProvider = sourceProvider
	}
	targetProvider, err := s.superMapSDXPostgreSQLTableProvider(ctx, tenantID, build.TargetEngine)
	if err != nil {
		return fmt.Errorf("resolve target SuperMap table provider: %w", err)
	}
	if targetProvider != nil {
		tableExecutor.TargetDeleteProvider = targetProvider
		tableExecutor.TargetNativePreparer = targetProvider
		tableExecutor.TargetNativeWriter = nil
		tableExecutor.TargetTableSessionProvider = targetProvider
	}
	if err := s.configureRuntimeFormatProviders(ctx, tenantID, spec, build, tableExecutor); err != nil {
		return err
	}
	return nil
}

func (s *ExecutionEngineService) configureRuntimeFormatProviders(
	ctx context.Context,
	tenantID uint,
	spec planner.TableExportTaskSpec,
	build *planner.TableTransferBuildResult,
	tableExecutor *executor.TableTransferExecutor,
) error {
	externalSource := false
	if pluginID := commonJSON.String(spec.Source.Attributes, "item.format_plugin", "id"); pluginID != "" {
		pluginVersion := commonJSON.String(spec.Source.Attributes, "item.format_plugin", "version")
		if pluginVersion == "" {
			return fmt.Errorf("external format plugin %q is missing release version", pluginID)
		}
		version := commonJSON.String(spec.Source.Attributes, "format_info."+string(build.Plan.Source.Format), "source_version")
		if version == "" {
			return fmt.Errorf("external format source %q requires scanned source version", build.Plan.Source.Format)
		}
		if tableExecutor.SourceContentReader == nil {
			return fmt.Errorf("external format source %q requires a content reader", build.Plan.Source.Format)
		}
		if s.systemRuntime == nil {
			return fmt.Errorf("system client is required to resolve external format %q", build.Plan.Source.Format)
		}
		client, release, err := externalformat.OpenTenantTable(ctx, s.systemRuntime, tenantID, build.Plan.Source.Format)
		if err != nil {
			return fmt.Errorf("resolve external format %q: %w", build.Plan.Source.Format, err)
		}
		if release.Descriptor.ID != pluginID || release.Descriptor.Version != pluginVersion || release.Descriptor.Format != build.Plan.Source.Format {
			return fmt.Errorf("external format release does not match scanned source plugin %q@%s", pluginID, pluginVersion)
		}
		bound, err := externalformat.NewTableProvider(client, build.Plan.Source.Format, tenantID, spec.Source.Locator, version, func(openCtx context.Context) (io.ReadCloser, error) {
			return tableExecutor.SourceContentReader.OpenContent(openCtx, build.Plan.Source.ConnInfo, build.Plan.Source.Path, build.Plan.Source.ContentRead)
		})
		if err != nil {
			return fmt.Errorf("bind external format %q: %w", build.Plan.Source.Format, err)
		}
		tableExecutor.SourceRuntimeTableProvider = bound
		externalSource = true
	}
	if !externalSource {
		if factory, err := format.GetRuntimeTableProviderFactory(build.Plan.Source.Format); err == nil {
			if build.Plan.Source.Layout != format.LayoutSingle {
				return fmt.Errorf("runtime table source requires single layout")
			}
			_, runtime, conn, err := s.resolveDirectWorkflowRuntime(ctx, tenantID, factory.RequiredTableReadOperators())
			if err != nil {
				return err
			}
			locator, err := spec.Source.ResourceLocator()
			if err != nil {
				return err
			}
			resource, err := workflowaccess.ResolveSource(workflowaccess.ResourceSpec{Engine: engineFromBinding(build.SourceEngine), Locator: locator, Kind: workflowaccess.KindFile, Format: string(build.Plan.Source.Format)})
			if err != nil {
				return err
			}
			plan, err := workflowaccess.NewSourcePlan(resource)
			if err != nil {
				return err
			}
			bound, err := factory.BindTableProvider(runtime, conn, plan)
			if err != nil {
				return err
			}
			tableExecutor.SourceRuntimeTableProvider = bound
		}
	}
	if factory, err := format.GetRuntimeScopeTableReaderFactory(build.Plan.Source.Format); err == nil {
		runtimeEngine, runtimeProvider, runtimeConn, err := s.resolveDirectWorkflowRuntime(ctx, tenantID, factory.RequiredScopeTableReadOperators())
		if err != nil {
			return fmt.Errorf("resolve %s reader runtime: %w", build.Plan.Source.Format, err)
		}
		locator, err := spec.Source.ResourceLocator()
		if err != nil {
			return fmt.Errorf("parse runtime format source locator: %w", err)
		}
		source, err := workflowaccess.ResolveSource(workflowaccess.ResourceSpec{
			Engine: engineFromBinding(build.SourceEngine), Locator: locator,
			Kind: runtimeFormatResourceKind(build.Plan.Source.Format), Format: string(build.Plan.Source.Format),
		})
		if err != nil {
			return fmt.Errorf("resolve %s source access: %w", build.Plan.Source.Format, err)
		}
		plan, err := workflowaccess.NewSourcePlan(source)
		if err != nil {
			return err
		}
		provider, err := factory.BindScopeTableReader(runtimeProvider, runtimeConn, plan)
		if err != nil {
			return fmt.Errorf("bind %s reader to runtime %d: %w", build.Plan.Source.Format, runtimeEngine.ID, err)
		}
		tableExecutor.SourceScopeReadProvider = provider
	}

	if factory, err := format.GetRuntimeScopeTableWriterFactory(build.Plan.Target.Format); err == nil {
		if !build.Plan.Target.DeleteBeforeWrite {
			return fmt.Errorf("runtime whole-scope target format %s requires replace apply mode", build.Plan.Target.Format)
		}
		runtimeEngine, runtimeProvider, runtimeConn, err := s.resolveDirectWorkflowRuntime(ctx, tenantID, factory.RequiredScopeTableWriteOperators())
		if err != nil {
			return fmt.Errorf("resolve %s writer runtime: %w", build.Plan.Target.Format, err)
		}
		target, err := runtimeFormatTarget(spec.Target, build)
		if err != nil {
			return fmt.Errorf("resolve %s target access: %w", build.Plan.Target.Format, err)
		}
		plan, err := workflowaccess.NewTargetPlan(target)
		if err != nil {
			return err
		}
		provider, err := factory.BindScopeTableWriter(runtimeProvider, runtimeConn, plan)
		if err != nil {
			return fmt.Errorf("bind %s writer to runtime %d: %w", build.Plan.Target.Format, runtimeEngine.ID, err)
		}
		tableExecutor.TargetScopeWriterProvider = provider
	}
	return nil
}

func engineFromBinding(binding planner.EngineBinding) *commonModels.Engine {
	return &commonModels.Engine{
		ID: binding.EngineID, EngineType: binding.Type,
		ConnectionInfo: commonModels.ConnectionInfo(binding.ConnInfo),
	}
}

func runtimeFormatTarget(endpoint planner.EndpointSpec, build *planner.TableTransferBuildResult) (workflowaccess.Target, error) {
	formatType := build.Plan.Target.Format
	name := filepath.Base(build.Plan.Target.Path.StringPath())
	if build.Plan.Target.IsFileGDBArchive() {
		bucket, object, err := engineplugin.SplitObjectRefPath(build.Plan.Target.Path.StringPath())
		if err != nil {
			return workflowaccess.Target{}, err
		}
		access, err := workflowaccess.ResolveObjectStoreTarget(build.TargetEngine.ConnInfo, bucket, object, workflowaccess.KindFile)
		if err != nil {
			return workflowaccess.Target{}, err
		}
		return workflowaccess.Target{
			Kind: workflowaccess.KindFile, Format: string(formatType), Name: name,
			WriteMode: workflowaccess.WriteModeCreate, ContentType: "application/zip", Access: access,
		}, nil
	}
	parent, err := endpoint.ParentResourceLocator()
	if err != nil {
		return workflowaccess.Target{}, fmt.Errorf("parse runtime format target parent locator: %w", err)
	}
	target, _, err := workflowaccess.ResolveTarget(workflowaccess.ResourceSpec{
		Engine: engineFromBinding(build.TargetEngine), Locator: parent,
		Kind: runtimeFormatResourceKind(formatType), Format: string(formatType), Name: name,
		WriteMode: workflowaccess.WriteModeReplace,
	})
	return target, err
}

func runtimeFormatResourceKind(formatType format.FormatType) string {
	descriptor, ok := format.GetFormatDescriptor(formatType)
	if ok {
		for _, layout := range descriptor.Layouts {
			if layout == format.LayoutWhole {
				return workflowaccess.KindDirectory
			}
		}
	}
	return workflowaccess.KindFile
}

func (s *ExecutionEngineService) resolveDirectWorkflowRuntime(
	ctx context.Context,
	tenantID uint,
	operators []string,
) (commonModels.Engine, engineplugin.WorkflowRuntimeProvider, engineplugin.ConnectionInfo, error) {
	if s.systemRuntime == nil {
		return commonModels.Engine{}, nil, nil, fmt.Errorf("system client is required to resolve workflow runtime")
	}
	descriptors, err := s.systemRuntime.WithTenantID(tenantID).ListEngineRuntimeDescriptors(ctx)
	if err != nil {
		return commonModels.Engine{}, nil, nil, fmt.Errorf("list workflow runtime descriptors: %w", err)
	}
	failures := make([]string, 0)
	for index := range descriptors {
		engine := descriptors[index].AsEngine()
		if !engineselection.IsAvailableForComputeEntrypoint(engine, "workflow") {
			continue
		}
		if err := dbbridge.RequireDirectWorkflowOperators(ctx, engine, operators...); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", engine.Name, err))
			continue
		}
		provider, err := dbbridge.WorkflowRuntimeProviderForEngine(engine)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", engine.Name, err))
			continue
		}
		return *engine, provider, engineplugin.ConnectionInfo(engine.ConnectionInfo), nil
	}
	return commonModels.Engine{}, nil, nil, fmt.Errorf("no active workflow runtime provides all required direct operators %s; %s", strings.Join(operators, ", "), strings.Join(failures, "; "))
}

func (s *ExecutionEngineService) superMapSDXPostgreSQLTableProvider(
	ctx context.Context,
	tenantID uint,
	binding planner.EngineBinding,
) (*supermapworkflow.SDXPostgreSQLTableProvider, error) {
	_, ok := planner.SuperMapSDXPostgreSQLWorkspace(binding)
	if !ok {
		return nil, nil
	}
	if s.systemRuntime == nil {
		return nil, fmt.Errorf("system client is required to resolve the bound SuperMap workflow runtime")
	}
	engine := &commonModels.Engine{
		ID:             binding.EngineID,
		EngineType:     binding.Type,
		Capabilities:   nil,
		ConnectionInfo: commonModels.ConnectionInfo(binding.ConnInfo),
	}
	if binding.Capabilities != nil {
		payload, err := engineplugin.MarshalEngineCapabilities(*binding.Capabilities)
		if err != nil {
			return nil, fmt.Errorf("serialize engine capabilities: %w", err)
		}
		jsonPayload := commonModels.JSONString(payload)
		engine.Capabilities = &jsonPayload
	}
	resolved, err := instanceprovider.Resolve(ctx, s.systemRuntime.WithTenantID(tenantID), engine, supermapworkflow.RequiredTableOperators()...)
	if err != nil {
		return nil, err
	}
	provider, ok := resolved.(*supermapworkflow.SDXPostgreSQLTableProvider)
	if !ok {
		return nil, fmt.Errorf("engine %d SuperMap workspace resolved to %T", binding.EngineID, resolved)
	}
	return provider, nil
}

func (s *ExecutionEngineService) selectDirectWorkflowRuntime(ctx context.Context, tenantID uint, operatorName string) (commonModels.Engine, commonModels.OperatorDescriptor, error) {
	if s.systemRuntime == nil {
		return commonModels.Engine{}, commonModels.OperatorDescriptor{}, fmt.Errorf("system client is required to resolve workflow runtime")
	}
	descriptors, err := s.systemRuntime.WithTenantID(tenantID).ListEngineRuntimeDescriptors(ctx)
	if err != nil {
		return commonModels.Engine{}, commonModels.OperatorDescriptor{}, fmt.Errorf("list workflow runtime descriptors: %w", err)
	}
	engines := make([]commonModels.Engine, 0, len(descriptors))
	for index := range descriptors {
		if engine := descriptors[index].AsEngine(); engine != nil {
			engines = append(engines, *engine)
		}
	}
	return dbbridge.ResolveDirectWorkflowOperator(ctx, engines, dbbridge.DirectWorkflowOperatorSelector{
		OperatorName: operatorName,
	})
}

func hasSpatialReprojectTransform(transforms []executor.TableTransformPlan) bool {
	for _, transform := range transforms {
		if strings.EqualFold(strings.TrimSpace(transform.Type), "spatial_reproject") {
			return true
		}
	}
	return false
}

func (s *ExecutionEngineService) executeCommonRawCopyTask(ctx context.Context, task *models.TransferTask, executionID uint, spec planner.RawCopyTaskSpec, resolver planner.EngineResolver) error {
	buildResult, err := planner.BuildRawCopyPlan(spec, resolver)
	if err != nil {
		wrapped := fmt.Errorf("build common raw copy plan: %w", err)
		s.updateExecutionError(ctx, task, executionID, wrapped)
		return wrapped
	}
	if buildResult.SourceEngine.Type == "rustfs" {
		return fmt.Errorf("%w: RustFS requires a manual exact Parquet object import", executor.ErrProtectionPreparation)
	}
	buildResult.Plan.ProgressCallback = s.rawCopyProgressCallback(task, executionID)

	sourceProvider, err := buildResult.SourceEngine.Provider()
	if err != nil {
		return err
	}
	targetProvider, err := buildResult.TargetEngine.Provider()
	if err != nil {
		return err
	}
	rawCopyExecutor, err := executor.NewRawCopyExecutorWithProviders(sourceProvider, targetProvider)
	if err != nil {
		wrapped := fmt.Errorf("create common raw copy executor: %w", err)
		s.updateExecutionError(ctx, task, executionID, wrapped)
		return wrapped
	}

	metrics, err := rawCopyExecutor.Execute(ctx, buildResult.Plan)
	if err != nil {
		wrapped := fmt.Errorf("execute common raw copy plan: %w", err)
		if metrics != nil {
			s.updateRawCopyMetrics(context.WithoutCancel(ctx), executionID, metrics)
		}
		s.updateExecutionError(ctx, task, executionID, wrapped)
		return wrapped
	}
	s.updateRawCopyMetrics(ctx, executionID, metrics)

	if err := s.writeBoundedExecutionOutputs(ctx, executionID, spec.Target.Locator, spec.Target.ParentLocator, spec.Target.Name, metrics.RecordsWritten); err != nil {
		s.updateExecutionError(ctx, task, executionID, err)
		return err
	}
	if task.AutoScanMetadata {
		s.triggerRawCopyMetadataScan(ctx, task, executionID, spec, buildResult.Plan.Target)
	}
	lineageMetadata := s.transferLineageMetadata(ctx, task, executionID, spec.Source, spec.Target.Locator, spec.Target.ParentLocator, spec.Target.Name, spec.Target.Policy, nil)

	if err := s.executionService.FinishExecution(ctx, executionID, models.ExecutionStatusSuccess, nil, lineageMetadata); err != nil {
		return err
	}
	return nil
}

func (s *ExecutionEngineService) executeCommonEncodedRecordExportTask(ctx context.Context, task *models.TransferTask, executionID uint, spec planner.EncodedRecordExportTaskSpec, resolver planner.EngineResolver) error {
	buildResult, err := planner.BuildEncodedRecordExportPlan(spec, resolver)
	if err != nil {
		wrapped := fmt.Errorf("build encoded record export plan: %w", err)
		s.updateExecutionError(ctx, task, executionID, wrapped)
		return wrapped
	}
	if buildResult.SourceEngine.Type == "rustfs" {
		return fmt.Errorf("%w: RustFS requires a manual exact Parquet object import", executor.ErrProtectionPreparation)
	}
	buildResult.Plan.ProgressCallback = s.encodedRecordExportProgressCallback(task, executionID)
	if s.protectionGate == nil {
		wrapped := fmt.Errorf("transfer source protection gate is not configured")
		s.updateExecutionError(ctx, task, executionID, wrapped)
		return wrapped
	}
	buildResult.Plan.BeforeEncode, err = s.protectionGate.PrepareBoundedEncodedRecordProtection(
		ctx, task.TenantID, task.Config, planner.EncodedRecordSourceFields(spec),
	)
	if err != nil {
		wrapped := fmt.Errorf("prepare encoded record source protection: %w", err)
		s.updateExecutionError(ctx, task, executionID, wrapped)
		return wrapped
	}

	sourceProvider, err := buildResult.SourceEngine.Provider()
	if err != nil {
		return err
	}
	targetProvider, err := buildResult.TargetEngine.Provider()
	if err != nil {
		return err
	}
	recordExecutor, err := executor.NewEncodedRecordExportExecutorWithProviders(sourceProvider, targetProvider)
	if err != nil {
		wrapped := fmt.Errorf("create encoded record export executor: %w", err)
		s.updateExecutionError(ctx, task, executionID, wrapped)
		return wrapped
	}
	metrics, err := recordExecutor.Execute(ctx, buildResult.Plan)
	if err != nil {
		wrapped := fmt.Errorf("execute encoded record export plan: %w", err)
		if metrics != nil {
			s.updateEncodedRecordExportMetrics(context.WithoutCancel(ctx), executionID, metrics)
		}
		s.updateExecutionError(ctx, task, executionID, wrapped)
		return wrapped
	}
	s.updateEncodedRecordExportMetrics(ctx, executionID, metrics)
	lineageMetadata := s.transferLineageMetadata(ctx, task, executionID, spec.Source, spec.Target.Locator, spec.Target.ParentLocator, spec.Target.Name, spec.Target.Policy, nil)
	if err := s.writeBoundedExecutionOutputs(ctx, executionID, spec.Target.Locator, spec.Target.ParentLocator, spec.Target.Name, metrics.RecordsWritten); err != nil {
		s.updateExecutionError(ctx, task, executionID, err)
		return err
	}
	if err := s.executionService.FinishExecution(ctx, executionID, models.ExecutionStatusSuccess, nil, lineageMetadata); err != nil {
		return err
	}
	return nil
}

func (s *ExecutionEngineService) transferLineageMetadata(ctx context.Context, task *models.TransferTask, executionID uint, source planner.EndpointSpec, targetLocator, targetParentLocator, targetName string, targetPolicy map[string]interface{}, fieldLineage *executor.TableFieldLineage) commonModels.JSONMap {
	if s == nil || s.executionService == nil || task == nil {
		return nil
	}
	inputs := transferLineageInputs(source)
	outputLocator := strings.TrimSpace(targetLocator)
	if outputLocator == "" {
		outputLocator = targetLineageLocator(targetParentLocator, targetName)
	}
	output := commonExecution.LineageResourceRef{Port: "target", Locator: outputLocator}
	if locator, err := resourcetree.ParseURI(output.Locator); err == nil && locator.ItemID != nil {
		output.ItemID = locator.ItemID
	}
	writeMode := ""
	if targetPolicy != nil {
		if value, ok := targetPolicy["apply_mode"].(string); ok {
			writeMode = strings.ToLower(strings.TrimSpace(value))
		}
	}
	output.WriteMode = writeMode
	facts := commonExecution.LineageFacts{
		SchemaVersion:      commonExecution.LineageFactsSchemaVersion,
		Inputs:             inputs,
		Outputs:            []commonExecution.LineageResourceRef{output},
		Operations:         []commonExecution.LineageOperation{{Kind: "derive", Operator: "transfer", InputPorts: lineageInputPorts(inputs), OutputPorts: []string{"target"}}},
		RuntimeExecutionID: executionIDString(s, ctx, executionID),
	}
	facts.Operations[0].FieldLineageStatus = "unavailable"
	if transferFieldLineageMatchesInputs(fieldLineage, inputs) {
		for i := range facts.Inputs {
			facts.Inputs[i].SchemaSnapshot = fieldLineage.Sources[facts.Inputs[i].Port]
		}
		facts.Outputs[0].SchemaSnapshot = fieldLineage.Target
		facts.Operations[0].FieldLineageStatus = "complete"
		facts.Operations[0].FieldMappings = append([]commonExecution.LineageFieldMapping(nil), fieldLineage.Mappings...)
	}
	return commonModels.JSONMap{"lineage_facts": facts}
}

func transferFieldLineageMatchesInputs(lineage *executor.TableFieldLineage, inputs []commonExecution.LineageResourceRef) bool {
	if lineage == nil || len(lineage.Sources) != len(inputs) || lineage.Target.Validate() != nil {
		return false
	}
	for _, input := range inputs {
		if lineage.Sources[input.Port].Validate() != nil {
			return false
		}
	}
	for _, mapping := range lineage.Mappings {
		if !lineage.Target.HasField(mapping.TargetField) || mapping.OutputPort != "target" {
			return false
		}
		if mapping.Transformation == "generated" {
			if mapping.InputPort != "" || mapping.SourceField != "" {
				return false
			}
		} else if (mapping.Transformation != "direct" && mapping.Transformation != "derived") || !lineage.Sources[mapping.InputPort].HasField(mapping.SourceField) {
			return false
		}
	}
	return true
}

func transferLineageInputs(source planner.EndpointSpec) []commonExecution.LineageResourceRef {
	if source.Query != nil && len(source.Query.Inputs) > 0 {
		inputs := make([]commonExecution.LineageResourceRef, 0, len(source.Query.Inputs))
		for _, queryInput := range source.Query.Inputs {
			inputs = append(inputs, lineageResourceRef(queryInput.Name, queryInput.Locator))
		}
		return inputs
	}
	return []commonExecution.LineageResourceRef{lineageResourceRef("source", source.Locator)}
}

func lineageResourceRef(port, locator string) commonExecution.LineageResourceRef {
	ref := commonExecution.LineageResourceRef{Port: strings.TrimSpace(port), Locator: strings.TrimSpace(locator)}
	if parsed, err := resourcetree.ParseURI(ref.Locator); err == nil && parsed.ItemID != nil {
		ref.ItemID = parsed.ItemID
	}
	return ref
}

func lineageInputPorts(inputs []commonExecution.LineageResourceRef) []string {
	ports := make([]string, 0, len(inputs))
	for _, input := range inputs {
		if port := strings.TrimSpace(input.Port); port != "" {
			ports = append(ports, port)
		}
	}
	return ports
}

func targetLineageLocator(parentURI, name string) string {
	if planner.IsInfraLocatorURI(parentURI) {
		parent, err := planner.ParseInfraLocatorURI(parentURI)
		if err != nil || parent == nil {
			return ""
		}
		switch parent.Type {
		case resourcetree.TypePrefix, resourcetree.TypeDirectory:
		default:
			return ""
		}
		child, err := parent.Child(name, resourcetree.TypeObject)
		if err != nil {
			return ""
		}
		return child.ToURI()
	}
	parent, err := resourcetree.ParseURI(strings.TrimSpace(parentURI))
	if err != nil || parent == nil || parent.EngineID == 0 || strings.TrimSpace(name) == "" {
		return ""
	}
	path := append(append([]string(nil), parent.Path...), strings.TrimSpace(name))
	resourceType := resourcetree.TypeObject
	switch parent.Type {
	case resourcetree.TypeSchema, resourcetree.TypeDatabase:
		resourceType = resourcetree.TypeTable
	case resourcetree.TypeDirectory, resourcetree.TypeDir, resourcetree.TypeRoot:
		resourceType = resourcetree.TypeFile
	}
	return (&resourcetree.ResourceLocator{EngineID: parent.EngineID, Path: path, Type: resourceType}).ToURI()
}

func (s *ExecutionEngineService) writeBoundedExecutionOutputs(ctx context.Context, executionID uint, targetLocator, targetParentLocator, targetName string, rowCount int64) error {
	locator := strings.TrimSpace(targetLocator)
	if locator == "" {
		locator = targetLineageLocator(targetParentLocator, targetName)
	}
	if locator == "" {
		return fmt.Errorf("bounded Transfer execution target locator is empty")
	}
	runtimeExecutionID := executionIDString(s, ctx, executionID)
	if runtimeExecutionID == "" {
		return fmt.Errorf("bounded Transfer execution identity is empty")
	}
	return s.executionService.UpdateExecution(ctx, executionID, map[string]interface{}{
		"metadata": commonModels.JSONMap{"outputs": commonModels.JSONMap{
			"execution_id":   runtimeExecutionID,
			"target_locator": locator,
			"row_count":      rowCount,
		}},
	})
}

func executionIDString(s *ExecutionEngineService, ctx context.Context, id uint) string {
	if s == nil || s.executionService == nil {
		return ""
	}
	execution, err := s.executionService.taskExecutionRepo.GetByID(ctx, int64(id), 0)
	if err != nil || execution == nil {
		return ""
	}
	return execution.ExecutionID
}

func (s *ExecutionEngineService) updateExecutionError(ctx context.Context, task *models.TransferTask, executionID uint, execErr error) {
	if execErr == nil {
		return
	}

	if err := s.executionService.FinishExecution(ctx, executionID, models.ExecutionStatusFailed, execErr, nil); err != nil {
		s.logger.Error("CRITICAL: failed to mark execution as failed - status inconsistency may occur",
			"error", err,
			"execution_id", executionID,
			"task_id", task.ID)
	} else {
		s.logger.Info("execution marked as failed", "execution_id", executionID)
	}

	// FinishExecution advances the execution and owner-task summary atomically
	// when the call carries a bounded execution lease.
}

func (s *ExecutionEngineService) updateTableTransferMetrics(ctx context.Context, executionID uint, recordsRead, recordsWritten int64) {
	if err := s.executionService.UpdateMetrics(ctx, executionID, map[string]interface{}{
		"records_read":    recordsRead,
		"records_written": recordsWritten,
	}); err != nil {
		s.logger.Error("failed to update common transfer execution metrics", "error", err, "execution_id", executionID)
	}
}

func (s *ExecutionEngineService) updateTableTargetRefs(ctx context.Context, executionID uint, refs []format.RelatedRef) {
	if len(refs) == 0 {
		return
	}
	payload := make([]map[string]interface{}, 0, len(refs))
	for _, ref := range refs {
		refPath := strings.TrimSpace(ref.Ref.Path)
		if refPath == "" {
			continue
		}
		payload = append(payload, map[string]interface{}{
			"path":      refPath,
			"role":      strings.TrimSpace(ref.Ref.Role),
			"required":  ref.Required,
			"primary":   ref.Primary,
			"extension": format.NormalizeExtension(filepath.Ext(refPath)),
		})
	}
	if len(payload) == 0 {
		return
	}
	if err := s.executionService.UpdateExecution(ctx, executionID, map[string]interface{}{
		"metadata": map[string]interface{}{
			"target_refs": payload,
		},
	}); err != nil {
		s.logger.Error("failed to update table target refs", "error", err, "execution_id", executionID)
	}
}

func (s *ExecutionEngineService) updateRawCopyMetrics(ctx context.Context, executionID uint, metrics *executor.RawCopyMetrics) {
	if metrics == nil {
		return
	}
	if err := s.executionService.UpdateMetrics(ctx, executionID, map[string]interface{}{
		"records_read":    metrics.RecordsRead,
		"records_written": metrics.RecordsWritten,
		"bytes_read":      metrics.BytesRead,
		"bytes_written":   metrics.BytesWritten,
	}); err != nil {
		s.logger.Error("failed to update raw copy execution metrics", "error", err, "execution_id", executionID)
	}
}

func (s *ExecutionEngineService) updateEncodedRecordExportMetrics(ctx context.Context, executionID uint, metrics *executor.EncodedRecordExportMetrics) {
	if metrics == nil {
		return
	}
	if err := s.executionService.UpdateMetrics(ctx, executionID, map[string]interface{}{
		"records_read": metrics.RecordsRead, "records_written": metrics.RecordsWritten,
		"bytes_read": metrics.BytesRead, "bytes_written": metrics.BytesWritten,
	}); err != nil {
		s.logger.Error("failed to update encoded record export metrics", "error", err, "execution_id", executionID)
	}
}

func (s *ExecutionEngineService) tableProgressCallback(task *models.TransferTask, executionID uint) executor.TableProgressCallback {
	report := s.taskProgressReporter(task)
	return func(ctx context.Context, event executor.TableProgressEvent) error {
		if s.executionService == nil {
			return nil
		}
		checkpointState := map[string]interface{}{
			"version":         "v1",
			"batch_index":     event.BatchIndex,
			"source_offset":   event.SourceOffset,
			"records_read":    event.RecordsRead,
			"records_written": event.RecordsWritten,
			// WriteBatch may only buffer data. The pipeline confirms the
			// complete snapshot after the writer closes successfully.
			"target_committed": event.Final,
			"updated_at":       time.Now().Format(time.RFC3339),
		}
		if event.ResumeMarker != nil {
			checkpointState["resume_marker"] = event.ResumeMarker.Clone()
		}
		if event.CommitMarker != nil {
			checkpointState["commit_marker"] = event.CommitMarker.Clone()
		}
		if event.Final {
			checkpointState["final"] = true
		}
		if err := s.executionService.recordBatchProgress(ctx, executionID, checkpointState, map[string]int64{
			"batch_index": event.BatchIndex, "batch_records": int64(event.BatchRows), "records_read": event.RecordsRead, "records_written": event.RecordsWritten,
		}); err != nil {
			return fmt.Errorf("record batch progress: %w", err)
		}
		report(ctx, runningProgress(event.BatchIndex))
		return nil
	}
}

func (s *ExecutionEngineService) rawCopyProgressCallback(task *models.TransferTask, executionID uint) executor.RawCopyProgressCallback {
	report := s.taskProgressReporter(task)
	return func(ctx context.Context, event executor.RawCopyProgressEvent) error {
		if s.executionService == nil {
			return nil
		}
		checkpointState := map[string]interface{}{
			"version":          "v1",
			"records_read":     event.RecordsRead,
			"records_written":  event.RecordsWritten,
			"bytes_read":       event.BytesRead,
			"bytes_written":    event.BytesWritten,
			"target_committed": true,
			"updated_at":       time.Now().Format(time.RFC3339),
		}
		if event.Final {
			checkpointState["final"] = true
		}
		if err := s.executionService.recordBatchProgress(ctx, executionID, checkpointState, map[string]int64{
			"bytes_read": event.BytesRead, "bytes_written": event.BytesWritten, "records_read": event.RecordsRead, "records_written": event.RecordsWritten,
		}); err != nil {
			return fmt.Errorf("record batch progress: %w", err)
		}
		progress := 99.0
		if event.Final {
			progress = 100
		}
		report(ctx, progress)
		return nil
	}
}

func (s *ExecutionEngineService) encodedRecordExportProgressCallback(task *models.TransferTask, executionID uint) executor.EncodedRecordExportProgressCallback {
	report := s.taskProgressReporter(task)
	return func(ctx context.Context, event executor.EncodedRecordExportProgressEvent) error {
		if s.executionService == nil {
			return nil
		}
		checkpointState := map[string]interface{}{
			"version": "v1", "batch_index": event.BatchIndex, "source_offset": event.SourceOffset,
			"records_read": event.RecordsRead, "records_written": event.RecordsWritten,
			"bytes_read": event.BytesRead, "bytes_written": event.BytesWritten,
			"target_committed": event.Final, "updated_at": time.Now().Format(time.RFC3339),
		}
		if event.Final {
			checkpointState["final"] = true
		}
		if err := s.executionService.recordBatchProgress(ctx, executionID, checkpointState, map[string]int64{
			"batch_index": event.BatchIndex, "batch_records": int64(event.BatchRecords), "records_read": event.RecordsRead, "records_written": event.RecordsWritten, "bytes_read": event.BytesRead, "bytes_written": event.BytesWritten,
		}); err != nil {
			return fmt.Errorf("record batch progress: %w", err)
		}
		progress := runningProgress(event.BatchIndex)
		if event.Final {
			progress = 100
		}
		report(ctx, progress)
		return nil
	}
}

// Execution counters and checkpoints advance every batch. The task only
// displays a percentage, which can stay at 99 for many batches.
func (s *ExecutionEngineService) taskProgressReporter(task *models.TransferTask) func(context.Context, float64) {
	last := -1.0
	return func(ctx context.Context, progress float64) {
		if task == nil || task.ID == 0 || progress == last {
			return
		}
		if err := s.taskRepo.UpdateProgress(ctx, task.ID, progress); err != nil {
			s.logger.Warn("failed to update task progress", "error", err, "task_id", task.ID, "progress", progress)
			return
		}
		last = progress
	}
}

func runningProgress(batchIndex int64) float64 {
	if batchIndex <= 0 {
		return 0
	}
	progress := float64(batchIndex)
	if progress > 99 {
		return 99
	}
	return progress
}

func (s *ExecutionEngineService) triggerMetadataScan(ctx context.Context, task *models.TransferTask, executionID uint, spec planner.TableExportTaskSpec, targetPlan executor.TableTargetPlan, targetRefs []format.RelatedRef) {
	refs := tableTargetRefGroups(targetPlan, targetRefs)
	var targets []string
	if len(refs) == 0 {
		targets = nativeTargetScanTargets(spec.Target)
	}
	s.submitProducedMetadataScan(ctx, task, executionID, commonClient.MetaScanOptions{EngineID: spec.Target.LocatorEngineID(), Targets: targets, RefGroups: refs})
}

func (s *ExecutionEngineService) submitProductionDeepScan(ctx context.Context, task *models.TransferTask, execution *commonExecution.TaskExecution, target planner.EndpointSpec) {
	run, err := s.metaClient.EnsureProductionDeepScan(ctx, task.TenantID, production.Reference{Owner: "transfer", ExecutionID: execution.ExecutionID, ResultID: execution.ExecutionID})
	if err != nil {
		s.updateMetadataScanFeedback(ctx, uint(execution.ID), map[string]interface{}{"status": "pending", "error_code": "production_scan_pending"})
		return
	}
	s.updateMetadataScanFeedback(ctx, uint(execution.ID), map[string]interface{}{
		"execution_id": run.ScanExecutionID, "basic_execution_id": run.BasicScanExecutionID, "engine_id": target.LocatorEngineID(), "targets": nativeTargetScanTargets(target), "status": "submitted",
	})
}

func (s *ExecutionEngineService) triggerRawCopyMetadataScan(ctx context.Context, task *models.TransferTask, executionID uint, spec planner.RawCopyTaskSpec, targetPlan executor.RawCopyEndpointPlan) {
	s.submitProducedMetadataScan(ctx, task, executionID, commonClient.MetaScanOptions{EngineID: spec.Target.LocatorEngineID(), RefGroups: singlePathRefGroups(targetPlan.Path.StringPath())})
}

func (s *ExecutionEngineService) submitProducedMetadataScan(ctx context.Context, task *models.TransferTask, executionID uint, opts commonClient.MetaScanOptions) {
	failure := func(code string) {
		s.updateMetadataScanFeedback(ctx, executionID, map[string]interface{}{"status": "failed", "error_code": code})
	}
	if s.executionService == nil || task == nil || executionID == 0 {
		failure("scan_origin_unavailable")
		return
	}
	parent, err := s.executionService.taskExecutionRepo.GetByID(ctx, int64(executionID), int(task.TenantID))
	if err != nil || parent == nil || parent.Module != commonExecution.ModuleTransfer || parent.TaskType != commonExecution.TaskTypeSync || parent.Status != commonExecution.ExecutionStatusRunning {
		failure("scan_origin_unavailable")
		return
	}
	var outputs map[string]interface{}
	data, err := json.Marshal(parent.Metadata["outputs"])
	if err != nil || json.Unmarshal(data, &outputs) != nil || outputs["execution_id"] != parent.ExecutionID {
		failure("scan_output_unavailable")
		return
	}
	if opts.EngineID == 0 || len(opts.Targets)+len(opts.RefGroups) == 0 {
		failure("scan_output_unavailable")
		return
	}
	outputs["ref_groups"] = opts.RefGroups
	if err := s.executionService.UpdateExecution(ctx, executionID, map[string]interface{}{"metadata": commonModels.JSONMap{"outputs": outputs}}); err != nil {
		failure("scan_output_unavailable")
		return
	}
	if s.metaClient == nil {
		failure("scan_service_unavailable")
		return
	}
	opts.ParentExecutionID, opts.Source = parent.ExecutionID, commonExecution.ModuleTransfer
	opts.ScanDepth, opts.Force, opts.TriggerType = "deep", true, commonExecution.TriggerTypeManual
	run, err := s.metaClient.WithTenantID(task.TenantID).CreateManualScanRun(ctx, opts)
	if err != nil || run == nil || run.ExecutionID == "" {
		failure("scan_submission_failed")
		return
	}
	s.updateMetadataScanExecution(ctx, executionID, run.ExecutionID, opts.EngineID, opts.Targets, len(opts.RefGroups))
}

func (s *ExecutionEngineService) updateMetadataScanExecution(ctx context.Context, executionID uint, scanExecutionID string, engineID uint, targets []string, refGroupCount int) {
	payload := map[string]interface{}{"execution_id": scanExecutionID, "engine_id": engineID, "status": "submitted"}
	if len(targets) > 0 {
		payload["targets"] = targets
	}
	if refGroupCount > 0 {
		payload["ref_group_count"] = refGroupCount
	}
	s.updateMetadataScanFeedback(ctx, executionID, payload)
}

func (s *ExecutionEngineService) updateMetadataScanFeedback(ctx context.Context, executionID uint, payload map[string]interface{}) {
	if executionID == 0 || s.executionService == nil {
		return
	}
	if err := s.executionService.UpdateExecution(ctx, executionID, map[string]interface{}{"metadata": commonModels.JSONMap{"metadata_scan": payload}}); err != nil {
		s.logger.Error("failed to persist metadata scan feedback", "execution_id", executionID, "error", err)
	}
}

func tableTargetRefGroups(target executor.TableTargetPlan, targetRefs []format.RelatedRef) []commonClient.MetaScanRefGroup {
	if target.Kind != executor.TableEndpointEncoded {
		return nil
	}
	if len(targetRefs) > 0 {
		return relatedRefsToMetaScanRefGroups(targetRefs)
	}
	if target.Format == "" {
		return singlePathRefGroups(target.Path.StringPath())
	}
	if _, err := format.GetTableWriterProvider(target.Format); err == nil {
		return singlePathRefGroups(target.Path.StringPath())
	}
	if _, err := format.GetMultiTableWriterProvider(target.Format); err != nil {
		return singlePathRefGroups(target.Path.StringPath())
	}
	return nil
}

func singlePathRefGroups(path string) []commonClient.MetaScanRefGroup {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	return []commonClient.MetaScanRefGroup{
		{
			Primary: path,
			Refs: []commonClient.MetaScanRef{
				{Path: path, Role: contentio.RoleMain, Required: true},
			},
		},
	}
}

func relatedRefsToMetaScanRefGroups(refs []format.RelatedRef) []commonClient.MetaScanRefGroup {
	if len(refs) == 0 {
		return nil
	}
	group := commonClient.MetaScanRefGroup{
		Refs: make([]commonClient.MetaScanRef, 0, len(refs)),
	}
	for _, ref := range refs {
		path := strings.TrimSpace(ref.Ref.Path)
		if path == "" {
			continue
		}
		if ref.Primary {
			group.Primary = path
		}
		group.Refs = append(group.Refs, commonClient.MetaScanRef{
			Path:     path,
			Role:     strings.TrimSpace(ref.Ref.Role),
			Required: ref.Required,
		})
	}
	if group.Primary == "" && len(group.Refs) > 0 {
		group.Primary = group.Refs[0].Path
	}
	if len(group.Refs) == 0 {
		return nil
	}
	return []commonClient.MetaScanRefGroup{group}
}

func nativeTargetScanTargets(endpoint planner.EndpointSpec) []string {
	loc, err := endpoint.ParentResourceLocator()
	if err != nil {
		return nil
	}

	switch loc.Type {
	case resourcetree.TypeSchema, resourcetree.TypeDatabase:
		name := strings.TrimSpace(endpoint.Name)
		if loc.EngineID == 0 || len(loc.Path) == 0 || name == "" {
			return nil
		}
		target := &resourcetree.ResourceLocator{
			EngineID: loc.EngineID,
			Path:     append(loc.Path, name),
			Type:     resourcetree.TypeTable,
		}
		return []string{target.ToURI()}
	}
	return nil
}

func cleanPathValue(value interface{}) string {
	if value == nil {
		return ""
	}
	text := strings.TrimSpace(fmt.Sprintf("%v", value))
	if text == "<nil>" {
		return ""
	}
	return text
}

// Verify the frozen execution before metadata inspection and again before data reads.
func (s *ExecutionEngineService) verifyInfraImportSource(ctx context.Context, current *commonExecution.TaskExecution, locator string) (*commonClient.ManagerImportSource, error) {
	if !planner.IsInfraLocatorURI(locator) {
		return nil, nil
	}
	if current != nil && current.ExecutionConfig["workflow_result"] != nil {
		spec, err := planner.ParseTableExportTaskSpec(current.ExecutionConfig, 1000)
		if err != nil || current.Source != "develop" || current.SourceTaskID != nil || planner.ValidateWorkflowResultExport(spec, uint(current.TenantID)) != nil || locator != spec.Source.Locator {
			return nil, fmt.Errorf("%w: workflow input binding", executor.ErrProtectionPreparation)
		}
		return nil, nil
	}
	deny := func() error {
		return fmt.Errorf("%w: private import source verification failed", executor.ErrProtectionPreparation)
	}
	lease, ok := commonExecution.LeaseFromContext(ctx)
	if !ok || ctx.Err() != nil || current == nil || current.TenantID <= 0 || current.Module != commonExecution.ModuleTransfer || current.TaskType != commonExecution.TaskTypeSync || current.ExecutionBoundary != commonExecution.ExecutionBoundaryBounded || current.Status != commonExecution.ExecutionStatusRunning || current.SourceTaskID == nil || s.importSourceVerifier == nil {
		return nil, deny()
	}
	actualLease, err := commonExecution.LeaseFromExecution(*current)
	if err != nil || lease != actualLease || lease.Attempt <= 0 {
		return nil, deny()
	}

	if err := commonExecution.CopyActorOrigin(&commonExecution.TaskExecution{TenantID: current.TenantID}, current); err != nil {
		return nil, deny()
	}
	taskID, err := commonExecution.ParseSourceTaskIDUint(current.SourceTaskID)
	if err != nil || taskID == 0 {
		return nil, deny()
	}
	request := commonClient.ManagerImportSourceRequest{ExecutionID: current.ExecutionID, TaskID: taskID, PrincipalID: *current.ActorPrincipalID, SourceLocator: locator}
	if request.Validate() != nil {
		return nil, deny()
	}
	result, err := s.importSourceVerifier.VerifyImportSource(ctx, uint(current.TenantID), request)
	if err != nil || result == nil || !result.Matches(uint(current.TenantID), request) {
		return nil, deny()
	}
	return result, nil
}

func (s *ExecutionEngineService) SetObjectArea(area objectstore.ContentArea) { s.objectArea = area }
