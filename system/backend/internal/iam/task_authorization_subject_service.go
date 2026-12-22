package iam

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/google/uuid"
)

var ErrTaskAuthorizationRevoked = errors.New("scheduled task actor no longer authorized")

const orchestratorExecutePermission = "orchestrator.workflow.execute"

// Fixed owner/type bindings also determine the only runtime allowed to resolve.
func taskAuthorizationBinding(owner, kind string) (permission, client string) {
	switch {
	case owner == "orchestrator" && kind == "orchestration":
		return orchestratorExecutePermission, "addp-orchestrator"
	case owner == "transfer" && kind == "sync":
		return "transfer.task.execute", "addp-transfer"
	default:
		return "", ""
	}
}

func TaskAuthorizationExecutePermission(owner, kind string) string {
	permission, _ := taskAuthorizationBinding(owner, kind)
	return permission
}

var sha256HexPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type AuthorizeTaskSubjectInput struct {
	OwnerModule          string
	TaskType             string
	TaskRef              uuid.UUID
	DefinitionHash       string
	TenantID             int64
	PrincipalID          int64
	TenantMembershipID   int64
	AuthorizationVersion int64
	Audit                AuditMetadata
}

type ResolveTaskSubjectInput struct {
	SubjectID          int64
	AuthorizedAt       *time.Time
	OwnerModule        string
	TaskType           string
	TaskRef            uuid.UUID
	DefinitionHash     string
	TenantID           int64
	ServicePrincipalID int64
	ServiceClientID    string
	Audit              AuditMetadata
}

type ResolvedTaskAuthorizationSubject struct {
	ID                            int64
	OwnerModule                   string
	TaskType                      string
	TaskRef                       uuid.UUID
	DefinitionHash                string
	TenantID                      int64
	PrincipalID                   int64
	TenantMembershipID            int64
	AuthorizationVersion          int64
	AuthorizedAt                  time.Time
	ExecutionAuthorizationVersion int64
}

type TaskAuthorizationSubjectService struct {
	repository *Repository
}

func NewTaskAuthorizationSubjectService(repository *Repository) (*TaskAuthorizationSubjectService, error) {
	if repository == nil {
		return nil, fmt.Errorf("%w: IAM repository is required", commonapi.ErrBadRequest)
	}
	return &TaskAuthorizationSubjectService{repository: repository}, nil
}

func (s *TaskAuthorizationSubjectService) Authorize(
	ctx context.Context,
	input AuthorizeTaskSubjectInput,
) (*ResolvedTaskAuthorizationSubject, error) {
	if err := validateTaskAuthorizationIdentity(input.OwnerModule, input.TaskType, input.TaskRef, input.DefinitionHash); err != nil {
		return nil, err
	}
	var result *ResolvedTaskAuthorizationSubject
	err := s.repository.Transaction(ctx, func(tx *Repository) error {
		principal, membership, now, err := lockAndValidateExecutionActor(
			ctx, tx, input.PrincipalID, input.TenantMembershipID,
			input.TenantID, input.AuthorizationVersion,
		)
		if err != nil {
			return err
		}
		permissions, err := tx.ListEffectiveRoleAssignmentPermissions(
			ctx, principal.ID, principal.PrincipalType, ContextTypeTenant,
			&membership.TenantID, &membership.ID, now,
		)
		if err != nil {
			return err
		}
		if !containsPermission(permissions, "system.execution_authorization.create") || !containsPermission(permissions, TaskAuthorizationExecutePermission(input.OwnerModule, input.TaskType)) {
			return ErrExecutionAuthorizationPermissionDenied
		}

		subject, err := tx.LockTaskAuthorizationSubject(ctx, input.OwnerModule, input.TaskRef)
		if err != nil && !errors.Is(err, commonapi.ErrNotFound) {
			return err
		}
		if subject == nil || subject.ID == 0 {
			subject = &TaskAuthorizationSubject{
				OwnerModule: input.OwnerModule, TaskType: input.TaskType,
				TaskRef: input.TaskRef, DefinitionHash: input.DefinitionHash,
				TenantID: input.TenantID, PrincipalID: input.PrincipalID,
				TenantMembershipID:   input.TenantMembershipID,
				AuthorizationVersion: input.AuthorizationVersion,
				AuthorizedAt:         now, CreatedAt: now, UpdatedAt: now,
			}
			if err := tx.CreateTaskAuthorizationSubject(ctx, subject); err != nil {
				return err
			}
		} else {
			if subject.TenantID != input.TenantID || subject.TaskType != input.TaskType {
				return commonapi.ErrConflict
			}
			subject.DefinitionHash = input.DefinitionHash
			subject.PrincipalID = input.PrincipalID
			subject.TenantMembershipID = input.TenantMembershipID
			subject.AuthorizationVersion = input.AuthorizationVersion
			subject.AuthorizedAt = now
			subject.UpdatedAt = now
			if err := tx.UpdateTaskAuthorizationSubject(ctx, subject); err != nil {
				return err
			}
		}
		if err := NewAuditWriter(tx).Write(ctx, AuditEvent{
			Metadata: input.Audit, EventName: "iam.task_authorization.authorized",
			Result: AuditResultSucceeded, RiskLevel: AuditRiskHigh, ModuleName: "system",
			EntityType: "task_authorization_subject", EntityID: strconv.FormatInt(subject.ID, 10),
			Details: map[string]any{
				"owner_module": input.OwnerModule, "task_type": input.TaskType,
				"task_ref": input.TaskRef.String(), "definition_hash": input.DefinitionHash,
			},
		}); err != nil {
			return err
		}
		result = mapResolvedTaskAuthorizationSubject(subject)
		return nil
	})
	return result, err
}

func (s *TaskAuthorizationSubjectService) Resolve(
	ctx context.Context,
	input ResolveTaskSubjectInput,
) (*ResolvedTaskAuthorizationSubject, error) {
	if input.SubjectID <= 0 || input.TenantID <= 0 || input.ServicePrincipalID <= 0 ||
		input.ServiceClientID == "" {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	if err := validateTaskAuthorizationIdentity(input.OwnerModule, input.TaskType, input.TaskRef, input.DefinitionHash); err != nil {
		return nil, err
	}
	_, expectedClient := taskAuthorizationBinding(input.OwnerModule, input.TaskType)
	if input.ServiceClientID != expectedClient {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	var result *ResolvedTaskAuthorizationSubject
	err := s.repository.Transaction(ctx, func(tx *Repository) error {
		subject, err := tx.GetTaskAuthorizationSubject(ctx, input.SubjectID)
		if err != nil {
			return ErrExecutionAuthorizationUnavailable
		}
		if subject.OwnerModule != input.OwnerModule || subject.TaskType != input.TaskType ||
			subject.TaskRef != input.TaskRef || subject.DefinitionHash != input.DefinitionHash ||
			subject.TenantID != input.TenantID ||
			(subject.OwnerModule == "transfer" && (input.AuthorizedAt == nil || !subject.AuthorizedAt.Equal(*input.AuthorizedAt))) {
			return ErrExecutionAuthorizationPermissionDenied
		}
		principal, membership, now, err := lockScheduledActor(ctx, tx, subject)
		if err != nil {
			return err
		}
		permissions, err := tx.ListEffectiveRoleAssignmentPermissions(
			ctx, principal.ID, principal.PrincipalType, ContextTypeTenant,
			&membership.TenantID, &membership.ID, now,
		)
		if err != nil {
			return err
		}
		if !containsPermission(permissions, "system.execution_authorization.create") || !containsPermission(permissions, TaskAuthorizationExecutePermission(input.OwnerModule, input.TaskType)) {
			if subject.OwnerModule == "transfer" {
				return ErrTaskAuthorizationRevoked
			}
			return ErrExecutionAuthorizationPermissionDenied
		}
		if err := NewAuditWriter(tx).Write(ctx, AuditEvent{
			Metadata: input.Audit, EventName: "iam.task_authorization.resolved",
			Result: AuditResultSucceeded, RiskLevel: AuditRiskMedium, ModuleName: "system",
			EntityType: "task_authorization_subject", EntityID: strconv.FormatInt(subject.ID, 10),
			Details: map[string]any{
				"owner_module": subject.OwnerModule, "task_ref": subject.TaskRef.String(),
				"authorization_version": subject.AuthorizationVersion, "execution_authorization_version": principal.AuthorizationVersion,
			},
		}); err != nil {
			return err
		}
		result = mapResolvedTaskAuthorizationSubject(subject)
		if subject.OwnerModule == "transfer" {
			result.ExecutionAuthorizationVersion = principal.AuthorizationVersion
		}
		return nil
	})
	if err != nil {
		code := "task_authorization_invalid"
		if errors.Is(err, ErrTaskAuthorizationRevoked) {
			code = "task_authorization_revoked"
		}
		auditErr := NewAuditWriter(s.repository).Write(ctx, AuditEvent{
			Metadata: input.Audit, EventName: "iam.task_authorization.resolve_denied",
			Result: AuditResultDenied, RiskLevel: AuditRiskMedium, ModuleName: "system",
			EntityType: "task_authorization_subject", EntityID: strconv.FormatInt(input.SubjectID, 10),
			Details: map[string]any{"owner_module": input.OwnerModule, "task_ref": input.TaskRef.String(), "code": code},
		})
		if auditErr != nil {
			return nil, auditErr
		}
	}
	return result, err
}

// A principal version spans tenants. Only Transfer can revalidate the
// original membership at a newer version for a future execution.
func lockScheduledActor(ctx context.Context, tx *Repository, subject *TaskAuthorizationSubject) (*Principal, *TenantMembership, time.Time, error) {
	if subject.OwnerModule != "transfer" {
		return lockAndValidateExecutionActor(ctx, tx, subject.PrincipalID, subject.TenantMembershipID, subject.TenantID, subject.AuthorizationVersion)
	}
	principal, membership, tenant, err := tx.LockUserAuthorizationSource(ctx, subject.PrincipalID, subject.TenantMembershipID, subject.TenantID)
	if errors.Is(err, commonapi.ErrNotFound) {
		return nil, nil, time.Time{}, ErrTaskAuthorizationRevoked
	}
	if err != nil || principal.AuthorizationVersion < subject.AuthorizationVersion {
		return nil, nil, time.Time{}, ErrExecutionAuthorizationUnavailable
	}
	now, err := tx.CurrentDatabaseTime(ctx)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	if !activeExecutionActor(principal, membership, tenant, now) {
		return nil, nil, time.Time{}, ErrTaskAuthorizationRevoked
	}
	return principal, membership, now, nil
}

func validateTaskAuthorizationIdentity(ownerModule, taskType string, taskRef uuid.UUID, definitionHash string) error {
	if TaskAuthorizationExecutePermission(ownerModule, taskType) == "" ||
		taskRef == uuid.Nil || !sha256HexPattern.MatchString(definitionHash) {
		return fmt.Errorf("%w: invalid task authorization identity", commonapi.ErrBadRequest)
	}
	return nil
}

func containsPermission(rows []RoleAssignmentPermissionProjection, key string) bool {
	for _, row := range rows {
		if row.PermissionKey == key {
			return true
		}
	}
	return false
}

func mapResolvedTaskAuthorizationSubject(subject *TaskAuthorizationSubject) *ResolvedTaskAuthorizationSubject {
	return &ResolvedTaskAuthorizationSubject{
		ID: subject.ID, OwnerModule: subject.OwnerModule, TaskType: subject.TaskType,
		TaskRef: subject.TaskRef, DefinitionHash: subject.DefinitionHash,
		TenantID: subject.TenantID, PrincipalID: subject.PrincipalID,
		TenantMembershipID:   subject.TenantMembershipID,
		AuthorizationVersion: subject.AuthorizationVersion, AuthorizedAt: subject.AuthorizedAt.UTC(),
	}
}
