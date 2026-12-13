package iam

import (
	"context"
	"fmt"
	"os"
	"time"

	commonauth "github.com/addp/common/authorization"
)

type PlatformAdministratorMode string

const (
	PlatformAdministratorModeStandard PlatformAdministratorMode = "standard"
	PlatformAdministratorModeSimple   PlatformAdministratorMode = "simple"
	PlatformSimpleAdministratorRole                             = commonauth.PlatformSimpleAdministratorRole
)

func LoadPlatformAdministratorMode() (PlatformAdministratorMode, error) {
	mode := PlatformAdministratorMode(os.Getenv("ADDP_PLATFORM_ADMIN_MODE")).effective()
	switch mode {
	case PlatformAdministratorModeStandard, PlatformAdministratorModeSimple:
		return mode, nil
	default:
		return "", fmt.Errorf("ADDP_PLATFORM_ADMIN_MODE must be standard or simple")
	}
}

func (mode PlatformAdministratorMode) effective() PlatformAdministratorMode {
	if mode == "" {
		return PlatformAdministratorModeStandard
	}
	return mode
}

func (mode PlatformAdministratorMode) BootstrapRoles() []string {
	if mode == PlatformAdministratorModeSimple {
		return []string{PlatformSimpleAdministratorRole}
	}
	return bootstrapRoleOrder
}

// VerifyPlatformAdministratorMode binds each process to the persisted bootstrap policy.
func (r *Repository) VerifyPlatformAdministratorMode(ctx context.Context, mode PlatformAdministratorMode) error {
	var stored PlatformAdministratorMode
	if err := r.db.WithContext(ctx).Model(&IAMBootstrapState{}).
		Select("administrator_mode").Where("singleton = true").Scan(&stored).Error; err != nil {
		return wrapRepositoryError(err)
	}
	if stored != "" && mode != stored {
		return fmt.Errorf("ADDP_PLATFORM_ADMIN_MODE differs from IAM bootstrap state")
	}
	return nil
}

// platformUserAssuranceAllowed only relaxes first-party browser assurance for
// the permanent, bootstrap-created simple administrator.
func (r *Repository) platformUserAssuranceAllowed(ctx context.Context, principalID int64, level AssuranceLevel, at time.Time) (bool, error) {
	if validPlatformContextAssurance(PrincipalTypeUser, level) {
		return true, nil
	}
	if level != AssuranceLevelAAL1 || os.Getenv("ADDP_PLATFORM_ADMIN_MODE") != string(PlatformAdministratorModeSimple) {
		return false, nil
	}
	var allowed bool
	err := r.db.WithContext(ctx).Raw(`
		SELECT EXISTS (
		    SELECT 1
		    FROM system.iam_bootstrap_state state
		    JOIN system.role_assignments assignment ON assignment.principal_id = ?
		    JOIN system.roles role ON role.id = assignment.role_id
		    WHERE state.singleton = true AND state.status = 'completed' AND state.administrator_mode = 'simple'
		      AND assignment.scope_type = 'platform' AND assignment.status = 'active'
		      AND assignment.source_type = 'bootstrap' AND assignment.valid_until IS NULL
		      AND assignment.valid_from <= ? AND role.status = 'active' AND role.role_key = ?
		)
	`, principalID, at, PlatformSimpleAdministratorRole).Scan(&allowed).Error
	return allowed, wrapRepositoryError(err)
}

// The caller holds the principal, membership and tenant locks for the self-assignment.
func (r *Repository) simpleTenantAdministrator(ctx context.Context, tenantID, principalID int64, at time.Time) (bool, error) {
	if os.Getenv("ADDP_PLATFORM_ADMIN_MODE") != string(PlatformAdministratorModeSimple) {
		return false, nil
	}
	var allowed bool
	err := r.db.WithContext(ctx).Raw(`
        SELECT EXISTS (
            SELECT 1
            FROM system.iam_bootstrap_state state
            JOIN system.role_assignments assignment ON assignment.tenant_id = ? AND assignment.principal_id = ?
            JOIN system.roles role ON role.id = assignment.role_id
            JOIN system.tenants tenant ON tenant.id = assignment.tenant_id
            JOIN system.principals principal ON principal.id = assignment.principal_id
            WHERE state.singleton = true AND state.status = 'completed' AND state.administrator_mode = 'simple'
              AND tenant.status = 'active' AND principal.status = 'active' AND principal.principal_type = 'user'
              AND assignment.scope_type = 'tenant' AND assignment.status = 'active'
              AND assignment.valid_from <= ? AND assignment.valid_until IS NULL
              AND role.status = 'active' AND role.role_type = 'tenant_builtin'
              AND role.tenant_id IS NULL AND role.role_key = ?
        )
    `, tenantID, principalID, at, tenantAdministratorRoleKey).Scan(&allowed).Error
	return allowed, wrapRepositoryError(err)
}
