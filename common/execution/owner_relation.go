package execution

import (
	"context"
	"fmt"

	"gorm.io/gorm"
)

// ForOwner selects a closed execution relation on the caller's transaction.
// Pass its result only to execution operations. Keep private writes on tx.
// The alias also scopes correlated queue predicates. No base-table fallback.
func ForOwner(tx *gorm.DB, owner string) *gorm.DB {
	scope := tx.Session(&gorm.Session{})
	if tx.Dialector.Name() == "postgres" && owner == AudienceKnowledge {
		return scope.Table("common.knowledge_task_executions AS task_executions").Session(&gorm.Session{})
	}
	scope.AddError(fmt.Errorf("unsupported execution owner or platform"))
	return scope
}

// CreateOwnerPending only supplies fields admitted at initial creation. Never
// request INSERT on authorization, lease, result, or generated identity columns.
func CreateOwnerPending(ctx context.Context, tx *gorm.DB, owner string, item *TaskExecution) error {
	if tx == nil || item == nil || item.Module != owner || item.Source != owner || item.ID != 0 || item.ParentExecutionID != nil || item.RetryOfExecutionID != nil || item.ExecutionAuthorizationID != nil || item.AuthorizationExpiresAt != nil {
		return fmt.Errorf("invalid initial owner execution")
	}
	insert := ForOwner(tx, owner).Select(
		"tenant_id", "execution_id", "module", "source", "task_type", "source_task_id",
		"trigger_type", "execution_boundary", "max_attempts", "actor_principal_id",
		"actor_tenant_membership_id", "issued_authorization_version", "triggered_by",
		"execution_config", "metadata", "status", "created_at", "updated_at")
	return CreatePending(ctx, insert, item)
}
