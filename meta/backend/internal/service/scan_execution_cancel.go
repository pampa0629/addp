package service

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/execution"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanresource"
	"github.com/addp/meta/internal/scantask"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const scanCancellationKey = models.ScanCancellationKey

var errScanCancellationRequested = scanresource.ErrScanCancellationRequested

type ScanCancellationActor struct {
	PrincipalID          int64
	MembershipID         *int64
	AuthorizationVersion int64
}

// Authorization is current and request-scoped. Holding the execution lock
// excludes claim/completion while recording intent; it never cancels an I/O
// context for an already admitted enumeration.
func (s *ScanExecutionService) CancelManagedScan(ctx context.Context, tenantID uint, id string, actor ScanCancellationActor, authorize func(context.Context, uint) error) (*execution.TaskExecution, error) {
	if authorize == nil {
		return nil, commonapi.ErrForbidden
	}
	return s.cancelScan(ctx, tenantID, id, actor, func(run *execution.TaskExecution, engineID uint) error {
		if frozen := models.NodeRefreshScope(run); !isPGCollection(run) && (frozen == nil || frozen.Query.Target.EngineID != engineID) {
			return commonapi.ErrForbidden
		}
		return authorize(ctx, engineID)
	})
}

func isPGCollection(run *execution.TaskExecution) bool {
	return run.SourceTaskID != nil && run.ExecutionConfig["engine_type"] == "postgresql" && run.ExecutionConfig["scan_depth"] == "basic"
}

func (s *ScanExecutionService) CancelOwnNodeScan(ctx context.Context, tenantID uint, id string, actor ScanCancellationActor) (*execution.TaskExecution, error) {
	return s.cancelScan(ctx, tenantID, id, actor, func(run *execution.TaskExecution, engineID uint) error {
		frozen := models.NodeRefreshScope(run)
		if frozen == nil || frozen.Query.Target.EngineID != engineID || frozen.Operator.PrincipalID != actor.PrincipalID || frozen.Operator.MembershipID != *actor.MembershipID {
			return commonapi.ErrForbidden
		}
		credential, _ := ctx.Value(refreshCredentialKey{}).(string)
		if credential == "" {
			return commonapi.ErrForbidden
		}
		if s.refreshScopes == nil {
			return ErrScanPlanFactsUnavailable
		}
		live, err := s.refreshScopes.GetMetadataRefreshScope(ctx, credential, frozen.Query)
		if err != nil {
			return err
		}
		if live == nil || live.Validate() != nil || live.TenantID != frozen.TenantID || live.EngineVersion != frozen.EngineVersion ||
			!reflect.DeepEqual(live.Query, frozen.Query) || live.Operator.PrincipalID != actor.PrincipalID || live.Operator.MembershipID != *actor.MembershipID ||
			live.Operator.AuthorizationVersion != actor.AuthorizationVersion || !authorization.MetadataRefreshScopeStillCovered(frozen.Ranges, live.Ranges, engineID) {
			return commonapi.ErrForbidden
		}
		return nil
	})
}

type scanCancelCheck func(*execution.TaskExecution, uint) error

func (s *ScanExecutionService) cancelScan(ctx context.Context, tenantID uint, id string, actor ScanCancellationActor, authorize scanCancelCheck) (*execution.TaskExecution, error) {
	parsed, err := uuid.Parse(id)
	if tenantID == 0 || err != nil || parsed == uuid.Nil || parsed.String() != id || actor.PrincipalID <= 0 || actor.MembershipID == nil || *actor.MembershipID <= 0 {
		return nil, commonapi.ErrBadRequest
	}
	return s.recordScanCancellation(ctx, tenantID, id, commonmodels.JSONMap{"principal_id": strconv.FormatInt(actor.PrincipalID, 10), "tenant_membership_id": strconv.FormatInt(*actor.MembershipID, 10), "reason": "user_requested"}, authorize)
}

func (s *ScanExecutionService) recordScanCancellation(ctx context.Context, tenantID uint, id string, intent commonmodels.JSONMap, authorize scanCancelCheck) (*execution.TaskExecution, error) {
	var run execution.TaskExecution
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id=? AND execution_id=? AND module=? AND task_type=? AND execution_boundary=?", tenantID, id, execution.ModuleMeta, execution.TaskTypeScan, execution.ExecutionBoundaryBounded).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&run).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return commonapi.ErrNotFound
			}
			return err
		}
		config := scanflow.ParseExecutionConfig(run.ExecutionConfig)
		if config.EngineID == 0 {
			return commonapi.ErrForbidden
		}
		if err := authorize(&run, config.EngineID); err != nil {
			return err
		}
		if run.IsCompleted() {
			return nil
		}
		now, err := execution.DatabaseNow(tx)
		if err != nil {
			return err
		}
		if _, exists := run.Metadata[scanCancellationKey]; !exists {
			if run.Metadata == nil {
				run.Metadata = commonmodels.JSONMap{}
			}
			intent["requested_at"] = now.UTC().Format(time.RFC3339Nano)
			run.Metadata[scanCancellationKey] = intent
			if err := tx.Model(&execution.TaskExecution{}).Where("tenant_id=? AND execution_id=?", tenantID, id).Update("metadata", run.Metadata).Error; err != nil {
				return err
			}
		}
		if run.Status == execution.ExecutionStatusPending {
			if beforeDispatch(&run, run.Attempt) {
				// Previously leased: keep cancellation intent for the next
				// worker's pre-read check, never pretend it was unstarted.
				return nil
			}
			if run.Attempt != 0 {
				return commonapi.ErrConflict
			}
			identity := execution.PendingIdentity{ExecutionID: run.ExecutionID, TenantID: run.TenantID, Module: run.Module, TaskType: run.TaskType, Source: run.Source}
			if err := execution.CancelUnstarted(ctx, tx, identity); err != nil {
				return err
			}
			if run.SourceTaskID != nil {
				taskID, err := execution.ParseSourceTaskIDUint(run.SourceTaskID)
				if err != nil {
					return err
				}
				if err := tx.Model(&models.ScanTask{}).Where("tenant_id=? AND id=? AND last_execution_id=?", tenantID, taskID, id).Updates(scantask.TaskStatusBackfillFields(id, execution.ExecutionStatusCancelled, now)).Error; err != nil {
					return err
				}
			}
			return tx.Where("tenant_id=? AND execution_id=?", tenantID, id).Take(&run).Error
		}
		if run.Status != execution.ExecutionStatusRunning {
			return commonapi.ErrConflict
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if run.Status == execution.ExecutionStatusCancelled {
		config := scanflow.ParseExecutionConfig(run.ExecutionConfig)
		if s.dedupService != nil {
			key := s.dedupService.GenerateExecutionLockKey(tenantID, config.EngineID, config.ItemID, config.CatalogPaths, config.RefGroups, config.Targets)
			s.releaseExecutionLock(ctx, true, key, id, "release cancelled scan lock failed")
		}
	}
	return &run, nil
}

func (s *ScanExecutionService) checkScanCancellation(ctx context.Context, tenantID int, id string) error {
	var run execution.TaskExecution
	if err := s.db.WithContext(ctx).Select("metadata, status").Where("tenant_id=? AND execution_id=? AND module=? AND task_type=?", tenantID, id, execution.ModuleMeta, execution.TaskTypeScan).Take(&run).Error; err != nil {
		return err
	}
	if _, exists := run.Metadata[scanCancellationKey]; exists {
		return errScanCancellationRequested
	}
	if run.Status == execution.ExecutionStatusCancelled {
		return errScanCancellationRequested
	}
	return nil
}
