package iam

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strconv"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	systemauth "github.com/addp/system/internal/authorization"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DevelopFileCreateApproverPreparer locks the target engine and current
// management scope in the approval transaction. The returned check uses the
// final database wall clock, including time spent waiting for locks.
type DevelopFileCreateApproverPreparer func(context.Context, *gorm.DB, int64, int64, execution.DevelopBoundFileTarget) (func(time.Time) (*time.Time, error), error)

func (s *DevelopFileAuthorizationService) SetCreateApproverPreparer(prepare DevelopFileCreateApproverPreparer) {
	s.prepareCreateApprover = prepare
}

func (s *DevelopFileAuthorizationService) SetCreateApprovalNotifier(notify func(context.Context, int64, uuid.UUID) error) {
	s.notifyCreateApproval = notify
}

type ApproveDevelopFileCreateInput struct {
	TargetIndex     int
	UserAccessToken string
	AuthorizationID int64
	ScopeDigest     string
	ExpiresAt       time.Time
	Audit           AuditMetadata
}

type DevelopFileCreateApprovalReceipt struct {
	ApprovalID string    `json:"approval_id"`
	ApprovedAt time.Time `json:"approved_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type ReadDevelopFileCreateApprovalContextInput struct {
	TargetIndex     int
	UserAccessToken string
	ExecutionID     uuid.UUID
}

// Descriptive original binding only; the approval command checks current
// eligibility again and this view never activates or extends an execution.
type DevelopFileCreateApprovalContext struct {
	TargetIndex            int                               `json:"target_index"`
	AuthorizationID        string                            `json:"authorization_id"`
	ExecutionID            string                            `json:"execution_id"`
	TenantID               string                            `json:"tenant_id"`
	ActorPrincipalID       string                            `json:"actor_principal_id"`
	ExpectedAttempt        int                               `json:"expected_attempt"`
	ScopeDigest            string                            `json:"scope_digest"`
	Target                 execution.DevelopBoundFileTarget  `json:"target"`
	AuthorizationExpiresAt time.Time                         `json:"authorization_expires_at"`
	ObservedAt             time.Time                         `json:"observed_at"`
	State                  string                            `json:"state"`
	Approval               *DevelopFileCreateApprovalReceipt `json:"approval,omitempty"`
}

func (s *DevelopFileAuthorizationService) ReadCreateApprovalContext(ctx context.Context, input ReadDevelopFileCreateApprovalContextInput) (*DevelopFileCreateApprovalContext, error) {
	if input.TargetIndex < 0 || input.ExecutionID == uuid.Nil {
		return nil, commonapi.ErrBadRequest
	}
	if s == nil || s.repository == nil || s.owner == nil || s.prepareCreateApprover == nil {
		return nil, ErrDevelopFileDependencyUnavailable
	}
	const permission = systemauth.PermissionSystemDevelopFileCreateApprovalCreate
	approver, _, err := s.repository.developFileUser(ctx, input.UserAccessToken, false, permission)
	if err != nil {
		return nil, err
	}
	sealed, err := s.repository.FindExecutionAuthorization(ctx, "develop", input.ExecutionID)
	if errors.Is(err, commonapi.ErrNotFound) {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	if err != nil {
		return nil, err
	}
	if sealed.TenantID != approver.TenantID || sealed.ActorPrincipalID == approver.ActorPrincipalID || sealed.DevelopFileScope == nil || input.TargetIndex >= len(sealed.DevelopFileScope.Targets) || execution.DevelopFileTargetFormat(sealed.DevelopFileScope.Targets[input.TargetIndex].Target) == "" {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	digest, err := sealed.DevelopFileScope.Digest()
	if err != nil {
		return nil, ErrExecutionAuthorizationConflict
	}
	binding := CheckDevelopFileInput{AuthorizationID: sealed.ID, ExecutionID: sealed.ExecutionID, TenantID: approver.TenantID, ExpectedAttempt: sealed.DevelopFileScope.ExpectedAttempt, ScopeDigest: digest}
	if err := matchDevelopFileAuthorization(sealed, binding); err != nil {
		return nil, err
	}
	facts, err := s.readOwner(ctx, sealed, sealed.ExecutionID)
	if err != nil {
		return nil, err
	}
	if facts.AuthorizationID != strconv.FormatInt(sealed.ID, 10) || facts.ScopeDigest != digest || (facts.AdmissionState != "pending" && facts.AdmissionState != "ready") || !reflect.DeepEqual(facts.BoundScope, sealed.DevelopFileScope) {
		return nil, ErrExecutionAuthorizationConflict
	}
	var result *DevelopFileCreateApprovalContext
	err = s.repository.Transaction(ctx, func(tx *Repository) error {
		current, _, err := tx.developFileUser(ctx, input.UserAccessToken, true, permission)
		if err != nil {
			return err
		}
		if !sameDevelopActor(approver, current) {
			return ErrExecutionAuthorizationPermissionDenied
		}
		var row ExecutionAuthorization
		if err := tx.db.WithContext(ctx).Clauses(clause.Locking{Strength: "SHARE"}).First(&row, sealed.ID).Error; err != nil {
			return err
		}
		if err := matchDevelopFileAuthorization(&row, binding); err != nil {
			return err
		}
		if !reflect.DeepEqual(row.DevelopFileScope, sealed.DevelopFileScope) {
			return ErrExecutionAuthorizationConflict
		}
		if _, err := tx.developFileExecution(ctx, &row, facts, binding.ExpectedAttempt, uuid.Nil, true); err != nil {
			return err
		}
		checkScope, err := s.prepareCreateApprover(ctx, tx.db, approver.TenantID, approver.TenantMembershipID, row.DevelopFileScope.Targets[input.TargetIndex])
		if err != nil {
			return err
		}
		if checkScope == nil {
			return ErrDevelopFileDependencyUnavailable
		}
		approval, err := tx.findDevelopFileCreateApproval(ctx, row.ID, input.TargetIndex)
		if err != nil {
			return err
		}
		final, credential, err := tx.developFileUser(ctx, input.UserAccessToken, true, permission)
		if err != nil {
			return err
		}
		now, err := tx.internalTaskDatabaseTime(ctx)
		if err != nil {
			return err
		}
		if !sameDevelopActor(approver, final) || !credential.Token.ExpiresAt.After(now) || !row.ExpiresAt.After(now) {
			return ErrExecutionAuthorizationPermissionDenied
		}
		if _, err := checkScope(now); err != nil {
			return err
		}
		result = &DevelopFileCreateApprovalContext{TargetIndex: input.TargetIndex, AuthorizationID: strconv.FormatInt(row.ID, 10), ExecutionID: row.ExecutionID.String(), TenantID: strconv.FormatInt(row.TenantID, 10), ActorPrincipalID: strconv.FormatInt(row.ActorPrincipalID, 10), ExpectedAttempt: binding.ExpectedAttempt, ScopeDigest: digest, Target: row.DevelopFileScope.Targets[input.TargetIndex], AuthorizationExpiresAt: row.ExpiresAt, ObservedAt: now, State: "awaiting_approval"}
		if approval != nil {
			result.State = "approved"
			if !approval.ExpiresAt.After(now) {
				result.State = "approval_expired"
			}
			result.Approval = &DevelopFileCreateApprovalReceipt{ApprovalID: approval.ID.String(), ApprovedAt: approval.ApprovedAt, ExpiresAt: approval.ExpiresAt}
		}
		return nil
	})
	return result, err
}

type developFileCreateApproval struct {
	CreateGrantRequestID         *uuid.UUID `gorm:"type:uuid"`
	ID                           uuid.UUID  `gorm:"type:uuid;primaryKey"`
	AuthorizationID              int64
	ScopeDigest                  string
	TargetIndex                  int
	ApproverPrincipalID          int64
	ApproverMembershipID         int64
	ApproverAuthorizationVersion int64
	ApprovedAt                   time.Time
	ExpiresAt                    time.Time
}

func (developFileCreateApproval) TableName() string { return "system.develop_file_create_approvals" }

func (r *Repository) developFileApprovals(ctx context.Context, row *ExecutionAuthorization) ([]developFileCreateApproval, error) {
	var approvals []developFileCreateApproval
	err := r.db.WithContext(ctx).Where("authorization_id = ?", row.ID).Order("target_index").Find(&approvals).Error
	if err != nil {
		return nil, err
	}
	for _, approval := range approvals {
		if approval.TargetIndex < 0 || approval.TargetIndex >= len(row.DevelopFileScope.Targets) {
			return nil, ErrExecutionAuthorizationConflict
		}
	}
	return approvals, nil
}

func (r *Repository) findDevelopFileCreateApproval(ctx context.Context, authorizationID int64, targetIndex int) (*developFileCreateApproval, error) {
	var approval developFileCreateApproval
	err := r.db.WithContext(ctx).Where("authorization_id = ? AND target_index = ?", authorizationID, targetIndex).Take(&approval).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &approval, nil
}

// The caller has already locked the original and approving Principals in
// ascending order. Check current scope under the same transaction as the EA.
func (s *DevelopFileAuthorizationService) prepareCurrentCreateApproval(ctx context.Context, tx *Repository, row *ExecutionAuthorization, approval *developFileCreateApproval, membership *TenantMembership) (func(time.Time) (time.Time, error), error) {
	if approval == nil || membership == nil || approval.TargetIndex < 0 || approval.TargetIndex >= len(row.DevelopFileScope.Targets) || approval.ID == uuid.Nil ||
		approval.AuthorizationID != row.ID || approval.ApproverPrincipalID == row.ActorPrincipalID {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	if s.prepareCreateApprover == nil {
		return nil, ErrDevelopFileDependencyUnavailable
	}
	checkScope, err := s.prepareCreateApprover(ctx, tx.db, row.TenantID, approval.ApproverMembershipID, row.DevelopFileScope.Targets[approval.TargetIndex])
	if err != nil {
		return nil, err
	}
	if checkScope == nil {
		return nil, ErrDevelopFileDependencyUnavailable
	}
	return func(now time.Time) (time.Time, error) {
		expires := approval.ExpiresAt
		if approval.ApprovedAt.After(now) || !approval.ExpiresAt.After(now) ||
			(membership.ExpiresAt != nil && !membership.ExpiresAt.After(now)) {
			return time.Time{}, ErrExecutionAuthorizationPermissionDenied
		}
		if membership.ExpiresAt != nil && membership.ExpiresAt.Before(expires) {
			expires = *membership.ExpiresAt
		}
		managementExpiry, err := checkScope(now)
		if err != nil {
			return time.Time{}, err
		}
		if managementExpiry != nil && managementExpiry.Before(expires) {
			expires = *managementExpiry
		}
		rows, err := tx.ListEffectiveRoleAssignmentPermissions(ctx, approval.ApproverPrincipalID, PrincipalTypeUser, ContextTypeTenant, &membership.TenantID, &membership.ID, now)
		if err != nil {
			return time.Time{}, err
		}
		var latest time.Time
		for _, permission := range rows {
			if permission.ScopeType == "tenant" && permission.PermissionKey == systemauth.PermissionSystemDevelopFileCreateApprovalCreate &&
				(permission.ValidUntil == nil || permission.ValidUntil.After(now)) {
				if permission.ValidUntil == nil {
					return expires, nil
				}
				if permission.ValidUntil.After(latest) {
					latest = *permission.ValidUntil
				}
			}
		}
		if latest.IsZero() {
			return time.Time{}, ErrExecutionAuthorizationPermissionDenied
		}
		if latest.Before(expires) {
			expires = latest
		}
		return expires, nil
	}, nil
}

func (s *DevelopFileAuthorizationService) ApproveCreate(ctx context.Context, input ApproveDevelopFileCreateInput) (*DevelopFileCreateApprovalReceipt, error) {
	if input.TargetIndex < 0 || input.AuthorizationID <= 0 || !validDevelopDigest(input.ScopeDigest) || input.ExpiresAt.IsZero() {
		return nil, commonapi.ErrBadRequest
	}
	if s == nil || s.repository == nil || s.owner == nil || s.prepareCreateApprover == nil {
		return nil, ErrDevelopFileDependencyUnavailable
	}
	const permission = systemauth.PermissionSystemDevelopFileCreateApprovalCreate
	approver, _, err := s.repository.developFileUser(ctx, input.UserAccessToken, false, permission)
	if err != nil {
		return nil, err
	}
	sealed, err := s.repository.GetExecutionAuthorization(ctx, input.AuthorizationID)
	if errors.Is(err, commonapi.ErrNotFound) {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	if err != nil {
		return nil, err
	}
	if sealed.TenantID != approver.TenantID || sealed.ActorPrincipalID == approver.ActorPrincipalID ||
		sealed.DevelopFileScope == nil || input.TargetIndex >= len(sealed.DevelopFileScope.Targets) ||
		execution.DevelopFileTargetFormat(sealed.DevelopFileScope.Targets[input.TargetIndex].Target) == "" {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	binding := CheckDevelopFileInput{AuthorizationID: sealed.ID, ExecutionID: sealed.ExecutionID, TenantID: approver.TenantID,
		ExpectedAttempt: sealed.DevelopFileScope.ExpectedAttempt, ScopeDigest: input.ScopeDigest}
	if err := matchDevelopFileAuthorization(sealed, binding); err != nil {
		return nil, err
	}
	facts, err := s.readOwner(ctx, sealed, sealed.ExecutionID)
	if err != nil {
		return nil, err
	}
	if facts.AuthorizationID != strconv.FormatInt(sealed.ID, 10) || facts.ScopeDigest != input.ScopeDigest ||
		facts.AdmissionState != "pending" || !reflect.DeepEqual(facts.BoundScope, sealed.DevelopFileScope) {
		return nil, ErrExecutionAuthorizationConflict
	}
	expires := input.ExpiresAt.UTC().Truncate(time.Microsecond)
	var receipt *DevelopFileCreateApprovalReceipt
	err = s.repository.Transaction(ctx, func(tx *Repository) error {
		current, _, err := tx.developFileUser(ctx, input.UserAccessToken, true, permission)
		if err != nil {
			return err
		}
		if !sameDevelopActor(approver, current) {
			return ErrExecutionAuthorizationPermissionDenied
		}
		_, membership, _, err := lockAndValidateExecutionSource(ctx, tx, current)
		if err != nil {
			return err
		}
		row, err := tx.LockExecutionAuthorization(ctx, sealed.ID)
		if err != nil {
			return err
		}
		if err := matchDevelopFileAuthorization(row, binding); err != nil {
			return err
		}
		if _, err := tx.developFileExecution(ctx, row, facts, binding.ExpectedAttempt, uuid.Nil, true); err != nil {
			return err
		}
		checkScope, err := s.prepareCreateApprover(ctx, tx.db, approver.TenantID, approver.TenantMembershipID, row.DevelopFileScope.Targets[input.TargetIndex])
		if err != nil {
			return err
		}
		if checkScope == nil {
			return ErrDevelopFileDependencyUnavailable
		}
		check := func(now time.Time) error {
			if !expires.After(now) || expires.After(row.ExpiresAt) {
				return commonapi.ErrBadRequest
			}
			if membership.ExpiresAt != nil && !membership.ExpiresAt.After(now) {
				return ErrExecutionAuthorizationPermissionDenied
			}
			_, err := checkScope(now)
			return err
		}
		now, err := tx.internalTaskDatabaseTime(ctx)
		if err != nil {
			return err
		}
		if err := check(now); err != nil {
			return err
		}
		id, err := uuid.NewRandom()
		if err != nil {
			return err
		}
		record := developFileCreateApproval{TargetIndex: input.TargetIndex, ID: id, AuthorizationID: row.ID, ScopeDigest: input.ScopeDigest,
			ApproverPrincipalID: approver.ActorPrincipalID, ApproverMembershipID: approver.TenantMembershipID,
			ApproverAuthorizationVersion: approver.IssuedAuthorizationVersion, ApprovedAt: now, ExpiresAt: expires}
		if err := insertDevelopFileDecision(tx.db.WithContext(ctx), &record); err != nil {
			return err
		}
		audit := input.Audit
		user, tenant := PrincipalTypeUser, ContextTypeTenant
		audit.PrincipalID, audit.PrincipalType, audit.ContextType, audit.TenantID = &record.ApproverPrincipalID, &user, &tenant, &row.TenantID
		if err := NewAuditWriter(tx).Write(ctx, AuditEvent{Metadata: audit, EventName: "iam.develop_file_create_approval.created", Result: AuditResultSucceeded,
			RiskLevel: AuditRiskHigh, ModuleName: "system", EntityType: "develop_file_create_approval", EntityID: id.String(),
			Details: map[string]any{"origin": "manual", "execution_id": row.ExecutionID.String(), "scope_digest": input.ScopeDigest, "target_index": input.TargetIndex}}); err != nil {
			return err
		}
		final, credential, err := tx.developFileUser(ctx, input.UserAccessToken, true, permission)
		if err != nil {
			return err
		}
		now, err = tx.internalTaskDatabaseTime(ctx)
		if err != nil {
			return err
		}
		if !sameDevelopActor(approver, final) || !credential.Token.ExpiresAt.After(now) {
			return ErrExecutionAuthorizationPermissionDenied
		}
		if err := check(now); err != nil {
			return err
		}
		receipt = &DevelopFileCreateApprovalReceipt{ApprovalID: id.String(), ApprovedAt: record.ApprovedAt, ExpiresAt: expires}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if s.notifyCreateApproval != nil {
		notifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		if err := s.notifyCreateApproval(notifyCtx, sealed.TenantID, sealed.ExecutionID); err != nil {
			slog.Warn("notify Develop after file approval commit failed", "execution_id", sealed.ExecutionID, "error", err)
		}
	}
	return receipt, nil
}

// Both approvals and publication preparations are single-use. Matched-row counts
// from a conflict update cannot distinguish the original insert on MySQL.
func insertDevelopFileDecision(db *gorm.DB, record any) error {
	err := db.Create(record).Error
	if err != nil {
		if translator, ok := db.Dialector.(gorm.ErrorTranslator); ok && errors.Is(translator.Translate(err), gorm.ErrDuplicatedKey) {
			return ErrExecutionAuthorizationConflict
		}
	}
	return err
}
