package repository

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	commonapi "github.com/addp/common/api"
	plugin "github.com/addp/common/engine/plugin"
	execution "github.com/addp/common/execution"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/common/production"
	"github.com/addp/common/resourcetree"
	"github.com/addp/transfer/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *TaskRepository) BeginTargetProduction(ctx context.Context, lease execution.Lease, locator string, engineVersion int64, namespaceTerm string) error {
	if engineVersion <= 0 || (namespaceTerm != plugin.EngineCatalogTermSchema && namespaceTerm != plugin.EngineCatalogTermDatabase) {
		return commonapi.ErrBadRequest
	}
	return r.changeTargetProduction(ctx, lease, locator, func(item execution.TaskExecution, now time.Time) (models.TargetProduction, error) {
		if _, exists := item.Metadata[models.TargetProductionMetadataKey]; exists {
			return models.TargetProduction{}, fmt.Errorf("%w: target production already started; do not replay target operations", commonapi.ErrConflict)
		}
		return models.TargetProduction{SchemaVersion: models.TargetProductionSchema, TenantID: item.TenantID, ExecutionID: item.ExecutionID, Attempt: item.Attempt, RetryOfExecutionID: item.RetryOfExecutionID, TargetLocator: locator, NamespaceTerm: namespaceTerm, TargetEngineVersion: engineVersion, Phase: models.TargetProductionPending, StartedAt: now}, nil
	})
}

func (r *TaskRepository) RecordTargetPreparation(ctx context.Context, lease execution.Lease, locator string, preparation plugin.TableTargetPreparation) error {
	return r.changeTargetProduction(ctx, lease, locator, func(item execution.TaskExecution, now time.Time) (models.TargetProduction, error) {
		record, err := targetProductionForExecution(item, locator)
		if err != nil {
			return record, err
		}
		switch preparation.Disposition {
		case plugin.TableTargetCreated, plugin.TableTargetRecreated, plugin.TableTargetReused:
		default:
			return record, fmt.Errorf("unavailable target preparation cannot be recorded")
		}
		if record.Phase != models.TargetProductionPending {
			if record.Preparation != preparation.Disposition {
				return record, fmt.Errorf("%w: target preparation is immutable", commonapi.ErrConflict)
			}
			return record, nil
		}
		record.Phase, record.Preparation, record.PreparedAt = models.TargetProductionPrepared, preparation.Disposition, &now
		return record, nil
	})
}

func (r *TaskRepository) RecordTargetCommit(ctx context.Context, lease execution.Lease, locator string, sources *plugin.QueryReadSet, createdAndCommitted bool, digest string, imported *production.PrivateUploadProof, versions []production.EngineVersion) error {
	if err := execution.ValidateProductionReadSet(sources); err != nil {
		return err
	}
	if production.ValidateEngineVersions(sources, versions) != nil {
		return production.ErrEvidence
	}
	versions = append([]production.EngineVersion(nil), versions...)
	sources = sources.Clone()
	if imported != nil {
		copy := *imported
		imported = &copy
	}
	return r.changeTargetProduction(ctx, lease, locator, func(item execution.TaskExecution, now time.Time) (models.TargetProduction, error) {
		record, err := targetProductionForExecution(item, locator)
		if err != nil {
			return record, err
		}
		if imported != nil {
			taskID, err := execution.ParseSourceTaskIDUint(item.SourceTaskID)
			if err != nil || taskID != imported.TaskID || item.ActorPrincipalID == nil || *item.ActorPrincipalID != imported.UploaderID {
				return record, fmt.Errorf("private import evidence does not match its execution")
			}
		}
		if record.Phase == models.TargetProductionPending {
			return record, fmt.Errorf("%w: target preparation is not recorded", commonapi.ErrConflict)
		}
		if createdAndCommitted && record.Preparation != plugin.TableTargetCreated {
			return record, fmt.Errorf("creation evidence cannot describe an existing target")
		}
		if record.Phase == models.TargetProductionPrepared {
			record.Phase, record.CommittedAt = models.TargetProductionCommitted, &now
			record.SourceReadSet = sources
			record.SourceEngineVersions = versions
			record.ManagerImport = imported
			record.CreatedAndCommitted = createdAndCommitted
			record.CreatedTableDigest = digest
		} else if !reflect.DeepEqual(record.SourceEngineVersions, versions) || !reflect.DeepEqual(record.SourceReadSet, sources) || !reflect.DeepEqual(record.ManagerImport, imported) || record.CreatedAndCommitted != createdAndCommitted || record.CreatedTableDigest != digest {
			return record, fmt.Errorf("%w: committed production facts are immutable", commonapi.ErrConflict)
		}
		return record, nil
	})
}

func targetProductionForExecution(item execution.TaskExecution, locator string) (models.TargetProduction, error) {
	record, err := models.DecodeTargetProduction(item.Metadata[models.TargetProductionMetadataKey])
	if err != nil {
		return record, err
	}
	if record.TenantID != item.TenantID || record.ExecutionID != item.ExecutionID || record.Attempt != item.Attempt || record.TargetLocator != locator || !sameProductionRetry(record.RetryOfExecutionID, item.RetryOfExecutionID) {
		return record, fmt.Errorf("%w: target production identity changed", commonapi.ErrConflict)
	}
	return record, nil
}

func sameProductionRetry(left, right *string) bool {
	return (left == nil && right == nil) || (left != nil && right != nil && *left == *right)
}

func (r *TaskRepository) changeTargetProduction(ctx context.Context, lease execution.Lease, locator string, change func(execution.TaskExecution, time.Time) (models.TargetProduction, error)) error {
	loc, err := resourcetree.ParseURI(locator)
	if err != nil || loc == nil || loc.EngineID == 0 || loc.Type != resourcetree.TypeTable || len(loc.Path) != 2 || loc.ItemID != nil || loc.NodeID != nil || loc.ToURI() != locator {
		return fmt.Errorf("exact canonical native table locator is required")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var item execution.TaskExecution
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("execution_id=? AND tenant_id=? AND module=? AND task_type=? AND execution_boundary=? AND status=? AND attempt=? AND lease_token=? AND lease_owner=?", lease.ExecutionID, lease.TenantID, execution.ModuleTransfer, execution.TaskTypeSync, execution.ExecutionBoundaryBounded, execution.ExecutionStatusRunning, lease.Attempt, lease.Token, lease.Owner).First(&item).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("%w: target production execution is not owned", commonapi.ErrConflict)
			}
			return err
		}
		now, err := execution.DatabaseNow(tx)
		if err != nil {
			return err
		}
		if item.LeaseExpiresAt == nil || !item.LeaseExpiresAt.After(now) {
			return fmt.Errorf("%w: target production lease expired", commonapi.ErrConflict)
		}
		prior, priorErr := models.DecodeTargetProduction(item.Metadata[models.TargetProductionMetadataKey])
		record, err := change(item, now)
		if err != nil {
			return err
		}
		encoded, err := models.EncodeTargetProduction(record)
		if err != nil {
			return err
		}
		if item.Metadata == nil {
			item.Metadata = commonmodels.JSONMap{}
		}
		item.Metadata[models.TargetProductionMetadataKey] = encoded
		_, hasDelivery := item.Metadata[models.ProductionAuthorizationMetadataKey]
		if !hasDelivery && priorErr == nil && prior.Phase == models.TargetProductionPrepared && record.Phase == models.TargetProductionCommitted {
			if state := models.InitialProductionAuthorization(&item, now); state != nil {
				item.Metadata[models.ProductionAuthorizationMetadataKey] = state
			}
		}
		return execution.UpdateWithLease(ctx, tx, lease, map[string]interface{}{"metadata": item.Metadata})
	})
}
