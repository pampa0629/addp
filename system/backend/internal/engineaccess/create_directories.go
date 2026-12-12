package engineaccess

import (
	"context"
	"encoding/json"
	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/google/uuid"
	"time"
)

const DevelopDirectoryWritePermission = "develop.data_write.execute"

type CreateDirectoryCandidate struct {
	EngineID    uint                     `json:"engine_id"`
	EngineName  string                   `json:"engine_name"`
	CatalogPath plugin.EngineCatalogPath `json:"catalog_path"`
	ExpiresAt   time.Time                `json:"expires_at"`
}

type createDirectoryGrant struct {
	RequestID   uuid.UUID
	EngineID    uint
	EngineName  string
	Version     int64
	CatalogPath json.RawMessage
	ExpiresAt   time.Time
}

const currentDirectoryGrants = sourceReadSubjectCTEs + `
 SELECT g.request_id,g.engine_id,e.name AS engine_name,e.version,g.catalog_path,g.expires_at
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
