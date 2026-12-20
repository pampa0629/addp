package repository

import (
	"context"
	"fmt"
	commonExecution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/quality/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"time"
)

func (r *PlanRepository) AttachPendingAuthorization(ctx context.Context, tenantID int64, executionID string, fields map[string]interface{}) error {
	id, idOK := fields["execution_authorization_id"].(*int64)
	principal, principalOK := fields["actor_principal_id"].(*int64)
	membership, membershipOK := fields["actor_tenant_membership_id"].(*int64)
	version, versionOK := fields["issued_authorization_version"].(*int64)
	expiresAt, expiryOK := fields["authorization_expires_at"].(time.Time)
	if len(fields) != 5 || !idOK || id == nil || !principalOK || principal == nil || !membershipOK || membership == nil || !versionOK || version == nil || !expiryOK {
		return fmt.Errorf("quality execution authorization fields are invalid")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var item commonExecution.TaskExecution
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND execution_id = ? AND module = ? AND task_type = ?", tenantID, executionID, commonExecution.ModuleQuality, commonExecution.TaskTypeQualityPlan).First(&item).Error
		if err != nil {
			return err
		}

		return commonExecution.AttachPendingAuthorization(ctx, tx, commonExecution.PendingIdentity{ExecutionID: item.ExecutionID, TenantID: item.TenantID, Module: item.Module, TaskType: item.TaskType, Source: item.Source}, commonExecution.PendingAuthorization{ID: *id, ExpiresAt: expiresAt, ActorPrincipalID: *principal, ActorTenantMembershipID: *membership, IssuedAuthorizationVersion: *version})
	})
}

// Only the submitting request can bind the user's authorization. A crashed
// request has no lease for the normal expired-attempt recovery loop to find.
func unadmittedManualPlans(tx *gorm.DB) *gorm.DB {
	return tx.Where("module = ? AND task_type = ? AND source = ? AND trigger_type = ? AND execution_boundary = ? AND status = ?",
		commonExecution.ModuleQuality, commonExecution.TaskTypeQualityPlan, commonExecution.ModuleQuality,
		commonExecution.TriggerTypeManual, commonExecution.ExecutionBoundaryBounded, commonExecution.ExecutionStatusPending).
		Where("parent_execution_id IS NULL AND source_task_id IS NOT NULL AND attempt = 0 AND progress = 0").
		Where("execution_authorization_id IS NULL AND authorization_expires_at IS NULL").
		Where("started_at IS NULL AND completed_at IS NULL AND execution_time_ms IS NULL").
		Where("lease_owner IS NULL AND lease_token IS NULL AND lease_expires_at IS NULL")
}

func (r *PlanRepository) RecoverInterruptedAuthorizations(ctx context.Context) error {
	// Allow the 30s System request and its local commit to finish.
	const grace = 2 * time.Minute
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now, err := commonExecution.DatabaseNow(tx)
		if err != nil {
			return err
		}
		var items []commonExecution.TaskExecution
		if err := unadmittedManualPlans(tx).Where("created_at < ?", now.Add(-grace)).
			Order("created_at, id").Limit(100).Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Find(&items).Error; err != nil {
			return err
		}
		for _, item := range items {
			taskID, err := commonExecution.ParseSourceTaskIDUint(item.SourceTaskID)
			if err != nil {
				return err
			}
			if err := failPendingPlan(ctx, tx, item, int64(taskID), now, "quality.authorization.issue_failed"); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *PlanRepository) FailPendingExecution(ctx context.Context, taskID, tenantID int64, executionID, errorCode string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var item commonExecution.TaskExecution
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("module = ? AND task_type = ? AND status = ?", commonExecution.ModuleQuality, commonExecution.TaskTypeQualityPlan, commonExecution.ExecutionStatusPending).
			Where("tenant_id = ? AND execution_id = ? AND source_task_id = ?", tenantID, executionID, *commonExecution.NewSourceTaskIDFromInt(int(taskID))).First(&item).Error; err != nil {
			return err
		}
		now, err := commonExecution.DatabaseNow(tx)
		if err != nil {
			return err
		}
		return failPendingPlan(ctx, tx, item, taskID, now, errorCode)
	})
}

func failPendingPlan(ctx context.Context, tx *gorm.DB, item commonExecution.TaskExecution, taskID int64, now time.Time, errorCode string) error {
	if err := tx.Model(&models.QualityPlan{}).Where("id = ? AND tenant_id = ? AND last_execution_id = ? AND last_execution_status = ?", taskID, item.TenantID, item.ExecutionID, commonExecution.ExecutionStatusPending).Updates(map[string]interface{}{"last_run_at": now, "last_execution_status": commonExecution.ExecutionStatusFailed}).Error; err != nil {
		return err
	}
	return commonExecution.FailPending(ctx, tx, commonExecution.PendingIdentity{ExecutionID: item.ExecutionID, TenantID: item.TenantID, Module: item.Module, TaskType: item.TaskType, Source: item.Source}, map[string]interface{}{"error_details": commonModels.JSONMap{"code": errorCode, "message": "quality execution authorization could not be prepared"}})
}
