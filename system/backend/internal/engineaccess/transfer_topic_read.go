package engineaccess

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/resourcetree"
	"github.com/addp/system/internal/iam"
	"github.com/google/uuid"
	"gorm.io/gorm/clause"
)

// Only the shared execution record can identify the original user. The worker
// proves its current lease, never a permission of its own on the topic.
type transferExecution struct {
	ExecutionAuthorizationID                                              *int64
	TriggerType, Source, ParentExecutionID                                string
	ActorPrincipalID, ActorTenantMembershipID, IssuedAuthorizationVersion int64
	ExecutionConfig, Metadata, ExecutionBoundary                          string
	Attempt                                                               int
	LeaseToken                                                            string
	LeaseExpiresAt                                                        *time.Time
	AuthorizationExpiresAt                                                *time.Time
}

func (r transferExecution) deadline(req client.TransferTopicReadRequest) (time.Time, error) {
	type config struct {
		Source struct{ Locator string }
		Load   struct {
			Change struct{ Type string } `json:"change_detection"`
		}
	}
	var saved config
	var until time.Time
	switch r.ExecutionBoundary {
	case execution.ExecutionBoundaryContinuous:
		var meta struct {
			Continuous struct {
				Owner string    `json:"owner_instance_id"`
				Fence uint64    `json:"fencing_token"`
				Until time.Time `json:"lease_until"`
			}
		}
		if req.OwnerInstanceID == "" || req.FencingToken == 0 || req.Attempt != 0 || req.LeaseToken != "" ||
			json.Unmarshal([]byte(r.Metadata), &meta) != nil || meta.Continuous.Owner != req.OwnerInstanceID || meta.Continuous.Fence != req.FencingToken ||
			json.Unmarshal([]byte(r.ExecutionConfig), &saved) != nil {
			return until, commonapi.ErrForbidden
		}
		until = meta.Continuous.Until
	case execution.ExecutionBoundaryBounded:
		var replay struct {
			Task   config `json:"task_config"`
			Replay struct{ Version string }
		}
		if req.Attempt <= 0 || r.Attempt != req.Attempt || req.LeaseToken == "" || subtle.ConstantTimeCompare([]byte(req.LeaseToken), []byte(r.LeaseToken)) != 1 ||
			req.OwnerInstanceID != "" || req.FencingToken != 0 || r.LeaseExpiresAt == nil || json.Unmarshal([]byte(r.ExecutionConfig), &replay) != nil || replay.Replay.Version != "transfer.bounded_replay/v1" {
			return until, commonapi.ErrForbidden
		}
		saved, until = replay.Task, *r.LeaseExpiresAt
	default:
		return until, commonapi.ErrForbidden
	}
	loc, err := resourcetree.ParseURI(saved.Source.Locator)
	if err != nil || saved.Load.Change.Type != "kafka" || loc.Type != "topic" || len(loc.Path) != 1 || loc.EngineID != req.Target.EngineID || !plugin.IsExactTopicPath(req.Target) || loc.Path[0] != req.Target.Segments[1].Name {
		return time.Time{}, commonapi.ErrForbidden
	}
	return until, nil
}

func (s *Service) CheckTransferTopicExecution(ctx context.Context, actor Actor, req client.TransferTopicReadRequest) (*SourceReadCheck, error) {
	id, err := uuid.Parse(req.ExecutionID)
	if err != nil || id == uuid.Nil || id.String() != req.ExecutionID || req.EngineVersion <= 0 || !plugin.IsExactTopicPath(req.Target) {
		return nil, commonapi.ErrBadRequest
	}
	if !validActor(actor) || s == nil || s.repository == nil {
		return nil, commonapi.ErrForbidden
	}
	const where = "tenant_id=? AND execution_id=? AND module='transfer' AND task_type=? AND source_task_id IS NOT NULL AND status='running'"
	args := []any{actor.TenantID, req.ExecutionID, execution.TaskTypeSync}
	table := (execution.TaskExecution{}).TableName()
	var pre transferExecution
	const fields = "actor_principal_id,actor_tenant_membership_id,issued_authorization_version,execution_boundary,execution_config,metadata,attempt,lease_token,lease_expires_at"
	if err := s.repository.db.WithContext(ctx).Table(table).Select(fields).Where(where, args...).Take(&pre).Error; err != nil {
		return nil, mapError(err)
	}
	if _, err := pre.deadline(req); err != nil {
		return nil, err
	}
	targets := []plugin.EngineCatalogPath{req.Target}
	bindings, err := s.resolveReadBindings(ctx, actor.TenantID, targets)
	if err != nil {
		return nil, err
	}
	var result SourceReadCheck
	err = s.withSourceRuntime(ctx, actor, "addp-transfer", "system.execution_authorization.execute", func(tx *Repository, check func() error) error {
		source := userProvenance{PrincipalID: pre.ActorPrincipalID, MembershipID: pre.ActorTenantMembershipID, AuthorizationVersion: pre.IssuedAuthorizationVersion}
		origin, err := tx.lockUserProvenance(ctx, actor.TenantID, source)
		if err != nil {
			return err
		}
		engine, err := tx.engine(ctx, actor.TenantID, int64(req.Target.EngineID), false)
		if err != nil {
			return err
		}
		if engine.EngineType != "kafka" || engine.Version != req.EngineVersion || engine.LifecycleState != "active" || engine.DeletedAt != nil {
			return commonapi.ErrForbidden
		}
		var run transferExecution
		if err := tx.db.WithContext(ctx).Table(table).Select(fields).Where(where, args...).Clauses(clause.Locking{Strength: "SHARE"}).Take(&run).Error; err != nil {
			return mapError(err)
		}
		until, err := run.deadline(req)
		if err != nil || run.ActorPrincipalID != source.PrincipalID || run.ActorTenantMembershipID != source.MembershipID || run.IssuedAuthorizationVersion != source.AuthorizationVersion {
			return commonapi.ErrForbidden
		}
		observed, err := verifyExecutionSourceRead(ctx, tx.db, sourceReadRequest{Action: "read", TenantID: actor.TenantID, Source: source, Targets: targets, Bindings: bindings})
		if err != nil {
			return err
		}
		if err := check(); err != nil {
			return err
		}
		now, err := tx.wallClock(ctx)
		if err != nil {
			return err
		}
		if !until.After(now) || origin.check(now) != nil {
			return commonapi.ErrForbidden
		}
		permissions, err := tx.identity().ListEffectiveRoleAssignmentPermissions(ctx, source.PrincipalID, iam.PrincipalTypeUser, iam.ContextTypeTenant, &actor.TenantID, &source.MembershipID, now)
		if err != nil {
			return err
		}
		if !hasCurrentTenantPermission(permissions, actor.TenantID, "transfer.task.execute", now) {
			return commonapi.ErrForbidden
		}
		result.ObservedAt = observed
		return nil
	}, pre.ActorPrincipalID)
	if err != nil {
		return nil, err
	}
	return &result, nil
}
