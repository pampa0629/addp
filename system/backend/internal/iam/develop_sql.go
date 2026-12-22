package iam

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/common/query"
)

// A later global version is not proof of revocation in this tenant. Only a
// persisted standalone SQL execution may instead prove current access. The
// original EA, version and membership remain immutable audit evidence.
func (r *Repository) standaloneSQL(ctx context.Context, a *ExecutionAuthorization, engineID int64, effect string, pending bool, now time.Time) (bool, error) {
	if a == nil || a.Audience != execution.AudienceDevelop || a.SourceType != executionAuthorizationSourceUser || a.SourceExecutionAttempt != nil || a.SourceExecutionLeaseToken != nil || a.SourceNotebookSessionAuthorizationID != nil || a.InternalTask != nil || a.DevelopFileScope != nil || a.SourceReadScope != nil || a.CleanupScope != nil || a.IssuedAuthorizationVersion <= 0 || effect != "read" && effect != "write" {
		return false, nil
	}
	q := r.db.WithContext(ctx).Table("common.task_executions").Select("execution_config").
		Where("tenant_id=? AND execution_id=? AND execution_authorization_id=? AND actor_principal_id=? AND actor_tenant_membership_id=? AND issued_authorization_version=?", a.TenantID, a.ExecutionID, a.ID, a.ActorPrincipalID, a.TenantMembershipID, a.IssuedAuthorizationVersion).
		Where("module='develop' AND source='develop' AND task_type='query' AND execution_boundary='bounded' AND parent_execution_id IS NULL")
	if pending {
		q = q.Where("status='pending' AND attempt=0 AND started_at IS NULL AND lease_token IS NULL AND lease_expires_at IS NULL")
	} else {
		q = q.Where("status='running' AND attempt>0 AND lease_token IS NOT NULL AND lease_expires_at>?", now)
	}
	var row struct{ ExecutionConfig string }
	result := q.Limit(1).Find(&row)
	if result.Error != nil || result.RowsAffected != 1 {
		return false, result.Error
	}
	var cfg struct {
		EngineID  int64           `json:"engine_id"`
		Federated json.RawMessage `json:"federated_query_binding"`
		Content   struct {
			Query string
			Type  string `json:"query_type"`
		}
	}
	if json.Unmarshal([]byte(row.ExecutionConfig), &cfg) != nil || cfg.EngineID <= 0 || engineID != 0 && engineID != cfg.EngineID || len(cfg.Federated) != 0 || !strings.EqualFold(strings.TrimSpace(cfg.Content.Type), "sql") {
		return false, nil
	}
	actual, err := query.Classify(cfg.Content.Query)
	if err != nil || string(actual) != effect {
		return false, nil
	}
	access, err := r.GetExecutionAuthorizationEngineAccess(ctx, a.ID, cfg.EngineID)
	if err != nil || len(access.Effects) != 1 || access.Effects[0] != effect {
		return false, err
	}
	var count int64
	err = r.db.WithContext(ctx).Table("system.engines").Where("tenant_id=? AND id=? AND engine_type IN ('postgresql','mysql') AND lifecycle_state='active' AND deleted_at IS NULL", a.TenantID, cfg.EngineID).Count(&count).Error
	return count == 1, err
}

func (r *Repository) lockDevelopSQLActor(ctx context.Context, a *ExecutionAuthorization, engineID int64, effect string, pending bool) (*Principal, *TenantMembership, time.Time, error) {
	principal, member, tenant, err := r.LockUserAuthorizationSource(ctx, a.ActorPrincipalID, a.TenantMembershipID, a.TenantID)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	now, err := r.CurrentDatabaseTime(ctx)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	if !activeExecutionActor(principal, member, tenant, now) || principal.AuthorizationVersion < a.IssuedAuthorizationVersion {
		return nil, nil, time.Time{}, ErrExecutionAuthorizationUnavailable
	}
	if principal.AuthorizationVersion != a.IssuedAuthorizationVersion {
		allowed, err := r.standaloneSQL(ctx, a, engineID, effect, pending, now)
		if err != nil {
			return nil, nil, time.Time{}, err
		}
		if !allowed {
			return nil, nil, time.Time{}, ErrExecutionAuthorizationUnavailable
		}
	}
	return principal, member, now, nil
}
