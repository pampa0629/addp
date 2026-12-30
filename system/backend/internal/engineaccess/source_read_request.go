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
	"github.com/addp/system/internal/authorization"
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
	ErrSourceReadRequestNotPending       = errors.Join(commonapi.ErrConflict, errors.New("source read request is not pending"))
	ErrSourceReadRequestAlreadyGranted   = errors.Join(commonapi.ErrConflict, errors.New("source read access is already granted"))
	ErrSourceReadRequestDecisionConflict = errors.Join(commonapi.ErrConflict, errors.New("source read request decision conflict"))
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

// SourceReadRequestDecisionInput is used only by the System authorization
// operator. Approval atomically issues the existing source Grant and seals the
// request status. Rejection only seals the request and never changes access.
type SourceReadRequestDecisionInput struct {
	Actor     Actor
	RequestID uuid.UUID
	Reason    string
	Audit     iam.AuditMetadata
}

type SourceReadRequestDecisionResult struct {
	Request *SourceReadRequest
	Grant   *SourceGrantView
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

// ListSourceReadRequests returns request summaries for a tenant authorization
// operator. It deliberately does not read the source or resolve requester
// names. The caller can use the stable membership and principal identifiers
// with the existing tenant-member APIs when a display name is needed.
func (s *Service) ListSourceReadRequests(ctx context.Context, actor Actor, engineID *int64, status string, page, size int) ([]SourceReadRequest, int64, error) {
	if !validActor(actor) || page < 1 || size < 1 || size > 100 || (engineID != nil && *engineID <= 0) {
		return nil, 0, commonapi.ErrBadRequest
	}
	if status != "" && status != "pending" && status != "approved" && status != "rejected" && status != "expired" && status != "cancelled" {
		return nil, 0, commonapi.ErrBadRequest
	}
	if s == nil || s.repository == nil {
		return nil, 0, ErrAuthorizationFactsUnavailable
	}
	query := s.repository.db.WithContext(ctx).Where("tenant_id=?", actor.TenantID)
	if engineID != nil {
		query = query.Where("engine_id=?", *engineID)
	}
	if status != "" {
		query = query.Where("status=?", status)
	}
	var total int64
	if err := query.Model(&SourceReadRequest{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := make([]SourceReadRequest, 0)
	if err := query.Order("requested_at DESC, request_id DESC").Offset((page - 1) * size).Limit(size).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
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

func (s *Service) sourceReadRequestForDecision(ctx context.Context, actor Actor, id uuid.UUID) (*SourceReadRequest, error) {
	if !validActor(actor) || id == uuid.Nil {
		return nil, commonapi.ErrBadRequest
	}
	if s == nil || s.repository == nil {
		return nil, ErrAuthorizationFactsUnavailable
	}
	var row SourceReadRequest
	if err := s.repository.db.WithContext(ctx).Where("tenant_id=? AND request_id=?", actor.TenantID, id).Take(&row).Error; err != nil {
		return nil, mapError(err)
	}
	return &row, nil
}

func decodeSourceReadRequestPath(row *SourceReadRequest) (plugin.EngineCatalogPath, error) {
	if row == nil || len(row.CatalogPath) == 0 {
		return plugin.EngineCatalogPath{}, commonapi.ErrBadRequest
	}
	var path plugin.EngineCatalogPath
	if err := json.Unmarshal(row.CatalogPath, &path); err != nil || !validSourceReadRequestPath(path, row.EngineID) {
		return plugin.EngineCatalogPath{}, ErrAuthorizationBoundaryChanged
	}
	return path, nil
}

// ApproveSourceReadRequest reuses the canonical independent Grant issuance
// path. The post-issue callback runs in that same transaction, so a successful
// approval can never leave a Grant with a pending request or vice versa.
func (s *Service) ApproveSourceReadRequest(ctx context.Context, input SourceReadRequestDecisionInput) (*SourceReadRequestDecisionResult, error) {
	if !validActor(input.Actor) || input.RequestID == uuid.Nil || !validReason(input.Reason) {
		return nil, commonapi.ErrBadRequest
	}
	row, err := s.sourceReadRequestForDecision(ctx, input.Actor, input.RequestID)
	if err != nil {
		return nil, err
	}
	if row.Status != "pending" {
		return nil, ErrSourceReadRequestDecisionConflict
	}
	path, err := decodeSourceReadRequestPath(row)
	if err != nil {
		return nil, err
	}
	grantInput := CreateIndependentGrantInput{
		Actor: input.Actor, EngineID: row.EngineID, RequestID: row.RequestID, CatalogPath: path,
		ItemFingerprint: row.ItemFingerprint, ExpectedBoundaryHash: row.BoundaryHash,
		RecipientType: "user", RecipientID: row.RequesterPrincipalID, Action: row.RequestedAction,
		ExpiryMode: row.ExpiryMode, Reason: strings.TrimSpace(input.Reason), Audit: input.Audit,
	}
	result := &SourceReadRequestDecisionResult{}
	grant, err := s.createIndependentGrant(ctx, grantInput, []string{authorization.PermissionSystemEngineAccessGrantApprove}, func(callbackCtx context.Context, tx *Repository, _ *sourceGrant) error {
		var locked SourceReadRequest
		if err := tx.db.WithContext(callbackCtx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id=? AND request_id=?", input.Actor.TenantID, input.RequestID).Take(&locked).Error; err != nil {
			return mapError(err)
		}
		if locked.Status != "pending" || locked.EngineID != row.EngineID || locked.ItemFingerprint != row.ItemFingerprint || locked.BoundaryHash != row.BoundaryHash {
			return ErrSourceReadRequestDecisionConflict
		}
		now, err := tx.wallClock(callbackCtx)
		if err != nil {
			return err
		}
		if err := tx.db.WithContext(callbackCtx).Model(&SourceReadRequest{}).Where("request_id=?", input.RequestID).Updates(map[string]any{"status": "approved", "decided_at": now, "updated_at": now}).Error; err != nil {
			return err
		}
		locked.Status, locked.DecidedAt, locked.UpdatedAt = "approved", &now, now
		result.Request = &locked
		principalType, contextType := iam.PrincipalTypeUser, iam.ContextTypeTenant
		metadata := input.Audit
		metadata.PrincipalID, metadata.PrincipalType, metadata.ContextType, metadata.TenantID = &input.Actor.PrincipalID, &principalType, &contextType, &input.Actor.TenantID
		return iam.NewAuditWriter(tx.identity()).Write(callbackCtx, iam.AuditEvent{Metadata: metadata, EventName: "system.source_read_request.approved", Result: iam.AuditResultSucceeded, RiskLevel: iam.AuditRiskHigh, ModuleName: "system", EntityType: "source_read_request", EntityID: input.RequestID.String(), Details: map[string]any{"engine_id": row.EngineID, "item_fingerprint": row.ItemFingerprint, "reason": strings.TrimSpace(input.Reason)}})
	})
	if err != nil {
		return nil, err
	}
	result.Grant = grant
	return result, nil
}

// RejectSourceReadRequest seals a pending request without touching any Grant.
func (s *Service) RejectSourceReadRequest(ctx context.Context, input SourceReadRequestDecisionInput) (*SourceReadRequestDecisionResult, error) {
	if !validActor(input.Actor) || input.RequestID == uuid.Nil || !validReason(input.Reason) {
		return nil, commonapi.ErrBadRequest
	}
	row, err := s.sourceReadRequestForDecision(ctx, input.Actor, input.RequestID)
	if err != nil {
		return nil, err
	}
	result := &SourceReadRequestDecisionResult{}
	err = s.withEngineManagementScope(ctx, input.Actor, row.EngineID, authorization.PermissionSystemEngineAccessGrantApprove, false, func(tx *Repository, check func() error) error {
		var locked SourceReadRequest
		if err := tx.db.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id=? AND request_id=?", input.Actor.TenantID, input.RequestID).Take(&locked).Error; err != nil {
			return mapError(err)
		}
		if locked.Status != "pending" {
			return ErrSourceReadRequestDecisionConflict
		}
		if err := check(); err != nil {
			return err
		}
		now, err := tx.wallClock(ctx)
		if err != nil {
			return err
		}
		if err := tx.db.WithContext(ctx).Model(&SourceReadRequest{}).Where("request_id=?", input.RequestID).Updates(map[string]any{"status": "rejected", "decided_at": now, "updated_at": now}).Error; err != nil {
			return err
		}
		locked.Status, locked.DecidedAt, locked.UpdatedAt = "rejected", &now, now
		result.Request = &locked
		principalType, contextType := iam.PrincipalTypeUser, iam.ContextTypeTenant
		metadata := input.Audit
		metadata.PrincipalID, metadata.PrincipalType, metadata.ContextType, metadata.TenantID = &input.Actor.PrincipalID, &principalType, &contextType, &input.Actor.TenantID
		return iam.NewAuditWriter(tx.identity()).Write(ctx, iam.AuditEvent{Metadata: metadata, EventName: "system.source_read_request.rejected", Result: iam.AuditResultSucceeded, RiskLevel: iam.AuditRiskMedium, ModuleName: "system", EntityType: "source_read_request", EntityID: input.RequestID.String(), Details: map[string]any{"engine_id": row.EngineID, "item_fingerprint": row.ItemFingerprint, "reason": strings.TrimSpace(input.Reason)}})
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
