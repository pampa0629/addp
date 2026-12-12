package iam

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrDevelopFileDependencyUnavailable = errors.New("Develop file authorization dependency unavailable")

type DevelopFileExecutionReader interface {
	ReadFileExecution(context.Context, uint, string) (*client.DevelopFileExecutionFacts, error)
}

type DevelopFileAuthorizationService struct {
	notifyCreateApproval  func(context.Context, int64, uuid.UUID) error
	repository            *Repository
	owner                 DevelopFileExecutionReader
	prepare               DevelopFileReadPreparer
	prepareCreateApprover DevelopFileCreateApproverPreparer
	recoveryEngine        func(context.Context, *gorm.DB, int64, execution.DevelopBoundFileTarget) (*models.Engine, error)
}

func NewDevelopFileAuthorizationService(repository *Repository, owner DevelopFileExecutionReader, prepare DevelopFileReadPreparer) *DevelopFileAuthorizationService {
	return &DevelopFileAuthorizationService{repository: repository, owner: owner, prepare: prepare}
}

// SetOwnerReader is composition-root wiring only, never caller input.
func (s *DevelopFileAuthorizationService) SetOwnerReader(owner DevelopFileExecutionReader) {
	s.owner = owner
}

type IssueDevelopFileAuthorizationInput struct {
	SourceAccessToken string
	ExecutionID       uuid.UUID
	IntentDigest      string
	Audit             AuditMetadata
}

type CheckDevelopFileInput struct {
	ServiceAccessToken string
	AuthorizationID    int64
	ExecutionID        uuid.UUID
	TenantID           int64
	ExpectedAttempt    int
	ScopeDigest        string
	LeaseToken         uuid.UUID
	Source             *plugin.EngineCatalogPath
	Audit              AuditMetadata
	publication        *developFilePublicationUse
}

func (s *DevelopFileAuthorizationService) Issue(ctx context.Context, input IssueDevelopFileAuthorizationInput) (*client.IssuedDevelopFileAuthorization, error) {
	if s == nil || s.repository == nil || input.ExecutionID == uuid.Nil || !validDevelopDigest(input.IntentDigest) {
		return nil, commonapi.ErrBadRequest
	}
	if s.owner == nil || s.prepare == nil {
		return nil, ErrDevelopFileDependencyUnavailable
	}
	identity, sourceUser, err := s.repository.developFileIssuer(ctx, input, false, developExecutionPermission, executionEffectPermissions["read"])
	if err != nil {
		return nil, err
	}
	facts, err := s.readOwner(ctx, identity, input.ExecutionID)
	if err != nil {
		return nil, err
	}
	digest, _ := facts.Intent.Digest()
	if digest != input.IntentDigest || facts.AdmissionState == "rejected" || (facts.Intent.Parent != nil) != (sourceUser.Principal.Type == "service_principal") {
		return nil, ErrExecutionAuthorizationConflict
	}
	requiredPermissions := []string{developExecutionPermission, executionEffectPermissions["read"]}
	if len(facts.Intent.Targets) != 0 {
		requiredPermissions = append(requiredPermissions, executionEffectPermissions["write"])
		if sourceUser.Principal.Type != "user" || !authorization.HasContextPermissions(*sourceUser, executionEffectPermissions["write"]) {
			return nil, ErrExecutionAuthorizationPermissionDenied
		}
	}
	prepared, err := s.prepare(ctx, identity, facts.Intent)
	if err != nil {
		return nil, err
	}
	if prepared == nil || prepared.Verify == nil || prepared.Scope.ValidateAgainstIntent(facts.Intent) != nil {
		return nil, ErrDevelopFileDependencyUnavailable
	}
	var result *client.IssuedDevelopFileAuthorization
	err = s.repository.Transaction(ctx, func(tx *Repository) error {
		row, user, err := tx.developFileIssuer(ctx, input, true, requiredPermissions...)
		if err != nil {
			return err
		}
		if !sameDevelopActor(row, identity) {
			return ErrExecutionAuthorizationPermissionDenied
		}
		row.ExecutionID = input.ExecutionID
		row.DevelopFileScope = prepared.Scope.Clone()
		var prior ExecutionAuthorization
		found := tx.db.WithContext(ctx).Clauses(clause.Locking{Strength: "SHARE"}).Where("audience='develop' AND execution_id=?", input.ExecutionID).Take(&prior)
		if found.Error == nil {
			if !sameDevelopActor(&prior, row) || prior.DevelopFileScope == nil || !reflect.DeepEqual(prior.DevelopFileScope, row.DevelopFileScope) || prior.SealedAt == nil || prior.RevokedAt != nil {
				return ErrExecutionAuthorizationConflict
			}
			row = &prior
		} else if !errors.Is(found.Error, gorm.ErrRecordNotFound) {
			return wrapRepositoryError(found.Error)
		}
		if facts.AuthorizationID != "" && facts.AuthorizationID != strconv.FormatInt(row.ID, 10) {
			return ErrExecutionAuthorizationConflict
		}
		if _, err := tx.developFileExecution(ctx, row, facts, 0, uuid.Nil, true); err != nil {
			return err
		}
		observed, err := prepared.Verify(ctx, tx.db, row, nil)
		if err != nil {
			return err
		}
		now, err := tx.internalTaskDatabaseTime(ctx)
		if err != nil {
			return err
		}
		if observed == nil || observed.ObservedAt.IsZero() || !user.Token.ExpiresAt.After(now) {
			return ErrExecutionAuthorizationUnavailable
		}
		if row.ID == 0 {
			row.CreatedAt = now
			row.ExpiresAt = now.Add(defaultExecutionAuthorizationTTL)
			accesses := developFileAccessRows(row.DevelopFileScope)
			if err := tx.CreateExecutionAuthorization(ctx, row, accesses); err != nil {
				return err
			}
			if err := writeDevelopFileAudit(ctx, tx, row, input.Audit, "iam.execution_authorization.issued", 0); err != nil {
				return err
			}
		}
		// Audit/lock waits cannot turn a stale token, role or source rule into
		// an issuance. Recheck the original credential and common pending row.
		current, currentUser, err := tx.developFileIssuer(ctx, input, true, requiredPermissions...)
		if err != nil {
			return err
		}
		if !sameDevelopActor(current, row) {
			return ErrExecutionAuthorizationPermissionDenied
		}
		if _, err := tx.developFileExecution(ctx, row, facts, 0, uuid.Nil, true); err != nil {
			return err
		}
		observed, err = prepared.Verify(ctx, tx.db, row, nil)
		if err != nil {
			return err
		}
		now, err = tx.internalTaskDatabaseTime(ctx)
		if err != nil {
			return err
		}
		if observed == nil || observed.ObservedAt.IsZero() || !row.ExpiresAt.After(now) || !currentUser.Token.ExpiresAt.After(now) || (observed.ExpiresAt != nil && !observed.ExpiresAt.After(now)) {
			return ErrExecutionAuthorizationUnavailable
		}
		result = developFileIssued(row)
		return result.Validate()
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *DevelopFileAuthorizationService) Check(ctx context.Context, input CheckDevelopFileInput) (*client.DevelopFileAdmissionObservation, *client.DevelopFileSourceAccessObservation, error) {
	running := input.Source != nil || input.publication != nil
	if s == nil || s.repository == nil || input.AuthorizationID <= 0 || input.TenantID <= 0 || input.ExecutionID == uuid.Nil || input.ExpectedAttempt <= 0 || !validDevelopDigest(input.ScopeDigest) || (running && input.LeaseToken == uuid.Nil) {
		return nil, nil, commonapi.ErrBadRequest
	}
	if s.owner == nil || s.prepare == nil {
		return nil, nil, ErrDevelopFileDependencyUnavailable
	}
	service, err := s.repository.developFileService(ctx, input)
	if err != nil {
		return nil, nil, err
	}
	pre, err := s.repository.GetExecutionAuthorization(ctx, input.AuthorizationID)
	if err != nil {
		return nil, nil, ErrExecutionAuthorizationUnavailable
	}
	if err := matchDevelopFileAuthorization(pre, input); err != nil {
		return nil, nil, err
	}
	if input.Source != nil {
		target := *input.Source
		target.Segments = append([]plugin.EngineCatalogSegment(nil), target.Segments...)
		input.Source = &target
		found := false
		for _, source := range pre.DevelopFileScope.Sources {
			if reflect.DeepEqual(source.Target, target) {
				found = true
				break
			}
		}
		if !found {
			return nil, nil, ErrExecutionAuthorizationPermissionDenied
		}
	}
	approvals, err := s.repository.developFileApprovals(ctx, pre)
	if err != nil {
		return nil, nil, err
	}
	complete := len(approvals) == len(pre.DevelopFileScope.Targets)
	if running && !complete {
		return nil, nil, ErrExecutionAuthorizationPermissionDenied
	}
	facts, err := s.readOwner(ctx, pre, input.ExecutionID)
	if err != nil {
		return nil, nil, err
	}
	if facts.AuthorizationID != strconv.FormatInt(pre.ID, 10) || facts.ScopeDigest != input.ScopeDigest || !reflect.DeepEqual(facts.BoundScope, pre.DevelopFileScope) || facts.AdmissionState == "rejected" {
		return nil, nil, ErrExecutionAuthorizationUnavailable
	}
	for i, publication := range facts.Publications {
		if i >= len(approvals) || approvals[i].TargetIndex != i || publication.ApprovalID != approvals[i].ID.String() {
			return nil, nil, ErrExecutionAuthorizationPermissionDenied
		}
	}
	if running && facts.AdmissionState != "ready" {
		return nil, nil, ErrExecutionAuthorizationUnavailable
	}
	if input.publication != nil && !input.publication.matches(facts) {
		return nil, nil, ErrExecutionAuthorizationPermissionDenied
	}
	prepared, err := s.prepare(ctx, pre, facts.Intent)
	if err != nil {
		return nil, nil, err
	}
	if prepared == nil || prepared.Verify == nil || !reflect.DeepEqual(&prepared.Scope, pre.DevelopFileScope) {
		return nil, nil, ErrDevelopFileDependencyUnavailable
	}
	var admission *client.DevelopFileAdmissionObservation
	var access *client.DevelopFileSourceAccessObservation
	err = s.repository.Transaction(ctx, func(tx *Repository) error {
		row, err := tx.GetExecutionAuthorization(ctx, input.AuthorizationID)
		if err != nil {
			return ErrExecutionAuthorizationUnavailable
		}
		if err := matchDevelopFileAuthorization(row, input); err != nil {
			return err
		}
		principals := []int64{row.ActorPrincipalID}
		activeApprovals := approvals
		if input.publication != nil {
			index := input.publication.request.TargetIndex
			activeApprovals = approvals[index : index+1]
		}
		for _, approval := range activeApprovals {
			if approval.ScopeDigest != input.ScopeDigest {
				return ErrExecutionAuthorizationPermissionDenied
			}
			if approval.CreateGrantRequestID != nil {
				continue
			}
			if approval.ApproverPrincipalID == row.ActorPrincipalID {
				return ErrExecutionAuthorizationPermissionDenied
			}
			principals = append(principals, approval.ApproverPrincipalID)
		}
		slices.Sort(principals)
		for _, id := range slices.Compact(principals) {
			if _, err := tx.LockPrincipal(ctx, id); err != nil {
				return err
			}
		}
		principal, membership, _, err := lockAndValidateExecutionSource(ctx, tx, row)
		if err != nil {
			return err
		}
		memberships := make([]*TenantMembership, len(activeApprovals))
		for i, approval := range activeApprovals {
			if approval.CreateGrantRequestID != nil {
				continue
			}
			approver, approverMember, _, err := tx.LockUserAuthorizationSource(ctx, approval.ApproverPrincipalID, approval.ApproverMembershipID, row.TenantID)
			if err != nil {
				return err
			}
			if approver.PrincipalType == PrincipalTypeUser && approver.Status == PrincipalStatusActive &&
				approver.AuthorizationVersion == approval.ApproverAuthorizationVersion &&
				approverMember.TenantID == row.TenantID && approverMember.PrincipalID == approver.ID &&
				approverMember.Status == TenantMembershipStatusActive {
				memberships[i] = approverMember
			}
		}
		row, err = tx.LockExecutionAuthorization(ctx, row.ID)
		if err != nil {
			return err
		}
		if err := matchDevelopFileAuthorization(row, input); err != nil {
			return err
		}
		currentApprovals, err := tx.developFileApprovals(ctx, row)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(currentApprovals, approvals) {
			return ErrExecutionAuthorizationUnavailable
		}
		// Serialize binding with manual approval using the same EA lock and
		// unique (authorization_id, target_index). An existing binding wins.
		var additions []developFileCreateApproval
		if !complete && len(prepared.CreateGrants) > 0 {
			now, err := tx.internalTaskDatabaseTime(ctx)
			if err != nil {
				return err
			}
			for index := range row.DevelopFileScope.Targets {
				grant, ok := prepared.CreateGrants[index]
				if !ok || slices.ContainsFunc(approvals, func(a developFileCreateApproval) bool { return a.TargetIndex == index }) {
					continue
				}
				id, err := uuid.NewRandom()
				if err != nil {
					return err
				}
				expiry := grant.ExpiresAt
				if row.ExpiresAt.Before(expiry) {
					expiry = row.ExpiresAt
				}
				additions = append(additions, developFileCreateApproval{ID: id, AuthorizationID: row.ID, ScopeDigest: input.ScopeDigest, TargetIndex: index, CreateGrantRequestID: &grant.RequestID, ApproverPrincipalID: grant.OperatorPrincipalID, ApproverMembershipID: grant.OperatorMembershipID, ApproverAuthorizationVersion: grant.OperatorAuthorizationVersion, ApprovedAt: now, ExpiresAt: expiry})
			}
			activeApprovals = append(activeApprovals, additions...)
			complete = len(activeApprovals) == len(row.DevelopFileScope.Targets)
		}
		var observation *DevelopFileReadObservation
		var expires, observedAt, businessDeadline time.Time
		var approvalIDs []string
		state := "ready"
		if !complete {
			state = "awaiting_approval"
		}
		checks := make([]func(time.Time) (time.Time, error), len(activeApprovals))
		preparationErrors := make([]error, len(activeApprovals))
		for i := range activeApprovals {
			if activeApprovals[i].CreateGrantRequestID != nil {
				continue
			}
			checks[i], preparationErrors[i] = s.prepareCurrentCreateApproval(ctx, tx, row, &activeApprovals[i], memberships[i])
		}
		check := func() error {
			currentService, err := tx.developFileService(ctx, input)
			if err != nil {
				return err
			}
			if currentService.Principal.ID != service.Principal.ID {
				return ErrExecutionAuthorizationPermissionDenied
			}
			window, err := tx.developFileExecution(ctx, row, facts, input.ExpectedAttempt, input.LeaseToken, !running)
			if err != nil {
				return err
			}
			observation, err = prepared.Verify(ctx, tx.db, row, input.Source)
			if err != nil {
				return err
			}
			if observation == nil || observation.ObservedAt.IsZero() {
				return ErrExecutionAuthorizationUnavailable
			}
			observedAt, err = tx.internalTaskDatabaseTime(ctx)
			if err != nil {
				return err
			}
			permissions, err := tx.ListEffectiveRoleAssignmentPermissions(ctx, principal.ID, principal.PrincipalType, ContextTypeTenant, &membership.TenantID, &membership.ID, observedAt)
			if err != nil {
				return err
			}
			if !developFilePermissions(permissions, len(row.DevelopFileScope.Targets) != 0) {
				return ErrExecutionAuthorizationPermissionDenied
			}
			expires = row.ExpiresAt
			if !running && !window.LeaseExpiresAt.IsZero() && window.LeaseExpiresAt.Before(expires) {
				expires = window.LeaseExpiresAt
			}
			approvalIDs = nil
			if state == "ready" {
				approvalIDs = make([]string, len(activeApprovals))
			}
			for i, approval := range activeApprovals {
				approvalErr := preparationErrors[i]
				var approvalExpiry time.Time
				if requestID := approval.CreateGrantRequestID; requestID != nil {
					grant, ok := prepared.CreateGrants[approval.TargetIndex]
					if !ok || grant.RequestID != *requestID || !observation.CurrentCreateGrants[*requestID] || !approval.ExpiresAt.After(observedAt) || approval.ExpiresAt.After(grant.ExpiresAt) {
						approvalErr = ErrExecutionAuthorizationPermissionDenied
					}
					approvalExpiry = approval.ExpiresAt
				} else if approvalErr == nil {
					approvalExpiry, approvalErr = checks[i](observedAt)
				}
				if approvalErr != nil {
					if !running && (errors.Is(approvalErr, commonapi.ErrForbidden) || errors.Is(approvalErr, ErrExecutionAuthorizationPermissionDenied)) {
						state, approvalIDs = "rejected", nil
						break
					}
					return approvalErr
				}
				if state == "ready" {
					index := approval.TargetIndex
					if input.publication != nil {
						index = 0
					}
					approvalIDs[index] = approval.ID.String()
				}
				if approvalExpiry.Before(expires) {
					expires = approvalExpiry
				}
			}
			for _, bound := range []*time.Time{membership.ExpiresAt, observation.ExpiresAt} {
				if bound != nil && !bound.IsZero() && bound.Before(expires) {
					expires = *bound
				}
			}
			requiredPermissions := []string{developExecutionPermission, executionEffectPermissions["read"]}
			if len(row.DevelopFileScope.Targets) != 0 {
				requiredPermissions = append(requiredPermissions, executionEffectPermissions["write"])
			}
			for _, key := range requiredPermissions {
				var latest *time.Time
				unlimited := false
				for _, p := range permissions {
					if p.ScopeType == "tenant" && p.PermissionKey == key {
						if p.ValidUntil == nil {
							unlimited = true
							break
						}
						if latest == nil || p.ValidUntil.After(*latest) {
							v := *p.ValidUntil
							latest = &v
						}
					}
				}
				if !unlimited && latest != nil && latest.Before(expires) {
					expires = *latest
				}
			}
			if running {
				businessDeadline = window.BudgetDeadline
				if expires.Before(businessDeadline) {
					businessDeadline = expires
				}
				if row.DevelopFileBusinessDeadline == nil {
					if input.publication != nil {
						return ErrExecutionAuthorizationUnavailable
					}
					if !businessDeadline.After(observedAt) {
						return ErrExecutionAuthorizationUnavailable
					}
					result := tx.db.WithContext(ctx).Model(&ExecutionAuthorization{}).
						Where("id=? AND develop_file_business_deadline IS NULL", row.ID).
						UpdateColumn("develop_file_business_deadline", businessDeadline)
					if result.Error != nil || result.RowsAffected != 1 {
						return ErrExecutionAuthorizationUnavailable
					}
					fixed := businessDeadline
					row.DevelopFileBusinessDeadline = &fixed
				}
				businessDeadline = *row.DevelopFileBusinessDeadline
				if businessDeadline.After(window.BudgetDeadline) {
					return ErrExecutionAuthorizationUnavailable
				}
				for _, bound := range []time.Time{businessDeadline, window.LeaseExpiresAt} {
					if bound.Before(expires) {
						expires = bound
					}
				}
			}
			if currentService.Token.ExpiresAt.Before(expires) {
				expires = currentService.Token.ExpiresAt
			}
			if !expires.After(observedAt) {
				return ErrExecutionAuthorizationUnavailable
			}
			return nil
		}
		if err := check(); err != nil {
			return err
		}
		if state != "rejected" {
			for i := range additions {
				record := &additions[i]
				if err := insertDevelopFileDecision(tx.db.WithContext(ctx), record); err != nil {
					return err
				}
				if err := NewAuditWriter(tx).Write(ctx, AuditEvent{Metadata: input.Audit, EventName: "iam.develop_file_create_approval.created", Result: AuditResultSucceeded, RiskLevel: AuditRiskHigh, ModuleName: "system", EntityType: "develop_file_create_approval", EntityID: record.ID.String(), Details: map[string]any{"origin": "create_grant", "request_id": record.CreateGrantRequestID.String(), "execution_id": row.ExecutionID.String(), "scope_digest": input.ScopeDigest, "target_index": record.TargetIndex}}); err != nil {
					return err
				}
			}
		}
		if input.publication != nil {
			if err := input.publication.audit(ctx, tx, input.Audit); err != nil {
				return err
			}
		} else if err := writeDevelopFileAudit(ctx, tx, row, input.Audit, "iam.execution_authorization.consumed", input.ExpectedAttempt); err != nil {
			return err
		}
		if err := check(); err != nil {
			return err
		}
		if input.publication != nil {
			return input.publication.consume(ctx, tx, row, prepared, facts.Publications[input.publication.request.TargetIndex].Request, observedAt, expires, businessDeadline)
		}
		if input.Source == nil {
			admission = &client.DevelopFileAdmissionObservation{AuthorizationID: strconv.FormatInt(row.ID, 10), ExecutionID: row.ExecutionID.String(), ExpectedAttempt: input.ExpectedAttempt, ScopeDigest: input.ScopeDigest, State: state, ApprovalIDs: approvalIDs, ObservedAt: observedAt, ExpiresAt: expires}
			if state == "awaiting_approval" {
				slices.SortFunc(activeApprovals, func(a, b developFileCreateApproval) int { return a.TargetIndex - b.TargetIndex })
				count := len(activeApprovals)
				admission.ApprovedCount = &count
				admission.ApprovalDeadline = row.ExpiresAt.UTC()
				for index := range row.DevelopFileScope.Targets {
					if len(activeApprovals) == 0 || activeApprovals[0].TargetIndex != index {
						admission.PendingTargetIndices = append(admission.PendingTargetIndices, index)
						continue
					}
					if expiry := activeApprovals[0].ExpiresAt; expiry.Before(admission.ApprovalDeadline) {
						admission.ApprovalDeadline = expiry.UTC()
					}
					activeApprovals = activeApprovals[1:]
				}
			}
		} else {
			access = &client.DevelopFileSourceAccessObservation{AuthorizationID: strconv.FormatInt(row.ID, 10), ExecutionID: row.ExecutionID.String(), Attempt: input.ExpectedAttempt, ScopeDigest: input.ScopeDigest, Source: *input.Source, ObservedAt: observedAt, ExpiresAt: expires, BusinessDeadline: businessDeadline, Engine: observation.Engine}
			if access.Engine == nil {
				return ErrExecutionAuthorizationUnavailable
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return admission, access, nil
}

func (s *DevelopFileAuthorizationService) readOwner(ctx context.Context, auth *ExecutionAuthorization, id uuid.UUID) (*client.DevelopFileExecutionFacts, error) {
	facts, err := s.owner.ReadFileExecution(ctx, uint(auth.TenantID), id.String())
	if err != nil || facts.Validate() != nil {
		return nil, ErrDevelopFileDependencyUnavailable
	}
	if facts.ExecutionID != id.String() || facts.TenantID != strconv.FormatInt(auth.TenantID, 10) || facts.Actor.PrincipalID != strconv.FormatInt(auth.ActorPrincipalID, 10) || facts.Actor.TenantMembershipID != strconv.FormatInt(auth.TenantMembershipID, 10) || facts.Actor.AuthorizationVersion != strconv.FormatInt(auth.IssuedAuthorizationVersion, 10) {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	return facts.Clone(), nil
}

// One issuer resolves root User credentials or a fixed Develop Service deriving
// a manual or scheduled child. The actor always comes from authoritative execution rows.
func (r *Repository) developFileIssuer(ctx context.Context, input IssueDevelopFileAuthorizationInput, lock bool, permissions ...string) (*ExecutionAuthorization, *authorization.AuthContext, error) {
	authService, err := NewAuthContextService(r)
	if err != nil {
		return nil, nil, err
	}
	current, err := authService.ResolveAccessToken(ctx, input.SourceAccessToken)
	if err != nil || current == nil {
		return nil, nil, commonapi.ErrUnauthorized
	}
	if current.Principal.Type == "user" {
		return r.developFileUser(ctx, input.SourceAccessToken, lock, permissions...)
	}
	if current.Context.TenantID == nil {
		return nil, nil, ErrExecutionAuthorizationPermissionDenied
	}
	tenant, err := strconv.ParseInt(*current.Context.TenantID, 10, 64)
	if err != nil {
		return nil, nil, ErrExecutionAuthorizationPermissionDenied
	}
	current, err = r.developFileService(ctx, CheckDevelopFileInput{ServiceAccessToken: input.SourceAccessToken, TenantID: tenant, Audit: input.Audit})
	if err != nil {
		return nil, nil, err
	}
	var child execution.TaskExecution
	if err := r.db.WithContext(ctx).Where("execution_id=? AND tenant_id=? AND module='develop' AND source='orchestrator' AND parent_execution_id IS NOT NULL AND trigger_type IN ('manual','scheduled')", input.ExecutionID, tenant).Take(&child).Error; err != nil || child.ActorPrincipalID == nil || child.ActorTenantMembershipID == nil || child.IssuedAuthorizationVersion == nil {
		return nil, nil, ErrExecutionAuthorizationUnavailable
	}
	row := &ExecutionAuthorization{ActorPrincipalID: *child.ActorPrincipalID, TenantID: tenant, TenantMembershipID: *child.ActorTenantMembershipID, IssuedAuthorizationVersion: *child.IssuedAuthorizationVersion, SourceType: "user", Audience: "develop"}
	if lock {
		principal, membership, now, err := lockAndValidateExecutionActor(ctx, r, row.ActorPrincipalID, row.TenantMembershipID, tenant, row.IssuedAuthorizationVersion)
		if err != nil {
			return nil, nil, err
		}
		rows, err := r.ListEffectiveRoleAssignmentPermissions(ctx, principal.ID, principal.PrincipalType, ContextTypeTenant, &membership.TenantID, &membership.ID, now)
		if err != nil {
			return nil, nil, err
		}
		if !developFilePermissions(rows, false) {
			return nil, nil, ErrExecutionAuthorizationPermissionDenied
		}
	}
	return row, current, nil
}

func (r *Repository) developFileUser(ctx context.Context, credential string, lock bool, permissions ...string) (*ExecutionAuthorization, *authorization.AuthContext, error) {
	snapshot, err := resolveDelegationSourceAccessTokenSnapshot(ctx, r, credential)
	if err != nil {
		return nil, nil, err
	}
	if lock {
		principal, err := r.LockPrincipal(ctx, snapshot.FamilyPrincipalID)
		if err != nil {
			return nil, nil, err
		}
		family, err := r.LockRefreshTokenFamily(ctx, snapshot.CredentialFamilyID)
		if err != nil {
			return nil, nil, err
		}
		token, err := r.LockAccessToken(ctx, snapshot.CredentialID)
		if err != nil {
			return nil, nil, err
		}
		snapshot, err = resolveDelegationSourceAccessTokenSnapshot(ctx, r, credential)
		if err != nil {
			return nil, nil, err
		}
		if !sameLockedUserAccessTokenSnapshot(snapshot, principal, family, token) {
			return nil, nil, commonapi.ErrUnauthorized
		}
	}
	s, err := NewAuthContextService(r)
	if err != nil {
		return nil, nil, err
	}
	current, err := s.ResolveUserAccessToken(ctx, credential)
	if err != nil {
		return nil, nil, err
	}
	if !developUserExecutionCredential(current, permissions...) || snapshot.TenantID == nil || snapshot.TenantMembershipID == nil {
		return nil, nil, ErrExecutionAuthorizationPermissionDenied
	}
	return &ExecutionAuthorization{ActorPrincipalID: snapshot.FamilyPrincipalID, TenantID: *snapshot.TenantID, TenantMembershipID: *snapshot.TenantMembershipID, IssuedAuthorizationVersion: snapshot.FamilyAuthorizationVersion, SourceType: "user", Audience: "develop"}, current, nil
}

func developUserExecutionCredential(auth *authorization.AuthContext, permissions ...string) bool {
	if auth == nil || auth.Principal.Type != "user" || auth.Context.Type != "tenant" || auth.Delegation != nil || len(auth.Client.Audiences) != 1 || auth.Client.Audiences[0] != "addp.api" || !authorization.HasContextPermissions(*auth, permissions...) {
		return false
	}
	if auth.Token.Type == "first_party_access_token" {
		return auth.Client.ScopeMode == "unrestricted" && len(auth.Client.Scopes) == 0
	}
	if auth.Token.Type == "oauth_access_token" && auth.Client.ScopeMode == "restricted" {
		for _, scope := range auth.Client.Scopes {
			if scope == "addp.api" {
				return true
			}
		}
	}
	return false
}

func (r *Repository) developFileService(ctx context.Context, input CheckDevelopFileInput) (*authorization.AuthContext, error) {
	s, err := NewAuthContextService(r)
	if err != nil {
		return nil, err
	}
	current, err := s.ResolveAccessToken(ctx, input.ServiceAccessToken)
	if err != nil {
		return nil, err
	}
	if current == nil || current.Principal.Type != "service_principal" || current.Context.Type != "tenant" || current.Context.TenantID == nil || *current.Context.TenantID != strconv.FormatInt(input.TenantID, 10) || current.Token.Type != "service_access_token" || current.Client.ClientID == nil || *current.Client.ClientID != "addp-develop" || current.Delegation != nil || len(current.Client.Audiences) != 1 || current.Client.Audiences[0] != "addp.api" || current.Client.ScopeMode != "unrestricted" || len(current.Client.Scopes) != 0 || !authorization.HasContextPermissions(*current, "system.execution_authorization.execute") {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	if input.Audit.PrincipalID == nil || strconv.FormatInt(*input.Audit.PrincipalID, 10) != current.Principal.ID || input.Audit.TenantID == nil || *input.Audit.TenantID != input.TenantID || input.Audit.PrincipalType == nil || *input.Audit.PrincipalType != PrincipalTypeServicePrincipal || input.Audit.ContextType == nil || *input.Audit.ContextType != ContextTypeTenant {
		return nil, commonapi.ErrBadRequest
	}
	return current, nil
}

// The fixed budget and renewable claim window have distinct meanings.
type developFileExecutionWindow struct {
	BudgetDeadline time.Time
	LeaseExpiresAt time.Time
}

func (r *Repository) developFileExecution(ctx context.Context, auth *ExecutionAuthorization, facts *client.DevelopFileExecutionFacts, attempt int, lease uuid.UUID, pending bool) (developFileExecutionWindow, error) {
	var row struct {
		Status                   string
		Attempt                  int
		StartedAt                *time.Time
		LeaseToken               *string
		LeaseOwner               *string
		LeaseExpiresAt           *time.Time
		ExecutionAuthorizationID *int64
		AuthorizationExpiresAt   *time.Time
		ExecutionConfig          json.RawMessage
		Source                   string
		ParentExecutionID        *string
		TriggerType              string
	}
	query := r.db.WithContext(ctx).Table("common.task_executions e").Select("e.status,e.attempt,e.started_at,e.lease_token,e.lease_owner,e.lease_expires_at,e.execution_authorization_id,e.authorization_expires_at,e.execution_config,e.source,e.parent_execution_id,e.trigger_type").Where("e.execution_id=? AND e.tenant_id=? AND e.module='develop' AND e.source IN ('develop','orchestrator') AND e.task_type='workflow' AND e.execution_boundary='bounded' AND e.trigger_type IN ('manual','scheduled') AND e.retry_of_execution_id IS NULL AND e.max_attempts=1 AND e.triggered_by=e.actor_principal_id AND e.actor_principal_id=? AND e.actor_tenant_membership_id=? AND e.issued_authorization_version=?", facts.ExecutionID, auth.TenantID, auth.ActorPrincipalID, auth.TenantMembershipID, auth.IssuedAuthorizationVersion)
	if err := query.Clauses(clause.Locking{Strength: "SHARE"}).Take(&row).Error; err != nil {
		return developFileExecutionWindow{}, ErrExecutionAuthorizationUnavailable
	}
	var parentLeaseExpiresAt *time.Time
	if facts.Intent.Parent == nil {
		if row.Source != "develop" || row.ParentExecutionID != nil || row.TriggerType != execution.TriggerTypeManual {
			return developFileExecutionWindow{}, ErrExecutionAuthorizationUnavailable
		}
	} else {
		frozen := facts.Intent.Parent
		if len(facts.Intent.Targets) != 0 || row.Source != "orchestrator" || row.ParentExecutionID == nil || *row.ParentExecutionID != frozen.ExecutionID {
			return developFileExecutionWindow{}, ErrExecutionAuthorizationUnavailable
		}
		var parent execution.TaskExecution
		err := r.db.WithContext(ctx).Clauses(clause.Locking{Strength: "SHARE"}).Where("execution_id=? AND tenant_id=? AND module='orchestrator' AND task_type='orchestration' AND status='running' AND trigger_type=? AND attempt=? AND lease_owner IS NOT NULL AND lease_owner<>'' AND lease_expires_at>"+r.executionClockSQL()+" AND triggered_by=actor_principal_id AND actor_principal_id=? AND actor_tenant_membership_id=? AND issued_authorization_version=?", frozen.ExecutionID, auth.TenantID, row.TriggerType, frozen.Attempt, auth.ActorPrincipalID, auth.TenantMembershipID, auth.IssuedAuthorizationVersion).Take(&parent).Error
		if err != nil || parent.LeaseToken == nil {
			return developFileExecutionWindow{}, ErrExecutionAuthorizationUnavailable
		}
		current, err := execution.NewDevelopFileParent(parent.ExecutionID, parent.Attempt, *parent.LeaseToken)
		if err != nil || !reflect.DeepEqual(current, frozen) {
			return developFileExecutionWindow{}, ErrExecutionAuthorizationUnavailable
		}
		parentLeaseExpiresAt = parent.LeaseExpiresAt
	}
	intent, err := execution.NewDevelopFileIntent(row.ExecutionConfig, facts.Intent.ExpectedAttempt, facts.Intent.TimeoutSeconds, facts.Intent.Sources, facts.Intent.Targets, facts.Intent.Parent)
	if err != nil || !reflect.DeepEqual(intent, &facts.Intent) || facts.Intent.ExpectedAttempt != 1 {
		return developFileExecutionWindow{}, ErrExecutionAuthorizationUnavailable
	}
	now, err := r.internalTaskDatabaseTime(ctx)
	if err != nil {
		return developFileExecutionWindow{}, err
	}
	bound := row.ExecutionAuthorizationID != nil && auth.ID > 0 && *row.ExecutionAuthorizationID == auth.ID && row.AuthorizationExpiresAt != nil && row.AuthorizationExpiresAt.Equal(auth.ExpiresAt)
	if pending {
		if row.Status != "pending" || row.Attempt != 0 || row.StartedAt != nil || row.LeaseToken != nil || row.LeaseOwner != nil || row.LeaseExpiresAt != nil || (row.ExecutionAuthorizationID != nil || row.AuthorizationExpiresAt != nil) && !bound || attempt > 0 && !bound {
			return developFileExecutionWindow{}, ErrExecutionAuthorizationUnavailable
		}
		window := developFileExecutionWindow{}
		if parentLeaseExpiresAt != nil {
			window.LeaseExpiresAt = *parentLeaseExpiresAt
		}
		return window, nil
	}
	if !bound || row.Status != "running" || attempt != facts.Intent.ExpectedAttempt || row.Attempt != attempt || row.StartedAt == nil || row.LeaseToken == nil || *row.LeaseToken != lease.String() || row.LeaseOwner == nil || strings.TrimSpace(*row.LeaseOwner) == "" || row.LeaseExpiresAt == nil || !row.LeaseExpiresAt.After(now) {
		return developFileExecutionWindow{}, ErrExecutionAuthorizationUnavailable
	}
	deadline, err := auth.DevelopFileScope.Deadline(*row.StartedAt)
	if err != nil || !deadline.After(now) {
		return developFileExecutionWindow{}, ErrExecutionAuthorizationUnavailable
	}
	expiry := *row.LeaseExpiresAt
	if parentLeaseExpiresAt != nil && parentLeaseExpiresAt.Before(expiry) {
		expiry = *parentLeaseExpiresAt
	}
	return developFileExecutionWindow{BudgetDeadline: deadline, LeaseExpiresAt: expiry}, nil
}

func sameDevelopActor(a, b *ExecutionAuthorization) bool {
	return sameUserExecutionActor(a, b) && a.Audience == "develop"
}

func sameUserExecutionActor(a, b *ExecutionAuthorization) bool {
	return a != nil && b != nil && a.Audience == b.Audience &&
		a.SourceType == executionAuthorizationSourceUser && b.SourceType == executionAuthorizationSourceUser &&
		a.TenantID == b.TenantID && a.ActorPrincipalID == b.ActorPrincipalID &&
		a.TenantMembershipID == b.TenantMembershipID && a.IssuedAuthorizationVersion == b.IssuedAuthorizationVersion
}
func validDevelopDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func developFilePermissions(rows []RoleAssignmentPermissionProjection, saved bool) bool {
	var tenant []RoleAssignmentPermissionProjection
	for _, row := range rows {
		if row.ScopeType == "tenant" {
			tenant = append(tenant, row)
		}
	}
	effects := []string{"read"}
	if saved {
		effects = append(effects, "write")
	}
	return containsAllExecutionPermissions(tenant, "develop", effects)
}
func matchDevelopFileAuthorization(row *ExecutionAuthorization, input CheckDevelopFileInput) error {
	if row == nil || row.Audience != "develop" || row.SourceType != "user" || row.DevelopFileScope.Validate() != nil || row.TenantID != input.TenantID || row.ExecutionID != input.ExecutionID || row.InternalTask != nil || row.SourceReadScope != nil || row.CleanupScope != nil || row.SealedAt == nil || row.RevokedAt != nil || row.DevelopFileScope.ExpectedAttempt != input.ExpectedAttempt {
		return ErrExecutionAuthorizationPermissionDenied
	}
	digest, _ := row.DevelopFileScope.Digest()
	if digest != input.ScopeDigest {
		return ErrExecutionAuthorizationPermissionDenied
	}
	return nil
}
func developFileAccessRows(scope *execution.DevelopBoundFileScope) []ExecutionAuthorizationEngineAccess {
	set := map[int64]bool{}
	for _, source := range scope.Sources {
		set[int64(source.Target.EngineID)] = true
	}
	ids := make([]int64, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	rows := make([]ExecutionAuthorizationEngineAccess, len(ids))
	for i, id := range ids {
		rows[i] = ExecutionAuthorizationEngineAccess{EngineID: id, Effects: []string{"read"}}
	}
	return rows
}
func developFileIssued(row *ExecutionAuthorization) *client.IssuedDevelopFileAuthorization {
	digest, _ := row.DevelopFileScope.Digest()
	result := &client.IssuedDevelopFileAuthorization{Scope: *row.DevelopFileScope.Clone(), ScopeDigest: digest, Authorization: client.IssuedExecutionAuthorization{ID: strconv.FormatInt(row.ID, 10), ExecutionID: row.ExecutionID.String(), Audience: "develop", TenantID: strconv.FormatInt(row.TenantID, 10), ActorPrincipalID: strconv.FormatInt(row.ActorPrincipalID, 10), TenantMembershipID: strconv.FormatInt(row.TenantMembershipID, 10), IssuedAuthorizationVersion: strconv.FormatInt(row.IssuedAuthorizationVersion, 10), SourceType: "user", ExpiresAt: row.ExpiresAt}}
	for _, a := range developFileAccessRows(row.DevelopFileScope) {
		result.Authorization.Accesses = append(result.Authorization.Accesses, client.ExecutionEngineAccessScope{EngineID: strconv.FormatInt(a.EngineID, 10), Effects: []string{"read"}})
	}
	return result
}
func writeDevelopFileAudit(ctx context.Context, r *Repository, row *ExecutionAuthorization, metadata AuditMetadata, event string, attempt int) error {
	if event == "iam.execution_authorization.issued" {
		p, t, c := row.ActorPrincipalID, PrincipalTypeUser, ContextTypeTenant
		metadata.PrincipalID = &p
		metadata.PrincipalType = &t
		metadata.ContextType = &c
		metadata.TenantID = &row.TenantID
	}
	digest, _ := row.DevelopFileScope.Digest()
	return NewAuditWriter(r).Write(ctx, AuditEvent{Metadata: metadata, EventName: event, Result: AuditResultSucceeded, RiskLevel: AuditRiskLow, ModuleName: "system", EntityType: "execution_authorization", EntityID: strconv.FormatInt(row.ID, 10), Details: map[string]any{"audience": "develop", "execution_id": row.ExecutionID.String(), "scope_digest": digest, "attempt": attempt}})
}
