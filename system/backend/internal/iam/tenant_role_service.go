package iam

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
)

const tenantAdministratorRoleKey = "tenant.administrator"

const maxTenantRoleAssignmentBatchSize = 50

var tenantCustomRoleKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*$`)

var ErrTenantRoleKeyInvalid = fmt.Errorf("%w: invalid tenant role key format", commonapi.ErrBadRequest)

var ErrTenantRoleAssignmentAlreadyExists = fmt.Errorf(
	"%w: tenant role assignment already exists in the requested scope",
	commonapi.ErrConflict,
)

var ErrTenantRoleAssignmentPrincipalTypeNotAllowed = fmt.Errorf(
	"%w: tenant role cannot be assigned to the target principal type",
	commonapi.ErrConflict,
)

var ErrTenantRoleAssignmentExpired = fmt.Errorf(
	"%w: expired tenant role assignment is read-only",
	commonapi.ErrConflict,
)

type TenantRoleAssignmentFilter struct {
	MembershipID   *int64
	PrincipalType  *PrincipalType
	EffectiveState *string
}

type CreateTenantRoleInput struct {
	TenantID    int64
	RoleKey     string
	Name        string
	Description string

	PermissionKeys   []string
	ActorPrincipalID int64
	Audit            AuditMetadata
}

type UpdateTenantRoleInput struct {
	TenantID    int64
	RoleID      int64
	Name        string
	Description string

	PermissionKeys   []string
	ActorPrincipalID int64
	Audit            AuditMetadata
}

type DeleteTenantRoleInput struct {
	TenantID         int64
	RoleID           int64
	Reason           string
	ActorPrincipalID int64
	Audit            AuditMetadata
}

type CreateTenantRoleAssignmentsInput struct {
	TenantID     int64
	MembershipID int64
	RoleIDs      []int64

	ValidUntil         *time.Time
	Reason             string
	ActorPrincipalID   int64
	AssuranceLevel     AssuranceLevel
	StepUpExpiresAt    *time.Time
	FirstPartyPassword bool
	Audit              AuditMetadata
}

type RevokeTenantRoleAssignmentInput struct {
	TenantID         int64
	AssignmentID     int64
	Reason           string
	ActorPrincipalID int64
	Audit            AuditMetadata
}

type TenantRoleService struct {
	repository *Repository
	now        DatabaseTimeReader
}

func NewTenantRoleService(repository *Repository, now func() time.Time) *TenantRoleService {
	var clock DatabaseTimeReader = readDatabaseTime
	if now != nil {
		clock = func(context.Context, *Repository) (time.Time, error) { return now().UTC(), nil }
	}
	return &TenantRoleService{repository: repository, now: clock}
}

func (s *TenantRoleService) ListRoles(ctx context.Context, tenantID int64) ([]TenantRole, error) {
	if err := s.validateTenant(tenantID); err != nil {
		return nil, err
	}
	return s.repository.ListTenantRoles(ctx, tenantID)
}

func (s *TenantRoleService) ListAssignablePermissions(ctx context.Context, tenantID int64) ([]TenantAssignablePermission, error) {
	if err := s.validateTenant(tenantID); err != nil {
		return nil, err
	}
	return s.repository.ListTenantAssignablePermissions(ctx)
}

func (s *TenantRoleService) CreateRole(ctx context.Context, input CreateTenantRoleInput) (*TenantRole, error) {
	roleKey, name, permissions, err := validateTenantRoleDefinition(
		input.RoleKey, input.Name, input.PermissionKeys,
	)
	if err != nil || input.TenantID <= 0 || input.ActorPrincipalID <= 0 {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%w: tenant and actor are required", commonapi.ErrBadRequest)
	}
	description := strings.TrimSpace(input.Description)
	role := &Role{
		TenantID: &input.TenantID, RoleKey: roleKey, Name: &name, Description: &description,
		RoleType: "tenant_custom", AllowedScopeTypes: DBStringList{"tenant"},
		AllowedPrincipalTypes: DBStringList{"user"}, Immutable: false, Status: "active",
		CreatedByPrincipalID: &input.ActorPrincipalID,
	}
	err = s.repository.Transaction(ctx, func(tx *Repository) error {
		if _, err := tx.LockPrincipal(ctx, input.ActorPrincipalID); err != nil {
			return err
		}
		if _, err := tx.LockTenantForUpdate(ctx, input.TenantID); err != nil {
			return err
		}
		conflicts, err := tx.TenantCustomRoleKeyConflictsWithBuiltin(ctx, roleKey)
		if err != nil {
			return err
		}
		if conflicts {
			return fmt.Errorf("%w: tenant custom role key conflicts with a built-in role", commonapi.ErrConflict)
		}
		if err := validateCustomizablePermissions(ctx, tx, permissions); err != nil {
			return err
		}
		if err := tx.CreateTenantCustomRole(ctx, role, permissions); err != nil {
			return err
		}
		return NewAuditWriter(tx).Write(ctx, AuditEvent{
			Metadata: input.Audit, EventName: "iam.tenant_role.created", Result: AuditResultSucceeded,
			RiskLevel: AuditRiskMedium, ModuleName: "system", EntityType: "role", EntityID: strconv.FormatInt(role.ID, 10),
			Details: map[string]any{"tenant_id": input.TenantID, "role_key": role.RoleKey, "permission_keys": permissions},
		})
	})
	if err != nil {
		return nil, err
	}
	return s.findRole(ctx, input.TenantID, role.ID)
}

func (s *TenantRoleService) UpdateRole(ctx context.Context, input UpdateTenantRoleInput) (*TenantRole, error) {
	_, name, permissions, err := validateTenantRoleDefinition("custom.placeholder", input.Name, input.PermissionKeys)
	if err != nil || input.TenantID <= 0 || input.RoleID <= 0 || input.ActorPrincipalID <= 0 {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%w: tenant, role and actor are required", commonapi.ErrBadRequest)
	}
	description := strings.TrimSpace(input.Description)
	err = s.repository.Transaction(ctx, func(tx *Repository) error {
		role, holders, err := tx.lockRoleMutationPrincipals(ctx, input.TenantID, input.RoleID, input.ActorPrincipalID)
		if err != nil {
			return err
		}
		if role.Immutable || role.RoleType != "tenant_custom" || role.Status != "active" {
			return commonapi.ErrForbidden
		}
		if err := validateCustomizablePermissions(ctx, tx, permissions); err != nil {
			return err
		}
		if err := tx.UpdateTenantCustomRole(ctx, role.ID, name, description, []string{"tenant"}, permissions, input.ActorPrincipalID); err != nil {
			return err
		}
		return NewAuditWriter(tx).Write(ctx, AuditEvent{
			Metadata: input.Audit, EventName: "iam.tenant_role.updated", Result: AuditResultSucceeded,
			RiskLevel: AuditRiskMedium, ModuleName: "system", EntityType: "role", EntityID: strconv.FormatInt(role.ID, 10),
			Details: map[string]any{"tenant_id": input.TenantID, "role_key": role.RoleKey, "permission_keys": permissions, "affected_principals": len(holders), "authorization_version_changed": len(holders) > 0},
		})
	})
	if err != nil {
		return nil, err
	}
	return s.findRole(ctx, input.TenantID, input.RoleID)
}

func (s *TenantRoleService) DeleteRole(ctx context.Context, input DeleteTenantRoleInput) error {
	if input.TenantID <= 0 || input.RoleID <= 0 || input.ActorPrincipalID <= 0 || strings.TrimSpace(input.Reason) == "" {
		return fmt.Errorf("%w: tenant, role, actor and reason are required", commonapi.ErrBadRequest)
	}
	return s.repository.Transaction(ctx, func(tx *Repository) error {
		role, holders, err := tx.lockRoleMutationPrincipals(ctx, input.TenantID, input.RoleID, input.ActorPrincipalID)
		if err != nil {
			return err
		}
		if role.Immutable || role.RoleType != "tenant_custom" || role.Status != "active" {
			return commonapi.ErrForbidden
		}
		now, err := s.now(ctx, tx)
		if err != nil {
			return err
		}
		if err := tx.DisableTenantCustomRole(ctx, role.ID, input.ActorPrincipalID, strings.TrimSpace(input.Reason), now); err != nil {
			return err
		}
		return NewAuditWriter(tx).Write(ctx, AuditEvent{
			Metadata: input.Audit, EventName: "iam.tenant_role.deleted", Result: AuditResultSucceeded,
			RiskLevel: AuditRiskHigh, ModuleName: "system", EntityType: "role", EntityID: strconv.FormatInt(role.ID, 10),
			Details: map[string]any{"tenant_id": input.TenantID, "role_key": role.RoleKey, "reason": strings.TrimSpace(input.Reason), "affected_principals": len(holders), "authorization_version_changed": len(holders) > 0},
		})
	})
}

func (s *TenantRoleService) ListAssignments(ctx context.Context, tenantID int64, filter TenantRoleAssignmentFilter, page, pageSize int) ([]ManagedTenantRoleAssignment, int64, error) {
	if err := s.validateTenant(tenantID); err != nil {
		return nil, 0, err
	}
	if err := validateManagementPagination(page, pageSize); err != nil {
		return nil, 0, err
	}
	if err := validateTenantRoleAssignmentFilter(filter); err != nil {
		return nil, 0, err
	}
	return s.repository.ListTenantRoleAssignments(ctx, tenantID, filter, page, pageSize)
}

func (s *TenantRoleService) GetAssignment(ctx context.Context, tenantID, assignmentID int64) (*ManagedTenantRoleAssignment, error) {
	if err := s.validateTenant(tenantID); err != nil {
		return nil, err
	}
	if assignmentID <= 0 {
		return nil, fmt.Errorf("%w: assignment is required", commonapi.ErrBadRequest)
	}
	return s.repository.GetManagedTenantRoleAssignment(ctx, tenantID, assignmentID)
}

// Validate the instant that will be stored, before creating any assignment in the batch.
func assignmentExpiry(until *time.Time, now time.Time) (*time.Time, error) {
	if until == nil {
		return nil, nil
	}
	expiry := until.UTC().Truncate(time.Microsecond)
	if !expiry.After(now) {
		return nil, fmt.Errorf("%w: assignment expiry must be in the future", commonapi.ErrBadRequest)
	}
	return &expiry, nil
}

func (s *TenantRoleService) CreateAssignments(ctx context.Context, input CreateTenantRoleAssignmentsInput) ([]ManagedTenantRoleAssignment, error) {
	roleIDs, err := normalizeTenantRoleAssignmentIDs(input.RoleIDs)
	if err != nil {
		return nil, err
	}
	grantReason := strings.TrimSpace(input.Reason)
	if input.TenantID <= 0 || input.MembershipID <= 0 || input.ActorPrincipalID <= 0 || grantReason == "" {
		return nil, fmt.Errorf("%w: tenant, membership, roles, actor and reason are required", commonapi.ErrBadRequest)
	}
	assignments := make([]*RoleAssignment, 0, len(roleIDs))
	err = s.repository.Transaction(ctx, func(tx *Repository) error {
		membership, err := tx.lockMembershipPrincipal(ctx, input.TenantID, input.MembershipID, input.ActorPrincipalID)
		if err != nil {
			return err
		}
		if _, err := tx.LockTenantForUpdate(ctx, input.TenantID); err != nil {
			return err
		}
		now, err := s.now(ctx, tx)
		if err != nil {
			return err
		}
		input.ValidUntil, err = assignmentExpiry(input.ValidUntil, now)
		if err != nil {
			return err
		}
		if membership.TenantID != input.TenantID || membership.Status != TenantMembershipStatusActive || (membership.ExpiresAt != nil && !membership.ExpiresAt.After(now)) {
			return commonapi.ErrForbidden
		}
		targetPrincipal, err := tx.GetPrincipal(ctx, membership.PrincipalID)
		if err != nil {
			return err
		}
		if err := tx.requireTenantManagedRoleTarget(ctx, input.TenantID, targetPrincipal); err != nil {
			return err
		}
		roles, err := tx.ListTenantRoles(ctx, input.TenantID)
		if err != nil {
			return err
		}
		rolesByID := make(map[int64]TenantRole, len(roles))
		for _, role := range roles {
			rolesByID[role.ID] = role
		}
		selectedRoles := make([]TenantRole, 0, len(roleIDs))
		requiresStepUp := false
		for _, roleID := range roleIDs {
			role, exists := rolesByID[roleID]
			if !exists {
				return commonapi.ErrNotFound
			}
			if !containsString(role.AllowedPrincipalTypes, string(targetPrincipal.PrincipalType)) {
				return ErrTenantRoleAssignmentPrincipalTypeNotAllowed
			}
			if !containsString(role.AllowedScopeTypes, "tenant") {
				return commonapi.ErrForbidden
			}
			if role.RoleKey == tenantAdministratorRoleKey && input.ValidUntil != nil {
				return fmt.Errorf("%w: tenant administrator assignment cannot expire", commonapi.ErrBadRequest)
			}
			if membership.PrincipalID == input.ActorPrincipalID {
				highRisk, err := tx.TenantRoleHasHighRiskPermission(ctx, role.ID)
				if err != nil {
					return err
				}
				requiresStepUp = requiresStepUp || highRisk
			}
			selectedRoles = append(selectedRoles, role)
		}
		simpleSelfGrant := false
		if requiresStepUp && ((input.AssuranceLevel != AssuranceLevelAAL2 && input.AssuranceLevel != AssuranceLevelAAL3) ||
			input.StepUpExpiresAt == nil || !input.StepUpExpiresAt.After(now)) {
			if !input.FirstPartyPassword || input.AssuranceLevel != AssuranceLevelAAL1 {
				return ErrStepUpRequired
			}
			simpleSelfGrant, err = tx.simpleTenantAdministrator(ctx, input.TenantID, input.ActorPrincipalID, now)
			if err != nil {
				return err
			}
			if !simpleSelfGrant {
				return ErrStepUpRequired
			}
		}
		tenantID := input.TenantID
		for _, role := range selectedRoles {
			assignment := &RoleAssignment{
				PrincipalID: membership.PrincipalID, RoleID: role.ID, ScopeType: "tenant", TenantID: &tenantID,
				Status: "active", ValidFrom: now,
				ValidUntil: input.ValidUntil, SourceType: "manual", CreatedByPrincipalID: &input.ActorPrincipalID, GrantReason: &grantReason,
			}
			if err := tx.CreateTenantRoleAssignment(ctx, assignment); err != nil {
				return err
			}
			if err := NewAuditWriter(tx).Write(ctx, AuditEvent{
				Metadata: input.Audit, EventName: "iam.tenant_role_assignment.created", Result: AuditResultSucceeded,
				RiskLevel: AuditRiskMedium, ModuleName: "system", EntityType: "role_assignment", EntityID: strconv.FormatInt(assignment.ID, 10),
				Details: map[string]any{"tenant_id": input.TenantID, "membership_id": membership.ID, "principal_id": membership.PrincipalID, "role_key": role.RoleKey, "scope_type": "tenant", "reason": grantReason, "simple_self_grant": simpleSelfGrant, "authorization_version_changed": true},
			}); err != nil {
				return err
			}
			assignments = append(assignments, assignment)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	managed := make([]ManagedTenantRoleAssignment, 0, len(assignments))
	for _, assignment := range assignments {
		resolved, err := s.repository.GetManagedTenantRoleAssignment(ctx, input.TenantID, assignment.ID)
		if err != nil {
			return nil, err
		}
		managed = append(managed, *resolved)
	}
	return managed, nil
}

func normalizeTenantRoleAssignmentIDs(roleIDs []int64) ([]int64, error) {
	if len(roleIDs) == 0 || len(roleIDs) > maxTenantRoleAssignmentBatchSize {
		return nil, fmt.Errorf("%w: role_ids must contain between 1 and %d roles", commonapi.ErrBadRequest, maxTenantRoleAssignmentBatchSize)
	}
	result := append([]int64(nil), roleIDs...)
	sort.Slice(result, func(left, right int) bool { return result[left] < result[right] })
	for index, roleID := range result {
		if roleID <= 0 {
			return nil, fmt.Errorf("%w: role IDs must be positive", commonapi.ErrBadRequest)
		}
		if index > 0 && result[index-1] == roleID {
			return nil, fmt.Errorf("%w: role_ids must not contain duplicates", commonapi.ErrBadRequest)
		}
	}
	return result, nil
}

func (s *TenantRoleService) RevokeAssignment(ctx context.Context, input RevokeTenantRoleAssignmentInput) (*ManagedTenantRoleAssignment, error) {
	if input.TenantID <= 0 || input.AssignmentID <= 0 || input.ActorPrincipalID <= 0 || strings.TrimSpace(input.Reason) == "" {
		return nil, fmt.Errorf("%w: tenant, assignment, actor and reason are required", commonapi.ErrBadRequest)
	}
	var assignment *RoleAssignment
	err := s.repository.Transaction(ctx, func(tx *Repository) error {
		source, err := tx.GetTenantRoleAssignment(ctx, input.TenantID, input.AssignmentID)
		if err != nil {
			return err
		}
		principals, err := tx.lockPrincipalsInOrder(ctx, input.ActorPrincipalID, source.PrincipalID)
		if err != nil {
			return err
		}
		if _, err := tx.LockTenantForUpdate(ctx, input.TenantID); err != nil {
			return err
		}
		assignment, err = tx.LockTenantRoleAssignment(ctx, input.TenantID, input.AssignmentID)
		if err != nil {
			return err
		}
		if err := tx.requireTenantManagedRoleTarget(ctx, input.TenantID, principals[source.PrincipalID]); err != nil {
			return err
		}
		if assignment.Status != "active" {
			return commonapi.ErrConflict
		}
		now, err := s.now(ctx, tx)
		if err != nil {
			return err
		}
		if assignment.ValidUntil != nil && !assignment.ValidUntil.After(now) {
			return ErrTenantRoleAssignmentExpired
		}
		if assignment.PrincipalID != source.PrincipalID {
			return commonapi.ErrConflict
		}
		revokedReason := strings.TrimSpace(input.Reason)
		if err := tx.RevokeTenantRoleAssignment(ctx, assignment.ID, input.ActorPrincipalID, revokedReason, now); err != nil {
			return err
		}
		return NewAuditWriter(tx).Write(ctx, AuditEvent{
			Metadata: input.Audit, EventName: "iam.tenant_role_assignment.revoked", Result: AuditResultSucceeded,
			RiskLevel: AuditRiskHigh, ModuleName: "system", EntityType: "role_assignment", EntityID: strconv.FormatInt(assignment.ID, 10),
			Details: map[string]any{"tenant_id": input.TenantID, "principal_id": assignment.PrincipalID, "reason": strings.TrimSpace(input.Reason), "authorization_version_changed": true},
		})
	})
	if err != nil {
		return nil, err
	}
	return s.repository.GetManagedTenantRoleAssignment(ctx, input.TenantID, assignment.ID)
}

func validateTenantRoleAssignmentFilter(filter TenantRoleAssignmentFilter) error {
	if filter.MembershipID != nil && *filter.MembershipID <= 0 {
		return fmt.Errorf("%w: membership filter must be positive", commonapi.ErrBadRequest)
	}
	if filter.PrincipalType != nil && *filter.PrincipalType != PrincipalTypeUser && *filter.PrincipalType != PrincipalTypeServicePrincipal {
		return fmt.Errorf("%w: invalid role assignment principal type filter", commonapi.ErrBadRequest)
	}
	if filter.EffectiveState != nil && !containsString([]string{"scheduled", "effective", "expired", "revoked"}, *filter.EffectiveState) {
		return fmt.Errorf("%w: invalid role assignment effective state filter", commonapi.ErrBadRequest)
	}
	return nil
}

func (s *TenantRoleService) findRole(ctx context.Context, tenantID, roleID int64) (*TenantRole, error) {
	roles, err := s.repository.ListTenantRoles(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	for index := range roles {
		if roles[index].ID == roleID {
			return &roles[index], nil
		}
	}
	return nil, commonapi.ErrNotFound
}

func (s *TenantRoleService) validateTenant(tenantID int64) error {
	if s == nil || s.repository == nil || tenantID <= 0 {
		return fmt.Errorf("%w: IAM repository and tenant are required", commonapi.ErrBadRequest)
	}
	return nil
}

func validateTenantRoleDefinition(roleKey, name string, permissionKeys []string) (string, string, []string, error) {
	roleKey, name = strings.TrimSpace(roleKey), strings.TrimSpace(name)
	if !tenantCustomRoleKeyPattern.MatchString(roleKey) {
		return "", "", nil, ErrTenantRoleKeyInvalid
	}
	if name == "" {
		return "", "", nil, fmt.Errorf("%w: role name is required", commonapi.ErrBadRequest)
	}
	permissions := uniqueSorted(permissionKeys)
	if len(permissions) == 0 {
		return "", "", nil, fmt.Errorf("%w: role permissions are required", commonapi.ErrBadRequest)
	}
	return roleKey, name, permissions, nil
}

func validateCustomizablePermissions(ctx context.Context, repository *Repository, permissionKeys []string) error {
	available, err := repository.ListTenantAssignablePermissions(ctx)
	if err != nil {
		return err
	}
	byKey := make(map[string]TenantAssignablePermission, len(available))
	for _, permission := range available {
		byKey[permission.PermissionKey] = permission
	}
	for _, key := range permissionKeys {
		permission, exists := byKey[key]
		if !exists || !containsString(permission.AllowedScopeTypes, "tenant") {
			return fmt.Errorf("%w: permission is not tenant customizable", commonapi.ErrBadRequest)
		}
	}
	return nil
}

func uniqueSorted(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			if _, ok := seen[value]; !ok {
				seen[value] = struct{}{}
				result = append(result, value)
			}
		}
	}
	sort.Strings(result)
	return result
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
