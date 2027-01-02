package engineaccess

import (
	"context"
	"errors"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/system/internal/authorization"
	"github.com/addp/system/internal/models"
	"gorm.io/gorm/clause"
)

// The scope is a publication, never a user or a directory. The current Git blob
// may change. Its typed ref, file identity and connection may not.
type KnowledgeGitScope struct {
	Revision          string `json:"revision" gorm:"primaryKey"`
	LibraryID         int64  `json:"library_id"`
	InitialGeneration string `json:"initial_generation"`
	ItemID            int64  `json:"item_id"`
	ItemFingerprint   string `json:"item_fingerprint"`
	ConnectionVersion int64  `json:"connection_version"`
	SourceFormat      string `json:"source_format"`
}

type ApproveKnowledgeGitSource struct {
	KnowledgeGitScope
	ExpiryMode string     `json:"expiry_mode" enums:"at_time,until_revoked"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	Reason     string     `json:"reason"`
}

type KnowledgeGitSource struct {
	KnowledgeGitScope
	TenantID           int64      `json:"-"`
	EngineID           int64      `json:"engine_id"`
	BoundaryHash       string     `json:"-"`
	IssuerID           int64      `json:"issuer_id,string"`
	IssuerMembershipID int64      `json:"issuer_membership_id,string"`
	IssuedAt           time.Time  `json:"issued_at"`
	Reason             string     `json:"reason"`
	ExpiresAt          *time.Time `json:"expires_at,omitempty"`
	RevokedAt          *time.Time `json:"revoked_at,omitempty"`
	RevokedBy          *int64     `json:"revoked_by,omitempty,string"`
	RevokeReason       *string    `json:"revoke_reason,omitempty"`
}

func (KnowledgeGitSource) TableName() string { return "system.knowledge_git_sources" }

func (s *Service) knowledgeGitBinding(ctx context.Context, tenant, engine int64, scope KnowledgeGitScope) (authorizationfacts.Binding, error) {
	if s.authorizationFacts == nil {
		return authorizationfacts.Binding{}, ErrIndependentGrantSourceUnavailable
	}
	f, err := s.readAuthorizationFact(ctx, uint(tenant), scope.ItemFingerprint)
	if errors.Is(err, ErrAuthorizationFactsUnavailable) {
		return authorizationfacts.Binding{}, ErrIndependentGrantSourceUnavailable
	}
	if err != nil {
		return authorizationfacts.Binding{}, err
	}
	if f == nil || f.EngineID != uint(engine) || f.ItemType != "file" || f.Document == nil || f.Document.ItemID != scope.ItemID || f.Document.Format != scope.SourceFormat {
		return authorizationfacts.Binding{}, ErrAuthorizationBoundaryChanged
	}
	b, err := f.ApprovedBinding()
	if err != nil || b.ItemFingerprint != scope.ItemFingerprint || !authorizationfacts.IsGitFileTarget(b.NativeTarget) || b.Validate() != nil {
		return authorizationfacts.Binding{}, ErrAuthorizationBoundaryChanged
	}
	return b, nil
}

func (s *Service) IssueKnowledgeGitSource(ctx context.Context, a Actor, engine int64, in ApproveKnowledgeGitSource) (*KnowledgeGitSource, error) {
	expires, err := shared.NormalizeSharingExpiry(in.ExpiryMode, in.ExpiresAt)
	if err != nil || !validReason(in.Reason) || !validRevision(in.Revision) || !validRevision(in.InitialGeneration) ||
		in.LibraryID <= 0 || in.ItemID <= 0 || in.ConnectionVersion <= 0 || !authorizationfacts.ValidItemFingerprint(in.ItemFingerprint) ||
		(in.SourceFormat != "text" && in.SourceFormat != "markdown" && in.SourceFormat != "pdf") {
		return nil, commonapi.ErrBadRequest
	}
	// Do not hold principal or engine locks during Meta RPC. Recheck all
	// management rights and the selected connection at the write boundary.
	var verifiedVersion int64
	manage := func(op func(*Repository, func() error) error) error {
		return s.withEngineManagementScope(ctx, a, engine, authorization.PermissionSystemEngineAccessGrantCreate, true, func(tx *Repository, check func() error) error {
			e, err := tx.engine(ctx, a.TenantID, engine, false)
			if err != nil {
				return err
			}
			if e.EngineType != "git" || e.LifecycleState != "active" || e.DeletedAt != nil || e.ConnectionVersion != in.ConnectionVersion ||
				(verifiedVersion > 0 && e.Version != verifiedVersion) {
				return ErrIndependentGrantEngineChanged
			}
			return op(tx, check)
		})
	}
	if err := manage(func(_ *Repository, check func() error) error { return check() }); err != nil {
		return nil, err
	}
	b, err := s.knowledgeGitBinding(ctx, a.TenantID, engine, in.KnowledgeGitScope)
	if err != nil {
		return nil, err
	}
	if s.independentTarget == nil {
		return nil, ErrIndependentGrantSourceUnavailable
	}
	verifiedVersion, err = s.independentTarget.VerifyIndependentReadTarget(ctx, a.TenantID, b.NativeTarget, IndependentReadIdentity{})
	if err != nil {
		return nil, err
	}
	if verifiedVersion <= 0 {
		return nil, ErrIndependentGrantSourceUnavailable
	}
	row := KnowledgeGitSource{
		KnowledgeGitScope: in.KnowledgeGitScope, TenantID: a.TenantID, EngineID: engine,
		IssuerID: a.PrincipalID, IssuerMembershipID: a.MembershipID,
		BoundaryHash: b.BoundaryHash, Reason: strings.TrimSpace(in.Reason), ExpiresAt: expires,
	}
	err = manage(func(tx *Repository, check func() error) error {
		now, err := tx.wallClock(ctx)
		if err != nil {
			return err
		}
		if expires != nil && !expires.After(now) {
			return ErrIndependentGrantExpiry
		}
		row.IssuedAt = now
		insert := tx.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		if insert.Error != nil {
			return insert.Error
		}
		if insert.RowsAffected != 1 {
			return ErrIndependentGrantConflict
		}
		if err := check(); err != nil {
			return err
		}
		now, err = tx.wallClock(ctx)
		if err != nil {
			return err
		}
		if expires != nil && !expires.After(now) {
			return ErrIndependentGrantExpiry
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *Service) KnowledgeGitSource(ctx context.Context, a Actor, engine int64, revision string) (*KnowledgeGitSource, error) {
	if !validRevision(revision) {
		return nil, commonapi.ErrBadRequest
	}
	var row KnowledgeGitSource
	err := s.withEngineManagementScope(ctx, a, engine, authorization.PermissionSystemEngineAccessGrantRead, false, func(tx *Repository, check func() error) error {
		if err := tx.db.WithContext(ctx).Where("tenant_id=? AND engine_id=? AND revision=?", a.TenantID, engine, revision).Take(&row).Error; err != nil {
			return mapError(err)
		}
		return check()
	})
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *Service) RevokeKnowledgeGitSource(ctx context.Context, a Actor, engine int64, revision, reason string) error {
	if !validRevision(revision) || !validReason(reason) {
		return commonapi.ErrBadRequest
	}
	reason = strings.TrimSpace(reason)
	return s.withEngineManagementScope(ctx, a, engine, authorization.PermissionSystemEngineAccessGrantRevoke, false, func(tx *Repository, check func() error) error {
		var row KnowledgeGitSource
		db := tx.db.WithContext(ctx)
		if err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id=? AND engine_id=? AND revision=?", a.TenantID, engine, revision).Take(&row).Error; err != nil {
			return mapError(err)
		}
		if row.RevokedAt != nil {
			if *row.RevokedBy != a.PrincipalID || *row.RevokeReason != reason {
				return ErrIndependentGrantConflict
			}
			return check()
		}
		now, err := tx.wallClock(ctx)
		if err != nil {
			return err
		}
		if row.ExpiresAt != nil && !row.ExpiresAt.After(now) {
			return ErrIndependentGrantExpiry
		}
		if err := db.Model(&row).Updates(map[string]any{"revoked_at": now, "revoked_by": a.PrincipalID, "revoke_reason": reason}).Error; err != nil {
			return err
		}
		return check()
	})
}

// CheckKnowledgeGitSource is a non-transferrable preflight, never a content
// ticket. A runtime must also hold the corresponding current link and lease.
func (s *Service) CheckKnowledgeGitSource(ctx context.Context, tenant, engine int64, scope KnowledgeGitScope) error {
	return s.checkKnowledgeGitSource(ctx, tenant, engine, scope, nil)
}

func (s *Service) checkKnowledgeGitSource(ctx context.Context, tenant, engine int64, scope KnowledgeGitScope, target *plugin.EngineCatalogPath) error {
	if tenant <= 0 || engine <= 0 || !validRevision(scope.Revision) || !validRevision(scope.InitialGeneration) || scope.ItemID <= 0 || scope.LibraryID <= 0 || !authorizationfacts.ValidItemFingerprint(scope.ItemFingerprint) || scope.ConnectionVersion != 0 {
		return commonapi.ErrBadRequest
	}
	// The connection version belongs to the source owner. Never let a client
	// substitute its own value or choose a different target for the Meta lookup.
	var saved KnowledgeGitSource
	err := s.repository.db.WithContext(ctx).Where("tenant_id=? AND engine_id=? AND revision=?", tenant, engine, scope.Revision).Take(&saved).Error
	if err != nil {
		return mapUserLookupError(err)
	}
	scope.ConnectionVersion = saved.ConnectionVersion
	if saved.KnowledgeGitScope != scope || saved.RevokedAt != nil {
		return commonapi.ErrForbidden
	}
	now, err := s.repository.wallClock(ctx)
	if err != nil {
		return err
	}
	if saved.ExpiresAt != nil && !saved.ExpiresAt.After(now) {
		return commonapi.ErrForbidden
	}
	b, err := s.knowledgeGitBinding(ctx, tenant, engine, scope)
	if err != nil {
		return err
	}
	if b.BoundaryHash != saved.BoundaryHash {
		return ErrAuthorizationBoundaryChanged
	}
	if target != nil {
		*target = b.NativeTarget
	}
	return s.repository.transaction(ctx, func(tx *Repository) error {
		// Use the same lock order as withdrawal. Re-read after remote work.
		var e models.Engine
		db := tx.db.WithContext(ctx)
		if err := db.Table("system.engines").Clauses(clause.Locking{Strength: "SHARE"}).Where("tenant_id=? AND id=?", tenant, engine).Take(&e).Error; err != nil {
			return mapUserLookupError(err)
		}
		if e.EngineType != "git" || e.DeletedAt != nil || e.LifecycleState != "active" || e.ConnectionVersion != scope.ConnectionVersion || s.catalogEligible == nil || !s.catalogEligible(&e) {
			return commonapi.ErrForbidden
		}
		var current KnowledgeGitSource
		if err := db.Clauses(clause.Locking{Strength: "SHARE"}).Where("tenant_id=? AND engine_id=? AND revision=?", tenant, engine, scope.Revision).Take(&current).Error; err != nil {
			return mapUserLookupError(err)
		}
		now, err := tx.wallClock(ctx)
		if err != nil {
			return err
		}
		if current.KnowledgeGitScope != scope || current.BoundaryHash != b.BoundaryHash || current.RevokedAt != nil || current.ExpiresAt != nil && !current.ExpiresAt.After(now) {
			return commonapi.ErrForbidden
		}
		return nil
	})
}
