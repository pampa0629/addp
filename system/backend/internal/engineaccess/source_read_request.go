package engineaccess

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/system/internal/iam"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm/clause"
)

const (
	SourceReadRequestActionRead         = "read"
	SourceReadRequestExpiryUntilRevoked = "until_revoked"
)

var (
	ErrSourceReadRequestNotPending     = errors.Join(commonapi.ErrConflict, errors.New("source read request is not pending"))
	ErrSourceReadRequestAlreadyGranted = errors.Join(commonapi.ErrConflict, errors.New("source read access is already granted"))
)

// SourceReadRequest is a user intent record. It is never an access Grant or a
// source credential. Approval must later be completed by the System grant
// workflow, which can atomically create the existing engine_access_grants row.
type SourceReadRequest struct {
	RequestID                     uuid.UUID       `gorm:"column:request_id;type:uuid;primaryKey" json:"request_id"`
	TenantID                      int64           `gorm:"column:tenant_id" json:"tenant_id"`
	EngineID                      int64           `gorm:"column:engine_id" json:"engine_id"`
	ItemID                        int64           `gorm:"column:item_id" json:"item_id"`
	CatalogPath                   json.RawMessage `gorm:"column:catalog_path;type:jsonb" json:"catalog_path"`
	SourceLocator                 string          `gorm:"column:source_locator" json:"source_locator"`
	ItemFingerprint               string          `gorm:"column:item_fingerprint" json:"item_fingerprint"`
	BoundaryHash                  string          `gorm:"column:boundary_hash" json:"boundary_hash"`
	LibraryID                     *int64          `gorm:"column:library_id" json:"library_id,omitempty"`
	Purpose                       string          `gorm:"column:purpose" json:"purpose"`
	Reason                        string          `gorm:"column:reason" json:"reason"`
	RequestedAction               string          `gorm:"column:requested_action" json:"requested_action"`
	ExpiryMode                    string          `gorm:"column:expiry_mode" json:"expiry_mode"`
	Status                        string          `gorm:"column:status" json:"status"`
	RequesterPrincipalID          int64           `gorm:"column:requester_principal_id" json:"requester_principal_id"`
	RequesterMembershipID         int64           `gorm:"column:requester_membership_id" json:"requester_membership_id"`
	RequesterAuthorizationVersion int64           `gorm:"column:requester_authorization_version" json:"requester_authorization_version"`
	RequestedAt                   time.Time       `gorm:"column:requested_at" json:"requested_at"`
	UpdatedAt                     time.Time       `gorm:"column:updated_at" json:"updated_at"`
	DecidedAt                     *time.Time      `gorm:"column:decided_at" json:"decided_at,omitempty"`
	CancelledAt                   *time.Time      `gorm:"column:cancelled_at" json:"cancelled_at,omitempty"`
}

func (SourceReadRequest) TableName() string { return "system.source_read_requests" }

type SourceReadRequestInput struct {
	Actor         Actor
	RequestID     uuid.UUID
	EngineID      int64
	ItemID        int64
	CatalogPath   plugin.EngineCatalogPath
	SourceLocator string
	LibraryID     *int64
	Purpose       string
	Reason        string
	Audit         iam.AuditMetadata
}

type SourceReadRequestResult struct {
	Request *SourceReadRequest
	Created bool
}

func validSourceReadRequestText(value string, max int) bool {
	value = strings.TrimSpace(value)
	return value != "" && len([]rune(value)) <= max && !strings.ContainsRune(value, 0)
}

func (s *Service) CreateSourceReadRequest(ctx context.Context, input SourceReadRequestInput) (*SourceReadRequestResult, error) {
	if !validActor(input.Actor) || input.RequestID == uuid.Nil || input.EngineID <= 0 || input.ItemID <= 0 ||
		!validSourceReadRequestText(input.SourceLocator, 8192) || !validSourceReadRequestText(input.Purpose, 512) ||
		!validSourceReadRequestText(input.Reason, 2000) || !validSourceReadRequestPath(input.CatalogPath, input.EngineID) {
		return nil, commonapi.ErrBadRequest
	}
	if s == nil || s.repository == nil || s.authorizationFacts == nil {
		return nil, ErrAuthorizationFactsUnavailable
	}
	candidate, err := authorizationfacts.PrimaryCandidateFingerprint(input.CatalogPath)
	if err != nil {
		return nil, commonapi.ErrBadRequest
	}
	facts, err := s.readAuthorizationFact(ctx, uint(input.Actor.TenantID), candidate)
	if err != nil {
		return nil, err
	}
	if facts == nil || facts.BasisState != authorizationfacts.AuthorizationBasisComplete || facts.EngineID != uint(input.EngineID) || facts.ItemFingerprint != candidate || facts.BoundaryHash == nil || facts.Validate() != nil {
		return nil, ErrAuthorizationBoundaryChanged
	}
	binding, err := facts.ProvePrimaryTarget(input.CatalogPath)
	if err != nil || binding.ItemFingerprint != candidate || binding.BoundaryHash != *facts.BoundaryHash {
		return nil, ErrAuthorizationBoundaryChanged
	}
	rawPath, err := json.Marshal(input.CatalogPath)
	if err != nil {
		return nil, commonapi.ErrBadRequest
	}
	now, err := s.repository.wallClock(ctx)
	if err != nil {
		return nil, err
	}
	request := &SourceReadRequest{
		RequestID:                     input.RequestID,
		TenantID:                      input.Actor.TenantID,
		EngineID:                      input.EngineID,
		ItemID:                        input.ItemID,
		CatalogPath:                   rawPath,
		SourceLocator:                 strings.TrimSpace(input.SourceLocator),
		ItemFingerprint:               candidate,
		BoundaryHash:                  *facts.BoundaryHash,
		LibraryID:                     input.LibraryID,
		Purpose:                       strings.TrimSpace(input.Purpose),
		Reason:                        strings.TrimSpace(input.Reason),
		RequestedAction:               SourceReadRequestActionRead,
		ExpiryMode:                    SourceReadRequestExpiryUntilRevoked,
		Status:                        "pending",
		RequesterPrincipalID:          input.Actor.PrincipalID,
		RequesterMembershipID:         input.Actor.MembershipID,
		RequesterAuthorizationVersion: input.Actor.AuthorizationVersion,
		RequestedAt:                   now,
		UpdatedAt:                     now,
	}
	var result SourceReadRequestResult
	err = s.repository.transaction(ctx, func(tx *Repository) error {
		// A current direct Grant means there is nothing to request. Organization
		// grants remain a live decision at the actual read boundary.
		var granted int64
		if err := tx.db.WithContext(ctx).Raw(`
            SELECT count(*) FROM system.engine_access_grants g
            LEFT JOIN system.engine_access_grant_revocations r ON r.request_id=g.request_id
            WHERE g.tenant_id=? AND g.engine_id=? AND g.item_fingerprint=?
              AND g.recipient_type='user' AND g.recipient_id=? AND g.action='read'
              AND r.request_id IS NULL
              AND (g.expiry_mode='until_revoked' OR (g.expires_at IS NOT NULL AND g.expires_at>?))`,
			input.Actor.TenantID, input.EngineID, candidate, input.Actor.PrincipalID, now).Scan(&granted).Error; err != nil {
			return err
		}
		if granted > 0 {
			return ErrSourceReadRequestAlreadyGranted
		}
		err := tx.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(request).Error
		if err != nil {
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) {
				return err
			}
		}
		current := &SourceReadRequest{}
		if err := tx.db.WithContext(ctx).Where(`tenant_id=? AND requester_principal_id=? AND requester_membership_id=? AND item_fingerprint=? AND requested_action=? AND status='pending'`, input.Actor.TenantID, input.Actor.PrincipalID, input.Actor.MembershipID, candidate, SourceReadRequestActionRead).Take(current).Error; err != nil {
			return err
		}
		result.Request = current
		result.Created = current.RequestID == request.RequestID
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Keep the audit fact separate from the request body. The source locator,
	// reason and purpose are intentionally not persisted in audit details.
	if result.Created {
		principalType, contextType := iam.PrincipalTypeUser, iam.ContextTypeTenant
		input.Audit.PrincipalID, input.Audit.PrincipalType, input.Audit.ContextType, input.Audit.TenantID = &input.Actor.PrincipalID, &principalType, &contextType, &input.Actor.TenantID
		if err := iam.NewAuditWriter(s.repository.identity()).Write(ctx, iam.AuditEvent{Metadata: input.Audit, EventName: "system.source_read_request.created", Result: iam.AuditResultSucceeded, RiskLevel: iam.AuditRiskMedium, ModuleName: "system", EntityType: "source_read_request", EntityID: result.Request.RequestID.String(), Details: map[string]any{"engine_id": input.EngineID, "item_fingerprint": candidate, "library_id": input.LibraryID}}); err != nil {
			return nil, err
		}
	}
	return &result, nil
}

func validSourceReadRequestPath(path plugin.EngineCatalogPath, engineID int64) bool {
	if path.EngineID == 0 || int64(path.EngineID) != engineID || len(path.Segments) == 0 {
		return false
	}
	_, fileErr := plugin.RequireFileLeafPath(path)
	_, objectErr := plugin.RequireObjectLeafPath(path)
	return fileErr == nil || objectErr == nil
}

func (s *Service) GetSourceReadRequest(ctx context.Context, actor Actor, id uuid.UUID) (*SourceReadRequest, error) {
	if !validActor(actor) || id == uuid.Nil {
		return nil, commonapi.ErrBadRequest
	}
	var row SourceReadRequest
	if err := s.repository.db.WithContext(ctx).Where("tenant_id=? AND request_id=? AND requester_principal_id=? AND requester_membership_id=?", actor.TenantID, id, actor.PrincipalID, actor.MembershipID).Take(&row).Error; err != nil {
		return nil, mapError(err)
	}
	return &row, nil
}

func (s *Service) CancelSourceReadRequest(ctx context.Context, actor Actor, id uuid.UUID, audit iam.AuditMetadata) (*SourceReadRequest, error) {
	if !validActor(actor) || id == uuid.Nil {
		return nil, commonapi.ErrBadRequest
	}
	var row SourceReadRequest
	err := s.repository.transaction(ctx, func(tx *Repository) error {
		if err := tx.db.WithContext(ctx).Where("tenant_id=? AND request_id=? AND requester_principal_id=? AND requester_membership_id=?", actor.TenantID, id, actor.PrincipalID, actor.MembershipID).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&row).Error; err != nil {
			return mapError(err)
		}
		if row.Status != "pending" {
			return ErrSourceReadRequestNotPending
		}
		now, err := tx.wallClock(ctx)
		if err != nil {
			return err
		}
		if err := tx.db.WithContext(ctx).Model(&SourceReadRequest{}).Where("request_id=?", id).Updates(map[string]any{"status": "cancelled", "cancelled_at": now, "updated_at": now}).Error; err != nil {
			return err
		}
		row.Status, row.CancelledAt, row.UpdatedAt = "cancelled", &now, now
		return nil
	})
	if err != nil {
		return nil, err
	}
	principalType, contextType := iam.PrincipalTypeUser, iam.ContextTypeTenant
	audit.PrincipalID, audit.PrincipalType, audit.ContextType, audit.TenantID = &actor.PrincipalID, &principalType, &contextType, &actor.TenantID
	if err := iam.NewAuditWriter(s.repository.identity()).Write(ctx, iam.AuditEvent{Metadata: audit, EventName: "system.source_read_request.cancelled", Result: iam.AuditResultSucceeded, RiskLevel: iam.AuditRiskMedium, ModuleName: "system", EntityType: "source_read_request", EntityID: id.String(), Details: map[string]any{}}); err != nil {
		return nil, err
	}
	return &row, nil
}
