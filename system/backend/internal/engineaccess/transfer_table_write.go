package engineaccess

import (
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/resourcetree"
	"github.com/addp/system/internal/iam"
	"github.com/google/uuid"
	"gorm.io/gorm/clause"
)

var ErrTransferClaimDenied = fmt.Errorf("transfer execution authorization denied: %w", commonapi.ErrForbidden)

type transferTableObserver interface {
	ObserveTransferTable(context.Context, int64, plugin.EngineCatalogPath, string) (int64, string, string, error)
}

func (s *Service) ConfigureTransferWrite(key []byte) error {
	if len(key) != 32 {
		return commonapi.ErrBadRequest
	}
	derived, err := hkdf.Key(sha256.New, key, nil, "transfer-bounded-table-write/v1", 32)
	if err != nil {
		return err
	}
	s.transferWriteKey = derived
	return nil
}

// This tag only authenticates the original observation. It grants no access.
// A continuation always repeats the live IAM and execution checks.
func (s *Service) writeTag(tenant int64, source userProvenance, req client.TransferTableWriteRequest, plan client.TransferWritePlan) (string, error) {
	req.Original = &plan
	req.ObservationTag = ""
	mac := hmac.New(sha256.New, s.transferWriteKey)
	if err := json.NewEncoder(mac).Encode([]any{tenant, source, req}); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (run transferExecution) mode(req client.TransferTableWriteRequest, kind string, cfg transferTableConfig) (string, error) {
	if req.Preflight {
		if !run.revalidatesActor(cfg) || req.Attempt != 0 || req.LeaseToken != "" || req.Original != nil || req.ObservationTag != "" {
			return "", commonapi.ErrForbidden
		}
	} else if req.Attempt <= 0 || run.Attempt != req.Attempt || req.LeaseToken == "" || subtle.ConstantTimeCompare([]byte(run.LeaseToken), []byte(req.LeaseToken)) != 1 || run.LeaseExpiresAt == nil {
		return "", commonapi.ErrForbidden
	}
	if run.ExecutionBoundary != execution.ExecutionBoundaryBounded || cfg.Target.Representation != "native" || !validWritePath(kind, req.Target) || len(req.Target.Segments) != 3 {
		return "", commonapi.ErrForbidden
	}
	parent, err := resourcetree.ParseURI(cfg.Target.Parent)
	if err != nil || (parent.Type != resourcetree.TypeSchema && parent.Type != resourcetree.TypeDatabase) ||
		!reflect.DeepEqual(plugin.TabularItemPath(parent.EngineID, req.Target.Segments[1].Term, strings.TrimSpace(parent.LastSegment()), strings.TrimSpace(cfg.Target.Name)), req.Target) {
		return "", commonapi.ErrForbidden
	}
	mode := strings.ToLower(strings.TrimSpace(cfg.Target.Policy.Mode))
	if cfg.Load.Mode == "snapshot" && cfg.Load.Change == nil {
		if cfg.Target.Override == "existing_table_append" && mode == "append" {
			return "existing", nil
		}
		if cfg.Target.Override == "" && (mode == "append" || mode == "replace") {
			return mode, nil
		}
	}
	if cfg.Load.Mode == "incremental" && cfg.Load.Change != nil && cfg.Load.Change.Type == "watermark" && mode == "upsert" && cfg.Target.Override == "" {
		return mode, nil
	}
	return "", commonapi.ErrForbidden
}

// A replacement requires deletion on the old identity and independent coverage
// for the new table. Never carry an exact insert grant across a DROP.
func selectTransferWrites(plan *client.TransferWritePlan, original *client.TransferWritePlan, parent, table []SourceGrantRelation, until *time.Time) error {
	plan.Grants = map[string]string{}
	need := func(rows []SourceGrantRelation, action string) bool {
		for _, row := range rows {
			if row.Action != action || row.Inspection == nil {
				continue
			}
			for _, g := range row.Inspection.Sources {
				if g.RequestID == uuid.Nil || original != nil && original.Grants[action] != g.RequestID.String() {
					continue
				}
				plan.Grants[action] = g.RequestID.String()
				if g.ExpiresAt != nil && g.ExpiresAt.Before(*until) {
					*until = *g.ExpiresAt
				}
				return true
			}
		}
		return false
	}
	load := table
	if plan.OriginalDigest == "" || plan.Mode == "replace" {
		if plan.Mode == "existing" || !need(parent, "create") || plan.OriginalDigest != "" && !need(table, "drop") {
			return commonapi.ErrForbidden
		}
		load = parent
	}
	if !need(load, "insert") || plan.Mode == "upsert" && !need(load, "update") {
		return commonapi.ErrForbidden
	}
	if original != nil && !reflect.DeepEqual(*plan, *original) {
		return commonapi.ErrForbidden
	}
	return nil
}

// Probe once outside the IAM transaction. Renewal checks the original grant IDs,
// including after DROP. The provider locks and compares the physical object in
// the writing transaction, so a renewal never authorizes a replacement by name.
func (s *Service) CheckTransferTableWrite(ctx context.Context, actor Actor, req client.TransferTableWriteRequest) (*client.TransferWriteDecision, error) {
	id, err := uuid.Parse(req.ExecutionID)
	if err != nil || id == uuid.Nil || id.String() != req.ExecutionID || req.EngineVersion <= 0 || len(req.Target.Segments) != 3 {
		return nil, commonapi.ErrBadRequest
	}
	if s == nil || s.repository == nil || !validActor(actor) || len(s.transferWriteKey) != 32 {
		return nil, commonapi.ErrForbidden
	}
	read := func(r *Repository, lock bool) (transferExecution, error) {
		var run transferExecution
		q := r.db.WithContext(ctx).Table((execution.TaskExecution{}).TableName()).Select("trigger_type,execution_authorization_id,source,parent_execution_id,actor_principal_id,actor_tenant_membership_id,issued_authorization_version,execution_boundary,execution_config,attempt,lease_token,lease_expires_at,authorization_expires_at").
			Where("tenant_id=? AND execution_id=? AND module='transfer' AND task_type=? AND source_task_id IS NOT NULL", actor.TenantID, req.ExecutionID, execution.TaskTypeSync)
		if req.Preflight {
			q = q.Where("status='pending' AND source='transfer' AND parent_execution_id IS NULL AND attempt=0 AND progress=0 AND started_at IS NULL AND completed_at IS NULL AND execution_time_ms IS NULL AND lease_token IS NULL AND lease_owner IS NULL AND lease_expires_at IS NULL")
		} else {
			q = q.Where("status='running'")
		}
		if lock {
			q = q.Clauses(clause.Locking{Strength: "SHARE"})
		}
		if err := q.Take(&run).Error; err != nil {
			return run, mapError(err)
		}
		return run, nil
	}
	pre, err := read(s.repository, false)
	if err != nil {
		return nil, err
	}
	binding, err := authorizationfacts.NativeCandidateBinding(req.Target)
	if err != nil {
		return nil, commonapi.ErrBadRequest
	}
	var result client.TransferWriteDecision
	plan := &result.Plan
	source := userProvenance{PrincipalID: pre.ActorPrincipalID, MembershipID: pre.ActorTenantMembershipID, AuthorizationVersion: pre.IssuedAuthorizationVersion}
	if !source.valid() {
		return nil, commonapi.ErrForbidden
	}
	var cfg transferTableConfig
	if json.Unmarshal([]byte(pre.ExecutionConfig), &cfg) != nil {
		return nil, commonapi.ErrForbidden
	}
	denied := commonapi.ErrForbidden
	if req.Preflight {
		denied = ErrTransferClaimDenied
	}
	var readScope *sourceReadRequest
	qualify := func(probe bool) error {
		var serviceUntil time.Time
		return s.withSourceRuntimeDeadline(ctx, actor, "addp-transfer", "system.execution_authorization.execute", &serviceUntil, func(tx *Repository, check func() error) error {
			origin, err := tx.lockUserProvenance(ctx, actor.TenantID, source)
			if err != nil {
				return err
			}
			e, err := tx.engine(ctx, actor.TenantID, int64(req.Target.EngineID), false)
			if err != nil {
				return err
			}
			if e.Version != req.EngineVersion || e.LifecycleState != "active" || e.DeletedAt != nil {
				return commonapi.ErrForbidden
			}
			run, err := read(tx, true)
			if err != nil {
				return err
			}
			mode, err := run.mode(req, e.EngineType, cfg)
			if err != nil || run.ActorPrincipalID != source.PrincipalID || run.ActorTenantMembershipID != source.MembershipID || run.IssuedAuthorizationVersion != source.AuthorizationVersion || run.ExecutionConfig != pre.ExecutionConfig || run.TriggerType != pre.TriggerType || run.Source != pre.Source || run.ParentExecutionID != pre.ParentExecutionID {
				return commonapi.ErrForbidden
			}
			var parentDeadline *time.Time
			if run.Source == execution.ModuleOrchestrator {
				token, err := uuid.Parse(req.LeaseToken)
				if err != nil {
					return commonapi.ErrForbidden
				}
				parent, err := uuid.Parse(run.ParentExecutionID)
				if err != nil {
					return commonapi.ErrForbidden
				}
				current, err := tx.identity().GetExecutionAuthorizationProvenance(ctx, parent, id, execution.AudienceTransfer, req.Attempt, token)
				if err != nil && !errors.Is(err, commonapi.ErrNotFound) {
					return err
				}
				if err != nil || current.TenantID != actor.TenantID || current.ActorPrincipalID != source.PrincipalID || current.ActorTenantMembershipID != source.MembershipID || current.IssuedAuthorizationVersion != source.AuthorizationVersion {
					return commonapi.ErrForbidden
				}
				parentDeadline = &current.LeaseExpiresAt
			}
			plan.Mode = mode
			now, err := tx.wallClock(ctx)
			if err != nil {
				return err
			}
			until := now.Add(30 * time.Second)
			clip := func(t *time.Time) {
				if t != nil && t.Before(until) {
					until = *t
				}
			}
			clip(run.LeaseExpiresAt)
			clip(parentDeadline)
			clip(run.AuthorizationExpiresAt)
			clip(origin.member.ExpiresAt)
			clip(&serviceUntil)
			rows, err := tx.identity().ListEffectiveRoleAssignmentPermissions(ctx, source.PrincipalID, iam.PrincipalTypeUser, iam.ContextTypeTenant, &actor.TenantID, &source.MembershipID, now)
			if err != nil {
				return err
			}
			required := []string{"transfer.task.execute"}
			if run.Source == execution.ModuleTransfer && run.TriggerType == execution.TriggerTypeScheduled {
				required = append(required, "system.execution_authorization.create")
			}
			for _, permission := range required {
				found := false
				for _, row := range rows {
					if hasCurrentTenantPermission([]iam.RoleAssignmentPermissionProjection{row}, actor.TenantID, permission, now) {
						clip(row.ValidUntil)
						found = true
					}
				}
				if !found {
					return denied
				}
			}
			if !until.After(now) || origin.checkIdentity(now) != nil || !origin.principal.CanAuthenticate() {
				return denied
			}
			current := origin.principal.AuthorizationVersion
			if current != source.AuthorizationVersion && (current < source.AuthorizationVersion || !run.revalidatesActor(cfg)) {
				return denied
			}
			if !probe {
				if readScope != nil {
					// Use the locked version only for the live Grant query. The tag
					// and persisted execution still bind the original actor version.
					readScope.Source.AuthorizationVersion = current
					paths, batch, err := readScope.encode()
					if err != nil {
						return err
					}
					observation, err := tx.queryCurrentSourceRules(ctx, *readScope, paths, batch)
					if err != nil {
						return err
					}
					if !observation.Covered {
						return denied
					}
					clip(observation.ExpiresAt)
				}
				parent := req.Target
				parent.Segments = parent.Segments[:2]
				scope, err := tx.currentTableWrites(ctx, actor.TenantID, source.PrincipalID, parent, "", "")
				if err != nil {
					return err
				}
				var table []SourceGrantRelation
				if plan.OriginalDigest != "" {
					table, err = tx.currentTableWrites(ctx, actor.TenantID, source.PrincipalID, req.Target, binding.ItemFingerprint, plan.Boundary)
					if err != nil {
						return err
					}
				}
				if err := selectTransferWrites(plan, req.Original, scope, table, &until); err != nil {
					return denied
				}
				result.ObservedAt, err = tx.wallClock(ctx)
				if err != nil {
					return err
				}
				if !until.After(result.ObservedAt) {
					return commonapi.ErrForbidden
				}
				result.ExpiresAt = until
				if !req.Preflight && req.Original == nil {
					principal, scope := iam.PrincipalTypeUser, iam.ContextTypeTenant
					if err := iam.NewAuditWriter(tx.identity()).Write(ctx, iam.AuditEvent{
						Metadata:  iam.AuditMetadata{PrincipalID: &source.PrincipalID, PrincipalType: &principal, TenantID: &actor.TenantID, ContextType: &scope},
						EventName: "system.transfer_table_write.authorized", Result: iam.AuditResultSucceeded, RiskLevel: iam.AuditRiskHigh, ModuleName: "system",
						EntityType: "transfer_execution", EntityID: req.ExecutionID,
						Details: map[string]any{"attempt": req.Attempt, "target": req.Target, "engine_version": req.EngineVersion, "mode": mode, "original_digest": plan.OriginalDigest, "grants": plan.Grants},
					}); err != nil {
						return err
					}
				}
			}
			if err := check(); err != nil {
				return err
			}
			if parentDeadline != nil {
				now, err := tx.wallClock(ctx)
				if err != nil {
					return err
				}
				if !until.After(now) {
					return commonapi.ErrForbidden
				}
			}
			return nil
		}, source.PrincipalID)
	}
	if req.Original == nil {
		if req.ObservationTag != "" {
			return nil, commonapi.ErrBadRequest
		}
		if err := qualify(true); err != nil {
			return nil, err
		}
		v, ok := s.independentTarget.(transferTableObserver)
		if !ok {
			return nil, ErrIndependentGrantSourceUnavailable
		}
		version, boundary, digest, err := v.ObserveTransferTable(ctx, actor.TenantID, req.Target, binding.BoundaryHash)
		if err != nil {
			return nil, err
		}
		if version != req.EngineVersion {
			return nil, ErrIndependentGrantEngineChanged
		}
		plan.OriginalDigest, plan.Boundary = digest, boundary
	} else {
		expected, err := s.writeTag(actor.TenantID, source, req, *req.Original)
		if err != nil || !hmac.Equal([]byte(expected), []byte(req.ObservationTag)) {
			return nil, commonapi.ErrForbidden
		}
		plan.OriginalDigest, plan.Boundary = req.Original.OriginalDigest, req.Original.Boundary
	}
	if (plan.OriginalDigest == "" && plan.Boundary != "") || (plan.OriginalDigest != "" && (!authorizationfacts.ValidItemFingerprint(plan.Boundary) || !authorizationfacts.ValidItemFingerprint(plan.OriginalDigest))) {
		return nil, commonapi.ErrForbidden
	}
	if pre.Source == execution.ModuleTransfer && cfg.Source.Representation == "native" ||
		pre.Source == execution.ModuleOrchestrator && cfg.applicable() {
		readScope, err = s.transferTableRead(ctx, actor.TenantID, source, cfg)
		if err != nil {
			return nil, err
		}
	}
	if err := qualify(false); err != nil {
		return nil, err
	}
	if req.Preflight {
		// No write plan, continuation tag or credential before a real attempt.
		return &client.TransferWriteDecision{ObservedAt: result.ObservedAt, ExpiresAt: result.ExpiresAt}, nil
	}
	result.ObservationTag, err = s.writeTag(actor.TenantID, source, req, *plan)
	if err != nil {
		return nil, err
	}
	return &result, nil
}
