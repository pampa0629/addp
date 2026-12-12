package engineaccess

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/system/internal/iam"
	"github.com/google/uuid"
)

const DevelopDirectoryWritePermission = "develop.data_write.execute"

type CreateDirectoryCandidate struct {
	EngineID    uint                     `json:"engine_id"`
	EngineName  string                   `json:"engine_name"`
	CatalogPath plugin.EngineCatalogPath `json:"catalog_path"`
	ExpiresAt   time.Time                `json:"expires_at"`
}

type createDirectoryGrant struct {
	OperatorPrincipalID          int64
	OperatorMembershipID         int64
	OperatorAuthorizationVersion int64
	RequestID                    uuid.UUID
	EngineID                     uint
	EngineName                   string
	Version                      int64
	CatalogPath                  json.RawMessage
	ExpiresAt                    time.Time
}

const currentDirectoryGrants = sourceReadSubjectCTEs + `
 SELECT g.operator_principal_id,g.operator_membership_id,g.operator_authorization_version,g.request_id,g.engine_id,e.name AS engine_name,e.version,g.catalog_path,g.expires_at
 FROM input JOIN current_source s ON s.tenant_id=input.tenant_id
 JOIN system.engine_access_grants g ON g.tenant_id=s.tenant_id AND g.recipient_type='user' AND g.recipient_id=s.principal_id
 JOIN system.engines e ON e.tenant_id=g.tenant_id AND e.id=g.engine_id
 WHERE e.engine_type='nfs' AND e.lifecycle_state='active' AND e.deleted_at IS NULL
 AND g.action='create' AND g.node_recursive=false AND g.expiry_mode='at_time' AND ` + sourceGrantCurrentPredicate

func (s *Service) MyCreateDirectories(ctx context.Context, credential string) ([]CreateDirectoryCandidate, error) {
	resolve := currentNavigationSubject(ctx, credential, func(c shared.AuthContext) error { return qualifyOrdinarySourceUser(c, DevelopDirectoryWritePermission) })
	read := func() (navigationSubject, []createDirectoryGrant, error) {
		var subject navigationSubject
		var rows []createDirectoryGrant
		err := s.repository.readCommitted(ctx, func(tx *Repository) error {
			var err error
			subject, err = resolve(tx)
			if err != nil {
				return err
			}
			u := subject.source
			if err = tx.db.WithContext(ctx).Raw(tx.sourceSubjectInput()+currentDirectoryGrants+" ORDER BY g.engine_id,g.request_id", subject.tenant, u.PrincipalID, u.MembershipID, u.AuthorizationVersion).Scan(&rows).Error; err != nil {
				return err
			}
			at, err := tx.wallClock(ctx)
			if err != nil {
				return err
			}
			if !subject.expiresAt.After(at) {
				return commonapi.ErrUnauthorized
			}
			return nil
		})
		return subject, rows, err
	}
	subject, before, err := read()
	if err != nil {
		return nil, err
	}
	verified := make(map[uuid.UUID]createDirectoryGrant)
	for _, g := range before {
		var q authorizationfacts.NodeIdentityQuery
		if s.nodeIdentities == nil || json.Unmarshal(g.CatalogPath, &q.Target) != nil || q.Target.EngineID != g.EngineID || !authorizationfacts.NodeIdentityMatchesEngine("nfs", q.Target) {
			return nil, ErrAuthorizationFactsUnavailable
		}
		facts, err := s.nodeIdentities.ResolveNodeIdentity(ctx, uint(subject.tenant), q)
		if err != nil || facts == nil || facts.Validate(uint(subject.tenant), q) != nil {
			return nil, ErrAuthorizationFactsUnavailable
		}
		if facts.Exists {
			verified[g.RequestID] = g
		}
	}
	result := []CreateDirectoryCandidate{}
	if len(verified) == 0 {
		return result, nil
	}
	after, rows, err := read()
	if err != nil {
		return nil, err
	}
	if after.tenant != subject.tenant || after.source != subject.source {
		return nil, commonapi.ErrForbidden
	}
	for _, g := range rows {
		if original, ok := verified[g.RequestID]; ok && original.Version == g.Version {
			var path plugin.EngineCatalogPath
			if err := json.Unmarshal(g.CatalogPath, &path); err != nil {
				return nil, err
			}
			result = append(result, CreateDirectoryCandidate{EngineID: g.EngineID, EngineName: g.EngineName, CatalogPath: path, ExpiresAt: g.ExpiresAt.UTC()})
		}
	}
	return result, nil
}

// Only the typed direct parent may authorize a target. Resolve Meta outside
// the IAM transaction, then recheck these same immutable IDs inside it.
func (s *Service) prepareCreateGrants(ctx context.Context, tenant int64, user userProvenance, targets []execution.DevelopBoundFileTarget) (map[int]iam.DevelopFileCreateGrant, error) {
	var grants []createDirectoryGrant
	if err := s.repository.db.WithContext(ctx).Raw(s.repository.sourceSubjectInput()+currentDirectoryGrants, tenant, user.PrincipalID, user.MembershipID, user.AuthorizationVersion).Scan(&grants).Error; err != nil {
		return nil, err
	}
	matched := make(map[int]iam.DevelopFileCreateGrant)
	for _, g := range grants {
		var query authorizationfacts.NodeIdentityQuery
		if json.Unmarshal(g.CatalogPath, &query.Target) != nil {
			return nil, ErrAuthorizationFactsUnavailable
		}
		verified := false
		for i, target := range targets {
			parent := target.Target
			parent.Segments = parent.Segments[:len(parent.Segments)-1]
			if !reflect.DeepEqual(parent, query.Target) {
				continue
			}
			if !verified {
				if s.nodeIdentities == nil || parent.EngineID != g.EngineID || strconv.FormatInt(g.Version, 10) != target.EngineVersion {
					return nil, ErrAuthorizationBoundaryChanged
				}
				node, err := s.nodeIdentities.ResolveNodeIdentity(ctx, uint(tenant), query)
				if err != nil || node == nil || node.Validate(uint(tenant), query) != nil {
					return nil, ErrAuthorizationFactsUnavailable
				}
				if !node.Exists {
					return nil, ErrAuthorizationBoundaryChanged
				}
				verified = true
			}
			if _, duplicate := matched[i]; duplicate {
				return nil, ErrAuthorizationBoundaryChanged
			}
			matched[i] = iam.DevelopFileCreateGrant{RequestID: g.RequestID, OperatorPrincipalID: g.OperatorPrincipalID, OperatorMembershipID: g.OperatorMembershipID, OperatorAuthorizationVersion: g.OperatorAuthorizationVersion, ExpiresAt: g.ExpiresAt}
		}
	}
	return matched, nil
}

func (tx *Repository) currentCreateGrantIDs(ctx context.Context, tenant int64, user userProvenance, grants map[int]iam.DevelopFileCreateGrant) (map[uuid.UUID]bool, error) {
	if len(grants) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, 0, len(grants))
	for _, grant := range grants {
		ids = append(ids, grant.RequestID)
	}
	var current []createDirectoryGrant
	if err := tx.db.WithContext(ctx).Raw(tx.sourceSubjectInput()+currentDirectoryGrants+" AND g.request_id IN ?", tenant, user.PrincipalID, user.MembershipID, user.AuthorizationVersion, ids).Scan(&current).Error; err != nil {
		return nil, err
	}
	found := make(map[uuid.UUID]bool, len(current))
	for _, grant := range current {
		found[grant.RequestID] = true
	}
	return found, nil
}
