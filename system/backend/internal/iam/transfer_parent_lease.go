package iam

import (
	"context"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/addp/common/models"
	"github.com/google/uuid"
	"gorm.io/gorm/clause"
)

type transferLeaseFacts struct {
	ExecutionAuthorizationProvenance
	ExecutionAuthorizationID *int64
	ParentExpiresAt          time.Time
}

// A running label can outlive its lease until the Orchestrator supervisor
// recovers the row. Lock both records and sample the database clock after
// any lock wait. Never return the parent lease token to the child.
func (r *Repository) transferLease(ctx context.Context, id uuid.UUID, attempt int, token uuid.UUID) (*transferLeaseFacts, error) {
	if id == uuid.Nil || attempt <= 0 || token == uuid.Nil {
		return nil, commonapi.ErrNotFound
	}
	var row struct {
		Facts transferLeaseFacts `gorm:"embedded"`
		execution.TransferStepFacts
		SourceTaskID    *string
		TriggerType     string
		Metadata        models.JSONMap
		ExecutionConfig models.JSONMap
	}
	err := r.db.WithContext(ctx).Table("common.task_executions AS child").
		Select(`child.execution_id, child.parent_execution_id, child.tenant_id, child.execution_authorization_id,
            child.actor_principal_id, child.actor_tenant_membership_id, child.issued_authorization_version,
            child.lease_expires_at, parent.lease_expires_at AS parent_expires_at, child.trigger_type, child.source_task_id, child.metadata, child.execution_config, `+execution.TransferStepColumns(r.db)).
		Joins(`JOIN common.task_executions AS parent ON parent.execution_id = child.parent_execution_id
        AND parent.tenant_id = child.tenant_id
        AND parent.trigger_type = child.trigger_type AND child.trigger_type IN ('manual','scheduled')
        AND parent.actor_principal_id = child.actor_principal_id
        AND parent.actor_tenant_membership_id = child.actor_tenant_membership_id
        AND parent.issued_authorization_version = child.issued_authorization_version`).
		Where(`child.execution_id = ? AND child.module = 'transfer' AND child.task_type = 'sync'
        AND child.source = 'orchestrator' AND child.execution_boundary = 'bounded' AND child.status = 'running'
        AND child.attempt = ? AND child.lease_token = ? AND child.lease_expires_at IS NOT NULL
        AND parent.module = 'orchestrator' AND parent.task_type = 'orchestration' AND parent.execution_boundary = 'bounded'
        AND parent.status = 'running' AND parent.attempt > 0 AND parent.lease_owner <> ''
        AND parent.lease_token IS NOT NULL AND parent.lease_expires_at IS NOT NULL`, id, attempt, token).
		Clauses(clause.Locking{Strength: "SHARE"}).Take(&row).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	parentID := row.Facts.ParentExecutionID.String()
	if !row.CheckTransferChild(&execution.TaskExecution{
		ExecutionID: id.String(), ParentExecutionID: &parentID, TenantID: int(row.Facts.TenantID),
		SourceTaskID: row.SourceTaskID, TriggerType: row.TriggerType,
		Metadata: row.Metadata, ExecutionConfig: row.ExecutionConfig,
	}) {
		return nil, commonapi.ErrNotFound
	}
	now, err := r.CurrentDatabaseTime(ctx)
	if err != nil {
		return nil, err
	}
	if row.Facts.ParentExpiresAt.Before(row.Facts.LeaseExpiresAt) {
		row.Facts.LeaseExpiresAt = row.Facts.ParentExpiresAt
	}
	if !row.Facts.LeaseExpiresAt.After(now) {
		return nil, commonapi.ErrNotFound
	}
	return &row.Facts, nil
}

func (r *Repository) transferAuthorizationLease(ctx context.Context, a *ExecutionAuthorization) (*transferLeaseFacts, error) {
	if a.SourceExecutionAttempt == nil || a.SourceExecutionLeaseToken == nil {
		return nil, ErrExecutionAuthorizationUnavailable
	}
	row, err := r.transferLease(ctx, a.ExecutionID, *a.SourceExecutionAttempt, *a.SourceExecutionLeaseToken)
	if err != nil {
		return nil, err
	}
	if row.TenantID != a.TenantID || row.ActorPrincipalID != a.ActorPrincipalID || row.ActorTenantMembershipID != a.TenantMembershipID || row.IssuedAuthorizationVersion != a.IssuedAuthorizationVersion {
		return nil, ErrExecutionAuthorizationUnavailable
	}
	return row, nil
}
