package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	commonAPI "github.com/addp/common/api"
	"github.com/addp/common/dataprotection"
	commonPlugin "github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/format"
	"github.com/addp/common/logger"
	commonModels "github.com/addp/common/models"
	"github.com/addp/transfer/internal/executor"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/planner"
	"github.com/addp/transfer/internal/repository"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ExecutionService 执行记录服务（使用统一执行表）
type ExecutionService struct {
	exportArtifactVerifier func(context.Context, int64, string) (bool, error)
	prepareRoleExecution   func(context.Context, *models.TransferTask, *commonExecution.TaskExecution) error
	db                     *gorm.DB
	taskExecutionRepo      *commonExecution.TaskExecutionRepository // 统一执行记录仓库
	taskRepo               *repository.TaskRepository
	logger                 *slog.Logger
	activeLeases           sync.Map
}

func (s *ExecutionService) SetExportArtifactVerifier(verify func(context.Context, int64, string) (bool, error)) {
	s.exportArtifactVerifier = verify
}

func (s *ExecutionService) ExportArtifactCurrent(ctx context.Context, tenant int64, executionID string) (bool, error) {
	if s.exportArtifactVerifier == nil {
		return false, dataprotection.ErrNotReady
	}
	return s.exportArtifactVerifier(ctx, tenant, executionID)
}

func (s *ExecutionService) BindBoundedLease(executionID uint, lease commonExecution.Lease) {
	s.activeLeases.Store(executionID, lease)
}

func (s *ExecutionService) UnbindBoundedLease(executionID uint) {
	s.activeLeases.Delete(executionID)
}

// NewExecutionService 创建执行服务
func NewExecutionService(db *gorm.DB, taskExecutionRepo *commonExecution.TaskExecutionRepository) *ExecutionService {
	return &ExecutionService{
		db:                db,
		taskExecutionRepo: taskExecutionRepo,
		taskRepo:          repository.NewTaskRepository(db),
		logger:            logger.With("component", "execution_service"),
	}
}

// convertToTransferExecution retains runtime facts for internal callers. It is
// not an HTTP projection; handlers use their explicit response types.
func (s *ExecutionService) convertToTransferExecution(exec *commonExecution.TaskExecution) *models.TaskExecution {
	if exec == nil {
		return nil
	}
	taskID, err := commonExecution.ParseSourceTaskIDUint(exec.SourceTaskID)
	if err != nil {
		taskID = 0
	}

	transferExec := &models.TaskExecution{
		ID:           uint(exec.ID),
		ExecutionID:  exec.ExecutionID,
		TaskID:       taskID,
		Status:       models.ExecutionStatus(exec.Status),
		TriggerType:  exec.TriggerType,
		ErrorDetails: commonExecution.Observe(exec).ErrorDetails,
	}

	// 安全转换指针字段
	if exec.RecordsRead != nil {
		transferExec.RecordsRead = *exec.RecordsRead
	}
	if exec.RecordsWritten != nil {
		transferExec.RecordsWritten = *exec.RecordsWritten
	}
	if exec.BytesRead != nil {
		transferExec.BytesRead = *exec.BytesRead
	}
	if exec.BytesWritten != nil {
		transferExec.BytesWritten = *exec.BytesWritten
	}
	// checkpoint 数据存在 metadata JSONB 中
	if exec.Metadata != nil {
		transferExec.Metadata = exec.Metadata
		if offset, ok := exec.Metadata.GetInt("checkpoint_offset"); ok {
			transferExec.CheckpointOffset = int64(offset)
		}
		if state, ok := exec.Metadata["checkpoint_state"].(map[string]interface{}); ok {
			transferExec.CheckpointState = state
		}
	}

	// 转换时间字段
	if exec.StartedAt != nil {
		transferExec.StartTime = models.LocalTime{Time: *exec.StartedAt}
	}
	if exec.CompletedAt != nil {
		transferExec.EndTime = &models.LocalTime{Time: *exec.CompletedAt}
	}

	// 转换触发人
	if exec.TriggeredBy != nil {
		triggerBy := uint(*exec.TriggeredBy)
		transferExec.TriggerBy = &triggerBy
	}

	// 从 error_details 提取错误信息
	if exec.ErrorDetails != nil {
		if errMsg, ok := exec.ErrorDetails["message"].(string); ok {
			transferExec.ErrorMsg = errMsg
		}
	}

	return transferExec
}

// GetExecution 获取执行记录
func (s *ExecutionService) GetExecution(ctx context.Context, id, tenantID uint) (*models.TaskExecution, error) {
	// 从统一表获取执行记录
	execution, err := s.taskExecutionRepo.GetByID(ctx, int64(id), int(tenantID))
	if err != nil {
		return nil, err
	}

	// 验证是否为 transfer 模块的执行
	if execution.Module != commonExecution.ModuleTransfer || execution.TaskType != commonExecution.TaskTypeSync {
		return nil, commonAPI.ErrNotFound
	}

	return s.convertToTransferExecution(execution), nil
}

// GetExecutionByExecutionID 按统一 execution_id 查询执行记录。
func (s *ExecutionService) GetExecutionByExecutionID(ctx context.Context, executionID string, tenantID uint) (*models.TaskExecution, error) {
	execution, err := s.GetTaskProviderExecutionByExecutionID(ctx, executionID, tenantID)
	if err != nil {
		return nil, err
	}
	return s.convertToTransferExecution(execution), nil
}

// GetOwnedExecutionByExecutionID returns a one-off execution only when its
// recorded source matches the authenticated caller module. This is the narrow
// status path used by Manager/Develop export sessions and does not grant access
// to Transfer task executions or executions created by another module.
func (s *ExecutionService) GetOwnedExecutionByExecutionID(ctx context.Context, executionID string, tenantID uint, sourceModule string) (*models.TaskExecution, error) {
	execution, err := s.GetTaskProviderExecutionByExecutionID(ctx, executionID, tenantID)
	if err != nil {
		return nil, err
	}
	if execution.SourceTaskID != nil || execution.Source != sourceModule {
		return nil, commonAPI.ErrNotFound
	}
	return s.convertToTransferExecution(execution), nil
}

// GetTaskProviderExecutionByExecutionID 返回 Transfer 的统一执行记录，供 TaskProvider 状态接口使用。
func (s *ExecutionService) GetTaskProviderExecutionByExecutionID(ctx context.Context, executionID string, tenantID uint) (*commonExecution.TaskExecution, error) {
	execution, err := s.taskExecutionRepo.GetByExecutionID(ctx, executionID, int(tenantID))
	if err != nil {
		return nil, err
	}
	if execution.Module != commonExecution.ModuleTransfer || execution.TaskType != commonExecution.TaskTypeSync {
		return nil, commonAPI.ErrNotFound
	}
	return execution, nil
}

// ListExecutions 列出任务的执行记录
func (s *ExecutionService) ListExecutions(ctx context.Context, taskID, tenantID uint, page, pageSize int) ([]models.TaskExecution, int64, error) {
	if page == 0 {
		page = 1
	}
	if pageSize == 0 {
		pageSize = 20
	}

	// 从统一表查询
	sourceTaskID := commonExecution.NewSourceTaskIDFromUint(taskID)
	filter := commonExecution.TaskExecutionFilter{
		TenantID:     int(tenantID),
		Module:       commonExecution.ModuleTransfer,
		TaskType:     commonExecution.TaskTypeSync,
		SourceTaskID: sourceTaskID,
		Page:         page,
		PageSize:     pageSize,
	}

	executions, total, err := s.taskExecutionRepo.List(ctx, filter)
	if err != nil {
		return nil, 0, err
	}

	// 转换为 Transfer 格式
	result := make([]models.TaskExecution, 0, len(executions))
	for _, exec := range executions {
		result = append(result, *s.convertToTransferExecution(exec))
	}

	return result, total, nil
}

// ListAllExecutions 列出租户的所有执行记录（跨任务）
func (s *ExecutionService) ListAllExecutions(ctx context.Context, tenantID uint, filters map[string]interface{}, page, pageSize int) ([]models.TaskExecution, int64, error) {
	if page == 0 {
		page = 1
	}
	if pageSize == 0 {
		pageSize = 20
	}

	// 构建过滤器
	filter := commonExecution.TaskExecutionFilter{
		TenantID: int(tenantID),
		Module:   commonExecution.ModuleTransfer,
		TaskType: commonExecution.TaskTypeSync,
		Page:     page,
		PageSize: pageSize,
	}

	// 应用额外过滤条件
	if status, ok := filters["status"].(string); ok && status != "" {
		filter.Status = status
	}
	if taskID, ok := filters["task_id"].(uint); ok && taskID > 0 {
		filter.SourceTaskID = commonExecution.NewSourceTaskIDFromUint(taskID)
	}

	executions, total, err := s.taskExecutionRepo.List(ctx, filter)
	if err != nil {
		return nil, 0, err
	}

	// 转换为 Transfer 格式
	result := make([]models.TaskExecution, 0, len(executions))
	for _, exec := range executions {
		result = append(result, *s.convertToTransferExecution(exec))
	}

	return result, total, nil
}

// GetLatestExecution 获取任务的最新执行记录
func (s *ExecutionService) GetLatestExecution(ctx context.Context, taskID, tenantID uint) (*models.TaskExecution, error) {
	// 检查任务权限
	task, err := s.taskRepo.GetByID(taskID)
	if err != nil {
		return nil, err
	}
	if task.TenantID != tenantID {
		return nil, fmt.Errorf("task not found or access denied")
	}

	// 从统一表查询最新记录
	sourceTaskID := commonExecution.NewSourceTaskIDFromUint(taskID)
	filter := commonExecution.TaskExecutionFilter{
		TenantID:     int(tenantID),
		Module:       commonExecution.ModuleTransfer,
		TaskType:     commonExecution.TaskTypeSync,
		SourceTaskID: sourceTaskID,
		Page:         1,
		PageSize:     1,
	}

	executions, _, err := s.taskExecutionRepo.List(ctx, filter)
	if err != nil {
		return nil, err
	}

	if len(executions) == 0 {
		return nil, gorm.ErrRecordNotFound
	}

	return s.convertToTransferExecution(executions[0]), nil
}

// GetRunningExecutions 获取所有运行中的执行记录
func (s *ExecutionService) GetRunningExecutions(ctx context.Context) ([]models.TaskExecution, error) {
	// 查询所有租户的运行中执行（这里不限制 tenantID，返回所有）
	filter := commonExecution.TaskExecutionFilter{
		TenantID: 0, // 0 表示不过滤租户
		Module:   commonExecution.ModuleTransfer,
		TaskType: commonExecution.TaskTypeSync,
		Status:   commonExecution.ExecutionStatusRunning,
		Page:     1,
		PageSize: 1000, // 假设最多1000个运行中任务
	}

	executions, _, err := s.taskExecutionRepo.List(ctx, filter)
	if err != nil {
		return nil, err
	}

	// 转换为 Transfer 格式
	result := make([]models.TaskExecution, 0, len(executions))
	for _, exec := range executions {
		result = append(result, *s.convertToTransferExecution(exec))
	}

	return result, nil
}

// CreateExecution 创建执行记录
func (s *ExecutionService) CreateExecution(ctx context.Context, taskID uint, triggerType string, triggerBy *uint) (*models.TaskExecution, error) {
	return s.CreateExecutionWithContext(ctx, taskID, triggerType, commonExecution.ModuleTransfer, nil, triggerBy)
}

// CreateExecutionWithContext 创建执行记录，并记录触发来源和父执行。
func (s *ExecutionService) CreateExecutionWithContext(ctx context.Context, taskID uint, triggerType string, source string, parentExecutionID *string, triggerBy *uint) (*models.TaskExecution, error) {
	normalizedTriggerType, err := commonExecution.NormalizeTriggerType(triggerType)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(source) == "" {
		source = commonExecution.ModuleTransfer
	}

	// 获取任务信息
	task, err := s.taskRepo.GetByID(taskID)
	if err != nil {
		return nil, fmt.Errorf("task not found: %w", err)
	}

	// 创建统一执行记录
	now := time.Now()
	var triggeredByInt *int
	if triggerBy != nil {
		val := int(*triggerBy)
		triggeredByInt = &val
	}

	execution := &commonExecution.TaskExecution{
		TenantID:          int(task.TenantID),
		ExecutionID:       uuid.New().String(),
		Module:            commonExecution.ModuleTransfer,
		TaskType:          commonExecution.TaskTypeSync,
		Source:            source,
		SourceTaskID:      commonExecution.NewSourceTaskIDFromUint(taskID),
		SourceTaskName:    &task.Name,
		ParentExecutionID: parentExecutionID,
		Status:            commonExecution.ExecutionStatusPending,
		Progress:          0,
		TriggerType:       normalizedTriggerType,
		TriggeredBy:       triggeredByInt,
		ExecutionConfig:   task.Config,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	boundary, boundaryErr := planner.TaskRuntimeBoundary(task.Config)
	if boundaryErr != nil {
		return nil, boundaryErr
	}
	execution.ExecutionBoundary = boundary

	if err := s.taskExecutionRepo.Create(ctx, execution); err != nil {
		return nil, fmt.Errorf("failed to create execution: %w", err)
	}

	s.logger.Info("execution created", "execution_id", execution.ExecutionID, "task_id", taskID)
	return s.convertToTransferExecution(execution), nil
}

// UpdateExecution 更新执行记录
func (s *ExecutionService) UpdateExecution(ctx context.Context, id uint, updates map[string]interface{}) error {
	return s.withLockedExecution(ctx, id, func(tx *gorm.DB, execution *commonExecution.TaskExecution) error {
		return s.updateLockedExecution(ctx, tx, execution, updates)
	})
}

// UpsertBatch has already committed. Cancellation must stop further business
// I/O, but must not discard this receipt. Keep the attempt lease in context
// and fence the final progress write in the same transaction as the cursor.
func (s *ExecutionService) confirmWatermarkBatch(ctx context.Context, id uint, state *models.SyncState, cursor *commonPlugin.WatermarkCursor, read, written int64) error {
	confirmCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	position := models.JSONMap{
		"type": "watermark", "version": "v1",
		"cursor": map[string]interface{}{"values": cursor.Values},
	}
	err := s.withLockedExecution(confirmCtx, id, func(tx *gorm.DB, item *commonExecution.TaskExecution) error {
		if item.SourceTaskID == nil || *item.SourceTaskID != fmt.Sprint(state.TaskID) ||
			metadataUint64(item.Metadata, "sync_state_id") != uint64(state.ID) ||
			metadataUint64(item.Metadata, "fencing_token") != state.FencingToken {
			return repository.ErrSyncStateFenced
		}
		if err := repository.NewSyncStateRepository(tx).CommitPosition(confirmCtx, state.ID, state.StateVersion, state.FencingToken, position, item.ExecutionID); err != nil {
			return err
		}
		return s.updateLockedExecution(confirmCtx, tx, item, map[string]interface{}{
			"records_read": read, "records_written": written,
			"checkpoint_offset": read,
			"checkpoint_state": map[string]interface{}{
				"version": "watermark/v1", "committed_position": position,
				"state_version": state.StateVersion + 1, "fencing_token": state.FencingToken, "target_committed": true,
			},
		})
	})
	if err == nil {
		state.StateVersion++
	}
	return err
}

// Serialize metadata merges with private production receipts; stale full-object
// updates must not erase a pending/prepared/committed fact.
func (s *ExecutionService) withLockedExecution(ctx context.Context, id uint, update func(*gorm.DB, *commonExecution.TaskExecution) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var item commonExecution.TaskExecution
		query := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id)
		if err := commonExecution.ApplyReadScopes(ctx, query).First(&item).Error; err != nil {
			return err
		}
		return update(tx, &item)
	})
}

func (s *ExecutionService) updateLockedExecution(ctx context.Context, tx *gorm.DB, execution *commonExecution.TaskExecution, updates map[string]interface{}) error {
	// 需要将 Transfer 的字段映射到统一表字段
	unifiedUpdates := make(map[string]interface{})

	for key, value := range updates {
		switch key {
		case "records_read":
			unifiedUpdates["records_read"] = value
		case "records_written":
			unifiedUpdates["records_written"] = value
		case "bytes_read":
			unifiedUpdates["bytes_read"] = value
		case "bytes_written":
			unifiedUpdates["bytes_written"] = value
		case "checkpoint_offset", "checkpoint_state":
			// checkpoint 数据存入 metadata JSONB，需先获取当前值再合并
			// 此处仅标记需要更新 metadata，统一在循环后处理
		case "metadata":
			// 统一在循环后合并入 metadata JSONB。
		case "error_msg":
			// 错误信息存入 error_details
			unifiedUpdates["error_details"] = commonModels.JSONMap{
				"message": value,
			}
		default:
			return fmt.Errorf("unsupported execution progress field %q", key)
		}
	}

	// 处理通用 metadata 和 checkpoint 数据：合并入现有 metadata。
	if _, hasMetadata := updates["metadata"]; hasMetadata {
		metadata := execution.Metadata
		if metadata == nil {
			metadata = commonModels.JSONMap{}
		}
		if values, ok := updates["metadata"].(map[string]interface{}); ok {
			if _, reserved := values[models.ExportProtectionMetadataKey]; reserved {
				return fmt.Errorf("export protection requires its owner write path")
			}
			if _, reserved := values[models.ProductionAuthorizationMetadataKey]; reserved {
				return fmt.Errorf("initial authorization requires its owner continuation path")
			}
			if _, reserved := values[models.TargetProductionMetadataKey]; reserved {
				return fmt.Errorf("private target production requires its owner write path")
			}
			for key, value := range values {
				metadata[key] = value
			}
		} else if values, ok := updates["metadata"].(commonModels.JSONMap); ok {
			if _, reserved := values[models.ExportProtectionMetadataKey]; reserved {
				return fmt.Errorf("export protection requires its owner write path")
			}
			if _, reserved := values[models.ProductionAuthorizationMetadataKey]; reserved {
				return fmt.Errorf("initial authorization requires its owner continuation path")
			}
			if _, reserved := values[models.TargetProductionMetadataKey]; reserved {
				return fmt.Errorf("private target production requires its owner write path")
			}
			for key, value := range values {
				metadata[key] = value
			}
		} else {
			return fmt.Errorf("metadata update must be map[string]interface{}")
		}
		unifiedUpdates["metadata"] = metadata
	}
	if _, hasOffset := updates["checkpoint_offset"]; hasOffset {
		metadata := execution.Metadata
		if metadata == nil {
			metadata = commonModels.JSONMap{}
		}
		metadata["checkpoint_offset"] = updates["checkpoint_offset"]
		if state, hasState := updates["checkpoint_state"]; hasState {
			metadata["checkpoint_state"] = state
		}
		unifiedUpdates["metadata"] = metadata
	}

	return s.updateExecutionFieldsInDB(ctx, tx, execution, unifiedUpdates)
}

// FinishExecution 完成执行（设置结束时间和状态）
func (s *ExecutionService) FinishExecution(ctx context.Context, id uint, status models.ExecutionStatus, execErr error, resultMetadata commonModels.JSONMap) error {
	if _, reserved := resultMetadata[models.ExportProtectionMetadataKey]; reserved {
		return fmt.Errorf("export protection requires its owner write path")
	}
	if _, reserved := resultMetadata[models.ProductionAuthorizationMetadataKey]; reserved {
		return fmt.Errorf("initial authorization requires its owner continuation path")
	}
	if _, reserved := resultMetadata[models.TargetProductionMetadataKey]; reserved {
		return fmt.Errorf("private target production requires its owner write path")
	}
	return s.withLockedExecution(ctx, id, func(tx *gorm.DB, execution *commonExecution.TaskExecution) error {
		return s.finishLockedExecution(ctx, tx, execution, status, execErr, resultMetadata)
	})
}

func (s *ExecutionService) finishLockedExecution(ctx context.Context, db *gorm.DB, execution *commonExecution.TaskExecution, status models.ExecutionStatus, execErr error, resultMetadata commonModels.JSONMap) error {
	updates := map[string]interface{}{"progress": 100}

	if len(resultMetadata) > 0 {
		metadata := execution.Metadata
		if metadata == nil {
			metadata = commonModels.JSONMap{}
		}
		for key, value := range resultMetadata {
			metadata[key] = value
		}
		updates["metadata"] = metadata
	}
	if errorDetails, changed := finishErrorDetails(execution.ErrorDetails, status, execErr); changed {
		updates["error_details"] = errorDetails
	}

	if lease, ok := s.leaseForExecution(ctx, uint(execution.ID), execution.ExecutionID); ok {
		return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if _, err := commonExecution.LockActiveLease(ctx, tx, lease); err != nil {
				return err
			}
			if execution.SourceTaskID == nil || isReplayExecutionConfig(execution.ExecutionConfig) {
				return commonExecution.CompleteWithEvent(ctx, tx, lease, string(status), updates)
			}
			taskID, err := commonExecution.ParseSourceTaskIDUint(execution.SourceTaskID)
			if err != nil {
				return err
			}
			progress := 0.0
			if status == models.ExecutionStatusSuccess {
				progress = 100
			}
			result := tx.Model(&models.TransferTask{}).
				Where("id = ? AND tenant_id = ? AND last_execution_id = ? AND last_execution_status = ?", taskID, execution.TenantID, execution.ExecutionID, commonExecution.ExecutionStatusRunning).
				Updates(map[string]interface{}{
					"status": models.TaskStatusIdle, "progress": progress,
					"last_execution_status": string(status),
				})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return fmt.Errorf("transfer task %d summary no longer matches execution %s", taskID, execution.ExecutionID)
			}
			return commonExecution.CompleteWithEvent(ctx, tx, lease, string(status), updates)
		})
	}
	return fmt.Errorf("transfer bounded completion requires its active lease; continuous runtime owns its separate adapter")
}

func (s *ExecutionService) FinishIfRunning(ctx context.Context, id uint, execErr error) error {
	execution, err := s.taskExecutionRepo.GetByID(ctx, int64(id), 0)
	if err != nil {
		return err
	}
	if execution.IsCompleted() {
		return nil
	}
	if execution.Status != commonExecution.ExecutionStatusRunning {
		return fmt.Errorf("bounded execution %s is not running", execution.ExecutionID)
	}
	if execErr != nil {
		return s.FinishExecution(ctx, id, models.ExecutionStatusFailed, execErr, nil)
	}
	return s.FinishExecution(ctx, id, models.ExecutionStatusSuccess, nil, nil)
}

func finishErrorDetails(existing commonModels.JSONMap, status models.ExecutionStatus, execErr error) (commonModels.JSONMap, bool) {
	if existing == nil {
		existing = commonModels.JSONMap{}
	}
	next := commonModels.JSONMap{}
	for key, value := range existing {
		next[key] = value
	}
	if execErr != nil {
		next["message"] = execErr.Error()
		delete(next, "diagnostic")
		if errors.Is(execErr, commonPlugin.ErrQueryOutputLineageUnresolved) {
			next["code"] = "query_output_lineage_unresolved"
		}
		stage := ""
		if errors.Is(execErr, executor.ErrProtectionResult) {
			stage = "result"
		} else if errors.Is(execErr, executor.ErrProtectionPreparation) {
			stage = "preparation"
		}
		var state interface{ SQLState() string }
		if commonPlugin.QueryErrorCodeOf(execErr) != "" || errors.As(execErr, &state) {
			stage = ""
		}
		if stage != "" {
			if !errors.Is(execErr, commonPlugin.ErrQueryOutputLineageUnresolved) {
				next["code"] = "data_protection_required"
			}
			next["diagnostic"] = commonExecution.NewFailureDiagnostic(stage, commonExecution.ProtectionFailureReason(execErr))
		}
		var writeError *commonPlugin.TableWriteError
		if errors.As(execErr, &writeError) && writeError != nil && writeError.Code.Valid() {
			if diagnostic := commonExecution.NewFailureDiagnostic("execution", string(writeError.Code)); diagnostic != nil {
				if writeError.Field.Valid(writeError.Code) {
					field := *writeError.Field
					diagnostic.Write = &field
				}
				next["diagnostic"] = diagnostic
				next["code"] = string(writeError.Code)
			}
		}
		var headerError *format.DelimitedHeaderError
		if errors.As(execErr, &headerError) && headerError != nil && headerError.Column > 0 &&
			headerError.FirstColumn >= 0 && headerError.FirstColumn < headerError.Column {
			reason := "delimited_header_empty"
			header := &commonExecution.DelimitedHeaderFailure{Column: headerError.Column}
			if headerError.FirstColumn > 0 {
				reason = "delimited_header_duplicate"
				header.FirstColumn = &headerError.FirstColumn
			}
			diagnostic := commonExecution.NewFailureDiagnostic("execution", reason)
			diagnostic.DelimitedHeader = header
			next["diagnostic"] = diagnostic
			next["code"] = "delimited_header_invalid"
		}
		if errors.Is(execErr, executor.ErrTargetMayHaveChanged) {
			diagnostic, _ := next["diagnostic"].(*commonExecution.FailureDiagnostic)
			if diagnostic == nil {
				diagnostic = commonExecution.NewFailureDiagnostic("execution", "execution_failed")
			}
			possible := true
			diagnostic.TargetChangePossible = &possible
			next["diagnostic"] = diagnostic
		}
		return next, true
	}
	if status == models.ExecutionStatusSuccess {
		if _, ok := next["message"]; ok {
			delete(next, "message")
			return next, true
		}
		return next, len(next) > 0
	}
	return next, false
}

// RetryExecution 重试失败的执行
func (s *ExecutionService) RetryExecution(ctx context.Context, id, tenantID, userID uint) (*models.TaskExecution, error) {
	// 获取原执行记录
	oldExecution, err := s.GetExecution(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}

	// 只有失败的执行才能重试
	if oldExecution.Status != models.ExecutionStatusFailed {
		return nil, fmt.Errorf("only failed executions can be retried")
	}

	s.logger.Info("retrying execution", "execution_id", id, "task_id", oldExecution.TaskID)

	task, err := s.taskRepo.GetByID(oldExecution.TaskID)
	if err != nil {
		return nil, fmt.Errorf("task not found: %w", err)
	}
	if oldExecution.Metadata["stop_reason"] == models.CDCBufferPositionLost {
		return nil, repository.ErrCDCBufferPositionLost
	}
	if task.Status == models.TaskStatusBlocked && planner.IsDatabaseCDCTaskConfig(task.Config) {
		if task.CDCBufferLoss != nil {
			return nil, repository.ErrCDCBufferPositionLost
		}
		return nil, ErrCDCSchemaChangeBlocked
	}
	if mode := taskApplyMode(task); mode != "replace" && mode != "upsert" {
		return nil, fmt.Errorf("retry execution only supports replace snapshot or resumable upsert tasks; got apply_mode %q", mode)
	}

	now := time.Now()
	triggeredBy := int(userID)
	record := &commonExecution.TaskExecution{
		TenantID: int(task.TenantID), ExecutionID: uuid.New().String(), Module: commonExecution.ModuleTransfer,
		TaskType: commonExecution.TaskTypeSync, Source: commonExecution.ModuleTransfer,
		SourceTaskID: commonExecution.NewSourceTaskIDFromUint(task.ID), SourceTaskName: &task.Name,
		Status: commonExecution.ExecutionStatusPending, TriggerType: commonExecution.TriggerTypeManual,
		ExecutionBoundary: commonExecution.ExecutionBoundaryBounded, RetryOfExecutionID: &oldExecution.ExecutionID,
		TriggeredBy: &triggeredBy, ExecutionConfig: task.Config, CreatedAt: now, UpdatedAt: now,
	}
	if err := commonExecution.ApplyUserOrigin(ctx, record); err != nil {
		return nil, err
	}
	if choices, err := models.SourceProtectionChoices(task.Config); err != nil {
		return nil, err
	} else if len(choices) > 0 {
		if s.prepareRoleExecution == nil {
			return nil, dataprotection.ErrRoleOptionIneligible
		}
		if err := s.prepareRoleExecution(ctx, task, record); err != nil {
			return nil, err
		}
	}
	if _, _, err := s.taskRepo.ClaimExecution(ctx, task.ID, tenantID, record, incrementalSourceIdentity(task)); err != nil {
		return nil, fmt.Errorf("claim retry execution: %w", err)
	}
	newExecution := s.convertToTransferExecution(record)

	s.logger.Info("execution retry created", "old_execution_id", id, "new_execution_id", newExecution.ID, "task_id", oldExecution.TaskID)
	return newExecution, nil
}

func taskApplyMode(task *models.TransferTask) string {
	if task == nil {
		return ""
	}
	target, ok := task.Config["target"].(map[string]interface{})
	if !ok {
		return ""
	}
	policy, ok := target["policy"].(map[string]interface{})
	if !ok {
		return ""
	}
	mode, _ := policy["apply_mode"].(string)
	return strings.ToLower(strings.TrimSpace(mode))
}

// GetExecutionEvents reuses the execution authorization scope.
func (s *ExecutionService) GetExecutionEvents(ctx context.Context, executionID string, tenantID uint, after int64, limit int) (*commonExecution.EventPage, error) {
	return s.taskExecutionRepo.ListEvents(ctx, executionID, int(tenantID), after, limit)
}

// GetExecutionStatistics 获取执行统计信息
func (s *ExecutionService) GetExecutionStatistics(ctx context.Context, tenantID uint, filters map[string]interface{}) (map[string]interface{}, error) {
	filter := commonExecution.TaskExecutionFilter{
		TenantID: int(tenantID),
		Module:   commonExecution.ModuleTransfer,
		TaskType: commonExecution.TaskTypeSync,
	}
	if taskID, ok := filters["task_id"].(uint); ok {
		filter.SourceTaskID = commonExecution.NewSourceTaskIDFromUint(taskID)
	}
	if start, ok := filters["start_time"].(time.Time); ok {
		filter.StartDate = &start
	}
	if end, ok := filters["end_time"].(time.Time); ok {
		filter.EndDate = &end
	}
	stats, err := s.taskExecutionRepo.GetStatistics(ctx, filter)
	if err != nil {
		return nil, err
	}

	return map[string]interface{}{
		"total_executions":   stats.Total,
		"success_executions": stats.SuccessCount,
		"failed_executions":  stats.FailedCount,
		"running_executions": stats.RunningCount,
		"success_rate":       stats.SuccessRate,
		"avg_execution_time": stats.AvgExecutionTimeMs,
	}, nil
}

// Publish the checkpoint, counters and event for one successful batch together.
// Merge under the execution lock so concurrent production receipts survive.
func (s *ExecutionService) recordBatchProgress(ctx context.Context, id uint, checkpoint map[string]interface{}, counters map[string]int64) error {
	lease, ok := s.executionLease(ctx, id)
	if !ok {
		return fmt.Errorf("transfer event requires the active bounded lease")
	}
	fields := make(map[string]any, 4)
	for _, key := range []string{"records_read", "records_written", "bytes_read", "bytes_written"} {
		if value, present := counters[key]; present {
			fields[key] = value
		}
	}
	return commonExecution.MergeProgressWithEvent(ctx, s.db, lease, commonExecution.ProgressPatch{
		ID: int64(id), Module: commonExecution.ModuleTransfer, Fields: fields, Counters: counters,
		Metadata: commonModels.JSONMap{"checkpoint_offset": counters["records_read"], "checkpoint_state": checkpoint},
	})
}

// UpdateMetrics 更新执行指标（用于实时指标更新）
func (s *ExecutionService) UpdateMetrics(ctx context.Context, id uint, metrics map[string]interface{}) error {
	// 获取执行记录
	execution, err := s.taskExecutionRepo.GetByID(ctx, int64(id), 0)
	if err != nil {
		return err
	}

	return s.updateExecutionFields(ctx, execution, metrics)
}

// ValidateClaim verifies the claim committed by the bounded supervisor before dispatch.
func (s *ExecutionService) ValidateClaim(ctx context.Context, id uint) error {
	execution, err := s.taskExecutionRepo.GetByID(ctx, int64(id), 0)
	if err != nil {
		return err
	}
	lease, ok := s.leaseForExecution(ctx, id, execution.ExecutionID)
	if !ok || execution.Module != commonExecution.ModuleTransfer || execution.TaskType != commonExecution.TaskTypeSync || execution.ExecutionBoundary != commonExecution.ExecutionBoundaryBounded {
		return fmt.Errorf("transfer dispatch requires its active bounded lease")
	}
	return commonExecution.UpdateWithLease(ctx, s.db, lease, nil)
}

func (s *ExecutionService) updateExecutionFields(ctx context.Context, execution *commonExecution.TaskExecution, fields map[string]interface{}) error {
	return s.updateExecutionFieldsInDB(ctx, s.db, execution, fields)
}

func (s *ExecutionService) updateExecutionFieldsInDB(ctx context.Context, db *gorm.DB, execution *commonExecution.TaskExecution, fields map[string]interface{}) error {
	if lease, ok := s.leaseForExecution(ctx, uint(execution.ID), execution.ExecutionID); ok {
		return commonExecution.UpdateWithLease(ctx, db, lease, fields)
	}
	return fmt.Errorf("transfer progress requires its active bounded lease")
}

func (s *ExecutionService) leaseForExecution(ctx context.Context, id uint, executionID string) (commonExecution.Lease, bool) {
	lease, ok := s.executionLease(ctx, id)
	return lease, ok && lease.ExecutionID == executionID
}

func (s *ExecutionService) executionLease(ctx context.Context, id uint) (commonExecution.Lease, bool) {
	if lease, ok := commonExecution.LeaseFromContext(ctx); ok {
		return lease, true
	}
	value, _ := s.activeLeases.Load(id)
	lease, ok := value.(commonExecution.Lease)
	return lease, ok
}
