package engineaccess

import (
	"context"
	"errors"
	"strconv"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	engineselection "github.com/addp/common/engine/selection"
	"github.com/addp/common/resourcetree"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
)

// AuthorizeCDCCaptureSource evaluates only the source projected by the Transfer owner.
// On resume the stored capture subject supplies the identity; current IAM and Grant
// state supply its authority. The encrypted Engine is captured in the same snapshot.
func (s *Service) AuthorizeCDCCaptureSource(ctx context.Context, binding client.CDCSourceBinding, credential string) (*models.Engine, client.CDCCaptureSubject, *time.Time, error) {
	return s.checkCDCCaptureSource(ctx, binding, credential, nil)
}

type CDCLeaseWindow struct {
	CheckedAt time.Time
	ExpiresAt time.Time
}

// RenewCDCSourceLease uses the authoritative database clock. No database
// password is needed to match the frozen source address.
func (s *Service) RenewCDCSourceLease(ctx context.Context, binding client.CDCSourceBinding) (*CDCLeaseWindow, error) {
	var checkedAt time.Time
	engine, _, expires, err := s.checkCDCCaptureSource(ctx, binding, "", &checkedAt)
	if err != nil {
		return nil, err
	}
	if !CDCCaptureSourceMatches(engine, binding.Source) {
		return nil, commonapi.ErrForbidden
	}
	return &CDCLeaseWindow{CheckedAt: checkedAt, ExpiresAt: *expires}, nil
}

// CDCCaptureSourceMatches verifies the frozen identity using only registered address fields.
func CDCCaptureSourceMatches(engine *models.Engine, source client.CDCCaptureSource) bool {
	if engine == nil || engine.EngineType != source.Provider {
		return false
	}
	db, fingerprint := plugin.CDCSourceIdentity(engine.EngineType, plugin.ConnectionInfo(engine.ConnectionInfo), source.Database)
	return source.Database != "" && fingerprint != "" && db == source.Database && source.Fingerprint == fingerprint
}

func (s *Service) checkCDCCaptureSource(ctx context.Context, binding client.CDCSourceBinding, credential string, receiptClock *time.Time) (*models.Engine, client.CDCCaptureSubject, *time.Time, error) {
	var subject client.CDCCaptureSubject
	locator, err := resourcetree.ParseURI(binding.Source.Locator)
	if err != nil || locator.Type != resourcetree.ResourceType("table") || len(locator.Path) != 2 {
		return nil, subject, nil, commonapi.ErrForbidden
	}
	tenant := int64(binding.TenantID)
	engine, err := s.repository.engine(ctx, tenant, int64(locator.EngineID), false)
	if err != nil {
		return nil, subject, nil, err
	}
	namespace := plugin.EngineCatalogTermSchema
	switch engine.EngineType {
	case "mysql":
		namespace = plugin.EngineCatalogTermDatabase
	case "postgresql", "oracle":
	default:
		return nil, subject, nil, commonapi.ErrForbidden
	}
	path := plugin.TabularItemPath(locator.EngineID, namespace, locator.Path[0], locator.Path[1])
	resolve := func(auth *iam.AuthContextService) (*authorization.AuthContext, error) {
		return auth.ResolveUserAccessToken(ctx, credential)
	}
	qualify := func(current authorization.AuthContext) error {
		return qualifyOrdinarySourceUser(current, "transfer.task.execute")
	}
	if credential == "" {
		subject = binding.Source.Subject
		if subject.PrincipalID <= 0 || subject.MembershipID <= 0 || subject.DefinitionHash != binding.DefinitionHash {
			return nil, subject, nil, commonapi.ErrForbidden
		}
	} else {
		userTenant, err := s.repository.resolveSourceCredentialTenant(ctx, resolve, qualify)
		if err != nil {
			return nil, subject, nil, err
		}
		if userTenant != tenant {
			return nil, subject, nil, commonapi.ErrForbidden
		}
	}
	paths := []plugin.EngineCatalogPath{path}
	facts, err := s.resolveReadBindings(ctx, tenant, paths)
	if err != nil {
		return nil, subject, nil, err
	}
	rules, err := bindSourceReadTargets(paths, facts, authorization.SourceAccessRead, nil)
	if err != nil {
		return nil, subject, nil, err
	}

	var approved *models.Engine
	var expires *time.Time
	err = s.repository.readCommitted(ctx, func(tx *Repository) error {
		identity := tx.identity()
		if credential != "" {
			auth, err := iam.NewAuthContextService(identity)
			if err != nil {
				return err
			}
			current, err := resolve(auth)
			if err != nil {
				return err
			}
			if err := qualify(*current); err != nil {
				return err
			}
			if current.Context.TenantID == nil || *current.Context.TenantID != strconv.FormatInt(tenant, 10) || current.Context.TenantMembershipID == nil {
				return commonapi.ErrForbidden
			}
			subject.PrincipalID, _ = strconv.ParseInt(current.Principal.ID, 10, 64)
			subject.MembershipID, _ = strconv.ParseInt(*current.Context.TenantMembershipID, 10, 64)
			subject.DefinitionHash = binding.DefinitionHash
			expires = &current.Token.ExpiresAt
		}
		principal, err := identity.GetPrincipal(ctx, subject.PrincipalID)
		if err != nil {
			if errors.Is(err, commonapi.ErrNotFound) {
				return commonapi.ErrForbidden
			}
			return err
		}
		currentEngine, err := tx.engine(ctx, tenant, int64(path.EngineID), false)
		if err != nil {
			return err
		}
		if !engineselection.IsAvailable(currentEngine) || currentEngine.Version != engine.Version || currentEngine.EngineType != engine.EngineType ||
			(binding.Source.CaptureID != 0 && binding.Source.Provider != engine.EngineType) {
			return commonapi.ErrForbidden
		}
		request := sourceReadRequest{Action: authorization.SourceAccessRead, TenantID: tenant,
			Source: userProvenance{PrincipalID: subject.PrincipalID, MembershipID: subject.MembershipID, AuthorizationVersion: principal.AuthorizationVersion}}
		if receiptClock != nil {
			checkedAt, err := tx.wallClock(ctx)
			if err != nil {
				return err
			}
			deadline := checkedAt.Add(time.Minute)
			expires = &deadline
		}
		observation, err := tx.queryCurrentSourceRules(ctx, request, paths, rules)
		if err != nil {
			return err
		}
		if observation == nil || !observation.Covered {
			return commonapi.ErrForbidden
		}
		if observation.ExpiresAt != nil && (expires == nil || observation.ExpiresAt.Before(*expires)) {
			expires = observation.ExpiresAt
		}
		now, err := tx.wallClock(ctx)
		if err != nil {
			return err
		}
		if expires != nil && !expires.After(now) {
			return commonapi.ErrForbidden
		}
		permissions, err := identity.ListEffectiveRoleAssignmentPermissions(ctx, subject.PrincipalID, iam.PrincipalTypeUser, iam.ContextTypeTenant, &tenant, &subject.MembershipID, now)
		if err != nil {
			return err
		}
		var allowed bool
		var permissionDeadline *time.Time
		for _, permission := range permissions {
			if permission.PermissionKey != "transfer.task.execute" {
				continue
			}
			allowed = true
			if permission.ValidUntil == nil {
				permissionDeadline = nil
				break
			}
			if permissionDeadline == nil || permission.ValidUntil.After(*permissionDeadline) {
				permissionDeadline = permission.ValidUntil
			}
		}
		if !allowed {
			return commonapi.ErrForbidden
		}
		if permissionDeadline != nil && (expires == nil || permissionDeadline.Before(*expires)) {
			expires = permissionDeadline
		}
		if receiptClock != nil {
			finishedAt, err := tx.wallClock(ctx)
			if err != nil {
				return err
			}
			*receiptClock = finishedAt
			if !expires.After(finishedAt) {
				return commonapi.ErrForbidden
			}
		}
		approved = currentEngine
		return nil
	})
	if err != nil {
		return nil, client.CDCCaptureSubject{}, nil, err
	}
	return approved, subject, expires, nil
}
