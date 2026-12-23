package iam

import (
	"context"
	"database/sql"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/lib/pq"
)

type SessionCredentialAuthSnapshot struct {
	SecurityLocked                bool
	CredentialID                  int64
	CredentialFamilyID            int64
	CredentialExpiresAt           time.Time
	CredentialRevokedAt           *time.Time
	CredentialCreatedAt           time.Time
	CredentialOwner               *string
	CredentialScopes              pq.StringArray `gorm:"type:text[]"`
	CredentialAgentRunID          *string
	CredentialToolCallID          *string
	SourceAccessTokenID           *int64
	SourceAccessTokenExpiresAt    *time.Time
	SourceAccessTokenRevokedAt    *time.Time
	SourceAccessTokenCreatedAt    *time.Time
	FamilyPrincipalID             int64
	FamilyContextType             ContextType
	FamilyTenantMembershipID      *int64
	FamilyAuthorizationVersion    int64
	FamilyClientID                string
	FamilyAuthType                string
	FamilyAudiences               DBStringList
	FamilyScopes                  DBStringList
	FamilyAuthenticationMethods   DBStringList
	FamilyAssuranceLevel          AssuranceLevel
	FamilyAuthenticatedAt         time.Time
	FamilyStepUpExpiresAt         *time.Time
	FamilyExpiresAt               time.Time
	FamilyRevokedAt               *time.Time
	PrincipalType                 PrincipalType
	PrincipalStatus               PrincipalStatus
	PrincipalAuthorizationVersion int64
	TenantMembershipID            *int64
	TenantID                      *int64
	TenantMembershipStatus        *TenantMembershipStatus
	TenantMembershipJoinedAt      *time.Time
	TenantMembershipExpiresAt     *time.Time
	TenantStatus                  *TenantStatus
	DatabaseTime                  time.Time
	simplePlatformAdministrator   bool
	queryTiming                   sessionSnapshotQueryTiming
}

type DepartmentMembershipProjection struct {
	MembershipID   int64
	DepartmentID   int64
	MembershipType string
	RelationRole   string
	AncestorIDs    []int64
}

type ProjectGroupMembershipProjection struct {
	MembershipID   int64
	ProjectGroupID int64
	RelationRole   string
}

type RoleAssignmentPermissionProjection struct {
	AssignmentID  int64
	RoleKey       string
	ScopeType     string
	TenantID      *int64
	SourceType    string
	ValidFrom     time.Time
	ValidUntil    *time.Time
	PermissionKey string
}

// Only the first snapshot of a slow transaction needs this server interval.
// It excludes checkout, authentication and pgx reset, and includes the
// BEGIN response and client scheduling until the snapshot reaches PostgreSQL.
// It is not used for credential validity or added to the client stage times.
func (r *Repository) beginObservationSQL() string {
	if r.observeSlowBegin && r.db.Dialector.Name() == "postgres" {
		return ", (EXTRACT(EPOCH FROM (statement_timestamp() - transaction_timestamp())) * 1000000)::bigint AS begin_to_snapshot_us"
	}
	return ""
}

type credentialSnapshotRow struct {
	SessionCredentialAuthSnapshot
	BeginToSnapshotUS sql.NullInt64
	SnapshotServerNS  int64
}

func (row *credentialSnapshotRow) snapshot() *SessionCredentialAuthSnapshot {
	row.queryTiming.beginToSnapshotUS = row.BeginToSnapshotUS
	return &row.SessionCredentialAuthSnapshot
}

func (r *Repository) GetAccessTokenAuthSnapshot(
	ctx context.Context,
	tokenHash string,
) (*SessionCredentialAuthSnapshot, error) {
	return r.getAccessTokenAuthSnapshot(ctx, "token_hash", tokenHash)
}

func (r *Repository) GetAccessTokenAuthSnapshotByID(
	ctx context.Context,
	tokenID int64,
) (*SessionCredentialAuthSnapshot, error) {
	if tokenID <= 0 {
		return nil, commonapi.ErrNotFound
	}
	return r.getAccessTokenAuthSnapshot(ctx, "id", tokenID)
}

func (r *Repository) getAccessTokenAuthSnapshot(
	ctx context.Context,
	lookupColumn string,
	lookupValue any,
) (*SessionCredentialAuthSnapshot, error) {
	if lookupColumn != "token_hash" && lookupColumn != "id" {
		return nil, commonapi.ErrBadRequest
	}
	var row credentialSnapshotRow
	var started time.Time
	databaseTime := r.statementTimeSQL()
	timingColumn := ""
	if r.db.Dialector.Name() != "mysql" && ctx.Value(authContextTimingKey{}) != nil {
		// Only in the Hosted comparison. Keep the existing transaction and
		// query; return the server clock at evaluation of this same result row.
		timingColumn = ", (EXTRACT(EPOCH FROM (clock_timestamp() - statement_timestamp())) * 1000000000)::bigint AS snapshot_server_ns"
	}
	query := `
		SELECT
			access_token.id AS credential_id,
			access_token.family_id AS credential_family_id,
			access_token.expires_at AS credential_expires_at,
			access_token.revoked_at AS credential_revoked_at,
			access_token.created_at AS credential_created_at,
			NULL AS credential_owner,
			family.principal_id AS family_principal_id,
			family.context_type AS family_context_type,
			family.tenant_membership_id AS family_tenant_membership_id,
			family.issued_authorization_version AS family_authorization_version,
			family.client_id AS family_client_id,
			family.auth_type AS family_auth_type,
			family.audiences AS family_audiences,
			family.scopes AS family_scopes,
			family.authentication_methods AS family_authentication_methods,
			family.assurance_level AS family_assurance_level,
			family.authenticated_at AS family_authenticated_at,
			family.step_up_expires_at AS family_step_up_expires_at,
			family.expires_at AS family_expires_at,
			family.revoked_at AS family_revoked_at,
			principal.principal_type,
			principal.status AS principal_status,
			principal.security_locked,
			principal.authorization_version AS principal_authorization_version,
			membership.id AS tenant_membership_id,
			membership.tenant_id,
			membership.status AS tenant_membership_status,
			membership.joined_at AS tenant_membership_joined_at,
			membership.expires_at AS tenant_membership_expires_at,
			tenant.status AS tenant_status,
			` + databaseTime + ` AS database_time` + timingColumn + r.beginObservationSQL() + `
		FROM system.access_tokens access_token
		JOIN system.refresh_token_families family ON family.id = access_token.family_id
		JOIN system.principals principal ON principal.id = family.principal_id
		LEFT JOIN system.tenant_memberships membership ON membership.id = family.tenant_membership_id
		LEFT JOIN system.tenants tenant ON tenant.id = membership.tenant_id
		WHERE access_token.` + lookupColumn + ` = ?
	`
	if timingColumn != "" {
		started = time.Now()
	}
	statement := r.db.WithContext(ctx).Raw(query, lookupValue)
	// Scan initializes its result to zero, so keep the in-flight clock outside it.
	var timing sessionSnapshotQueryTiming
	if !started.IsZero() {
		statement.Statement.ConnPool = snapshotQueryConnection{ConnPool: statement.Statement.ConnPool, timing: &timing}
	}
	result := statement.Scan(&row)
	if !started.IsZero() {
		finished := time.Now()
		timing.wall, timing.serverNS = finished.Sub(started), row.SnapshotServerNS
		timing.beforeDispatch = timing.dispatch.Sub(started)
		timing.toFirstRow = timing.firstRow.Sub(timing.dispatch)
		timing.afterFirstRow = finished.Sub(timing.firstRow)
		row.queryTiming = timing
	}
	if result.Error != nil {
		return nil, wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return nil, commonapi.ErrNotFound
	}
	snapshot := row.snapshot()
	if snapshot.FamilyContextType == ContextTypePlatform && snapshot.FamilyAuthType == "first_party" &&
		snapshot.PrincipalType == PrincipalTypeUser && snapshot.FamilyAssuranceLevel == AssuranceLevelAAL1 {
		allowed, err := r.platformUserAssuranceAllowed(ctx, snapshot.FamilyPrincipalID, snapshot.FamilyAssuranceLevel, snapshot.DatabaseTime)
		if err != nil {
			return nil, err
		}
		snapshot.simplePlatformAdministrator = allowed
	}
	return snapshot, nil
}

func (r *Repository) GetResourceAccessTicketAuthSnapshot(
	ctx context.Context,
	tokenHash string,
) (*SessionCredentialAuthSnapshot, error) {
	var row credentialSnapshotRow
	result := r.db.WithContext(ctx).Raw(`
		SELECT
			ticket.id AS credential_id,
			ticket.family_id AS credential_family_id,
			ticket.expires_at AS credential_expires_at,
			ticket.revoked_at AS credential_revoked_at,
			ticket.created_at AS credential_created_at,
			ticket.owner AS credential_owner,
			family.principal_id AS family_principal_id,
			family.context_type AS family_context_type,
			family.tenant_membership_id AS family_tenant_membership_id,
			family.issued_authorization_version AS family_authorization_version,
			family.client_id AS family_client_id,
			family.auth_type AS family_auth_type,
			family.audiences AS family_audiences,
			family.scopes AS family_scopes,
			family.authentication_methods AS family_authentication_methods,
			family.assurance_level AS family_assurance_level,
			family.authenticated_at AS family_authenticated_at,
			family.step_up_expires_at AS family_step_up_expires_at,
			family.expires_at AS family_expires_at,
			family.revoked_at AS family_revoked_at,
			principal.principal_type,
			principal.status AS principal_status,
			principal.security_locked,
			principal.authorization_version AS principal_authorization_version,
			membership.id AS tenant_membership_id,
			membership.tenant_id,
			membership.status AS tenant_membership_status,
			membership.joined_at AS tenant_membership_joined_at,
			membership.expires_at AS tenant_membership_expires_at,
			tenant.status AS tenant_status,
			`+r.statementTimeSQL()+` AS database_time`+r.beginObservationSQL()+`
		FROM system.resource_access_tickets ticket
		JOIN system.refresh_token_families family ON family.id = ticket.family_id
		JOIN system.principals principal ON principal.id = family.principal_id
		LEFT JOIN system.tenant_memberships membership ON membership.id = family.tenant_membership_id
		LEFT JOIN system.tenants tenant ON tenant.id = membership.tenant_id
		WHERE ticket.token_hash = ?
	`, tokenHash).Scan(&row)
	if result.Error != nil {
		return nil, wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return nil, commonapi.ErrNotFound
	}
	return row.snapshot(), nil
}

func (r *Repository) GetDelegatedAccessTokenAuthSnapshot(
	ctx context.Context,
	tokenHash string,
) (*SessionCredentialAuthSnapshot, error) {
	var row credentialSnapshotRow
	result := r.db.WithContext(ctx).Raw(`
		SELECT
			delegated.id AS credential_id,
			source.family_id AS credential_family_id,
			delegated.expires_at AS credential_expires_at,
			delegated.revoked_at AS credential_revoked_at,
			delegated.created_at AS credential_created_at,
			delegated.audience AS credential_owner,
			delegated.scopes AS credential_scopes,
			delegated.agent_run_id AS credential_agent_run_id,
			delegated.tool_call_id AS credential_tool_call_id,
			source.id AS source_access_token_id,
			source.expires_at AS source_access_token_expires_at,
			source.revoked_at AS source_access_token_revoked_at,
			source.created_at AS source_access_token_created_at,
			family.principal_id AS family_principal_id,
			family.context_type AS family_context_type,
			family.tenant_membership_id AS family_tenant_membership_id,
			family.issued_authorization_version AS family_authorization_version,
			family.client_id AS family_client_id,
			family.auth_type AS family_auth_type,
			family.audiences AS family_audiences,
			family.scopes AS family_scopes,
			family.authentication_methods AS family_authentication_methods,
			family.assurance_level AS family_assurance_level,
			family.authenticated_at AS family_authenticated_at,
			family.step_up_expires_at AS family_step_up_expires_at,
			family.expires_at AS family_expires_at,
			family.revoked_at AS family_revoked_at,
			principal.principal_type,
			principal.status AS principal_status,
			principal.security_locked,
			principal.authorization_version AS principal_authorization_version,
			membership.id AS tenant_membership_id,
			membership.tenant_id,
			membership.status AS tenant_membership_status,
			membership.joined_at AS tenant_membership_joined_at,
			membership.expires_at AS tenant_membership_expires_at,
			tenant.status AS tenant_status,
			`+r.statementTimeSQL()+` AS database_time`+r.beginObservationSQL()+`
		FROM system.delegated_access_tokens delegated
		JOIN system.access_tokens source ON source.id = delegated.source_access_token_id
		JOIN system.refresh_token_families family ON family.id = source.family_id
		JOIN system.principals principal ON principal.id = family.principal_id
		LEFT JOIN system.tenant_memberships membership ON membership.id = family.tenant_membership_id
		LEFT JOIN system.tenants tenant ON tenant.id = membership.tenant_id
		WHERE delegated.token_hash = ?
	`, tokenHash).Scan(&row)
	if result.Error != nil {
		return nil, wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return nil, commonapi.ErrNotFound
	}
	return row.snapshot(), nil
}

// ListEffectiveOrganizationMemberships reads both membership sets in one
// round trip. UNION ALL avoids multiplying each department path by every group.
func (r *Repository) ListEffectiveOrganizationMemberships(
	ctx context.Context,
	tenantMembershipID int64,
	tenantID int64,
) ([]DepartmentMembershipProjection, []ProjectGroupMembershipProjection, error) {
	rows, err := r.db.WithContext(ctx).Raw(`
		WITH RECURSIVE direct_memberships AS (
			SELECT
				membership.id AS membership_id,
				membership.department_id,
				membership.membership_type,
				membership.relation_role,
				department.parent_id
			FROM system.department_memberships membership
			JOIN system.departments department
			  ON department.id = membership.department_id
			 AND department.tenant_id = membership.tenant_id
			WHERE membership.tenant_membership_id = ?
			  AND membership.tenant_id = ?
			  AND membership.status = 'active'
			  AND department.status = 'active'
		), ancestors AS (
			SELECT direct.department_id AS origin_id, parent.id AS ancestor_id, parent.parent_id, 1 AS depth
			FROM direct_memberships direct
			JOIN system.departments parent ON parent.id = direct.parent_id AND parent.tenant_id = ?
			UNION ALL
			SELECT ancestor.origin_id, parent.id, parent.parent_id, ancestor.depth + 1
			FROM ancestors ancestor
			JOIN system.departments parent ON parent.id = ancestor.parent_id AND parent.tenant_id = ?
		)
		SELECT
			0 AS is_project,
			direct.membership_id,
			direct.department_id AS target_id,
			direct.membership_type,
			direct.relation_role,
			ancestor.ancestor_id,
			ancestor.depth AS path_depth
		FROM direct_memberships direct
		LEFT JOIN ancestors ancestor ON ancestor.origin_id = direct.department_id
		UNION ALL
		SELECT
			1, membership.id, membership.project_group_id, '',
			membership.relation_role, NULL, NULL
		FROM system.project_group_memberships membership
		JOIN system.project_groups project_group
		  ON project_group.id = membership.project_group_id
		 AND project_group.tenant_id = membership.tenant_id
		WHERE membership.tenant_membership_id = ?
		  AND membership.tenant_id = ?
		  AND membership.status = 'active'
		  AND project_group.status = 'active'
		ORDER BY is_project, target_id, membership_id, path_depth DESC
	`, tenantMembershipID, tenantID, tenantID, tenantID, tenantMembershipID, tenantID).Rows()
	if err != nil {
		return nil, nil, wrapRepositoryError(err)
	}
	defer rows.Close()
	var departments []DepartmentMembershipProjection
	var groups []ProjectGroupMembershipProjection
	for rows.Next() {
		var isProject bool
		var membershipID, targetID int64
		var membershipType, role string
		var ancestor, depth sql.NullInt64
		if err := rows.Scan(&isProject, &membershipID, &targetID, &membershipType, &role, &ancestor, &depth); err != nil {
			return nil, nil, wrapRepositoryError(err)
		}
		if isProject {
			groups = append(groups, ProjectGroupMembershipProjection{
				MembershipID: membershipID, ProjectGroupID: targetID, RelationRole: role,
			})
			continue
		}
		if len(departments) == 0 || departments[len(departments)-1].MembershipID != membershipID {
			departments = append(departments, DepartmentMembershipProjection{
				MembershipID: membershipID, DepartmentID: targetID, MembershipType: membershipType,
				RelationRole: role, AncestorIDs: []int64{},
			})
		}
		if ancestor.Valid {
			current := &departments[len(departments)-1]
			current.AncestorIDs = append(current.AncestorIDs, ancestor.Int64)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, wrapRepositoryError(err)
	}
	return departments, groups, nil
}

func (r *Repository) ListEffectiveRoleAssignmentPermissions(
	ctx context.Context,
	principalID int64,
	principalType PrincipalType,
	contextType ContextType,
	tenantID *int64,
	tenantMembershipID *int64,
	at time.Time,
) ([]RoleAssignmentPermissionProjection, error) {
	grouped := r.db.Dialector.Name() == "postgres"
	keys := "permission.permission_key"
	permissions := "system.permissions"
	if grouped {
		keys = "array_agg(permission.permission_key ORDER BY permission.permission_key) AS permission_keys"
		permissions = "active_permissions"
	}
	principalAllowed := "? = ANY(role.allowed_principal_types)"
	if r.db.Dialector.Name() == "mysql" {
		principalAllowed = "JSON_CONTAINS(role.allowed_principal_types, JSON_QUOTE(?))"
	}
	query := `
		SELECT
			assignment.id AS assignment_id,
			role.role_key,
			assignment.scope_type,
			assignment.tenant_id,
			assignment.source_type,
			assignment.valid_from,
			assignment.valid_until,
			` + keys + `
		FROM system.role_assignments assignment
		JOIN system.roles role ON role.id = assignment.role_id
		JOIN system.role_permissions role_permission ON role_permission.role_id = role.id
		JOIN ` + permissions + ` permission ON permission.id = role_permission.permission_id
		WHERE assignment.principal_id = ?
		  AND assignment.status = 'active'
		  AND assignment.valid_from <= ?
		  AND (assignment.valid_until IS NULL OR assignment.valid_until > ?)
		  AND role.status = 'active'
		  AND ` + principalAllowed + `
	`
	arguments := []any{principalID, at, at, principalType}
	if contextType == ContextTypePlatform {
		query += ` AND assignment.scope_type = 'platform' `
	} else if contextType == ContextTypeTenant && tenantID != nil && tenantMembershipID != nil {
		query += `
			AND assignment.tenant_id = ?
			AND assignment.scope_type = 'tenant'
		`
		arguments = append(arguments, *tenantID)
	} else {
		return nil, commonapi.ErrBadRequest
	}
	// Each request selects one scope and (for tenant requests) one tenant.
	// Send the repeated assignment metadata once per assignment on PostgreSQL.
	var rows []RoleAssignmentPermissionProjection
	if grouped {
		// Read the permission catalog once in this statement's snapshot.
		// Otherwise large roles can trigger one primary-key lookup per binding.
		query = `WITH active_permissions AS MATERIALIZED (
			SELECT id, permission_key FROM system.permissions WHERE status = 'active'
		)` + query
		query += ` GROUP BY assignment.id, role.role_key ORDER BY role.role_key, assignment.id`
		var groups []struct {
			RoleAssignmentPermissionProjection `gorm:"embedded"`
			PermissionKeys                     pq.StringArray `gorm:"type:text[]"`
		}
		if err := r.db.WithContext(ctx).Raw(query, arguments...).Scan(&groups).Error; err != nil {
			return nil, wrapRepositoryError(err)
		}
		if len(groups) == 0 {
			return nil, nil
		}
		count := 0
		for _, group := range groups {
			count += len(group.PermissionKeys)
		}
		rows = make([]RoleAssignmentPermissionProjection, 0, count)
		for _, group := range groups {
			for _, key := range group.PermissionKeys {
				row := group.RoleAssignmentPermissionProjection
				row.PermissionKey = key
				rows = append(rows, row)
			}
		}
		return rows, nil
	}
	query += ` AND permission.status = 'active' ORDER BY role.role_key, assignment.id, permission.permission_key`
	if err := r.db.WithContext(ctx).Raw(query, arguments...).Scan(&rows).Error; err != nil {
		return nil, wrapRepositoryError(err)
	}
	return rows, nil
}
