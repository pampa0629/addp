package engineaccess

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	commonapi "github.com/addp/common/api"
	auth "github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/nfs"
	"github.com/addp/system/internal/authorization"
	"github.com/addp/system/internal/iam"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// The immutable revision also serves as the grant identifier. Revocation never
// deletes it, so a delayed issue/retry cannot resurrect that revision.
type ServiceSourceGrant struct {
	Revision          string     `gorm:"primaryKey" json:"revision"`
	TenantID          int64      `json:"-"`
	ServiceType       string     `json:"service_type"`
	ServiceID         uint       `json:"service_id"`
	DefinitionHash    string     `json:"-"`
	EngineID          uint       `json:"engine_id"`
	ItemID            uint       `json:"item_id"`
	ItemFingerprint   string     `json:"item_fingerprint"`
	BoundaryHash      string     `json:"-"`
	SourceName        string     `json:"source_name"`
	ConnectionVersion int64      `json:"-"`
	RelationIdentity  string     `json:"-"`
	IssuerID          int64      `json:"issuer_id,string"`
	IssuedAt          time.Time  `json:"issued_at"`
	ExpiresAt         *time.Time `json:"expires_at,omitempty"`
	RevokedAt         *time.Time `json:"revoked_at,omitempty"`
	RevokedBy         *int64     `json:"revoked_by,omitempty,string"`
	Reason            *string    `json:"reason,omitempty"`
}

func (ServiceSourceGrant) TableName() string { return "system.service_source_grants" }

func validRevision(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}

func (s *Service) publicationFacts(ctx context.Context, tenant int64, source client.ServiceSource, preflight func([]plugin.EngineCatalogPath, []authorizationfacts.Binding) error) (*ServiceSourceGrant, []authorizationfacts.Binding, int64, error) {
	paths := append([]plugin.EngineCatalogPath{source.Target}, source.Dependencies...)
	check, err := s.serviceMapSourceBindings(paths)
	if err != nil || tenant <= 0 || !validRevision(source.Revision) ||
		(source.ServiceType != "query" && source.ServiceType != "map") || source.ServiceID == 0 || source.ItemID == 0 ||
		!authorizationfacts.ValidItemFingerprint(source.DefinitionHash) {
		return nil, nil, 0, commonapi.ErrBadRequest
	}
	if len(paths) > 1 {
		if source.ServiceType != "map" || !authorizationfacts.ValidItemFingerprint(source.WorkspaceSHA256) {
			return nil, nil, 0, commonapi.ErrBadRequest
		}
		for i := 2; i < len(paths); i++ {
			if paths[i-1].StringPath() >= paths[i].StringPath() {
				return nil, nil, 0, commonapi.ErrBadRequest
			}
		}
	} else if source.WorkspaceSHA256 != "" {
		return nil, nil, 0, commonapi.ErrBadRequest
	}
	bindings, err := s.resolveReadBindings(ctx, tenant, paths)
	if err != nil {
		return nil, nil, 0, err
	}
	engine, err := s.repository.engine(ctx, tenant, int64(source.Target.EngineID), false)
	if err != nil {
		return nil, nil, 0, err
	}
	if engine.LifecycleState != "active" || engine.DeletedAt != nil || engine.ConnectionVersion <= 0 || s.executionEngineSnapshot == nil {
		return nil, nil, 0, commonapi.ErrForbidden
	}
	decoded, err := s.executionEngineSnapshot(engine)
	if err != nil || decoded == nil {
		return nil, nil, 0, commonapi.ErrForbidden
	}
	if len(paths) > 1 {
		if err := check(ctx, tenant, bindings); err != nil {
			return nil, nil, 0, err
		}
		if engine.EngineType != "nfs" || s.workspaceRevision == nil {
			return nil, nil, 0, commonapi.ErrForbidden
		}
		if preflight != nil {
			if err := preflight(paths, bindings); err != nil {
				return nil, nil, 0, err
			}
		}
		identity, err := s.workspaceIdentity(ctx, plugin.ConnectionInfo(decoded.ConnectionInfo), source, bindings, preflight != nil)
		if err != nil {
			return nil, nil, 0, err
		}
		return &ServiceSourceGrant{TenantID: tenant, Revision: source.Revision, ServiceType: source.ServiceType, ServiceID: source.ServiceID,
			DefinitionHash: source.DefinitionHash, EngineID: engine.ID, ConnectionVersion: engine.ConnectionVersion, RelationIdentity: identity,
			ItemID: source.ItemID, ItemFingerprint: bindings[0].ItemFingerprint, BoundaryHash: bindings[0].BoundaryHash, SourceName: source.Target.StringPath()}, bindings, engine.Version, nil
	}
	if !plugin.SupportsServiceTableSourceGrant(engine.EngineType) {
		return nil, nil, 0, commonapi.ErrForbidden
	}
	db, err := dbbridge.GetOrCreatePool(decoded, dbbridge.DefaultPoolConfig())
	if err != nil {
		return nil, nil, 0, errSourceReadRules
	}
	parts := source.Target.Segments
	if len(parts) != 3 || parts[1].Name == "" || parts[2].Name == "" || parts[2].Term != plugin.EngineCatalogTermTable {
		return nil, nil, 0, commonapi.ErrForbidden
	}
	// A path alone cannot distinguish a replacement table. Never infer the
	// dependencies of views, partitions, inherited relations or RLS policies.
	var identity string
	switch engine.EngineType {
	case "postgresql":
		if parts[1].Term != plugin.EngineCatalogTermSchema {
			return nil, nil, 0, commonapi.ErrForbidden
		}
		err = db.WithContext(ctx).Raw(`SELECT concat(d.oid, '/', n.oid, '/', c.oid)
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 JOIN pg_catalog.pg_am a ON a.oid=c.relam
 CROSS JOIN pg_catalog.pg_database d
 WHERE d.datname=pg_catalog.current_database() AND n.nspname=? AND c.relname=?
 AND c.relkind='r' AND c.relpersistence IN ('p','u') AND a.amname='heap'
 AND NOT c.relrowsecurity AND NOT EXISTS
	 (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhparent=c.oid OR i.inhrelid=c.oid)`, parts[1].Name, parts[2].Name).Scan(&identity).Error
	case "clickhouse":
		if parts[1].Term != plugin.EngineCatalogTermDatabase {
			return nil, nil, 0, commonapi.ErrForbidden
		}
		identity, err = clickHouseTableIdentity(ctx, db, parts[1].Name, parts[2].Name)
	default:
		return nil, nil, 0, commonapi.ErrForbidden
	}
	if err != nil {
		return nil, nil, 0, errSourceReadRules
	}
	if identity == "" {
		return nil, nil, 0, commonapi.ErrForbidden
	}
	return &ServiceSourceGrant{TenantID: tenant, Revision: source.Revision, ServiceType: source.ServiceType, ServiceID: source.ServiceID,
		DefinitionHash: source.DefinitionHash, EngineID: engine.ID, ConnectionVersion: engine.ConnectionVersion, RelationIdentity: identity,
		ItemID: source.ItemID, ItemFingerprint: bindings[0].ItemFingerprint, BoundaryHash: bindings[0].BoundaryHash,
		SourceName: parts[1].Name + "." + parts[2].Name}, bindings, engine.Version, nil
}

func clickHouseTableIdentity(ctx context.Context, db *gorm.DB, database, table string) (string, error) {
	var identity string
	err := db.WithContext(ctx).Raw(`SELECT concat(database, '/', name, '/', toString(uuid), '/', engine)
 FROM system.tables
 WHERE database=? AND name=?
 AND engine NOT IN ('View', 'MaterializedView', 'LiveView', 'Dictionary', 'Executable')`, database, table).Scan(&identity).Error
	return identity, err
}

func (s *Service) workspaceIdentity(ctx context.Context, conn plugin.ConnectionInfo, source client.ServiceSource, bindings []authorizationfacts.Binding, issuing bool) (string, error) {
	// Preserve the workspace as the management entry point. One revision
	// covers all ordered DataItem boundaries and all physical members.
	digest := sha256.New()
	enc := json.NewEncoder(digest)
	if err := enc.Encode(source.WorkspaceSHA256); err != nil {
		return "", errSourceReadRules
	}
	for i, b := range bindings {
		if err := enc.Encode([]string{b.ItemFingerprint, b.BoundaryHash}); err != nil {
			return "", errSourceReadRules
		}
		for _, ref := range b.FileComposition.Refs {
			expected := ""
			if i == 0 && ref.Primary {
				expected = source.WorkspaceSHA256
			}
			version, err := s.workspaceRevision(ctx, conn, ref.Target, expected, issuing)
			if errors.Is(err, nfs.ErrRevisionChanged) {
				return "", commonapi.ErrForbidden
			}
			if err != nil || version == "" {
				return "", errSourceReadRules
			}
			if err := enc.Encode([]string{ref.Target.StringPath(), version}); err != nil {
				return "", errSourceReadRules
			}
		}
	}
	return fmt.Sprintf("%x", digest.Sum(nil)), nil
}

func (s *Service) IssueServiceSource(ctx context.Context, tenant int64, req client.ServiceSourcePublication) (*SourceReadCheck, error) {
	resolve := func(a *iam.AuthContextService) (*auth.AuthContext, error) {
		return a.ResolveUserAccessToken(ctx, req.UserCredential)
	}
	qualify := func(current auth.AuthContext) error {
		if current.Token.Type != "first_party_access_token" {
			return commonapi.ErrForbidden
		}
		return qualifyOrdinarySourceUser(current, ServiceMapPublishPermission)
	}
	if req.UserCredential == "" {
		return nil, commonapi.ErrUnauthorized
	}
	actual, err := s.repository.resolveSourceCredentialTenant(ctx, resolve, qualify)
	if err != nil {
		return nil, err
	}
	if actual != tenant {
		return nil, commonapi.ErrForbidden
	}
	// Only read workspace bytes after the publisher is authorized. The
	// write transaction observes the same bindings again after the NFS operation.
	preflight := func(paths []plugin.EngineCatalogPath, bindings []authorizationfacts.Binding) error {
		rules, err := s.repository.observeSourceRules(ctx, req.UserCredential, auth.SourceAccessRead, paths, bindings, nil, tenant, resolve, qualify, nil)
		if err != nil {
			return err
		}
		if rules == nil || !rules.Covered {
			return commonapi.ErrForbidden
		}
		return nil
	}
	grant, bindings, version, err := s.publicationFacts(ctx, tenant, req.Source, preflight)
	if err != nil {
		return nil, err
	}
	engineType := "postgresql"
	if len(req.Source.Target.Segments) == 3 && req.Source.Target.Segments[1].Term == plugin.EngineCatalogTermDatabase {
		engineType = "clickhouse"
	}
	engine := &sourceReadEngineVersion{ID: grant.EngineID, Type: engineType, Version: version}
	if len(bindings) > 1 {
		engine.Type = "nfs"
	}
	engine.publish = func(tx *Repository, issuer int64, rules *sourceReadRules, now time.Time) error {
		grant.IssuerID, grant.IssuedAt, grant.ExpiresAt = issuer, now, rules.ExpiresAt
		return tx.db.WithContext(ctx).Create(grant).Error
	}
	rules, err := s.repository.observeSourceRules(ctx, req.UserCredential, auth.SourceAccessRead, append([]plugin.EngineCatalogPath{req.Source.Target}, req.Source.Dependencies...), bindings, nil, tenant, resolve, qualify, engine)
	if err != nil {
		return nil, err
	}
	return &SourceReadCheck{ObservedAt: rules.ObservedAt}, nil
}

func (s *Service) CheckServiceSource(ctx context.Context, tenant int64, source client.ServiceSource) (*SourceReadCheck, error) {
	current, _, _, err := s.publicationFacts(ctx, tenant, source, nil)
	if err != nil {
		return nil, err
	}
	return s.repository.checkServiceSource(ctx, current)
}

func (r *Repository) checkServiceSource(ctx context.Context, current *ServiceSourceGrant) (*SourceReadCheck, error) {
	var saved ServiceSourceGrant
	// All non-zero identity fields come from the trusted definition and live
	// observations. No joins to issuer membership or personal grant tables.
	if err := r.db.WithContext(ctx).Where(current).Take(&saved).Error; err != nil {
		return nil, mapUserLookupError(err)
	}
	now, err := r.wallClock(ctx)
	if err != nil {
		return nil, err
	}
	if saved.RevokedAt != nil || saved.ExpiresAt != nil && !saved.ExpiresAt.After(now) {
		return nil, commonapi.ErrForbidden
	}
	return &SourceReadCheck{ObservedAt: now}, nil
}

func (s *Service) ListServiceSources(ctx context.Context, actor Actor, engineID int64, item uint) ([]ServiceSourceGrant, error) {
	rows := []ServiceSourceGrant{}
	err := s.withEngineManagementScope(ctx, actor, engineID, authorization.PermissionSystemEngineAccessGrantRead, false, func(tx *Repository, check func() error) error {
		if err := tx.db.WithContext(ctx).Where("tenant_id=? AND engine_id=? AND item_id=?", actor.TenantID, engineID, item).Order("issued_at DESC").Find(&rows).Error; err != nil {
			return err
		}
		return check()
	})
	return rows, err
}

func (s *Service) RevokeServiceSource(ctx context.Context, actor Actor, engineID int64, revision, reason string) error {
	reason = strings.TrimSpace(reason)
	if !validRevision(revision) || reason == "" || utf8.RuneCountInString(reason) > 2000 {
		return commonapi.ErrBadRequest
	}
	return s.withEngineManagementScope(ctx, actor, engineID, authorization.PermissionSystemEngineAccessGrantRevoke, false, func(tx *Repository, check func() error) error {
		now, err := tx.wallClock(ctx)
		if err != nil {
			return err
		}
		result := tx.db.WithContext(ctx).Model(&ServiceSourceGrant{}).Where("tenant_id=? AND engine_id=? AND revision=? AND revoked_at IS NULL", actor.TenantID, engineID, revision).Updates(map[string]any{"revoked_at": now, "revoked_by": actor.PrincipalID, "reason": reason})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return commonapi.ErrNotFound
		}
		return check()
	})
}
