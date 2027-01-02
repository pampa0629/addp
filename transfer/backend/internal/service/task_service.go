package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"time"

	commonAPI "github.com/addp/common/api"
	commonAuthorization "github.com/addp/common/authorization"
	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/logger"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/taskprovider"
	"github.com/addp/transfer/internal/config"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/planner"
	"github.com/addp/transfer/internal/protection"
	"github.com/addp/transfer/internal/repository"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrInvalidTaskConfig = errors.New("invalid transfer task config")
var ErrUnsupportedTaskType = errors.New("unsupported transfer task_type")
var ErrDeadLetterNotFound = errors.New("transfer dead-letter record not found")
var ErrTaskDeleteRequiresStopped = errors.New("transfer task must be stopped before deletion")
var ErrTaskDeleteCleanupFailed = errors.New("transfer task-owned resource cleanup failed")
var ErrSchemaChangeNotFound = errors.New("schema change request not found")
var ErrSchemaChangeNotAdditive = errors.New("schema change is not eligible for additive migration")
var ErrSchemaChangeApprovalConflict = errors.New("schema change approval conflicts with current source or mapping")
var ErrSchemaChangeControlUnavailable = errors.New("schema change control is unavailable")
var ErrExportSourceUnavailable = errors.New("export execution source is unavailable")

type ExportExecutionSourceResolver interface {
	ResolveExportExecutionSource(context.Context, string, uint, commonClient.TransferExportSessionReference, string) (*commonClient.ExportExecutionSource, error)
}

type CaptureControl interface {
	Start(ctx context.Context, task *models.TransferTask) (*models.CaptureResource, error)
	Pause(ctx context.Context, task *models.TransferTask) error
	Resume(ctx context.Context, task *models.TransferTask) error
	Stop(ctx context.Context, task *models.TransferTask) error
	Get(ctx context.Context, taskID, tenantID uint) (*models.CaptureResource, error)
	HasStopInitiatedGeneration(ctx context.Context, taskID, tenantID uint) (bool, error)
}

type SchemaChangeInspector func(context.Context, planner.DatabaseCDCTaskSpec, planner.DatabaseCDCBindings, []string) ([]models.SchemaChangeField, error)

type TaskExecutionEngine interface {
	CheckBoundedClaim(context.Context, *commonExecution.TaskExecution) (*time.Time, error)
	ExecuteExecution(ctx context.Context, executionID uint) error
	PrepareReplayExecution(ctx context.Context, tenantID uint, taskConfig map[string]interface{}, request ReplayExecutionRequest, executionApplyIdentity string) (*ReplayExecutionPreparation, error)
}

func (s *TaskService) SetTopicReadChecker(check func(context.Context, string, plugin.EngineCatalogPath) error) {
	s.checkTopicRead = check
}

// TaskService 任务服务
type TaskService struct {
	initialProtectionSync func(context.Context, int64) error

	checkTopicRead      func(context.Context, string, plugin.EngineCatalogPath) error
	cdcSourceAuthorize  func(context.Context, uint, uint, commonClient.CDCCaptureSourceRequest) (*commonClient.CDCCaptureSourceConnection, error)
	cdcApprovalScope    CDCTargetScopeReader
	objectAuthorization transferObjectAuthorizationIssuer
	roleProtection      *RoleProtectionService
	taskAuthorizer      TaskSubjectAuthorizer
	configChecker       *TaskConfigCheckService
	configDrafter       *TaskConfigDraftService
	db                  *gorm.DB
	taskRepo            *repository.TaskRepository
	deadLetterRepo      *repository.DeadLetterRepository
	schemaChangeRepo    *repository.SchemaChangeRequestRepository
	executionService    *ExecutionService // 使用统一执行服务
	executionEngine     TaskExecutionEngine
	cfg                 *config.Config
	captureControl      CaptureControl
	taskCleanup         TaskOwnedResourceCleanup
	engineDescriptor    protection.EngineDescriptorGetter
	engineResolver      planner.EngineResolver
	schemaInspector     SchemaChangeInspector
	metaClient          *commonClient.MetaClient
	exportSource        ExportExecutionSourceResolver
	logger              *slog.Logger
}

// SetInitialProtectionSync lets the monolith join the owner runner before
// enqueueing. Never hold a claim or an acknowledgement barrier across the wait.
func (s *TaskService) SetInitialProtectionSync(initialized func(context.Context, int64) (bool, error), wait func(context.Context, int64) error) {
	s.initialProtectionSync = func(ctx context.Context, tenant int64) error {
		ready, err := initialized(ctx, tenant)
		if err != nil {
			return dataprotection.ErrNotReady
		}
		if ready {
			return nil
		}
		waitCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if err := wait(waitCtx, tenant); err != nil {
			return dataprotection.ErrNotReady
		}
		// WaitForTenant also returns after a failed sync. The persisted
		// checkpoint is authoritative, including for an empty initial feed.
		if ready, err := initialized(waitCtx, tenant); err != nil || !ready || waitCtx.Err() != nil {
			return dataprotection.ErrNotReady
		}
		return nil
	}
}

func (s *TaskService) prepareInitialProtection(ctx context.Context, tenant uint) error {
	if s.initialProtectionSync == nil {
		return nil
	}
	return s.initialProtectionSync(ctx, int64(tenant))
}

func (s *TaskService) SetExportExecutionSourceResolver(resolver ExportExecutionSourceResolver) {
	s.exportSource = resolver
}

func (s *TaskService) SetCaptureControl(control CaptureControl) {
	s.captureControl = control
}

func (s *TaskService) SetTaskOwnedResourceCleanup(cleanup TaskOwnedResourceCleanup) {
	s.taskCleanup = cleanup
}

func (s *TaskService) SetEngineDescriptorLookup(lookup protection.EngineDescriptorGetter) {
	s.engineDescriptor = lookup
}

func (s *TaskService) SetEngineResolver(resolver planner.EngineResolver) {
	s.engineResolver = resolver
}

func (s *TaskService) SetSchemaChangeInspector(inspector SchemaChangeInspector) {
	s.schemaInspector = inspector
}

// NewTaskService 创建任务服务
func NewTaskService(
	db *gorm.DB,
	executionEngine TaskExecutionEngine,
	cfg *config.Config,
) *TaskService {
	return &TaskService{
		db:               db,
		taskRepo:         repository.NewTaskRepository(db),
		deadLetterRepo:   repository.NewDeadLetterRepository(db),
		schemaChangeRepo: repository.NewSchemaChangeRequestRepository(db),
		executionEngine:  executionEngine,
		cfg:              cfg,
		logger:           logger.With("component", "task_service"),
	}
}

// SetMetaClient shares the process's tenant-scoped token provider.
func (s *TaskService) SetMetaClient(meta *commonClient.MetaClient) {
	s.metaClient = meta
}

// ListDeadLetters 返回认证租户下 owner task 的安全 DLQ 控制索引。
func (s *TaskService) ListDeadLetters(ctx context.Context, taskID, tenantID uint, request models.DeadLetterListRequest) ([]models.DeadLetterView, int64, error) {
	if _, err := s.GetTask(ctx, taskID, tenantID); err != nil {
		return nil, 0, err
	}
	deadLetters, total, err := s.deadLetterRepo.ListByTask(ctx, tenantID, taskID, request)
	if err != nil {
		return nil, 0, err
	}
	views := make([]models.DeadLetterView, 0, len(deadLetters))
	for _, deadLetter := range deadLetters {
		views = append(views, models.NewDeadLetterView(deadLetter))
	}
	return views, total, nil
}

// GetDeadLetter 返回 owner task 下单条安全 DLQ 控制索引。
func (s *TaskService) GetDeadLetter(ctx context.Context, taskID, tenantID uint, identity string) (*models.DeadLetterView, error) {
	if _, err := s.GetTask(ctx, taskID, tenantID); err != nil {
		return nil, err
	}
	deadLetter, err := s.deadLetterRepo.GetByTask(ctx, tenantID, taskID, identity)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDeadLetterNotFound
		}
		return nil, err
	}
	view := models.NewDeadLetterView(*deadLetter)
	return &view, nil
}

// SetExecutionService 设置执行服务（在创建后注入，避免循环依赖）
func (s *TaskService) SetExecutionService(executionService *ExecutionService) {
	s.executionService = executionService
	executionService.prepareRoleExecution = s.authorizeRoleExecution
}

// CreateTask 创建任务
func (s *TaskService) CreateTask(ctx context.Context, req *models.CreateTaskRequest, tenantID, userID uint) (*models.TransferTask, error) {
	s.logger.Info("creating task", "name", req.Name, "tenant_id", tenantID)

	batchSize := req.BatchSize
	if batchSize == 0 {
		batchSize = 1000
	}
	if err := s.validateTaskConfig(ctx, tenantID, req.Config, batchSize); err != nil {
		return nil, err
	}
	boundary, _ := planner.TaskRuntimeBoundary(req.Config)
	schedule := strings.TrimSpace(req.Schedule)
	enabled := false
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	if schedule == "" {
		enabled = false
	}
	if boundary == planner.RuntimeBoundaryContinuous && (schedule != "" || enabled) {
		return nil, fmt.Errorf("%w: continuous tasks do not support task-owned schedules", ErrInvalidTaskConfig)
	}
	nextRunAt, err := transferTaskNextRunAt(schedule, enabled, time.Now())
	if err != nil {
		return nil, err
	}

	// 构建任务对象
	task := &models.TransferTask{
		Name:         req.Name,
		Description:  req.Description,
		TaskType:     req.TaskType,
		Config:       req.Config,
		Schedule:     schedule,
		BatchSize:    batchSize,
		Status:       models.TaskStatusIdle,
		DesiredState: models.TaskDesiredStateStopped,
		Progress:     0,
		Enabled:      enabled,
		NextRunAt:    nextRunAt,
		TenantID:     tenantID,
		CreatedBy:    &userID,
	}

	// 处理 auto_scan_metadata 字段
	if req.AutoScanMetadata != nil {
		task.AutoScanMetadata = *req.AutoScanMetadata
	} else {
		task.AutoScanMetadata = true // 默认为 true
	}

	if err := normalizeTransferTaskType(&task.TaskType); err != nil {
		return nil, err
	}

	if err := s.validateRoleTask(ctx, task); err != nil {
		return nil, err
	}
	if err := s.authorizeSchedule(ctx, task); err != nil {
		return nil, err
	}

	// 创建任务
	if err := s.taskRepo.Create(task); err != nil {
		s.logger.Error("failed to create task", "error", err)
		return nil, fmt.Errorf("failed to create task: %w", err)
	}

	s.logger.Info("task created successfully", "task_id", task.ID)
	return task, nil
}

// GetTask 获取任务
func (s *TaskService) GetTask(ctx context.Context, id, tenantID uint) (*models.TransferTask, error) {
	task, err := s.taskRepo.GetByID(id)
	if err != nil {
		return nil, err
	}

	// 检查租户权限
	if task.TenantID != tenantID {
		return nil, commonAPI.ErrNotFound
	}
	s.attachCaptureSummary(ctx, task)

	return task, nil
}

func (s *TaskService) attachCaptureSummary(ctx context.Context, task *models.TransferTask) {
	if task == nil || s.captureControl == nil || !planner.IsDatabaseCDCTaskConfig(task.Config) {
		return
	}
	resource, err := s.captureControl.Get(ctx, task.ID, task.TenantID)
	if err == nil {
		task.Capture = models.NewCaptureSummary(resource)
	}
}

// UpdateTask 更新任务
func (s *TaskService) UpdateTask(ctx context.Context, id, tenantID uint, req *models.UpdateTaskRequest) (*models.TransferTask, error) {
	var result *models.TransferTask
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var task models.TransferTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND tenant_id = ?", id, tenantID).First(&task).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return commonAPI.ErrNotFound
			}
			return err
		}
		scoped := *s
		scoped.db = tx
		scoped.taskRepo = repository.NewTaskRepository(tx)
		var err error
		result, err = scoped.updateTaskDefinition(ctx, &task, req)
		return err
	})
	return result, err
}

func (s *TaskService) updateTaskDefinition(ctx context.Context, task *models.TransferTask, req *models.UpdateTaskRequest) (*models.TransferTask, error) {
	id, tenantID := task.ID, task.TenantID
	if task.CDCBufferLoss != nil {
		return nil, repository.ErrCDCBufferPositionLost
	}
	// 运行中的任务需要先停止才能更新
	if task.Status == models.TaskStatusRunning {
		return nil, fmt.Errorf("cannot update task in %s status", task.Status)
	}
	if s.captureControl != nil {
		terminal, err := s.captureControl.HasStopInitiatedGeneration(ctx, id, tenantID)
		if err != nil {
			return nil, err
		}
		if terminal {
			return nil, repository.ErrCaptureTerminal
		}
		if req.Config != nil && planner.IsDatabaseCDCTaskConfig(task.Config) {
			if _, err := s.captureControl.Get(ctx, id, tenantID); err == nil {
				return nil, fmt.Errorf("database CDC config is immutable after capture generation creation")
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, err
			}
		}
	}

	effectiveConfig := task.Config
	if req.Config != nil {
		effectiveConfig = req.Config
	}
	effectiveBatchSize := task.BatchSize
	if req.BatchSize != nil {
		effectiveBatchSize = *req.BatchSize
	}
	if err := s.validateTaskConfig(ctx, tenantID, effectiveConfig, effectiveBatchSize); err != nil {
		return nil, err
	}
	effectiveBoundary, _ := planner.TaskRuntimeBoundary(effectiveConfig)

	// 更新字段
	if req.Name != nil {
		task.Name = *req.Name
	}
	if req.Description != nil {
		task.Description = *req.Description
	}
	if req.TaskType != nil {
		task.TaskType = *req.TaskType
		if err := normalizeTransferTaskType(&task.TaskType); err != nil {
			return nil, err
		}
	}
	if req.Config != nil {
		task.Config = req.Config
	}
	if req.Schedule != nil {
		task.Schedule = strings.TrimSpace(*req.Schedule)
	}
	if req.BatchSize != nil {
		task.BatchSize = *req.BatchSize
	}
	if req.Enabled != nil {
		task.Enabled = *req.Enabled
	}
	if task.Schedule == "" {
		task.Enabled = false
	}
	if effectiveBoundary == planner.RuntimeBoundaryContinuous && (task.Schedule != "" || task.Enabled) {
		return nil, fmt.Errorf("%w: continuous tasks do not support task-owned schedules", ErrInvalidTaskConfig)
	}
	if req.AutoScanMetadata != nil {
		task.AutoScanMetadata = *req.AutoScanMetadata
	}
	nextRunAt, err := transferTaskNextRunAt(task.Schedule, task.Enabled, time.Now())
	if err != nil {
		return nil, err
	}
	task.NextRunAt = nextRunAt
	if err := s.validateRoleTask(ctx, task); err != nil {
		return nil, err
	}
	if err := s.authorizeSchedule(ctx, task); err != nil {
		return nil, err
	}

	if err := s.taskRepo.Update(task); err != nil {
		return nil, fmt.Errorf("failed to update task: %w", err)
	}

	s.logger.Info("task updated", "task_id", id)
	return task, nil
}

func normalizeTransferTaskType(taskType *string) error {
	if taskType == nil || strings.TrimSpace(*taskType) == "" {
		return fmt.Errorf("%w: task_type must be sync", ErrUnsupportedTaskType)
	}
	*taskType = strings.TrimSpace(*taskType)
	if *taskType != commonExecution.TaskTypeSync {
		return fmt.Errorf("%w: %s", ErrUnsupportedTaskType, *taskType)
	}
	return nil
}

func validateNewTaskConfig(config map[string]interface{}, batchSize int) error {
	if _, err := models.SourceProtectionChoices(config); err != nil {
		return err
	}
	boundary, boundaryErr := planner.TaskRuntimeBoundary(config)
	if boundaryErr != nil {
		return fmt.Errorf("%w: %v", ErrInvalidTaskConfig, boundaryErr)
	}
	if boundary == planner.RuntimeBoundaryContinuous {
		if _, cdcErr := planner.ParseDatabaseCDCTaskSpec(config); cdcErr == nil {
			return nil
		} else if _, kafkaErr := planner.ParseContinuousTaskSpec(config); kafkaErr == nil {
			return nil
		} else {
			return fmt.Errorf("%w: continuous_kafka=%v; database_cdc=%v", ErrInvalidTaskConfig, kafkaErr, cdcErr)
		}
	}
	if _, err := planner.ParseRawCopyTaskSpec(config); err == nil {
		return nil
	} else {
		rawErr := err
		if _, recordErr := planner.ParseEncodedRecordExportTaskSpec(config, batchSize); recordErr == nil {
			return nil
		} else if _, tableErr := planner.ParseTableExportTaskSpec(config, batchSize); tableErr == nil {
			return nil
		} else {
			return fmt.Errorf("%w: table=%v; encoded_record_export=%v; raw_copy=%v", ErrInvalidTaskConfig, tableErr, recordErr, rawErr)
		}
	}
}

func (s *TaskService) validateTaskConfig(ctx context.Context, tenantID uint, config map[string]interface{}, batchSize int) error {
	if _, present := config["workflow_result"]; present {
		return ErrInvalidTaskConfig
	}
	if _, present := config["object_source"]; present {
		return ErrInvalidTaskConfig
	}
	if _, present := config["filegdb_source"]; present {
		return ErrInvalidTaskConfig
	}
	if err := validateNewTaskConfig(config, batchSize); err != nil {
		return err
	}
	resolver := planner.DescriptorEngineResolver{Context: ctx, TenantID: tenantID, Lookup: s.engineDescriptor}
	if spec, err := planner.ParseTableExportTaskSpec(config, batchSize); err == nil && spec.Source.Query != nil {
		if err := planner.ValidateTableQuerySourceBinding(spec, resolver); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidTaskConfig, err)
		}
	}
	spec, err := planner.ParseDatabaseCDCTaskSpec(config)
	if err != nil {
		return nil
	}
	if _, err := planner.ResolveDatabaseCDCBindings(spec, resolver); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidTaskConfig, err)
	}
	return nil
}

// DeleteTask 删除任务
func (s *TaskService) DeleteTask(ctx context.Context, id, tenantID uint) error {
	task, err := s.GetTask(ctx, id, tenantID)
	if err != nil {
		return err
	}

	// 只有非运行中的任务才能删除
	if task.Status == models.TaskStatusRunning {
		return ErrTaskDeleteRequiresStopped
	}
	if s.taskCleanup == nil {
		return ErrTaskDeleteCleanupFailed
	}
	if _, err := s.taskCleanup.DeleteTaskAndOwnedResources(ctx, task, repository.TaskDefinitionDeleteSoft); err != nil {
		if errors.Is(err, repository.ErrTaskDeletionRuntimeActive) {
			return ErrTaskDeleteRequiresStopped
		}
		return fmt.Errorf("%w: %v", ErrTaskDeleteCleanupFailed, err)
	}

	s.logger.Info("task deleted", "task_id", id)
	return nil
}

// ListTasks 列出任务
func (s *TaskService) ListTasks(ctx context.Context, tenantID uint, req *models.ListTasksRequest) ([]models.TransferTask, int64, error) {
	if req.Page == 0 {
		req.Page = 1
	}
	if req.PageSize == 0 {
		req.PageSize = 20
	}

	filters := make(map[string]interface{})
	if req.ChangeDetection != "" {
		if req.ChangeDetection != "cdc" || req.RuntimeBoundary == "bounded" {
			return nil, 0, ErrInvalidTaskConfig
		}
		filters["change_detection"] = req.ChangeDetection
	}
	if req.Status != nil {
		filters["status"] = *req.Status
	}
	if req.TaskType != "" {
		if req.TaskType != commonExecution.TaskTypeSync {
			return nil, 0, fmt.Errorf("%w: %s", ErrUnsupportedTaskType, req.TaskType)
		}
		filters["task_type"] = req.TaskType
	}
	if req.RuntimeBoundary != "" {
		if req.RuntimeBoundary != "bounded" && req.RuntimeBoundary != planner.RuntimeBoundaryContinuous {
			return nil, 0, fmt.Errorf("%w: unsupported runtime_boundary %q", ErrInvalidTaskConfig, req.RuntimeBoundary)
		}
		filters["runtime_boundary"] = req.RuntimeBoundary
	}

	tasks, total, err := s.taskRepo.List(tenantID, filters, req.Page, req.PageSize)
	if err != nil {
		return nil, 0, err
	}
	for index := range tasks {
		s.attachCaptureSummary(ctx, &tasks[index])
	}
	return tasks, total, nil
}

// GetTaskStatistics 获取任务统计
func (s *TaskService) GetTaskStatistics(ctx context.Context, tenantID uint) (*models.TaskStatistics, error) {
	return s.taskRepo.GetStatistics(tenantID)
}

// StartTask 启动任务（立即执行）
func (s *TaskService) StartTask(ctx context.Context, id, tenantID, userID uint) (*models.TaskExecution, error) {
	return s.StartTaskWithContext(ctx, id, tenantID, userID, commonExecution.TriggerTypeManual, commonExecution.ModuleTransfer, nil)
}

// CreateAdHocExecution creates a bounded sync execution without a persistent
// Transfer task definition. The execution config is the complete frozen input.
func (s *TaskService) CreateAdHocExecution(
	ctx context.Context,
	req *models.CreateAdHocExecutionRequest,
	sourceModule string,
	tenantID uint,
) (*models.CreateAdHocExecutionResponse, error) {
	if s == nil || s.executionService == nil || req == nil || tenantID == 0 {
		return nil, fmt.Errorf("%w: ad-hoc execution context is incomplete", ErrInvalidTaskConfig)
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidTaskConfig)
	}
	source := strings.TrimSpace(sourceModule)
	if commonAuthorization.ValidateOwnerModuleName(source) != nil {
		return nil, fmt.Errorf("%w: source module is required", ErrInvalidTaskConfig)
	}
	executionID := uuid.NewString()
	var triggeredBy *int
	if req.ExportSession != nil {
		if (source != "manager" && source != "develop") || req.ExportSession.Validate() != nil {
			return nil, fmt.Errorf("%w: invalid export source reference", ErrInvalidTaskConfig)
		}
		digest, err := commonClient.ExportRequestDigest(req)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid export digest", ErrInvalidTaskConfig)
		}
		if s.exportSource == nil {
			return nil, ErrExportSourceUnavailable
		}
		provenance, err := s.exportSource.ResolveExportExecutionSource(ctx, source, tenantID, *req.ExportSession, digest)
		if err != nil {
			if status, ok := commonClient.TenantAPIStatusCode(err); ok && (status == 400 || status == 403 || status == 404) {
				return nil, commonAPI.ErrForbidden
			}
			return nil, ErrExportSourceUnavailable
		}
		if provenance == nil || provenance.TenantID != tenantID || provenance.UserID == 0 || int(provenance.UserID) <= 0 {
			return nil, commonAPI.ErrForbidden
		}
		actor := int(provenance.UserID)
		triggeredBy = &actor
		executionID = req.ExportSession.ExecutionID
	}
	configBytes, err := json.Marshal(req.Config)
	if err != nil {
		return nil, fmt.Errorf("%w: encode config: %v", ErrInvalidTaskConfig, err)
	}
	config := map[string]interface{}{}
	if err := json.Unmarshal(configBytes, &config); err != nil {
		return nil, fmt.Errorf("%w: decode config: %v", ErrInvalidTaskConfig, err)
	}
	target := req.Config.Target
	fileGDBArchive := planner.IsFileGDBArchiveTarget(target.Format, target.Locator, target.ParentLocator)
	if fileGDBArchive {
		actor := req.FileGDBActor
		if source != commonExecution.ModuleManager || req.ExportSession == nil || actor == nil || triggeredBy == nil ||
			actor.PrincipalID != int64(*triggeredBy) || actor.TenantMembershipID <= 0 || actor.AuthorizationVersion <= 0 ||
			req.AutoScanMetadata || req.ExecutionAuthorization != nil {
			return nil, commonAPI.ErrForbidden
		}
		if req.Config.FileGDBSource == nil {
			return nil, ErrInvalidTaskConfig
		}
	} else if req.Config.FileGDBSource != nil || req.FileGDBActor != nil {
		return nil, ErrInvalidTaskConfig
	}
	batchSize := req.BatchSize
	if batchSize <= 0 {
		batchSize = 1000
	}
	if req.Config.WorkflowResult != nil {
		if source != "develop" || req.ExportSession == nil || req.ExecutionAuthorization != nil || req.FileGDBActor != nil || req.AutoScanMetadata {
			return nil, commonAPI.ErrForbidden
		}
		spec, err := planner.ParseTableExportTaskSpec(config, batchSize)
		if err != nil || planner.ValidateWorkflowResultExport(spec, tenantID) != nil || !time.Now().Before(req.Config.WorkflowResult.ExpiresAt) {
			return nil, ErrInvalidTaskConfig
		}
	} else if fileGDBArchive {
		if _, err := planner.ParseTableExportTaskSpec(config, batchSize); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidTaskConfig, err)
		}
	} else if err := s.validateTaskConfig(ctx, tenantID, config, batchSize); err != nil {
		return nil, err
	}
	boundary, err := planner.TaskRuntimeBoundary(config)
	if err != nil || boundary != commonExecution.ExecutionBoundaryBounded {
		return nil, fmt.Errorf("%w: ad-hoc execution must be bounded", ErrInvalidTaskConfig)
	}
	now := time.Now()
	record := &commonExecution.TaskExecution{
		TenantID: int(tenantID), ExecutionID: executionID, Module: commonExecution.ModuleTransfer,
		TaskType: commonExecution.TaskTypeSync, Source: source,
		Status: commonExecution.ExecutionStatusPending, Progress: 0,
		ExecutionBoundary: commonExecution.ExecutionBoundaryBounded, MaxAttempts: 1,
		TriggerType: commonExecution.TriggerTypeManual, TriggeredBy: triggeredBy,
		ExecutionConfig: config,
		Metadata: commonModels.JSONMap{"ad_hoc": commonModels.JSONMap{
			"name": name, "batch_size": batchSize, "auto_scan_metadata": req.AutoScanMetadata,
		}},
		CreatedAt: now, UpdatedAt: now,
	}
	if req.ExportSession != nil {
		record.Metadata[models.ExportProtectionMetadataKey] = &models.ExportProtectionReceipt{}
	}
	if fileGDBArchive {
		actor := req.FileGDBActor
		record.ActorPrincipalID = &actor.PrincipalID
		record.ActorTenantMembershipID = &actor.TenantMembershipID
		record.IssuedAuthorizationVersion = &actor.AuthorizationVersion
	}
	choices, err := models.SourceProtectionChoices(config)
	if err != nil {
		return nil, err
	}
	if len(choices) > 0 {
		if req.ExportSession == nil || source != "develop" || req.ExecutionAuthorization == nil {
			return nil, dataprotection.ErrRoleOptionIneligible
		}
		if err := attachRoleAuthorization(record, req.ExecutionAuthorization); err != nil {
			return nil, err
		}
	} else if req.ExecutionAuthorization != nil {
		return nil, dataprotection.ErrRoleOptionUnavailable
	}
	if err := s.prepareInitialProtection(ctx, tenantID); err != nil {
		return nil, err
	}
	if err := s.executionService.taskExecutionRepo.Create(ctx, record); err != nil {
		return nil, fmt.Errorf("create ad-hoc transfer execution: %w", err)
	}
	return &models.CreateAdHocExecutionResponse{ExecutionID: record.ExecutionID, Status: record.Status}, nil
}

func (s *TaskService) BindFileGDBExportAuthorization(ctx context.Context, tenant uint, id string, issued *commonClient.IssuedFileGDBExportAuthorization) error {
	if s == nil || s.taskRepo == nil {
		return ErrExportSourceUnavailable
	}
	return s.taskRepo.BindFileGDBExportAuthorization(ctx, tenant, id, issued)
}

// ReplayTask 为业务 Kafka continuous owner task 创建独立 bounded replay execution。
// 它不 claim owner task、不修改 desired_state/status/last_execution，也不创建 sync state。
func (s *TaskService) ReplayTask(ctx context.Context, id, tenantID, userID uint, req models.ReplayTaskRequest) (*models.TaskExecution, error) {
	if s.executionEngine == nil || s.executionService == nil {
		return nil, ErrReplayRuntimeUnavailable
	}
	task, err := s.GetTask(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	if err := normalizeTransferTaskType(&task.TaskType); err != nil {
		return nil, err
	}
	ranges := make([]planner.ReplayOffsetRange, len(req.Ranges))
	for i, replayRange := range req.Ranges {
		ranges[i] = planner.ReplayOffsetRange{
			Partition: replayRange.Partition, StartOffset: replayRange.StartOffset, EndOffset: replayRange.EndOffset,
		}
	}
	applyIdentity := uuid.NewString()
	for applyIdentity == task.ApplyIdentity {
		applyIdentity = uuid.NewString()
	}
	now := time.Now()
	triggeredBy := int(userID)
	executionRecord := &commonExecution.TaskExecution{
		TenantID: int(task.TenantID), ExecutionID: uuid.NewString(), Module: commonExecution.ModuleTransfer,
		TaskType: commonExecution.TaskTypeSync, Source: commonExecution.ModuleTransfer,
		SourceTaskID: commonExecution.NewSourceTaskIDFromUint(task.ID), SourceTaskName: &task.Name,
		Status: commonExecution.ExecutionStatusPending, TriggerType: commonExecution.TriggerTypeManual,
		ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
		TriggeredBy:       &triggeredBy,
		CreatedAt:         now, UpdatedAt: now,
	}
	if err := commonExecution.ApplyUserOrigin(ctx, executionRecord); err != nil {
		return nil, err
	}
	if err := s.authorizeTopic(ctx, task.Config); err != nil {
		return nil, err
	}
	if err := s.prepareInitialProtection(ctx, task.TenantID); err != nil {
		return nil, err
	}
	preparation, err := s.executionEngine.PrepareReplayExecution(ctx, task.TenantID, task.Config, ReplayExecutionRequest{
		Ranges: ranges,
		Target: planner.ReplayTargetSpec{ParentLocator: req.Target.ParentLocator, Name: req.Target.Name},
	}, applyIdentity)
	if err != nil {
		return nil, err
	}
	// Retention inspection may outlive the initiating grant. Do not persist
	// its offsets or enqueue work after the user has lost access.
	if err := s.authorizeTopic(ctx, task.Config); err != nil {
		return nil, err
	}
	executionRecord.ExecutionConfig, executionRecord.Metadata = preparation.ExecutionConfig, preparation.Metadata
	if err := s.executionService.taskExecutionRepo.Create(ctx, executionRecord); err != nil {
		return nil, fmt.Errorf("create bounded replay execution: %w", err)
	}
	return s.executionService.convertToTransferExecution(executionRecord), nil
}

// StartTaskWithContext 启动任务并记录统一任务体系上下文。
func (s *TaskService) StartTaskWithContext(ctx context.Context, id, tenantID, userID uint, triggerType string, source string, parentExecutionID *string) (*models.TaskExecution, error) {
	return s.startTaskWithContext(ctx, id, tenantID, userID, triggerType, source, parentExecutionID, "", nil, nil)
}

// StartTaskWithExecutionParameters starts a TaskProvider execution after its
// execution inputs have been resolved by Orchestrator.
func (s *TaskService) StartTaskWithExecutionParameters(
	ctx context.Context,
	id, tenantID, userID uint,
	triggerType, source string,
	parentExecutionID *string,
	dispatchID string,
	parameters map[string]interface{},
) (*models.TaskExecution, error) {
	return s.startTaskWithContext(ctx, id, tenantID, userID, triggerType, source, parentExecutionID, dispatchID, parameters, nil)
}

func (s *TaskService) startTaskWithContext(
	ctx context.Context,
	id, tenantID, userID uint,
	triggerType, source string,
	parentExecutionID *string,
	dispatchID string,
	parameters map[string]interface{},
	review *models.RunApproval,
) (*models.TaskExecution, error) {
	s.logger.Info("starting task", "task_id", id)

	// 1. 检查任务存在性和权限
	task, err := s.GetTask(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	if review != nil {
		if err := validateRunApprovalTask(task, review); err != nil {
			return nil, err
		}
	}

	// 2. 启动前再次校验，阻止历史旧 JSON 任务进入 worker。
	if err := normalizeTransferTaskType(&task.TaskType); err != nil {
		return nil, err
	}
	isDatabaseCDC := planner.IsDatabaseCDCTaskConfig(task.Config)
	if isDatabaseCDC && task.Status == models.TaskStatusBlocked {
		if task.CDCBufferLoss != nil {
			return nil, repository.ErrCDCBufferPositionLost
		}
		return nil, ErrCDCSchemaChangeBlocked
	}
	if isDatabaseCDC && s.captureControl != nil {
		terminal, err := s.captureControl.HasStopInitiatedGeneration(ctx, id, tenantID)
		if err != nil {
			return nil, err
		}
		if terminal {
			return nil, repository.ErrCaptureTerminal
		}
	}
	if err := s.validateTaskConfig(ctx, tenantID, task.Config, task.BatchSize); err != nil {
		return nil, err
	}

	boundary, err := planner.TaskRuntimeBoundary(task.Config)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidTaskConfig, err)
	}
	normalizedTriggerType, err := commonExecution.NormalizeTriggerType(triggerType)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(source) == "" {
		source = commonExecution.ModuleTransfer
	}
	contract := TransferTaskExecutionContract(task.Config)
	if err := taskprovider.ValidateExecutionParameters(contract.InputSchema, parameters, taskprovider.ParameterValidationOptions{}); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidTaskConfig, err)
	}
	targetOverride, hasTargetOverride, err := executionTargetOverride(parameters)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidTaskConfig, err)
	}
	if hasTargetOverride &&
		(source != commonExecution.ModuleOrchestrator || parentExecutionID == nil || strings.TrimSpace(*parentExecutionID) == "") {
		return nil, fmt.Errorf("%w: target overrides require an Orchestrator parent execution", ErrInvalidTaskConfig)
	}
	if parentExecutionID != nil || source == commonExecution.ModuleOrchestrator || dispatchID != "" {
		if parentExecutionID == nil || source != commonExecution.ModuleOrchestrator || !commonExecution.ValidDispatchID(dispatchID) || boundary != commonExecution.ExecutionBoundaryBounded {
			return nil, commonAPI.ErrForbidden
		}
	}
	executionConfig := task.Config
	if hasTargetOverride {
		executionConfig, err = resolveTargetOverrideExecutionConfig(task.Config, task.BatchSize, targetOverride)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidTaskConfig, err)
		}
	}
	now := time.Now()
	triggeredBy := int(userID)
	executionRecord := &commonExecution.TaskExecution{
		TenantID: int(task.TenantID), ExecutionID: uuid.New().String(), Module: commonExecution.ModuleTransfer,
		TaskType: commonExecution.TaskTypeSync, Source: source, SourceTaskID: commonExecution.NewSourceTaskIDFromUint(id),
		SourceTaskName: &task.Name, ParentExecutionID: parentExecutionID, Status: commonExecution.ExecutionStatusPending,
		TriggerType: normalizedTriggerType, TriggeredBy: &triggeredBy, ExecutionConfig: executionConfig,
		ExecutionBoundary: boundary,
		CreatedAt:         now, UpdatedAt: now,
	}
	if parentExecutionID == nil {
		if err := commonExecution.ApplyUserOrigin(ctx, executionRecord); err != nil {
			return nil, err
		}
	}
	if boundary == commonExecution.ExecutionBoundaryBounded {
		if err := s.prepareInitialProtection(ctx, task.TenantID); err != nil {
			return nil, err
		}
	}
	objectImport, err := s.prepareObjectExecution(ctx, task, executionRecord)
	if err != nil {
		return nil, err
	}
	if err := s.authorizeRoleExecution(ctx, task, executionRecord); err != nil {
		return nil, err
	}
	if hasTargetOverride {
		executionRecord.MaxAttempts = 1
		executionRecord.Metadata = commonModels.JSONMap{"execution_inputs": map[string]any{"target_locator": targetOverride}}
	}
	if boundary == planner.RuntimeBoundaryContinuous {
		if task.Schedule != "" || task.Enabled {
			return nil, fmt.Errorf("continuous tasks do not support task-owned schedules")
		}
		if !isDatabaseCDC {
			if err := s.authorizeTopic(ctx, task.Config); err != nil {
				return nil, err
			}
		}
		if isDatabaseCDC {
			target, err := cdcTargetBinding(task)
			if err != nil {
				return nil, err
			}
			if s.engineDescriptor == nil {
				return nil, ErrTaskAuthorizationUnavailable
			}
			engine, err := s.engineDescriptor(ctx, tenantID, target.EngineID)
			if err != nil {
				return nil, err
			}
			if engine == nil || engine.ID != target.EngineID || engine.Version <= 0 {
				return nil, commonAPI.ErrForbidden
			}
			target.EngineVersion = engine.Version
			facts, _ := ctx.Value(protectionAuthContextKey{}).(commonAuthorization.AuthContext)
			admission := repository.CDCStartAdmission{Target: target, CanExecute: commonAuthorization.HasContextPermissions(facts, "transfer.task.execute")}
			if executionRecord.ActorPrincipalID != nil {
				admission.StarterID = *executionRecord.ActorPrincipalID
			}
			if err := admission.Check(s.db.WithContext(ctx), task, false); err != nil {
				return nil, err
			}
			ctx = repository.WithCDCStartAdmission(ctx, admission)
		}
		// Wait only after admission, before creating capture resources or an execution.
		if err := s.prepareInitialProtection(ctx, task.TenantID); err != nil {
			return nil, err
		}
		if isDatabaseCDC {
			if err := s.ensureDatabaseCDCCapture(ctx, task); err != nil {
				return nil, err
			}
		}
		_, err = s.taskRepo.StartContinuousExecution(ctx, id, tenantID, executionRecord)
		if err != nil {
			if errors.Is(err, repository.ErrContinuousTaskBlocked) {
				return nil, ErrCDCSchemaChangeBlocked
			}
			if errors.Is(err, repository.ErrContinuousTaskAlreadyRunning) {
				return nil, fmt.Errorf("continuous task is already running")
			}
			return nil, fmt.Errorf("start continuous execution: %w", err)
		}
		return s.executionService.convertToTransferExecution(executionRecord), nil
	}
	var reviewGuard func(*gorm.DB, *models.TransferTask) error
	if parentExecutionID != nil {
		if executionRecord.Metadata == nil {
			executionRecord.Metadata = commonModels.JSONMap{}
		}
		executionRecord.Metadata["dispatch_id"] = dispatchID
		// Freeze only the definition that was validated and resolved above.
		reviewGuard = func(_ *gorm.DB, locked *models.TransferTask) error {
			if locked.TaskType != task.TaskType || locked.BatchSize != task.BatchSize || !reflect.DeepEqual(locked.Config, task.Config) {
				return commonAPI.ErrForbidden
			}
			return nil
		}
	} else if review != nil {
		reviewGuard = consumeRunApproval(review, executionRecord.ExecutionID)
	}
	_, _, err = s.taskRepo.ClaimExecutionWithReview(ctx, id, tenantID, executionRecord, incrementalSourceIdentity(task), reviewGuard)
	if err != nil {
		if errors.Is(err, repository.ErrTaskAlreadyRunning) {
			if dispatchID != "" {
				return nil, commonAPI.ErrForbidden
			}
			return nil, fmt.Errorf("task is already running")
		}
		return nil, fmt.Errorf("claim task execution: %w", err)
	}
	if objectImport {
		if err := s.issueObjectExecution(ctx, executionRecord); err != nil {
			return nil, err
		}
	}
	execution := s.executionService.convertToTransferExecution(executionRecord)

	s.logger.Info("bounded execution created", "task_id", id, "execution_id", execution.ID)
	return execution, nil
}

func resolveTargetOverrideExecutionConfig(config map[string]interface{}, batchSize int, targetLocator string) (commonModels.JSONMap, error) {
	spec, err := planner.ParseTableExportTaskSpec(config, batchSize)
	if err != nil {
		return nil, err
	}
	resolved, err := planner.ResolveTargetOverride(spec, targetLocator)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(resolved)
	if err != nil {
		return nil, fmt.Errorf("marshal effective target override config: %w", err)
	}
	var effective commonModels.JSONMap
	if err := json.Unmarshal(payload, &effective); err != nil {
		return nil, fmt.Errorf("decode effective target override config: %w", err)
	}
	return effective, nil
}

func executionTargetOverride(parameters map[string]interface{}) (string, bool, error) {
	if parameters == nil {
		return "", false, nil
	}
	raw, exists := parameters["target_locator"]
	if !exists {
		return "", false, nil
	}
	value, ok := raw.(string)
	if !ok || strings.TrimSpace(value) == "" {
		return "", false, fmt.Errorf("target_locator must identify a table")
	}
	return strings.TrimSpace(value), true, nil
}

func TransferTaskExecutionContract(config map[string]interface{}) taskprovider.ExecutionContract {
	contract := taskprovider.EmptyExecutionContract()
	contract.OutputSchema = map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"execution_id":   map[string]interface{}{"type": "string"},
			"target_locator": map[string]interface{}{"type": "string"},
			"row_count":      map[string]interface{}{"type": "integer", "minimum": float64(0)},
		},
		"required":             []interface{}{"execution_id", "target_locator", "row_count"},
		"additionalProperties": false,
	}
	if planner.AllowsTargetOverrideTaskConfig(config) {
		contract.InputSchema = map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"target_locator": map[string]interface{}{
					"type": "string", "format": "resource-locator", "minLength": float64(1),
				},
			},
			"additionalProperties": false,
		}
		if spec, err := planner.ParseTableExportTaskSpec(config, 1); err == nil {
			if locator, locatorErr := planner.NativeTableTargetLocator(spec); locatorErr == nil {
				contract.InputDefaults["target_locator"] = locator
			}
		}
		contract.InputUISchema["target_locator"] = map[string]interface{}{"order": 0}
	}
	return contract
}

func (s *TaskService) ensureDatabaseCDCCapture(ctx context.Context, task *models.TransferTask) error {
	if s.captureControl == nil {
		return ErrCDCCaptureControlUnavailable
	}
	resource, err := s.captureControl.Get(ctx, task.ID, task.TenantID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resource = nil
	} else if err != nil {
		return fmt.Errorf("load database CDC capture: %w", err)
	}
	if resource != nil && resource.Status == models.CaptureStatusStopped {
		return repository.ErrCaptureTerminal
	}
	admission, err := s.authorizeCDCSource(ctx, task, resource)
	if err != nil {
		return err
	}
	if admission.Connection.ExpiresAt != nil {
		deadline, cancel := context.WithDeadline(ctx, *admission.Connection.ExpiresAt)
		defer cancel()
		ctx = deadline
	}
	ctx = repository.WithCDCSourceAdmission(ctx, admission)
	if resource == nil {
		if _, err := s.captureControl.Start(ctx, task); err != nil {
			return fmt.Errorf("start database CDC capture: %w", err)
		}
		return nil
	}
	if err := s.captureControl.Resume(ctx, task); err != nil {
		return fmt.Errorf("resume database CDC capture: %w", err)
	}
	return nil
}

// PauseTask 暂停任务（暂停定时调度）
func (s *TaskService) PauseTask(ctx context.Context, id, tenantID uint) error {
	task, err := s.GetTask(ctx, id, tenantID)
	if err != nil {
		return err
	}

	boundary, err := planner.TaskRuntimeBoundary(task.Config)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidTaskConfig, err)
	}
	if boundary == planner.RuntimeBoundaryContinuous {
		isCDC := planner.IsDatabaseCDCTaskConfig(task.Config)
		if isCDC && task.Status == models.TaskStatusBlocked {
			if task.CDCBufferLoss != nil {
				return repository.ErrCDCBufferPositionLost
			}
			return ErrCDCSchemaChangeBlocked
		}
		if isCDC && s.captureControl == nil {
			return ErrCDCCaptureControlUnavailable
		}
		if err := s.taskRepo.SetContinuousDesiredState(ctx, id, tenantID, models.TaskDesiredStatePaused, "paused"); err != nil {
			return fmt.Errorf("failed to pause continuous task: %w", err)
		}
		if isCDC {
			if err := s.captureControl.Pause(ctx, task); err != nil {
				return fmt.Errorf("observe database CDC capture while pausing target apply: %w", err)
			}
		}
		s.logger.Info("continuous task pause requested", "task_id", id)
		return nil
	}
	if task.Schedule == "" {
		return fmt.Errorf("manual tasks cannot be paused")
	}

	updates := map[string]interface{}{
		"enabled": false, "next_run_at": nil,
		"authorization_subject_id": nil, "authorization_definition_hash": nil,
		"authorization_principal_id": nil, "authorization_membership_id": nil,
		"authorization_version": nil, "authorized_at": nil,
	}

	if err := s.taskRepo.UpdateFields(id, updates); err != nil {
		return fmt.Errorf("failed to pause task: %w", err)
	}

	s.logger.Info("task paused", "task_id", id)
	return nil
}

func incrementalSourceIdentity(task *models.TransferTask) string {
	if task == nil {
		return ""
	}
	spec, err := planner.ParseTableExportTaskSpec(task.Config, task.BatchSize)
	if err != nil || !planner.IsWatermarkIncrementalSpec(spec) {
		return ""
	}
	return strings.TrimSpace(spec.Source.Locator)
}

func IncrementalSourceIdentityForTask(task *models.TransferTask) string {
	return incrementalSourceIdentity(task)
}

// ResumeTask 恢复任务（恢复定时调度）
func (s *TaskService) ResumeTask(ctx context.Context, id, tenantID, userID uint) (*models.TaskExecution, error) {
	task, err := s.GetTask(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	boundary, err := planner.TaskRuntimeBoundary(task.Config)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidTaskConfig, err)
	}
	if boundary == planner.RuntimeBoundaryContinuous {
		return s.StartTask(ctx, id, tenantID, userID)
	}

	if task.Schedule == "" {
		return nil, fmt.Errorf("manual tasks do not support resume")
	}

	if task.Enabled {
		return nil, fmt.Errorf("task is already enabled")
	}

	// Resume only changes future scheduling. An existing bounded execution may
	// still be active; its configuration, identity and summary stay untouched.
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current models.TransferTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND tenant_id=?", id, tenantID).First(&current).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return commonAPI.ErrNotFound
			}
			return err
		}
		if current.Schedule == "" {
			return fmt.Errorf("manual tasks do not support resume")
		}
		if current.Enabled {
			return fmt.Errorf("task is already enabled")
		}
		boundary, err := planner.TaskRuntimeBoundary(current.Config)
		if err != nil || boundary != commonExecution.ExecutionBoundaryBounded {
			return ErrInvalidTaskConfig
		}
		current.Enabled = true
		current.NextRunAt, err = transferTaskNextRunAt(current.Schedule, true, time.Now())
		if err != nil {
			return err
		}
		if err := s.authorizeSchedule(ctx, &current); err != nil {
			return err
		}
		return tx.Model(&current).Select("enabled", "next_run_at", "authorization_subject_id", "authorization_definition_hash", "authorization_principal_id", "authorization_membership_id", "authorization_version", "authorized_at").Updates(&current).Error
	}); err != nil {
		return nil, err
	}

	s.logger.Info("task resumed", "task_id", id)
	return nil, nil
}

// StopTask 将 continuous task 收敛到 stopped；数据库 CDC stop 是不可逆 capture 终态。
func (s *TaskService) StopTask(ctx context.Context, id, tenantID uint, req models.StopTaskRequest) error {
	task, err := s.GetTask(ctx, id, tenantID)
	if err != nil {
		return err
	}
	boundary, err := planner.TaskRuntimeBoundary(task.Config)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidTaskConfig, err)
	}
	if boundary != planner.RuntimeBoundaryContinuous {
		return fmt.Errorf("bounded tasks do not support stop; pause their schedule instead")
	}
	isCDC := planner.IsDatabaseCDCTaskConfig(task.Config)
	if isCDC && (!req.Confirmed || req.ConfirmationText != task.Name) {
		return ErrCDCStopConfirmationRequired
	}
	if isCDC && s.captureControl == nil {
		return ErrCDCCaptureControlUnavailable
	}
	if err := s.taskRepo.SetContinuousDesiredState(ctx, id, tenantID, models.TaskDesiredStateStopped, "stopped"); err != nil {
		return fmt.Errorf("failed to stop continuous task: %w", err)
	}
	if isCDC {
		if s.cfg != nil {
			if err := s.taskRepo.WaitContinuousRuntimeStopped(ctx, id, s.cfg.ContinuousRuntimeStopTimeout, s.cfg.ContinuousRuntimeStopPollInterval); err != nil {
				return fmt.Errorf("wait for database CDC target apply runtime to stop: %w", err)
			}
		}
		if err := s.taskRepo.FinalizeContinuousStop(ctx, id, tenantID, "stopped", time.Now()); err != nil {
			return fmt.Errorf("finalize database CDC target apply runtime stop: %w", err)
		}
		if err := s.captureControl.Stop(ctx, task); err != nil {
			return fmt.Errorf("cleanup database CDC capture: %w", err)
		}
		if task.CDCBufferLoss != nil {
			return s.taskRepo.CompleteBufferLossStop(ctx, id, tenantID)
		}
	}
	s.logger.Info("continuous task stop requested", "task_id", id)
	return nil
}

func transferTaskNextRunAt(schedule string, enabled bool, now time.Time) (*time.Time, error) {
	if strings.TrimSpace(schedule) == "" || !enabled {
		return nil, nil
	}
	return nextTransferRunAt(schedule, now)
}

// ExecuteExecution 执行已领取的 bounded execution。
func (s *TaskService) ExecuteExecution(ctx context.Context, executionID uint) error {
	return s.executionEngine.ExecuteExecution(ctx, executionID)
}

// GetStatistics 获取任务统计信息
func (s *TaskService) GetStatistics(ctx context.Context, tenantID uint) (*models.TaskStatistics, error) {
	return s.taskRepo.GetStatistics(tenantID)
}
