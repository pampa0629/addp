package engineaccess

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/system/internal/authorization"
	"github.com/addp/system/internal/iam"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	ErrIndependentGrantConflict          = errors.Join(commonapi.ErrConflict, errors.New("independent grant command conflict"))
	ErrIndependentGrantEngineChanged     = errors.Join(commonapi.ErrConflict, errors.New("source engine changed"))
	ErrIndependentGrantExpiry            = errors.Join(commonapi.ErrConflict, errors.New("grant expiry is no longer future"))
	ErrIndependentGrantSourceUnavailable = errors.New("independent grant source structure unavailable")
)

// IndependentReadIdentity contains the format or native table identity observed by Meta.
type IndependentReadIdentity struct {
	NativeObjectFormat string
	FileComposition    *authorizationfacts.FileCompositionBoundary
	TableUUID          string
	ScopeFormat        string
}

// IndependentTargetVerifier resolves source structure outside IAM locks.
type IndependentTargetVerifier interface {
	VerifyIndependentReadTarget(context.Context, int64, engineplugin.EngineCatalogPath, IndependentReadIdentity) (int64, error)
}

func (s *Service) WithIndependentTargetVerifier(verifier IndependentTargetVerifier) *Service {
	s.independentTarget = verifier
	return s
}

// SourceGrantView exposes issuance/revocation history, not an access verdict.
// Do not expose the operator's historical authorization version as a credential.
type SourceGrantView struct {
	VersionScope          string           `json:"version_scope,omitempty" enums:"current,history"`
	CreatorOriginID       *uuid.UUID       `json:"creator_origin_id,omitempty" swaggertype:"string"`
	RequestID             uuid.UUID        `json:"request_id"`
	GrantedAt             time.Time        `json:"granted_at"`
	ApprovalMode          string           `json:"approval_mode"`
	CatalogRequestID      *uuid.UUID       `json:"catalog_request_id"`
	EngineID              int64            `json:"engine_id,string" swaggertype:"string"`
	CatalogPath           json.RawMessage  `json:"catalog_path" swaggertype:"object"`
	NodeRecursive         *bool            `json:"node_recursive,omitempty"`
	ItemFingerprint       string           `json:"item_fingerprint,omitempty"`
	BoundaryHash          string           `json:"boundary_hash,omitempty"`
	FileComposition       json.RawMessage  `json:"file_composition,omitempty" swaggertype:"object"`
	ScopeBoundary         json.RawMessage  `json:"scope,omitempty" swaggertype:"object"`
	MetadataTarget        json.RawMessage  `json:"metadata_target,omitempty" swaggertype:"object"`
	RecipientType         string           `json:"recipient_type"`
	RecipientID           int64            `json:"recipient_id,string" swaggertype:"string"`
	Action                string           `json:"action"`
	ExpiryMode            string           `json:"expiry_mode"`
	ExpiresAt             *time.Time       `json:"expires_at"`
	OperatorPrincipalID   int64            `json:"operator_principal_id,string" swaggertype:"string"`
	OperatorMembershipID  int64            `json:"operator_membership_id,string" swaggertype:"string"`
	Reason                *string          `json:"reason"`
	Revocation            *GrantRevocation `json:"revocation"`
	ProducerOwner         *string          `json:"producer_owner,omitempty"`
	UploadID              *uuid.UUID       `json:"upload_id,omitempty"`
	ProductionResultID    *uuid.UUID       `json:"production_result_id,omitempty"`
	ProductionExecutionID *uuid.UUID       `json:"production_execution_id,omitempty"`
	IssuerPrincipalID     *int64           `json:"issuer_principal_id,omitempty,string" swaggertype:"string"`
	IssuerMembershipID    *int64           `json:"issuer_membership_id,omitempty,string" swaggertype:"string"`
}

func sourceGrantView(row *sourceGrant) SourceGrantView {
	return SourceGrantView{VersionScope: row.VersionScope, CreatorOriginID: row.CreatorOriginID, RequestID: row.RequestID, GrantedAt: row.GrantedAt, ApprovalMode: row.ApprovalMode,
		CatalogRequestID: row.CatalogRequestID, EngineID: row.EngineID, CatalogPath: row.CatalogPath, NodeRecursive: row.NodeRecursive,
		ItemFingerprint: row.ItemFingerprint, BoundaryHash: row.BoundaryHash, FileComposition: row.FileComposition, ScopeBoundary: row.ScopeBoundary, MetadataTarget: row.MetadataTarget,
		RecipientType: row.RecipientType, RecipientID: row.RecipientID, Action: row.Action,
		ExpiryMode: row.ExpiryMode, ExpiresAt: row.ExpiresAt,
		OperatorPrincipalID: row.OperatorPrincipalID, OperatorMembershipID: row.OperatorMembershipID, Reason: row.Reason,
		ProducerOwner: row.ProducerOwner, UploadID: row.UploadID, ProductionExecutionID: row.ProductionExecutionID, ProductionResultID: row.ProductionResultID,
		IssuerPrincipalID: row.IssuerPrincipalID, IssuerMembershipID: row.IssuerMembershipID}
}

type CreateIndependentGrantInput struct {
	VersionScope               string
	ConfirmDropGrant           bool
	Actor                      Actor
	EngineID                   int64
	RequestID                  uuid.UUID
	CatalogPath                engineplugin.EngineCatalogPath
	NodeRecursive              *bool
	ItemFingerprint            string
	ExpectedBoundaryHash       string
	RecipientType              string
	RecipientID                int64
	Action, ExpiryMode, Reason string
	ExpiresAt                  *time.Time
	Audit                      iam.AuditMetadata
}

func prepareIndependentGrant(input CreateIndependentGrantInput) (*sourceGrant, error) {
	if input.VersionScope == "current" {
		input.VersionScope = ""
	}
	if input.VersionScope != "" && (input.VersionScope != "history" || input.Action != shared.SourceAccessRead ||
		(input.NodeRecursive == nil && !authorizationfacts.IsGitFileTarget(input.CatalogPath)) ||
		(input.NodeRecursive != nil && !authorizationfacts.NodeIdentityMatchesEngine("git", input.CatalogPath))) {
		return nil, commonapi.ErrBadRequest
	}
	// Confirmation belongs to this specific grant, never to a later DDL execution.
	if input.ConfirmDropGrant != (input.Action == "drop") {
		return nil, commonapi.ErrBadRequest
	}
	if err := validateIndependentGrantTarget(input); err != nil {
		return nil, commonapi.ErrBadRequest
	}
	path, err := encodeIndependentGrantTarget(input.CatalogPath, input.NodeRecursive)
	expires, expiryErr := shared.NormalizeSharingExpiry(input.ExpiryMode, input.ExpiresAt)
	segments := input.CatalogPath.Segments
	if isTableWrite(input.Action, input.CatalogPath) {
		if !validTableWriteGrant(input.CatalogPath, input.NodeRecursive, input.Action, input.RecipientType) {
			return nil, commonapi.ErrBadRequest
		}
	} else if input.Action == shared.SourceAccessCreate {
		if input.NodeRecursive == nil || *input.NodeRecursive || len(segments) < 2 || segments[len(segments)-1].Kind != engineplugin.EngineCatalogKindDirectory ||
			input.RecipientType != "user" || input.ExpiryMode != shared.SharingExpiryAtTime {
			return nil, commonapi.ErrBadRequest
		}
	} else if !shared.ValidSourceAccessAction(input.Action) {
		return nil, commonapi.ErrBadRequest
	}
	if err != nil || expiryErr != nil || input.RequestID == uuid.Nil ||
		input.EngineID <= 0 || int64(input.CatalogPath.EngineID) != input.EngineID ||
		(input.NodeRecursive == nil && input.Action != shared.SourceAccessMetadataRead && !authorizationfacts.ValidParquetScopeRoot(input.CatalogPath) &&
			(len(segments) < 2 || !independentReadTargetSegment(segments[len(segments)-1]))) ||
		input.RecipientID <= 0 || !oneOfRecipient(input.RecipientType) || !validReason(input.Reason) {
		return nil, commonapi.ErrBadRequest
	}
	reason := strings.TrimSpace(input.Reason)
	return &sourceGrant{VersionScope: input.VersionScope, RequestID: input.RequestID, ApprovalMode: approvalModeIndependent,
		TenantID: input.Actor.TenantID, EngineID: input.EngineID, CatalogPath: path,
		ItemFingerprint: input.ItemFingerprint, BoundaryHash: input.ExpectedBoundaryHash, NodeRecursive: cloneBool(input.NodeRecursive),
		RecipientType: input.RecipientType, RecipientID: input.RecipientID, Action: input.Action,
		ExpiryMode: input.ExpiryMode, ExpiresAt: expires,
		OperatorPrincipalID: input.Actor.PrincipalID, OperatorMembershipID: input.Actor.MembershipID,
		OperatorAuthorizationVersion: input.Actor.AuthorizationVersion, Reason: &reason}, nil
}

func independentReadTargetSegment(segment engineplugin.EngineCatalogSegment) bool {
	return segment.Term == segment.Kind && (segment.Kind == engineplugin.EngineCatalogKindTable || segment.Kind == engineplugin.EngineCatalogKindCollection || segment.Kind == engineplugin.EngineCatalogTermKeyspace || segment.Kind == "topic" || segment.Kind == "index" || segment.Kind == engineplugin.EngineCatalogKindFile || segment.Kind == engineplugin.EngineCatalogKindObject || segment.Kind == engineplugin.EngineCatalogKindDirectory)
}

func sameIndependentGrant(a, b *sourceGrant) bool {
	return a.ApprovalMode == approvalModeIndependent && a.CatalogRequestID == nil &&
		a.RequestID == b.RequestID && a.TenantID == b.TenantID && a.EngineID == b.EngineID && equalJSON(a.CatalogPath, b.CatalogPath) &&
		a.ItemFingerprint == b.ItemFingerprint && (a.BoundaryHash == b.BoundaryHash || sameWriteConfirmation(a, b)) && sameOptionalBool(a.NodeRecursive, b.NodeRecursive) &&
		a.RecipientType == b.RecipientType && a.RecipientID == b.RecipientID &&
		(a.VersionScope == "history") == (b.VersionScope == "history") && a.Action == b.Action && a.OperatorPrincipalID == b.OperatorPrincipalID && a.OperatorMembershipID == b.OperatorMembershipID &&
		a.Reason != nil && b.Reason != nil && *a.Reason == *b.Reason &&
		shared.EqualSharingExpiry(a.ExpiryMode, a.ExpiresAt, b.ExpiryMode, b.ExpiresAt)
}

func (r *Repository) findSourceGrant(ctx context.Context, id uuid.UUID) (*sourceGrant, error) {
	var row sourceGrant
	err := r.db.WithContext(ctx).Where("request_id = ?", id).Take(&row).Error
	return &row, err
}

func (r *Repository) sourceGrantHistory(ctx context.Context, row *sourceGrant) (*SourceGrantView, error) {
	view := sourceGrantView(row)
	revocation, err := r.findGrantRevocation(ctx, row.RequestID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if err == nil {
		view.Revocation = revocation
	}
	return &view, nil
}

func (r *Repository) matchIndependentGrant(ctx context.Context, wanted *sourceGrant) (*SourceGrantView, error) {
	prior, err := r.findSourceGrant(ctx, wanted.RequestID)
	if err != nil {
		return nil, err
	}
	if prior.TenantID != wanted.TenantID || prior.EngineID != wanted.EngineID {
		return nil, commonapi.ErrNotFound
	}
	if !sameIndependentGrant(prior, wanted) {
		return nil, ErrIndependentGrantConflict
	}
	return r.sourceGrantHistory(ctx, prior)
}

func (s *Service) CreateIndependentGrant(ctx context.Context, input CreateIndependentGrantInput) (*SourceGrantView, error) {
	return s.createIndependentGrant(ctx, input, nil, nil)
}

// independentGrantPostIssue runs inside the same transaction as the grant
// insert. It is used by first-party workflows that need to seal an external
// intent together with the immutable Grant. The callback must not perform
// source I/O or start another transaction.
type independentGrantPostIssue func(context.Context, *Repository, *sourceGrant) error

func (s *Service) createIndependentGrant(ctx context.Context, input CreateIndependentGrantInput, extraPermissions []string, postIssue independentGrantPostIssue) (*SourceGrantView, error) {
	row, err := prepareIndependentGrant(input)
	if err != nil {
		return nil, err
	}
	var result *SourceGrantView
	permissions := []string{authorization.PermissionSystemEngineAccessGrantCreate}
	permissions = append(permissions, extraPermissions...)
	write := isTableWrite(input.Action, input.CatalogPath)
	if write {
		permissions = append(permissions, authorization.PermissionSystemEngineAccessGrantApprove)
	}
	// Authenticate before source IO or history lookup. Historical replay needs
	// current operator qualification, not a running source or current recipient.
	err = s.withEngineManagementRecipientScope(ctx, input.Actor, input.EngineID, permissions, false, nil,
		func(tx *Repository, check func() error, _ *lockedFulfillmentRecipient) error {
			if write {
				engine, err := tx.engine(ctx, row.TenantID, row.EngineID, false)
				if err != nil {
					return err
				}
				if !validWritePath(engine.EngineType, input.CatalogPath) {
					return commonapi.ErrBadRequest
				}
			} else if err := tx.checkSourceAccessAction(ctx, row.TenantID, row.EngineID, row.Action); err != nil {
				return err
			}
			prior, err := tx.matchIndependentGrant(ctx, row)
			if qualificationErr := check(); qualificationErr != nil {
				return qualificationErr
			}
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			result = prior
			if result != nil && postIssue != nil {
				if err := postIssue(ctx, tx, row); err != nil {
					return err
				}
			}
			return nil
		})
	if err != nil || result != nil {
		return result, err
	}
	verified := *row
	engineVersion, err := s.verifyNewIndependentGrantTarget(ctx, input, &verified)
	if err != nil {
		return nil, err
	}
	recipient := &fulfillmentRequest{TenantID: row.TenantID, RecipientType: row.RecipientType, RecipientID: row.RecipientID}
	err = s.withEngineManagementRecipientScope(ctx, input.Actor, input.EngineID, permissions, true, recipient,
		func(tx *Repository, check func() error, subject *lockedFulfillmentRecipient) error {
			if err := tx.lockAccessRequest(ctx, row.RequestID); err != nil {
				return err
			}
			if err := check(); err != nil {
				return err
			}
			prior, err := tx.matchIndependentGrant(ctx, row)
			if err == nil {
				result = prior
				if postIssue != nil {
					if err := postIssue(ctx, tx, &verified); err != nil {
						return err
					}
				}
				return check()
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if err := tx.lockFulfillmentTarget(ctx, row.TenantID, row.CatalogPath); err != nil {
				return err
			}
			checkNew := func() error {
				if err := check(); err != nil {
					return err
				}
				engine, err := tx.engine(ctx, row.TenantID, row.EngineID, false)
				if err != nil {
					return err
				}
				if row.VersionScope == "history" && (engine.EngineType != "git" || tx.db.Dialector.Name() != "postgres") {
					return commonapi.ErrBadRequest
				}
				if (engine.EngineType == "iceberg_rest" || engine.EngineType == "redis") && row.NodeRecursive != nil && len(input.CatalogPath.Segments) == 1 && !*row.NodeRecursive {
					return commonapi.ErrBadRequest
				}
				if row.NodeRecursive == nil && (engine.EngineType == "iceberg_rest") != authorizationfacts.IsIcebergTarget(input.CatalogPath) {
					return commonapi.ErrBadRequest
				}
				if write {
					if !validWritePath(engine.EngineType, input.CatalogPath) {
						return commonapi.ErrBadRequest
					}
				} else if !sourceAccessActionSupported(row.Action, engine.EngineType) || (row.NodeRecursive != nil && !authorizationfacts.NodeIdentityMatchesEngine(engine.EngineType, input.CatalogPath)) {
					return commonapi.ErrBadRequest
				}
				if engine.Version != engineVersion {
					return ErrIndependentGrantEngineChanged
				}
				now, err := tx.wallClock(ctx)
				if err != nil {
					return err
				}
				if err := subject.check(now); err != nil {
					return err
				}
				if !shared.SharingExpiryFuture(row.ExpiryMode, row.ExpiresAt, now) {
					return ErrIndependentGrantExpiry
				}
				return nil
			}
			if err := checkNew(); err != nil {
				return err
			}
			if err := tx.insertSourceGrant(ctx, &verified); err != nil {
				return err
			}
			if postIssue != nil {
				if err := postIssue(ctx, tx, &verified); err != nil {
					return err
				}
			}
			audit := input.Audit
			principalType, contextType := iam.PrincipalTypeUser, iam.ContextTypeTenant
			audit.PrincipalID, audit.PrincipalType = &input.Actor.PrincipalID, &principalType
			audit.TenantID, audit.ContextType = &input.Actor.TenantID, &contextType
			if err := iam.NewAuditWriter(tx.identity()).Write(ctx, iam.AuditEvent{Metadata: audit,
				EventName: "system.engine_access_grant.issued", Result: iam.AuditResultSucceeded, RiskLevel: iam.AuditRiskHigh,
				ModuleName: "system", EntityType: "engine_access_grant", EntityID: row.RequestID.String(),
				Details: map[string]any{"request_id": row.RequestID, "engine_id": row.EngineID, "approval_mode": row.ApprovalMode,
					"catalog_path": input.CatalogPath, "node_recursive": row.NodeRecursive, "recipient_type": row.RecipientType, "recipient_id": row.RecipientID,
					"action": row.Action, "version_scope": row.VersionScope, "confirm_drop_grant": input.ConfirmDropGrant, "expiry_mode": row.ExpiryMode, "expires_at": row.ExpiresAt, "reason": *row.Reason},
			}); err != nil {
				return err
			}
			if err := checkNew(); err != nil {
				return err
			}
			result, err = tx.sourceGrantHistory(ctx, &verified)
			return err
		})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (r *Repository) listSourceGrants(ctx context.Context, tenantID, engineID int64, page, size int, filter SourceGrantFilter) ([]SourceGrantView, int64, error) {
	query := r.db.WithContext(ctx).Model(&sourceGrant{}).Where("tenant_id = ? AND engine_id = ?", tenantID, engineID)
	predicate, args := filter.predicate(r.db.Dialector.Name())
	query = query.Where(predicate, args...)
	if filter.State != "" {
		now, err := r.wallClock(ctx)
		if err != nil {
			return nil, 0, err
		}
		revoked := `EXISTS (SELECT 1 FROM system.engine_access_grant_revocations rev WHERE rev.request_id = system.engine_access_grants.request_id)`
		switch filter.State {
		case "revoked":
			query = query.Where(revoked)
		case "expired":
			query = query.Where("NOT "+revoked).Where("expires_at <= ?", now)
		case "active":
			query = query.Where("NOT "+revoked).Where("granted_at <= ? AND (expires_at IS NULL OR expires_at > ?)", now, now)
		}
	}
	// A single statement keeps the total, page and withdrawal in one snapshot,
	// including under READ COMMITTED. The total row survives an empty page.
	filtered := query.Session(&gorm.Session{})
	count := filtered.Select("COUNT(*) AS total")
	orderedPage := filtered.Select("request_id, granted_at").
		Order("granted_at DESC, request_id DESC").Offset((page - 1) * size).Limit(size)
	var rows []struct {
		Grant         sourceGrant     `gorm:"embedded"`
		Revocation    GrantRevocation `gorm:"embedded;embeddedPrefix:revocation_"`
		Total         int64
		HasGrant      bool
		HasRevocation bool
	}
	if err := r.db.WithContext(ctx).Raw(`
SELECT g.*, history_total.total, g.request_id IS NOT NULL AS has_grant,
	rev.request_id IS NOT NULL AS has_revocation,
	rev.request_id AS revocation_request_id,
	rev.revoked_by_principal_id AS revocation_revoked_by_principal_id,
	rev.revoked_by_membership_id AS revocation_revoked_by_membership_id,
	rev.revoked_at AS revocation_revoked_at,
	rev.reason AS revocation_reason,
	rev.revoked_request_ids AS revocation_revoked_request_ids
FROM (?) AS history_total
LEFT JOIN (?) AS history_page ON TRUE
LEFT JOIN system.engine_access_grants g ON g.request_id = history_page.request_id
LEFT JOIN system.engine_access_grant_revocations rev ON rev.request_id = history_page.request_id
ORDER BY history_page.granted_at DESC, history_page.request_id DESC
`, count, orderedPage).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	views := make([]SourceGrantView, 0, len(rows))
	var total int64
	for i := range rows {
		row := &rows[i]
		total = row.Total
		if row.HasGrant {
			view := sourceGrantView(&row.Grant)
			if row.HasRevocation {
				view.Revocation = &row.Revocation
			}
			views = append(views, view)
		}
	}
	return views, total, nil
}

func (s *Service) ListSourceGrants(ctx context.Context, actor Actor, engineID int64, page, size int, filter SourceGrantFilter) ([]SourceGrantView, int64, error) {
	if filter.EffectiveWrite || page <= 0 || size <= 0 || size > 100 || page > int(^uint(0)>>1)/size {
		return nil, 0, commonapi.ErrBadRequest
	}
	if err := filter.ValidateForEngine(engineID); err != nil {
		return nil, 0, err
	}
	var rows []SourceGrantView
	var total int64
	err := s.withEngineManagementScope(ctx, actor, engineID, authorization.PermissionSystemEngineAccessGrantRead, false,
		func(tx *Repository, check func() error) error {
			var err error
			rows, total, err = tx.listSourceGrants(ctx, actor.TenantID, engineID, page, size, filter)
			if err != nil {
				return err
			}
			return check()
		})
	if err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}
