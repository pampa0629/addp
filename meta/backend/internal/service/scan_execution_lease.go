package service

import (
	"context"
	"fmt"
	"strconv"
	"time"

	commonExecution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scantask"
	"gorm.io/gorm"
)

func (s *ScanExecutionService) ClaimNextBoundedExecution(ctx context.Context, workerID string, now time.Time, leaseDuration time.Duration) (*commonExecution.TaskExecution, *commonExecution.Lease, error) {
	var execution *commonExecution.TaskExecution
	var lease *commonExecution.Lease
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		candidate, err := repository.NextScanCandidate(ctx, tx)
		if err != nil || candidate == nil {
			return err
		}
		execution, lease, err = commonExecution.ClaimPending(ctx, tx, *candidate, commonExecution.ClaimOptions{
			Module: commonExecution.ModuleMeta, TaskType: commonExecution.TaskTypeScan,
			WorkerID: workerID, LeaseDuration: leaseDuration,
		}, nil)
		if err == nil && execution != nil {
			err = commonExecution.AppendBoundedEvent(ctx, tx, *lease, commonExecution.EventInput{Kind: "started"})
		}
		if err != nil || execution == nil || execution.SourceTaskID == nil {
			return err
		}
		taskID, err := commonExecution.ParseSourceTaskIDUint(execution.SourceTaskID)
		if err != nil {
			return err
		}
		result := tx.Model(&models.ScanTask{}).
			Where("id = ? AND tenant_id = ? AND last_execution_id = ? AND last_execution_status = ?", taskID, execution.TenantID, execution.ExecutionID, commonExecution.ExecutionStatusPending).
			Updates(map[string]interface{}{"last_run_at": execution.StartedAt, "last_execution_status": commonExecution.ExecutionStatusRunning, "updated_at": now})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			if absent, err := scanTaskDefinitionAbsent(tx, execution.TenantID, taskID); err != nil {
				return err
			} else if absent {
				// A deleted definition must not strand its pending execution.
				// The owner check will deny it before source dispatch and record
				// the failed attempt without recreating a task summary.
				return commonExecution.UpdateWithLease(ctx, tx, *lease, nil)
			}
			return fmt.Errorf("meta task %d summary no longer matches execution %s", taskID, execution.ExecutionID)
		}
		var fields map[string]any
		if recoverableBasicScan(execution) && (execution.Attempt == 1 || beforeDispatch(execution, execution.Attempt-1)) {
			execution.Metadata = commonModels.JSONMap{scanAdmissionKey: strconv.Itoa(lease.Attempt)}
			fields = map[string]any{"metadata": execution.Metadata}
		}
		return commonExecution.UpdateWithLease(ctx, tx, *lease, fields)
	})
	if err != nil {
		return nil, nil, err
	}
	return execution, lease, nil
}

// This is positive evidence for one attempt, never inferred from a lack of
// progress. Workers predating this protocol cannot create a matching marker.
const scanAdmissionKey = "scan_before_dispatch_attempt"

func recoverableBasicScan(run *commonExecution.TaskExecution) bool {
	cfg := run.ExecutionConfig
	digest, _ := cfg["task_definition_digest"].(string)
	if run.Source != commonExecution.ModuleMeta || run.SourceTaskID == nil || run.ParentExecutionID != nil ||
		run.ExecutionAuthorizationID != nil || run.Progress != 0 || digest == "" ||
		cfg["engine_type"] != "postgresql" || cfg["scan_depth"] != "basic" {
		return false
	}
	for _, k := range []string{"initial_production_receipt", "production_basic_execution_id", "upload_receipt", "refresh_scope"} {
		if _, exists := cfg[k]; exists {
			return false
		}
	}
	for k := range run.Metadata {
		if k != commonExecution.ObservabilityKey && k != scanAdmissionKey {
			return false
		}
	}
	return true
}

func beforeDispatch(run *commonExecution.TaskExecution, attempt int) bool {
	return attempt > 0 && run.Metadata[scanAdmissionKey] == strconv.Itoa(attempt)
}

// Retire the marker under the active lease before the first source operation.
// A concurrently recorded cancellation must survive this transition.
func (s *ScanExecutionService) beginScan(ctx context.Context, run *commonExecution.TaskExecution, lease commonExecution.Lease) error {
	fields := scantask.RunningExecutionFields()
	if !beforeDispatch(run, lease.Attempt) {
		return commonExecution.UpdateWithLease(ctx, s.db, lease, fields)
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := commonExecution.LockActiveLease(ctx, tx, lease)
		if err != nil {
			return err
		}
		if !beforeDispatch(current, lease.Attempt) {
			return fmt.Errorf("scan admission already consumed")
		}
		delete(current.Metadata, scanAdmissionKey)
		fields["metadata"] = current.Metadata
		return commonExecution.UpdateWithLease(ctx, tx, lease, fields)
	})
}

func (s *ScanExecutionService) FailExpiredBoundedExecutions(ctx context.Context, now time.Time, limit int) (int, error) {
	type expiredLock struct {
		executionID string
		tenantID    int
		config      scanflow.ExecutionConfig
	}
	locks := make([]expiredLock, 0)
	count := 0
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		items, err := commonExecution.FindExpiredForUpdate(ctx, tx, commonExecution.ExpiredOptions{
			Module: commonExecution.ModuleMeta, TaskType: commonExecution.TaskTypeScan, Limit: limit,
		})
		if err != nil {
			return err
		}
		for i := range items {
			item := items[i]
			lease, err := commonExecution.LeaseFromExecution(item)
			if err != nil {
				return err
			}
			if item.Attempt < item.MaxAttempts && recoverableBasicScan(&item) && beforeDispatch(&item, item.Attempt) {
				if err := commonExecution.RetryExpired(ctx, tx, lease, "采集前租约过期，等待重新领取"); err != nil {
					return err
				}
				if err := updateScanTaskSummary(tx, &item, commonExecution.ExecutionStatusPending, now); err != nil {
					return err
				}
				// The same execution still owns its deduplication lock.
				count++
				continue
			}
			fields := map[string]interface{}{
				"current_step": "执行租约已过期，需要显式重试",
				"error_details": commonModels.JSONMap{
					"code":    "meta.execution.lease_expired_recovery_required",
					"message": "meta scan execution lease expired; inspect partial metadata before retrying",
				},
			}
			if err := commonExecution.FailExpiredWithEvent(ctx, tx, lease, fields); err != nil {
				return err
			}
			if err := updateScanTaskSummary(tx, &item, commonExecution.ExecutionStatusFailed, now); err != nil {
				return err
			}
			locks = append(locks, expiredLock{executionID: item.ExecutionID, tenantID: item.TenantID, config: scanflow.ParseExecutionConfig(item.ExecutionConfig)})
			count++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, item := range locks {
		if s.dedupService == nil || item.config.EngineID == 0 {
			continue
		}
		lockKey := s.dedupService.GenerateExecutionLockKey(uint(item.tenantID), item.config.EngineID, item.config.ItemID, item.config.CatalogPaths, item.config.RefGroups, item.config.Targets)
		s.releaseExecutionLock(ctx, true, lockKey, item.executionID, "释放过期扫描执行范围锁失败", "execution_id", item.executionID)
	}
	return count, nil
}

func (s *ScanExecutionService) completeBoundedExecution(ctx context.Context, execution *commonExecution.TaskExecution, status string, completedAt time.Time, fields map[string]interface{}) error {
	if execution == nil {
		return fmt.Errorf("scan execution is required")
	}
	lease, ok := s.boundedLease(ctx, execution.ExecutionID)
	if !ok {
		return fmt.Errorf("scan execution %s has no active bounded lease", execution.ExecutionID)
	}
	delete(fields, "status")
	delete(fields, "completed_at")
	delete(fields, "updated_at")
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Completion owns summary counters; preserve the final typed progress snapshot.
		current, err := commonExecution.LockActiveLease(ctx, tx, lease)
		if err != nil {
			return err
		}
		if cancellation, requested := current.Metadata[scanCancellationKey]; requested {
			status = commonExecution.ExecutionStatusCancelled
			// Do not publish the losing completion's failure or 100% progress.
			delete(fields, "progress")
			delete(fields, "error_details")
			fields["current_step"] = "cancelled"
			metadata, ok := fields["metadata"].(commonModels.JSONMap)
			if !ok {
				metadata = commonModels.JSONMap{}
				fields["metadata"] = metadata
			}
			metadata[scanCancellationKey] = cancellation
		}
		if progress := models.ObserveScanProgress(current.Metadata); progress != nil {
			if metadata, ok := fields["metadata"].(commonModels.JSONMap); ok {
				metadata["scan_progress"] = progress
			}
		}
		if origin, exists := current.Metadata["schema_change_source"]; exists {
			if metadata, ok := fields["metadata"].(commonModels.JSONMap); ok {
				metadata["schema_change_source"] = origin
			}
		}
		if isMosaicProducedScan(execution) {
			if metadata, ok := fields["metadata"].(commonModels.JSONMap); ok {
				metadata["produced_target"] = current.Metadata["produced_target"]
			}
		}
		if err := updateScanTaskSummary(tx, execution, status, completedAt); err != nil {
			return err
		}
		if err := commonExecution.CompleteWithEvent(ctx, tx, lease, status, fields); err != nil {
			return err
		}
		// NOTIFY is delivered only after commit. It carries no path, blob, or authority.
		if hint := gitScanHint(current, status); hint != "" && tx.Dialector.Name() == "postgres" {
			return tx.Exec("SELECT pg_notify('addp_meta_git_scan', ?)", hint).Error
		}
		return nil
	})
}

func updateScanTaskSummary(tx *gorm.DB, execution *commonExecution.TaskExecution, status string, completedAt time.Time) error {
	if execution == nil || execution.SourceTaskID == nil {
		return nil
	}
	taskID, err := commonExecution.ParseSourceTaskIDUint(execution.SourceTaskID)
	if err != nil {
		return err
	}
	result := tx.Model(&models.ScanTask{}).
		Where("id = ? AND tenant_id = ? AND last_execution_id = ? AND last_execution_status = ?", taskID, execution.TenantID, execution.ExecutionID, commonExecution.ExecutionStatusRunning).
		Updates(scantask.TaskStatusBackfillFields(execution.ExecutionID, status, completedAt))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		if absent, err := scanTaskDefinitionAbsent(tx, execution.TenantID, taskID); err != nil {
			return err
		} else if absent {
			return nil
		}
		return fmt.Errorf("meta task %d summary no longer matches execution %s", taskID, execution.ExecutionID)
	}
	return nil
}

func scanTaskDefinitionAbsent(tx *gorm.DB, tenantID int, taskID uint) (bool, error) {
	var count int64
	err := tx.Model(&models.ScanTask{}).Where("tenant_id=? AND id=?", tenantID, taskID).Count(&count).Error
	return count == 0, err
}

func gitScanHint(run *commonExecution.TaskExecution, status string) string {
	if status != commonExecution.ExecutionStatusSuccess || run.TenantID <= 0 {
		return ""
	}
	cfg := scanflow.ParseExecutionConfig(run.ExecutionConfig)
	if cfg.StorageType != "git" || cfg.EngineID == 0 {
		return ""
	}
	return fmt.Sprintf("%d/%d", run.TenantID, cfg.EngineID)
}
