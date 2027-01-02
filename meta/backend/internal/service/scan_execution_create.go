package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	commonAPI "github.com/addp/common/api"
	commonExecution "github.com/addp/common/execution"
	metaErrors "github.com/addp/meta/internal/errors"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scantask"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func validateManualScanRequestTriggerType(triggerType string) error {
	normalized := strings.ToLower(strings.TrimSpace(triggerType))
	if normalized == "" {
		return nil
	}
	if normalized == models.TriggerTypeManual {
		return nil
	}
	return fmt.Errorf("unsupported trigger_type %q: use manual", triggerType)
}

// CreateManualRun 创建手动扫描执行并入队
func (s *ScanExecutionService) CreateManualRun(ctx context.Context, tenantID, userID uint, req *models.ScanRequest) (*commonExecution.TaskExecution, error) {
	return s.createManualRun(ctx, tenantID, userID, req, nil)
}

// Only fixed internal adapters can supply verified completed-production
// provenance. Public manual requests keep their running-parent checks.
type manualScanProvenance func(*gorm.DB, *commonExecution.TaskExecution) (*commonExecution.TaskExecution, error)

func (s *ScanExecutionService) createManualRun(ctx context.Context, tenantID, userID uint, req *models.ScanRequest, provenance manualScanProvenance) (*commonExecution.TaskExecution, error) {
	if req == nil {
		return nil, errors.New("请求不能为空")
	}
	if err := validateManualScanRequestTriggerType(req.TriggerType); err != nil {
		return nil, err
	}
	req.Source = strings.TrimSpace(req.Source)
	if req.SchemaChangeSource != nil && (req.ParentExecutionID != "" || req.Source != commonExecution.ModuleTransfer || req.EngineID == 0 || req.ItemID != 0 || req.NodeID != 0 || len(req.CatalogPaths) != 0 || len(req.RefGroups) != 0 || len(req.Targets) != 1 || req.ScanDepth != "deep" || !req.Force) {
		return nil, commonAPI.ErrBadRequest
	}
	if req.ParentExecutionID != "" {
		if req.Source != commonExecution.ModuleDevelop && req.Source != commonExecution.ModuleManager && req.Source != commonExecution.ModuleTransfer {
			return nil, commonAPI.ErrBadRequest
		}
	} else if userID == 0 && req.SchemaChangeSource == nil && provenance == nil {
		return nil, commonAPI.ErrForbidden
	}
	var userOrigin *commonExecution.TaskExecution
	if provenance == nil && req.ParentExecutionID == "" && req.SchemaChangeSource == nil {
		var err error
		userOrigin, err = verifiedScanUserOrigin(ctx, tenantID, userID)
		if err != nil {
			return nil, err
		}
	}
	scope, err := s.scanService.ResolveScanScope(tenantID, scanflow.Options{
		EngineID:     req.EngineID,
		CatalogPaths: req.CatalogPaths,
		RefGroups:    req.RefGroups,
		NodeID:       req.NodeID,
		ItemID:       req.ItemID,
		Targets:      req.Targets,
		ScanDepth:    req.ScanDepth,
		Force:        req.Force,
		Source:       req.Source,
	})
	if err != nil {
		return nil, fmt.Errorf("解析扫描范围失败: %w", err)
	}

	req.Encoding = strings.ToLower(strings.TrimSpace(req.Encoding))
	if req.Encoding != "" || req.HasHeader != nil {
		if req.ItemID == 0 || scope.ScanDepth != scanflow.ScanDepthDeep {
			return nil, metaErrors.ErrInvalidDelimitedOptions
		}
		switch req.Encoding {
		case "", "utf-8", "gbk", "gb18030", "utf-16le", "utf-16be":
		default:
			return nil, metaErrors.ErrInvalidDelimitedOptions
		}
		item, err := s.scanService.repo.GetItemByID(tenantID, req.ItemID)
		if err != nil {
			return nil, err
		}
		descriptor := scanflow.KnownItemDescriptorFromAttributes(item.Attributes)
		if descriptor.Layout != "single" || descriptor.DataType != "table" || (descriptor.Format != "csv" && descriptor.Format != "tsv") {
			return nil, metaErrors.ErrInvalidDelimitedOptions
		}
	}

	resource, err := s.engineService.GetResourceByID(scope.EngineID, tenantID)
	if err != nil {
		return nil, fmt.Errorf("验证资源失败: %w", err)
	}
	execution := scantask.NewManualExecution(
		tenantID,
		userID,
		scope.EngineID,
		req.ItemID,
		scantask.NormalizeStorageType(resource.EngineType),
		scope.Targets,
		scope.CatalogPaths,
		scope.RefGroups,
		scope.ScanDepth,
		scope.Force,
		scope.Source,
		time.Now(),
	)
	if userOrigin != nil {
		if err := commonExecution.CopyActorOrigin(execution, userOrigin); err != nil {
			return nil, err
		}
	}

	if req.Encoding != "" {
		execution.ExecutionConfig["encoding"] = req.Encoding
	}
	if req.HasHeader != nil {
		execution.ExecutionConfig["has_header"] = *req.HasHeader
	}
	freezeScanEngineSnapshot(execution, resource)
	if userOrigin != nil {
		refreshScope, err := s.prepareManualRefreshScope(ctx, execution, resource, req, scope)
		if err != nil {
			return nil, err
		}
		if err := freezeManualRefreshScope(execution, refreshScope); err != nil {
			return nil, err
		}
	}

	lockKey := ""
	lockAcquired := false
	if s.dedupService != nil {
		lockKey = s.dedupService.GenerateExecutionLockKey(tenantID, scope.EngineID, req.ItemID, scope.CatalogPaths, scope.RefGroups, scope.Targets)
		acquired, err := s.dedupService.TryAcquireOwnedLock(ctx, lockKey, execution.ExecutionID, 2*time.Hour)
		if err != nil {
			s.log.Warn("标记扫描范围运行失败，将继续创建执行", "error", err, "lock_key", lockKey)
		} else if !acquired {
			return nil, metaErrors.ErrScanScopeActive
		} else {
			lockAcquired = true
		}
	}

	var prior *commonExecution.TaskExecution
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if provenance != nil {
			var err error
			prior, err = provenance(tx, execution)
			if err != nil || prior != nil {
				return err
			}
		} else if err := inheritProducedTargetActor(tx, execution, req); err != nil {
			return err
		}
		return tx.Create(execution).Error
	}); err != nil {
		s.releaseExecutionLock(ctx, lockAcquired, lockKey, execution.ExecutionID, "创建执行失败后释放扫描范围锁失败", "execution_id", execution.ExecutionID)
		return nil, err
	}
	if prior != nil {
		s.releaseExecutionLock(ctx, lockAcquired, lockKey, execution.ExecutionID, "释放未使用扫描范围锁失败", "execution_id", execution.ExecutionID)
		return prior, nil
	}

	return execution, nil
}

type UnscannedRunSubmissionFailure struct {
	EngineID   uint   `json:"engine_id"`
	EngineName string `json:"engine_name"`
	Message    string `json:"message"`
}

type UnscannedRunSubmission struct {
	Runs               []*commonExecution.TaskExecution
	SubmissionFailures []UnscannedRunSubmissionFailure
}

func (s *ScanExecutionService) CreateUnscannedRuns(ctx context.Context, tenantID, userID uint) (UnscannedRunSubmission, error) {
	result := UnscannedRunSubmission{
		Runs:               []*commonExecution.TaskExecution{},
		SubmissionFailures: []UnscannedRunSubmissionFailure{},
	}
	resources, err := s.engineService.GetEnginesWithStats(tenantID)
	if err != nil {
		return result, err
	}

	for _, resource := range resources {
		if resource == nil {
			continue
		}
		if resource.ScannedAt != "" && resource.UnscannedCatalogNodes <= 0 {
			continue
		}
		run, err := s.CreateManualRun(ctx, tenantID, userID, &models.ScanRequest{
			EngineID:  resource.EngineID,
			ScanDepth: scanflow.ScanDepthDeep,
			Force:     false,
			Source:    commonExecution.ModuleMeta,
		})
		if err != nil {
			result.SubmissionFailures = append(result.SubmissionFailures, UnscannedRunSubmissionFailure{
				EngineID:   resource.EngineID,
				EngineName: resource.ResourceName,
				Message:    boundedSubmissionFailure(err.Error()),
			})
			s.log.Warn("未扫描引擎后台扫描运行创建失败，跳过该引擎",
				"engine_id", resource.EngineID,
				"engine_name", resource.ResourceName,
				"error", err,
			)
			continue
		}
		result.Runs = append(result.Runs, run)
	}
	return result, nil
}

func boundedSubmissionFailure(message string) string {
	const maxRunes = 512
	runes := []rune(message)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return message
}

// CreateTaskManualRun 基于已有扫描任务定义创建一次手动执行
func (s *ScanExecutionService) CreateTaskManualRun(ctx context.Context, task *models.ScanTask, userID uint) (*commonExecution.TaskExecution, error) {
	return s.CreateTaskRunWithContext(ctx, task, userID, commonExecution.TriggerTypeManual, commonExecution.ModuleMeta, nil)
}

// CreateTaskRunWithContext 基于已有扫描任务定义创建一次执行，并记录任务体系上下文。
func (s *ScanExecutionService) CreateTaskRunWithContext(ctx context.Context, task *models.ScanTask, userID uint, triggerType string, source string, parentExecutionID *string) (*commonExecution.TaskExecution, error) {
	if task == nil {
		return nil, errors.New("扫描任务不能为空")
	}
	normalizedTriggerType, err := commonExecution.NormalizeTriggerType(triggerType)
	if err != nil {
		return nil, err
	}
	var userOrigin *commonExecution.TaskExecution
	if normalizedTriggerType == commonExecution.TriggerTypeManual && parentExecutionID == nil {
		userOrigin, err = verifiedScanUserOrigin(ctx, task.TenantID, userID)
		if err != nil {
			return nil, err
		}
	}
	var execution *commonExecution.TaskExecution

	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current models.ScanTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND tenant_id = ?", task.ID, task.TenantID).
			First(&current).Error; err != nil {
			return err
		}
		resource := s.lookupScanEngine(current.EngineID, current.TenantID)
		if resource == nil {
			return ErrScanPlanFactsUnavailable
		}
		storageType := scantask.NormalizeStorageType(resource.EngineType)
		if resource != nil && resource.EngineType == "postgresql" && (parentExecutionID != nil || source != commonExecution.ModuleMeta) {
			return commonAPI.ErrForbidden
		}
		if normalizedTriggerType == commonExecution.TriggerTypeManual && parentExecutionID == nil {
			if err := checkScanTaskManagement(ctx, &current, "execute"); err != nil {
				return err
			}
		}
		active, err := metaTaskActiveExecutionCount(tx, current.ID, current.TenantID)
		if err != nil {
			return err
		}
		if active > 0 {
			return fmt.Errorf("%w: meta scan task %d already has an active execution", commonAPI.ErrConflict, current.ID)
		}
		execution = scantask.NewTaskExecution(&current, userID, storageType, normalizedTriggerType, source, parentExecutionID, time.Now())
		freezeScanEngineSnapshot(execution, resource)
		if err := freezeScanTaskDefinition(tx, execution); err != nil {
			return err
		}
		if userOrigin != nil {
			if err := commonExecution.CopyActorOrigin(execution, userOrigin); err != nil {
				return err
			}
		}
		if execution.ParentExecutionID != nil {
			if err := commonExecution.InheritOrchestratorActor(tx, execution); err != nil {
				return err
			}
		}
		if err := tx.Create(execution).Error; err != nil {
			return err
		}
		result := tx.Model(&models.ScanTask{}).Where("id = ? AND tenant_id = ?", current.ID, current.TenantID).Updates(map[string]interface{}{
			"last_execution_id": execution.ExecutionID, "last_execution_status": commonExecution.ExecutionStatusPending, "updated_at": execution.CreatedAt,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("meta scan task %d disappeared while creating execution", current.ID)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	return execution, nil
}

func metaTaskActiveExecutionCount(tx *gorm.DB, taskID, tenantID uint) (int64, error) {
	var count int64
	err := tx.Model(&commonExecution.TaskExecution{}).
		Where("tenant_id = ? AND module = ? AND task_type = ? AND source_task_id = ? AND status IN ?",
			tenantID, commonExecution.ModuleMeta, commonExecution.TaskTypeScan, *commonExecution.NewSourceTaskIDFromUint(taskID),
			[]string{commonExecution.ExecutionStatusPending, commonExecution.ExecutionStatusRunning}).
		Count(&count).Error
	return count, err
}
