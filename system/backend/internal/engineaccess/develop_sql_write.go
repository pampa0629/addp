package engineaccess

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/query"
	"github.com/addp/system/internal/iam"
	"github.com/google/uuid"
	"gorm.io/gorm/clause"
)

type sqlWriteExecution struct {
	ExecutionConfig   string
	LeaseExpiresAt    time.Time
	ParentExecutionID *uuid.UUID
}

func (r *Repository) sqlWriteExecution(ctx context.Context, a *iam.AuthorizedExecutionEngineAccess, req *client.DevelopSQLWriteRequest, lock bool) (sqlWriteExecution, error) {
	var run sqlWriteExecution
	q := r.db.WithContext(ctx).Table((execution.TaskExecution{}).TableName()).Select("execution_config,lease_expires_at,parent_execution_id").
		Where("module='develop' AND task_type='query' AND status='running' AND tenant_id=? AND execution_id=? AND execution_authorization_id=?", a.TenantID, a.ExecutionID.String(), a.AuthorizationID).
		Where("actor_principal_id=? AND actor_tenant_membership_id=? AND issued_authorization_version=?", a.ActorPrincipalID, a.TenantMembershipID, a.IssuedAuthorizationVersion).
		Where("attempt=? AND lease_token=?", req.Attempt, req.LeaseToken)
	if lock {
		q = q.Clauses(clause.Locking{Strength: "SHARE"})
	}
	if err := q.Take(&run).Error; err != nil {
		return run, mapError(err)
	}
	now, err := r.wallClock(ctx)
	if err != nil {
		return run, err
	}
	if !run.LeaseExpiresAt.After(now) {
		return run, commonapi.ErrForbidden
	}
	return run, nil
}

func (run sqlWriteExecution) target(kind, database string, id int64) (plugin.EngineCatalogPath, string, error) {
	var cfg struct {
		EngineID int64 `json:"engine_id"`
		Content  struct {
			Query string
			Type  string `json:"query_type"`
		}
		Parameters map[string]any `json:"runtime_parameters"`
	}
	var empty plugin.EngineCatalogPath
	if json.Unmarshal([]byte(run.ExecutionConfig), &cfg) != nil || cfg.EngineID != id || !strings.EqualFold(strings.TrimSpace(cfg.Content.Type), "sql") {
		return empty, "", commonapi.ErrForbidden
	}
	raw := cfg.Content.Query
	if cfg.Parameters != nil {
		bound, _, err := query.BindSQL(raw, cfg.Parameters, query.SQLPlaceholderStyleForDialect(kind))
		if err != nil {
			return empty, "", commonapi.ErrForbidden
		}
		raw = bound
	}
	p, err := plugin.Get(kind)
	provider, ok := p.(plugin.SQLWriteProvider)
	if err != nil || !ok {
		return empty, "", commonapi.ErrForbidden
	}
	path, action, err := provider.SQLWriteTarget(raw, database, uint(id))
	if err != nil || !validWritePath(kind, path) {
		return empty, "", commonapi.ErrForbidden
	}
	return path, action, nil
}

// CheckDevelopSQLWrite resolves the frozen SQL before issuing a connection.
// Observe native identity outside the IAM transaction, then lock and compare
// the attempt again. Renewals must still be covered by the original grant.
func (s *Service) CheckDevelopSQLWrite(ctx context.Context, actor Actor, a *iam.AuthorizedExecutionEngineAccess, req *client.DevelopSQLWriteRequest) (*client.DevelopSQLWriteDecision, error) {
	if s == nil || s.repository == nil || a == nil || !a.DevelopSQLWrite || !validActor(actor) || actor.TenantID != a.TenantID {
		return nil, commonapi.ErrForbidden
	}
	e, err := s.repository.engine(ctx, a.TenantID, a.EngineID, false)
	if err != nil {
		return nil, err
	}
	if e.EngineType != "postgresql" && e.EngineType != "mysql" {
		return nil, nil
	}
	if req == nil || req.Attempt < 1 {
		return nil, commonapi.ErrForbidden
	}
	if token, err := uuid.Parse(req.LeaseToken); err != nil || token == uuid.Nil || token.String() != req.LeaseToken {
		return nil, commonapi.ErrForbidden
	}
	run, err := s.repository.sqlWriteExecution(ctx, a, req, false)
	if err != nil {
		return nil, err
	}
	database, _ := e.ConnectionInfo["database"].(string)
	path, action, err := run.target(e.EngineType, database, a.EngineID)
	if err != nil {
		return nil, err
	}
	binding, err := authorizationfacts.NativeCandidateBinding(path)
	if err != nil {
		return nil, commonapi.ErrForbidden
	}
	observer, ok := s.independentTarget.(transferTableObserver)
	if !ok {
		return nil, ErrIndependentGrantSourceUnavailable
	}
	version, boundary, digest, err := observer.ObserveTransferTable(ctx, a.TenantID, path, binding.BoundaryHash)
	if err != nil {
		return nil, err
	}
	if version != e.Version || version <= 0 || digest == "" || boundary == "" {
		return nil, commonapi.ErrForbidden
	}
	decision := client.DevelopSQLWriteDecision{Namespace: path.Segments[1].Name, Table: path.Segments[2].Name, Action: action, EngineVersion: version, Digest: digest}
	source := userProvenance{PrincipalID: a.ActorPrincipalID, MembershipID: a.TenantMembershipID, AuthorizationVersion: a.IssuedAuthorizationVersion}
	var until time.Time
	err = s.withSourceRuntimeDeadline(ctx, actor, "addp-develop", "system.execution_authorization.execute", &until, func(tx *Repository, check func() error) error {
		origin, err := tx.lockUserProvenance(ctx, a.TenantID, source)
		if err != nil {
			return err
		}
		ea, err := tx.identity().LockExecutionAuthorization(ctx, a.AuthorizationID)
		if err != nil {
			return err
		}
		if ea.RevokedAt != nil || ea.SealedAt == nil || ea.TenantID != a.TenantID || ea.ExecutionID != a.ExecutionID || ea.ActorPrincipalID != source.PrincipalID || ea.TenantMembershipID != source.MembershipID || ea.IssuedAuthorizationVersion != source.AuthorizationVersion {
			return commonapi.ErrForbidden
		}
		current, err := tx.engine(ctx, a.TenantID, a.EngineID, false)
		if err != nil {
			return err
		}
		if current.Version != version || current.LifecycleState != "active" || current.DeletedAt != nil {
			return commonapi.ErrForbidden
		}
		locked, err := tx.sqlWriteExecution(ctx, a, req, true)
		if err != nil {
			return err
		}
		if locked.ExecutionConfig != run.ExecutionConfig {
			return commonapi.ErrForbidden
		}
		clip := func(t *time.Time) {
			if t != nil && t.Before(until) {
				until = *t
			}
		}
		clip(&locked.LeaseExpiresAt)
		if locked.ParentExecutionID != nil || ea.SourceExecutionAttempt != nil || ea.SourceExecutionLeaseToken != nil {
			now, err := tx.wallClock(ctx)
			if err != nil {
				return err
			}
			deadline, err := tx.identity().DevelopClaimDeadline(ctx, ea, req.Attempt, req.LeaseToken, []string{execution.TaskTypeQuery}, now)
			if err != nil {
				return commonapi.ErrForbidden
			}
			clip(&deadline)
		}
		clip(&ea.ExpiresAt)
		clip(origin.member.ExpiresAt)
		rows, err := tx.currentTableWrites(ctx, a.TenantID, a.ActorPrincipalID, path, binding.ItemFingerprint, boundary)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.Action != action || row.Inspection == nil {
				continue
			}
			for _, grant := range row.Inspection.Sources {
				if grant.RequestID == uuid.Nil || req.GrantID != "" && req.GrantID != grant.RequestID.String() {
					continue
				}
				decision.GrantID = grant.RequestID.String()
				clip(grant.ExpiresAt)
				break
			}
		}
		if decision.GrantID == "" {
			return commonapi.ErrForbidden
		}
		now, err := tx.wallClock(ctx)
		if err != nil {
			return err
		}
		max := now.Add(30 * time.Second)
		clip(&max)
		perms, err := tx.identity().ListEffectiveRoleAssignmentPermissions(ctx, a.ActorPrincipalID, iam.PrincipalTypeUser, iam.ContextTypeTenant, &a.TenantID, &a.TenantMembershipID, now)
		if err != nil {
			return err
		}
		for _, key := range []string{"develop.task.execute", "develop.data_write.execute"} {
			found := false
			for _, row := range perms {
				if hasCurrentTenantPermission([]iam.RoleAssignmentPermissionProjection{row}, a.TenantID, key, now) {
					clip(row.ValidUntil)
					found = true
				}
			}
			if !found {
				return commonapi.ErrForbidden
			}
		}
		if req.GrantID == "" {
			principal, scope := iam.PrincipalTypeUser, iam.ContextTypeTenant
			if err := iam.NewAuditWriter(tx.identity()).Write(ctx, iam.AuditEvent{
				Metadata:  iam.AuditMetadata{PrincipalID: &a.ActorPrincipalID, PrincipalType: &principal, TenantID: &a.TenantID, ContextType: &scope},
				EventName: "system.develop_sql_write.authorized", Result: iam.AuditResultSucceeded, RiskLevel: iam.AuditRiskHigh, ModuleName: "system",
				EntityType: "develop_execution", EntityID: a.ExecutionID.String(),
				Details: map[string]any{"attempt": req.Attempt, "target": path, "action": action, "engine_version": version, "grant_id": decision.GrantID, "original_digest": digest},
			}); err != nil {
				return err
			}
		}
		decision.ObservedAt, err = tx.wallClock(ctx)
		if err != nil {
			return err
		}
		decision.ExpiresAt = until
		if !until.After(decision.ObservedAt) || origin.check(decision.ObservedAt) != nil {
			return commonapi.ErrForbidden
		}
		return check()
	}, a.ActorPrincipalID)
	if err != nil {
		return nil, err
	}
	return &decision, nil
}
