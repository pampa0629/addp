package iam

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	commonrepo "github.com/addp/common/repository"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Repository struct {
	db               *gorm.DB
	observeSlowBegin bool
}

func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Transaction(ctx context.Context, operation func(*Repository) error) error {
	if operation == nil {
		return fmt.Errorf("%w: transaction operation is required", commonapi.ErrBadRequest)
	}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return operation(NewRepository(tx))
	})
	return wrapRepositoryError(err)
}

func (r *Repository) ReadOnlyRepeatableReadTransaction(
	ctx context.Context,
	operation func(*Repository) error,
) error {
	if operation == nil {
		return fmt.Errorf("%w: transaction operation is required", commonapi.ErrBadRequest)
	}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return operation(NewRepository(tx))
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return wrapRepositoryError(err)
}

func (r *Repository) CreatePrincipal(ctx context.Context, principal *Principal) error {
	if principal == nil {
		return fmt.Errorf("%w: principal is required", commonapi.ErrBadRequest)
	}
	if database.IsOceanBase(r.db) && principal.PrincipalType == PrincipalTypeUser {
		err := r.db.WithContext(ctx).Raw("CALL system.create_iam_user_principal()").Row().Scan(&principal.ID)
		if err == nil {
			principal.AuthorizationVersion = 1
		}
		return wrapRepositoryError(err)
	}
	return r.createPrincipal(ctx, principal)
}

func (r *Repository) createPrincipal(ctx context.Context, principal *Principal) error {
	return wrapRepositoryError(r.db.WithContext(ctx).Create(principal).Error)
}

func (r *Repository) CreateUser(ctx context.Context, user *User) error {
	if user == nil {
		return fmt.Errorf("%w: user is required", commonapi.ErrBadRequest)
	}
	return wrapRepositoryError(r.db.WithContext(ctx).Create(user).Error)
}

func (r *Repository) CreateLocalAccount(ctx context.Context, account *LocalAccount) error {
	if account == nil {
		return fmt.Errorf("%w: local account is required", commonapi.ErrBadRequest)
	}
	normalized, err := NormalizeUsername(account.Username)
	if err != nil {
		return err
	}
	account.NormalizedUsername = normalized
	return wrapRepositoryError(r.db.WithContext(ctx).Create(account).Error)
}

func (r *Repository) CreateMFACredential(ctx context.Context, credential *MFACredential) error {
	if credential == nil {
		return fmt.Errorf("%w: MFA credential is required", commonapi.ErrBadRequest)
	}
	return wrapRepositoryError(r.db.WithContext(ctx).Create(credential).Error)
}

func (r *Repository) HasActiveMFACredential(ctx context.Context, userID int64) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&MFACredential{}).
		Where("user_id = ? AND method = ? AND status = ?", userID, "totp", MFACredentialStatusActive).
		Count(&count).Error
	return count > 0, wrapRepositoryError(err)
}

func (r *Repository) LockActiveMFACredential(ctx context.Context, userID int64) (*MFACredential, error) {
	var credential MFACredential
	err := r.db.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("user_id = ? AND method = ? AND status = ?", userID, "totp", MFACredentialStatusActive).
		Take(&credential).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &credential, nil
}

func (r *Repository) UpdateMFALastAcceptedCounter(ctx context.Context, credentialID, counter int64) error {
	result := r.db.WithContext(ctx).Model(&MFACredential{}).
		Where("id = ? AND (last_accepted_counter IS NULL OR last_accepted_counter < ?)", credentialID, counter).
		Update("last_accepted_counter", counter)
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return commonapi.ErrUnauthorized
	}
	return nil
}

func (r *Repository) CreateMFAChallenge(ctx context.Context, challenge *MFAChallenge) error {
	if challenge == nil {
		return fmt.Errorf("%w: MFA challenge is required", commonapi.ErrBadRequest)
	}
	return wrapRepositoryError(r.db.WithContext(ctx).Create(challenge).Error)
}

func (r *Repository) GetMFAChallengeByHash(ctx context.Context, tokenHash string) (*MFAChallenge, error) {
	var challenge MFAChallenge
	if err := r.db.WithContext(ctx).Where("token_hash = ?", tokenHash).Take(&challenge).Error; err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &challenge, nil
}

func (r *Repository) LockMFAChallengeByHash(ctx context.Context, tokenHash string) (*MFAChallenge, error) {
	var challenge MFAChallenge
	err := r.db.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("token_hash = ?", tokenHash).
		Take(&challenge).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &challenge, nil
}

func (r *Repository) RecordMFAChallengeFailure(ctx context.Context, challengeID int64, consume bool, now time.Time) error {
	updates := map[string]any{"failed_attempts": gorm.Expr("failed_attempts + 1")}
	if consume {
		updates["consumed_at"] = now
	}
	result := r.db.WithContext(ctx).Model(&MFAChallenge{}).
		Where("id = ? AND consumed_at IS NULL AND failed_attempts < 5", challengeID).
		Updates(updates)
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return commonapi.ErrUnauthorized
	}
	return nil
}

func (r *Repository) ConsumeMFAChallenge(ctx context.Context, challengeID int64, now time.Time) error {
	result := r.db.WithContext(ctx).Model(&MFAChallenge{}).
		Where("id = ? AND consumed_at IS NULL", challengeID).
		Update("consumed_at", now)
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return commonapi.ErrUnauthorized
	}
	return nil
}

func (r *Repository) CreateMFAEnrollment(ctx context.Context, enrollment *MFAEnrollment) error {
	if enrollment == nil {
		return fmt.Errorf("%w: MFA enrollment is required", commonapi.ErrBadRequest)
	}
	return wrapRepositoryError(r.db.WithContext(ctx).Create(enrollment).Error)
}

func (r *Repository) GetMFAEnrollmentByHash(ctx context.Context, tokenHash string) (*MFAEnrollment, error) {
	var enrollment MFAEnrollment
	if err := r.db.WithContext(ctx).Where("token_hash = ?", tokenHash).Take(&enrollment).Error; err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &enrollment, nil
}

func (r *Repository) LockMFAEnrollmentByHash(ctx context.Context, tokenHash string) (*MFAEnrollment, error) {
	var enrollment MFAEnrollment
	err := r.db.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("token_hash = ?", tokenHash).
		Take(&enrollment).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &enrollment, nil
}

func (r *Repository) RecordMFAEnrollmentFailure(ctx context.Context, enrollmentID int64, consume bool, now time.Time) error {
	updates := map[string]any{"failed_attempts": gorm.Expr("failed_attempts + 1")}
	if consume {
		updates["consumed_at"] = now
	}
	result := r.db.WithContext(ctx).Model(&MFAEnrollment{}).
		Where("id = ? AND consumed_at IS NULL AND failed_attempts < 5", enrollmentID).
		Updates(updates)
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return commonapi.ErrUnauthorized
	}
	return nil
}

func (r *Repository) ConsumeMFAEnrollment(ctx context.Context, enrollmentID int64, now time.Time) error {
	result := r.db.WithContext(ctx).Model(&MFAEnrollment{}).
		Where("id = ? AND consumed_at IS NULL", enrollmentID).
		Update("consumed_at", now)
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return commonapi.ErrUnauthorized
	}
	return nil
}

// Prepare uses the singleton primary key under read committed. Apply takes an
// InnoDB next-key lock before checking that the first user can still be created.
func (r *Repository) bootstrapTransaction(ctx context.Context, isolation sql.IsolationLevel, operation func(*Repository) error) error {
	if r.db.Dialector.Name() != "mysql" {
		return r.Transaction(ctx, operation)
	}
	return wrapRepositoryError(r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return operation(NewRepository(tx)) }, &sql.TxOptions{Isolation: isolation}))
}

func (r *Repository) LockIAMBootstrapTable(ctx context.Context) error {
	if r.db.Dialector.Name() == "mysql" {
		return nil
	} // Concurrent prepares serialize on the singleton INSERT.
	return wrapRepositoryError(r.db.WithContext(ctx).
		Exec("LOCK TABLE system.iam_bootstrap_state IN EXCLUSIVE MODE").Error)
}

func (r *Repository) LockIAMBootstrapPrincipalWrites(ctx context.Context) error {
	// OceanBase online User creation locks the same already-locked bootstrap singleton.
	if database.IsOceanBase(r.db) {
		return nil
	}
	if r.db.Dialector.Name() == "mysql" {
		var found []int64
		return wrapRepositoryError(r.db.WithContext(ctx).Raw("SELECT id FROM system.principals WHERE principal_type='user' LIMIT 1 FOR SHARE").Scan(&found).Error)
	}
	return wrapRepositoryError(r.db.WithContext(ctx).
		Exec("LOCK TABLE system.principals IN SHARE MODE").Error)
}

func (r *Repository) CreateIAMBootstrapState(ctx context.Context, state *IAMBootstrapState) error {
	if state == nil {
		return fmt.Errorf("%w: IAM bootstrap state is required", commonapi.ErrBadRequest)
	}
	return wrapRepositoryError(r.db.WithContext(ctx).Create(state).Error)
}

func (r *Repository) LockIAMBootstrapState(ctx context.Context) (*IAMBootstrapState, error) {
	var state IAMBootstrapState
	result := r.db.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("singleton = true").
		Limit(1).
		Find(&state)
	if result.Error != nil {
		return nil, wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return nil, commonapi.ErrNotFound
	}
	return &state, nil
}

func (r *Repository) CompleteIAMBootstrap(ctx context.Context, completedAt time.Time) error {
	result := r.db.WithContext(ctx).Model(&IAMBootstrapState{}).
		Where("singleton = true AND status = ? AND secret_hash IS NOT NULL", IAMBootstrapStatusPrepared).
		Updates(map[string]any{
			"status": IAMBootstrapStatusCompleted, "secret_hash": nil, "completed_at": completedAt,
		})
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return commonapi.ErrConflict
	}
	return nil
}

func (r *Repository) CountIAMBootstrapBlockingUserFacts(ctx context.Context) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Raw(`
		SELECT count(*)
		FROM system.principals
		WHERE principal_type = 'user'
	`).Scan(&count).Error
	return count, wrapRepositoryError(err)
}

func (r *Repository) CreateBootstrapRoleAssignment(
	ctx context.Context,
	principalID int64,
	roleKey string,
	reason string,
	validFrom time.Time,
) (int64, error) {
	if r.db.Dialector.Name() == "mysql" {
		var roleID int64
		err := r.db.WithContext(ctx).Raw("SELECT id FROM system.roles WHERE role_key=? AND role_type='platform_builtin' AND status='active'", roleKey).Row().Scan(&roleID)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, fmt.Errorf("%w: bootstrap role does not exist", commonapi.ErrBadRequest)
		}
		if err != nil {
			return 0, wrapRepositoryError(err)
		}
		result, err := r.db.Statement.ConnPool.ExecContext(ctx, `INSERT INTO system.role_assignments (principal_id,role_id,scope_type,status,valid_from,source_type,grant_reason)
			VALUES (?,?,'platform','active',?,'bootstrap',?)`, principalID, roleID, validFrom, reason)
		if err != nil {
			return 0, wrapRepositoryError(err)
		}
		return result.LastInsertId()
	}
	var assignmentID int64
	err := r.db.WithContext(ctx).Raw(`
		INSERT INTO system.role_assignments
		    (principal_id, role_id, scope_type, status, valid_from, source_type, grant_reason)
		SELECT ?, role.id, 'platform', 'active', ?, 'bootstrap', ?
		FROM system.roles role
		WHERE role.role_key = ?
		  AND role.role_type = 'platform_builtin'
		  AND role.status = 'active'
		RETURNING id
	`, principalID, validFrom, reason, roleKey).Scan(&assignmentID).Error
	if err != nil {
		return 0, wrapRepositoryError(err)
	}
	if assignmentID <= 0 {
		return 0, fmt.Errorf("%w: bootstrap role does not exist", commonapi.ErrBadRequest)
	}
	return assignmentID, nil
}

func (r *Repository) CreateTenant(ctx context.Context, tenant *Tenant) error {
	if tenant == nil {
		return fmt.Errorf("%w: tenant is required", commonapi.ErrBadRequest)
	}
	normalized, err := NormalizeTenantCode(tenant.Code)
	if err != nil {
		return err
	}
	tenant.Code = normalized
	if database.IsOceanBase(r.db) {
		return wrapRepositoryError(r.db.WithContext(ctx).Raw("CALL system.create_iam_tenant(?,?,?)",
			tenant.Code, tenant.Name, tenant.Description).Row().Scan(&tenant.ID))
	}
	return wrapRepositoryError(r.db.WithContext(ctx).Create(tenant).Error)
}

func (r *Repository) CreateTenantMembership(ctx context.Context, membership *TenantMembership) error {
	if membership == nil {
		return fmt.Errorf("%w: tenant membership is required", commonapi.ErrBadRequest)
	}
	return wrapRepositoryError(r.db.WithContext(ctx).Create(membership).Error)
}

func (r *Repository) CreateAuditLog(ctx context.Context, auditLog *AuditLog) error {
	if auditLog == nil {
		return fmt.Errorf("%w: audit log is required", commonapi.ErrBadRequest)
	}
	db := r.db.WithContext(ctx)
	// AuditLog is a single INSERT with no associations. PostgreSQL commits it
	// atomically, including its triggers. Never detach a caller-owned transaction.
	if _, standalone := db.Statement.ConnPool.(*sql.DB); standalone && db.Dialector.Name() == "postgres" {
		db = db.Session(&gorm.Session{SkipDefaultTransaction: true})
	}
	return wrapRepositoryError(db.Create(auditLog).Error)
}

func (r *Repository) CreateContextSelectionTicket(
	ctx context.Context,
	ticket *ContextSelectionTicket,
) error {
	if ticket == nil {
		return fmt.Errorf("%w: context selection ticket is required", commonapi.ErrBadRequest)
	}
	return wrapRepositoryError(r.db.WithContext(ctx).Create(ticket).Error)
}

func (r *Repository) CreateContextSelectionOption(
	ctx context.Context,
	option *ContextSelectionOption,
) error {
	if option == nil {
		return fmt.Errorf("%w: context selection option is required", commonapi.ErrBadRequest)
	}
	return wrapRepositoryError(r.db.WithContext(ctx).Create(option).Error)
}

func (r *Repository) CreateRefreshTokenFamily(ctx context.Context, family *RefreshTokenFamily) error {
	if family == nil {
		return fmt.Errorf("%w: refresh token family is required", commonapi.ErrBadRequest)
	}
	return wrapRepositoryError(r.db.WithContext(ctx).Create(family).Error)
}

func (r *Repository) CreateAccessToken(ctx context.Context, token *AccessToken) error {
	if token == nil {
		return fmt.Errorf("%w: access token is required", commonapi.ErrBadRequest)
	}
	return wrapRepositoryError(r.db.WithContext(ctx).Create(token).Error)
}

func (r *Repository) CreateRefreshToken(ctx context.Context, token *RefreshToken) error {
	if token == nil {
		return fmt.Errorf("%w: refresh token is required", commonapi.ErrBadRequest)
	}
	return wrapRepositoryError(r.db.WithContext(ctx).Create(token).Error)
}

func (r *Repository) CreateResourceAccessTicket(
	ctx context.Context,
	ticket *ResourceAccessTicket,
) error {
	if ticket == nil {
		return fmt.Errorf("%w: resource access ticket is required", commonapi.ErrBadRequest)
	}
	return wrapRepositoryError(r.db.WithContext(ctx).Create(ticket).Error)
}

func (r *Repository) CreateDelegatedAccessToken(
	ctx context.Context,
	token *DelegatedAccessToken,
) error {
	if token == nil {
		return fmt.Errorf("%w: delegated access token is required", commonapi.ErrBadRequest)
	}
	err := r.db.WithContext(ctx).Create(token).Error
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) && postgresError.Code == "23505" &&
		postgresError.ConstraintName == "delegated_access_tokens_agent_run_id_tool_call_id_key" {
		return ErrDelegationConflict
	}
	return wrapRepositoryError(err)
}

func (r *Repository) CreateExecutionAuthorization(
	ctx context.Context,
	authorization *ExecutionAuthorization,
	accesses []ExecutionAuthorizationEngineAccess,
) error {
	if authorization == nil {
		return fmt.Errorf("%w: execution authorization is required", commonapi.ErrBadRequest)
	}
	if authorization.DevelopFileScope != nil {
		if authorization.DevelopFileScope.Validate() != nil || authorization.Audience != "develop" || authorization.SourceType != "user" || authorization.SourceReadScope != nil || authorization.InternalTask != nil || authorization.CleanupScope != nil || authorization.SourceDefinitionID != nil || authorization.SourceDefinitionVersion != nil || authorization.SourceNotebookSessionAuthorizationID != nil || authorization.SourceExecutionAttempt != nil || authorization.SourceExecutionLeaseToken != nil {
			return fmt.Errorf("%w: invalid Develop file authorization purpose", commonapi.ErrBadRequest)
		}
		expected := developFileAccessRows(authorization.DevelopFileScope)
		if len(expected) != len(accesses) {
			return commonapi.ErrBadRequest
		}
		for i := range expected {
			if expected[i].EngineID != accesses[i].EngineID || len(accesses[i].Effects) != 1 || accesses[i].Effects[0] != "read" {
				return commonapi.ErrBadRequest
			}
		}
	}
	purposes := 0
	if len(accesses) > 0 {
		purposes++
	}
	if authorization.InternalTask != nil {
		purposes++
	}
	if authorization.CleanupScope != nil {
		purposes++
	}
	if purposes != 1 || (authorization.Audience == "cleanup") != (authorization.CleanupScope != nil) ||
		(authorization.CleanupScope != nil && (authorization.CleanupScope.Validate() != nil || authorization.SourceReadScope != nil)) {
		return fmt.Errorf("%w: exactly one execution authorization purpose is required", commonapi.ErrBadRequest)
	}
	if authorization.Audience == "knowledge" {
		if authorization.SourceType != "user" || authorization.SourceExecutionAttempt != nil || authorization.SourceExecutionLeaseToken != nil || authorization.SourceNotebookSessionAuthorizationID != nil || !validKnowledgeAccesses(authorization.SourceReadScope, accesses) {
			return commonapi.ErrBadRequest
		}
	} else if authorization.Audience == "manager" || authorization.SourceReadScope != nil {
		targets, scopeErr := authorization.SourceReadScope.Targets()
		expectedAudience := "manager"
		if authorization.SourceReadScope.FileGDB() != nil || authorization.SourceReadScope.Object() != nil {
			expectedAudience = "transfer"
		}
		expectedCount := 1
		if object := authorization.SourceReadScope.Object(); object != nil {
			expectedCount = 2
			if len(accesses) != 2 || accesses[1].EngineID != int64(object.TargetEngineID) || len(accesses[1].Effects) != 1 || accesses[1].Effects[0] != "write" {
				return commonapi.ErrBadRequest
			}
		}
		if authorization.SourceReadScope == nil || authorization.SourceReadScope.knowledge != nil || authorization.Audience != expectedAudience || authorization.InternalTask != nil ||
			scopeErr != nil || len(targets) == 0 || len(accesses) != expectedCount ||
			accesses[0].EngineID != int64(targets[0].EngineID) ||
			len(accesses[0].Effects) != 1 || accesses[0].Effects[0] != "read" {
			return fmt.Errorf("%w: complete Manager source boundary is required", commonapi.ErrBadRequest)
		}
	}
	err := r.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		if createErr := db.Create(authorization).Error; createErr != nil {
			if db.Dialector.Name() == "mysql" {
				mysqlError := platformmysql.Diagnostic(createErr)
				if errors.Is(createErr, gorm.ErrDuplicatedKey) ||
					(mysqlError != nil && mysqlError.Number == 1062) {
					return ErrExecutionAuthorizationConflict
				}
				if mysqlError != nil && mysqlError.Number == 3819 {
					return fmt.Errorf("%w: invalid execution authorization boundary", commonapi.ErrBadRequest)
				}
			}
			var postgresError *pgconn.PgError
			if errors.As(createErr, &postgresError) && postgresError.Code == "23505" &&
				(postgresError.ConstraintName == "execution_authorizations_audience_execution_id_key" ||
					postgresError.ConstraintName == "uq_execution_authorizations_static_execution" ||
					postgresError.ConstraintName == "uq_execution_authorizations_execution_attempt") {
				return ErrExecutionAuthorizationConflict
			}
			return createErr
		}
		for index := range accesses {
			accesses[index].AuthorizationID = authorization.ID
		}
		if len(accesses) > 0 {
			if createErr := db.Create(&accesses).Error; createErr != nil {
				return createErr
			}
		}
		sealedAt := authorization.CreatedAt
		result := db.Model(&ExecutionAuthorization{}).
			Where("id = ? AND sealed_at IS NULL", authorization.ID).
			Update("sealed_at", sealedAt)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("%w: execution authorization sealing failed", commonapi.ErrConflict)
		}
		authorization.SealedAt = &sealedAt
		return nil
	})
	return wrapRepositoryError(err)
}

func (r *Repository) GetExecutionAuthorizationEngineAccess(
	ctx context.Context,
	authorizationID int64,
	engineID int64,
) (*ExecutionAuthorizationEngineAccess, error) {
	var access ExecutionAuthorizationEngineAccess
	if authorizationID <= 0 || engineID <= 0 {
		return nil, commonapi.ErrNotFound
	}
	err := r.db.WithContext(ctx).
		Where("authorization_id = ? AND engine_id = ?", authorizationID, engineID).
		First(&access).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &access, nil
}

func (r *Repository) ExecutionAuthorizationLeaseCurrent(
	ctx context.Context,
	authorization *ExecutionAuthorization,
) (bool, error) {
	if authorization == nil || authorization.ExecutionID == uuid.Nil || authorization.SourceExecutionAttempt == nil ||
		authorization.SourceExecutionLeaseToken == nil || *authorization.SourceExecutionAttempt <= 0 ||
		*authorization.SourceExecutionLeaseToken == uuid.Nil || strings.TrimSpace(authorization.Audience) == "" {
		return false, commonapi.ErrBadRequest
	}
	if authorization.Audience == execution.AudienceTransfer {
		_, err := r.transferAuthorizationLease(ctx, authorization)
		if errors.Is(err, commonapi.ErrNotFound) || errors.Is(err, ErrExecutionAuthorizationUnavailable) {
			return false, nil
		}
		return err == nil, err
	}
	var current bool
	err := r.db.WithContext(ctx).Raw(fmt.Sprintf(`
		SELECT EXISTS (
			SELECT 1
			FROM common.task_executions child
			JOIN common.task_executions parent
			  ON parent.execution_id = child.parent_execution_id
			 AND parent.tenant_id = child.tenant_id
			WHERE child.execution_id = ?
			  AND child.tenant_id = ?
			  AND child.module = ?
			  AND child.status = 'running'
			  AND child.attempt = ?
			  AND child.lease_token = ?
			  AND child.lease_expires_at > %s
			  AND parent.module = 'orchestrator'
			  AND parent.actor_principal_id = child.actor_principal_id
			  AND parent.actor_tenant_membership_id = child.actor_tenant_membership_id
			  AND parent.issued_authorization_version = child.issued_authorization_version
			  AND parent.status = 'running'
			  AND child.actor_principal_id = ?
			  AND child.actor_tenant_membership_id = ?
			  AND child.issued_authorization_version = ?
		)
	`, r.statementTimeSQL()), authorization.ExecutionID, authorization.TenantID, authorization.Audience,
		*authorization.SourceExecutionAttempt, *authorization.SourceExecutionLeaseToken,
		authorization.ActorPrincipalID, authorization.TenantMembershipID,
		authorization.IssuedAuthorizationVersion).Scan(&current).Error
	return current, wrapRepositoryError(err)
}

func (r *Repository) GetExecutionAuthorization(
	ctx context.Context,
	authorizationID int64,
) (*ExecutionAuthorization, error) {
	var authorization ExecutionAuthorization
	if authorizationID <= 0 {
		return nil, commonapi.ErrNotFound
	}
	if err := r.db.WithContext(ctx).First(&authorization, authorizationID).Error; err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &authorization, nil
}

func (r *Repository) LockExecutionAuthorization(
	ctx context.Context,
	authorizationID int64,
) (*ExecutionAuthorization, error) {
	var authorization ExecutionAuthorization
	if authorizationID <= 0 {
		return nil, commonapi.ErrNotFound
	}
	err := r.db.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		First(&authorization, authorizationID).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &authorization, nil
}

func (r *Repository) CreateNotebookSessionAuthorization(
	ctx context.Context,
	authorization *NotebookSessionAuthorization,
) error {
	if authorization == nil {
		return fmt.Errorf("%w: notebook session authorization is required", commonapi.ErrBadRequest)
	}
	err := r.db.WithContext(ctx).Create(authorization).Error
	if translator, ok := r.db.Dialector.(gorm.ErrorTranslator); err != nil && ok && errors.Is(translator.Translate(err), gorm.ErrDuplicatedKey) {
		return ErrNotebookSessionAuthorizationConflict
	}
	return wrapRepositoryError(err)
}

func (r *Repository) LockNotebookSessionAuthorization(
	ctx context.Context,
	authorizationID uuid.UUID,
) (*NotebookSessionAuthorization, error) {
	if authorizationID == uuid.Nil {
		return nil, commonapi.ErrNotFound
	}
	var authorization NotebookSessionAuthorization
	err := r.db.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", authorizationID).
		Take(&authorization).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &authorization, nil
}

func (r *Repository) GetNotebookSessionAuthorization(
	ctx context.Context,
	authorizationID uuid.UUID,
) (*NotebookSessionAuthorization, error) {
	if authorizationID == uuid.Nil {
		return nil, commonapi.ErrNotFound
	}
	var authorization NotebookSessionAuthorization
	if err := r.db.WithContext(ctx).
		Where("id = ?", authorizationID).
		Take(&authorization).Error; err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &authorization, nil
}

// RevokeNotebookSessionAuthorization is intentionally idempotent and does not
// reveal whether a UUID belongs to another Tenant or Session.
func (r *Repository) RevokeNotebookSessionAuthorization(
	ctx context.Context,
	authorizationID, sessionID uuid.UUID,
	tenantID int64,
	revokedAt time.Time,
	reason string,
) error {
	if authorizationID == uuid.Nil || sessionID == uuid.Nil || tenantID <= 0 ||
		strings.TrimSpace(reason) == "" {
		return fmt.Errorf("%w: invalid notebook session authorization revocation", commonapi.ErrBadRequest)
	}
	return wrapRepositoryError(r.db.WithContext(ctx).
		Model(&NotebookSessionAuthorization{}).
		Where("id = ? AND session_id = ? AND tenant_id = ? AND revoked_at IS NULL", authorizationID, sessionID, tenantID).
		Updates(map[string]any{"revoked_at": revokedAt, "revoked_reason": reason}).Error)
}

func (r *Repository) FindExecutionAuthorization(
	ctx context.Context,
	audience string,
	executionID uuid.UUID,
) (*ExecutionAuthorization, error) {
	var authorization ExecutionAuthorization
	if executionID == uuid.Nil || strings.TrimSpace(audience) == "" {
		return nil, commonapi.ErrNotFound
	}
	if err := r.db.WithContext(ctx).
		Where("audience = ? AND execution_id = ?", audience, executionID).
		Take(&authorization).Error; err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &authorization, nil
}

func (r *Repository) ExecutionAuthorizationEngineAvailable(
	ctx context.Context,
	tenantID int64,
	engineID int64,
) (bool, error) {
	if tenantID <= 0 || engineID <= 0 {
		return false, commonapi.ErrBadRequest
	}
	var available bool
	err := r.db.WithContext(ctx).Raw(`
		SELECT EXISTS (
			SELECT 1
			FROM system.engines engine
			WHERE engine.id = ?
			  AND engine.lifecycle_state = 'active'
			  AND engine.connection_status = 'online'
			  AND (
				  engine.tenant_id = ?
				  OR (engine.tenant_id IS NULL AND engine.is_builtin = true)
			  )
		)
	`, engineID, tenantID).Scan(&available).Error
	return available, wrapRepositoryError(err)
}

type ExecutionAuthorizationProvenance struct {
	ParentExecutionID          uuid.UUID `gorm:"column:parent_execution_id"`
	ExecutionID                uuid.UUID `gorm:"column:execution_id"`
	TenantID                   int64     `gorm:"column:tenant_id"`
	ActorPrincipalID           int64     `gorm:"column:actor_principal_id"`
	ActorTenantMembershipID    int64     `gorm:"column:actor_tenant_membership_id"`
	IssuedAuthorizationVersion int64     `gorm:"column:issued_authorization_version"`
	LeaseExpiresAt             time.Time
}

func (r *Repository) GetExecutionAuthorizationProvenance(
	ctx context.Context,
	parentExecutionID uuid.UUID,
	executionID uuid.UUID,
	audience string,
	attempt int,
	leaseToken uuid.UUID,
) (*ExecutionAuthorizationProvenance, error) {
	hasAttempt := attempt != 0
	hasLeaseToken := leaseToken != uuid.Nil
	if parentExecutionID == uuid.Nil || executionID == uuid.Nil || strings.TrimSpace(audience) == "" ||
		hasAttempt != hasLeaseToken || attempt < 0 {
		return nil, commonapi.ErrBadRequest
	}
	if audience == execution.AudienceTransfer {
		row, err := r.transferLease(ctx, executionID, attempt, leaseToken)
		if err != nil {
			return nil, err
		}
		if row.ParentExecutionID != parentExecutionID {
			return nil, commonapi.ErrNotFound
		}
		return &row.ExecutionAuthorizationProvenance, nil
	}
	executionStatePredicate := "child.status = 'pending'"
	queryArgs := []interface{}{parentExecutionID, executionID, audience}
	if hasAttempt {
		executionStatePredicate = "child.status = 'running' AND child.attempt = ? AND child.lease_token = ? AND child.lease_expires_at > " + r.statementTimeSQL()
		queryArgs = append(queryArgs, attempt, leaseToken)
	}
	var provenance ExecutionAuthorizationProvenance
	err := r.db.WithContext(ctx).Raw(fmt.Sprintf(`
		SELECT parent.execution_id AS parent_execution_id,
		       child.execution_id,
		       child.tenant_id,
		       child.actor_principal_id,
		       child.actor_tenant_membership_id,
		       child.issued_authorization_version
		FROM common.task_executions child
		JOIN common.task_executions parent
		  ON parent.execution_id = child.parent_execution_id
		 AND parent.tenant_id = child.tenant_id
		WHERE parent.execution_id = ?
		  AND child.execution_id = ?
		  AND parent.module = 'orchestrator'
		  AND child.module = ?
		  AND parent.status = 'running'
		  AND %s
		  AND parent.actor_principal_id = child.actor_principal_id
		  AND parent.actor_tenant_membership_id = child.actor_tenant_membership_id
		  AND parent.issued_authorization_version = child.issued_authorization_version
		  AND child.actor_principal_id IS NOT NULL
		  AND child.actor_tenant_membership_id IS NOT NULL
		  AND child.issued_authorization_version IS NOT NULL
	`, executionStatePredicate), queryArgs...).Take(&provenance).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &provenance, nil
}

func (r *Repository) LockTaskAuthorizationSubject(
	ctx context.Context,
	ownerModule string,
	taskRef uuid.UUID,
) (*TaskAuthorizationSubject, error) {
	var subject TaskAuthorizationSubject
	err := r.db.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("owner_module = ? AND task_ref = ?", ownerModule, taskRef).
		Take(&subject).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &subject, nil
}

func (r *Repository) CreateTaskAuthorizationSubject(
	ctx context.Context,
	subject *TaskAuthorizationSubject,
) error {
	if subject == nil {
		return commonapi.ErrBadRequest
	}
	return wrapRepositoryError(r.db.WithContext(ctx).Create(subject).Error)
}

func (r *Repository) UpdateTaskAuthorizationSubject(
	ctx context.Context,
	subject *TaskAuthorizationSubject,
) error {
	if subject == nil || subject.ID <= 0 {
		return commonapi.ErrBadRequest
	}
	result := r.db.WithContext(ctx).Model(&TaskAuthorizationSubject{}).
		Where("id = ? AND tenant_id = ?", subject.ID, subject.TenantID).
		Updates(map[string]any{
			"definition_hash":       subject.DefinitionHash,
			"principal_id":          subject.PrincipalID,
			"tenant_membership_id":  subject.TenantMembershipID,
			"authorization_version": subject.AuthorizationVersion,
			"authorized_at":         subject.AuthorizedAt,
			"updated_at":            subject.UpdatedAt,
		})
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return commonapi.ErrNotFound
	}
	return nil
}

func (r *Repository) GetTaskAuthorizationSubject(
	ctx context.Context,
	id int64,
) (*TaskAuthorizationSubject, error) {
	var subject TaskAuthorizationSubject
	if id <= 0 {
		return nil, commonapi.ErrNotFound
	}
	if err := r.db.WithContext(ctx).First(&subject, id).Error; err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &subject, nil
}

func (r *Repository) GetRefreshTokenByHash(ctx context.Context, tokenHash string) (*RefreshToken, error) {
	var token RefreshToken
	if err := r.db.WithContext(ctx).Where("token_hash = ?", tokenHash).Take(&token).Error; err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &token, nil
}

func (r *Repository) GetAccessTokenByHash(ctx context.Context, tokenHash string) (*AccessToken, error) {
	var token AccessToken
	if err := r.db.WithContext(ctx).Where("token_hash = ?", tokenHash).Take(&token).Error; err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &token, nil
}

func (r *Repository) GetRefreshTokenFamily(ctx context.Context, familyID int64) (*RefreshTokenFamily, error) {
	var family RefreshTokenFamily
	if err := r.db.WithContext(ctx).First(&family, familyID).Error; err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &family, nil
}

func (r *Repository) LockRefreshTokenFamily(ctx context.Context, familyID int64) (*RefreshTokenFamily, error) {
	var family RefreshTokenFamily
	err := r.db.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		First(&family, familyID).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &family, nil
}

func (r *Repository) AdvanceRefreshTokenFamilyAuthorizationVersion(
	ctx context.Context,
	familyID int64,
	currentVersion int64,
) error {
	result := r.db.WithContext(ctx).Model(&RefreshTokenFamily{}).
		Where("id = ? AND revoked_at IS NULL AND issued_authorization_version < ?", familyID, currentVersion).
		Update("issued_authorization_version", currentVersion)
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("%w: token family authorization version was not advanced", commonapi.ErrConflict)
	}
	return nil
}

func (r *Repository) RefreshTokenFamilyContextIsActive(
	ctx context.Context,
	principal *Principal,
	family *RefreshTokenFamily,
	at time.Time,
) (bool, error) {
	if principal == nil || family == nil || principal.ID != family.PrincipalID ||
		!principal.CanAuthenticate() || !family.ExpiresAt.After(at) || family.RevokedAt != nil {
		return false, nil
	}
	switch family.ContextType {
	case ContextTypePlatform:
		if family.TenantMembershipID != nil {
			return false, nil
		}
		if principal.PrincipalType == PrincipalTypeUser && family.AuthType == "first_party" && family.AssuranceLevel == AssuranceLevelAAL1 {
			return r.platformUserAssuranceAllowed(ctx, principal.ID, family.AssuranceLevel, at)
		}
		if !validPlatformContextAssurance(principal.PrincipalType, family.AssuranceLevel) {
			return false, nil
		}
		return r.HasEffectivePlatformRole(ctx, principal.ID, at)
	case ContextTypeTenant:
		if family.TenantMembershipID == nil {
			return false, nil
		}
		membership, err := r.GetTenantMembershipByID(ctx, *family.TenantMembershipID)
		if err != nil {
			if errors.Is(err, commonapi.ErrNotFound) {
				return false, nil
			}
			return false, err
		}
		if membership.PrincipalID != principal.ID || membership.Status != TenantMembershipStatusActive ||
			(membership.ExpiresAt != nil && !membership.ExpiresAt.After(at)) {
			return false, nil
		}
		tenant, err := r.GetTenant(ctx, membership.TenantID)
		if err != nil {
			if errors.Is(err, commonapi.ErrNotFound) {
				return false, nil
			}
			return false, err
		}
		return tenant.Status == TenantStatusActive, nil
	default:
		return false, nil
	}
}

func (r *Repository) LockRefreshTokenByHash(ctx context.Context, tokenHash string) (*RefreshToken, error) {
	var token RefreshToken
	err := r.db.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("token_hash = ?", tokenHash).
		Take(&token).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &token, nil
}

func (r *Repository) LockAccessToken(ctx context.Context, tokenID int64) (*AccessToken, error) {
	var token AccessToken
	err := r.db.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		First(&token, tokenID).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &token, nil
}

func (r *Repository) LockActiveResourceAccessTickets(
	ctx context.Context,
	familyID int64,
) ([]ResourceAccessTicket, error) {
	var tickets []ResourceAccessTicket
	err := r.db.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("family_id = ? AND revoked_at IS NULL", familyID).
		Order("id ASC").
		Find(&tickets).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return tickets, nil
}

func (r *Repository) MarkRefreshTokenUsed(ctx context.Context, tokenID int64, usedAt time.Time) error {
	result := r.db.WithContext(ctx).
		Model(&RefreshToken{}).
		Where("id = ? AND used_at IS NULL AND revoked_at IS NULL", tokenID).
		Update("used_at", usedAt)
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("%w: refresh token is no longer current", commonapi.ErrConflict)
	}
	return nil
}

func (r *Repository) LinkRefreshTokenReplacement(
	ctx context.Context,
	tokenID int64,
	replacementTokenID int64,
) error {
	result := r.db.WithContext(ctx).
		Model(&RefreshToken{}).
		Where("id = ? AND replaced_by_token_id IS NULL", tokenID).
		Update("replaced_by_token_id", replacementTokenID)
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("%w: refresh token replacement is already linked", commonapi.ErrConflict)
	}
	return nil
}

func (r *Repository) MarkRefreshTokenReuseDetected(
	ctx context.Context,
	tokenID int64,
	detectedAt time.Time,
) error {
	result := r.db.WithContext(ctx).
		Model(&RefreshToken{}).
		Where("id = ? AND used_at IS NOT NULL AND reuse_detected_at IS NULL", tokenID).
		Update("reuse_detected_at", detectedAt)
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("%w: refresh token reuse was already handled", commonapi.ErrConflict)
	}
	return nil
}

func (r *Repository) RevokeAccessToken(ctx context.Context, tokenID int64, revokedAt time.Time) error {
	return wrapRepositoryError(r.db.WithContext(ctx).
		Model(&AccessToken{}).
		Where("id = ? AND revoked_at IS NULL", tokenID).
		Update("revoked_at", revokedAt).Error)
}

func (r *Repository) RevokeActiveResourceAccessTickets(
	ctx context.Context,
	familyID int64,
	revokedAt time.Time,
) error {
	return wrapRepositoryError(r.db.WithContext(ctx).
		Model(&ResourceAccessTicket{}).
		Where("family_id = ? AND revoked_at IS NULL", familyID).
		Update("revoked_at", revokedAt).Error)
}

func (r *Repository) RevokeTokenFamily(
	ctx context.Context,
	familyID int64,
	revokedAt time.Time,
	reason string,
) error {
	if strings.TrimSpace(reason) == "" {
		return fmt.Errorf("%w: token family revocation reason is required", commonapi.ErrBadRequest)
	}
	result := r.db.WithContext(ctx).
		Model(&RefreshTokenFamily{}).
		Where("id = ? AND revoked_at IS NULL", familyID).
		Updates(map[string]any{"revoked_at": revokedAt, "revoked_reason": reason})
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("%w: token family is already revoked", commonapi.ErrConflict)
	}
	return nil
}

func (r *Repository) GetPrincipal(ctx context.Context, principalID int64) (*Principal, error) {
	var principal Principal
	err := r.db.WithContext(ctx).First(&principal, principalID).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &principal, nil
}

func (r *Repository) GetUser(ctx context.Context, userID int64) (*User, error) {
	var user User
	err := r.db.WithContext(ctx).First(&user, userID).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &user, nil
}

func (r *Repository) GetTenant(ctx context.Context, tenantID int64) (*Tenant, error) {
	var tenant Tenant
	err := r.db.WithContext(ctx).First(&tenant, tenantID).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &tenant, nil
}

func (r *Repository) LockPrincipal(ctx context.Context, principalID int64) (*Principal, error) {
	query := r.db.WithContext(ctx)
	if database.IsOceanBase(query) {
		if _, ok := query.Statement.ConnPool.(gorm.TxCommitter); !ok {
			return nil, commonapi.ErrBadRequest
		}
		if err := lockOceanBasePrincipalWriter(query, principalID); err != nil {
			return nil, wrapRepositoryError(err)
		}
		// The platform dialect reads the current row at READ COMMITTED after the slot locks.
	} else {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var principal Principal
	err := query.First(&principal, principalID).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &principal, nil
}

func (r *Repository) LockTenant(ctx context.Context, tenantID int64) (*Tenant, error) {
	query := r.db.WithContext(ctx)
	if database.IsOceanBase(query) {
		if err := query.Exec("CALL system.lock_iam_tenant_context_reader(?)", tenantID).Error; err != nil {
			return nil, wrapRepositoryError(err)
		}
	} else {
		query = query.Clauses(clause.Locking{Strength: "SHARE"})
	}
	var tenant Tenant
	err := query.First(&tenant, tenantID).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &tenant, nil
}

func (r *Repository) HasEffectivePlatformRole(
	ctx context.Context,
	principalID int64,
	at time.Time,
) (bool, error) {
	var exists bool
	err := r.db.WithContext(ctx).Raw(`
		SELECT EXISTS (
		    SELECT 1
		    FROM system.role_assignments assignment
		    JOIN system.roles role ON role.id = assignment.role_id
		    WHERE assignment.principal_id = ?
		      AND assignment.scope_type = 'platform'
		      AND assignment.status = 'active'
		      AND assignment.valid_from <= ?
		      AND (assignment.valid_until IS NULL OR assignment.valid_until > ?)
		      AND role.status = 'active'
		)
	`, principalID, at, at).Scan(&exists).Error
	return exists, wrapRepositoryError(err)
}

func (r *Repository) GetContextSelectionTicketByHash(
	ctx context.Context,
	tokenHash string,
) (*ContextSelectionTicket, error) {
	var ticket ContextSelectionTicket
	err := r.db.WithContext(ctx).
		Where("token_hash = ?", tokenHash).
		Take(&ticket).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &ticket, nil
}

func (r *Repository) LockContextSelectionTicketByHash(
	ctx context.Context,
	tokenHash string,
) (*ContextSelectionTicket, error) {
	var ticket ContextSelectionTicket
	err := r.db.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("token_hash = ?", tokenHash).
		Take(&ticket).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &ticket, nil
}

func (r *Repository) GetContextSelectionOption(
	ctx context.Context,
	ticketID int64,
	contextType ContextType,
	tenantMembershipID *int64,
) (*ContextSelectionOption, error) {
	var option ContextSelectionOption
	query := r.db.WithContext(ctx).
		Where("ticket_id = ? AND context_type = ?", ticketID, contextType)
	if tenantMembershipID == nil {
		query = query.Where("tenant_membership_id IS NULL")
	} else {
		query = query.Where("tenant_membership_id = ?", *tenantMembershipID)
	}
	if err := query.Take(&option).Error; err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &option, nil
}

func (r *Repository) ConsumeContextSelectionTicket(
	ctx context.Context,
	ticketID int64,
	consumedAt time.Time,
) error {
	result := r.db.WithContext(ctx).
		Model(&ContextSelectionTicket{}).
		Where("id = ? AND consumed_at IS NULL", ticketID).
		Update("consumed_at", consumedAt)
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("%w: context selection ticket is already consumed", commonapi.ErrConflict)
	}
	return nil
}

func (r *Repository) LockTenantMembershipByID(
	ctx context.Context,
	membershipID int64,
) (*TenantMembership, error) {
	query := r.db.WithContext(ctx)
	if database.IsOceanBase(query) {
		if err := query.Exec("CALL system.lock_iam_membership_by_id(?)", membershipID).Error; err != nil {
			return nil, wrapRepositoryError(err)
		}
	} else {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var membership TenantMembership
	err := query.First(&membership, membershipID).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &membership, nil
}

func (r *Repository) GetTenantMembershipByID(
	ctx context.Context,
	membershipID int64,
) (*TenantMembership, error) {
	var membership TenantMembership
	if err := r.db.WithContext(ctx).First(&membership, membershipID).Error; err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &membership, nil
}

func (r *Repository) GetLocalAccountByNormalizedUsername(
	ctx context.Context,
	normalizedUsername string,
) (*LocalAccount, error) {
	var account LocalAccount
	err := withLocalUsername(r.db.WithContext(ctx), normalizedUsername).Take(&account).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &account, nil
}

func (r *Repository) LockLocalAccountByUserID(ctx context.Context, userID int64) (*LocalAccount, error) {
	var account LocalAccount
	err := r.db.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("user_id = ?", userID).
		Take(&account).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &account, nil
}

func (r *Repository) GetLocalAccountByUserID(ctx context.Context, userID int64) (*LocalAccount, error) {
	var account LocalAccount
	if err := r.db.WithContext(ctx).Where("user_id = ?", userID).Take(&account).Error; err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &account, nil
}

func (r *Repository) UpdateLocalAccountLastAuthenticated(
	ctx context.Context,
	accountID int64,
	authenticatedAt time.Time,
) error {
	result := r.db.WithContext(ctx).
		Model(&LocalAccount{}).
		Where("id = ?", accountID).
		Update("last_authenticated_at", authenticatedAt)
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return commonapi.ErrNotFound
	}
	return nil
}

func (r *Repository) UpdateLocalAccountPassword(
	ctx context.Context,
	accountID int64,
	passwordHash string,
	changedAt time.Time,
) error {
	result := r.db.WithContext(ctx).
		Model(&LocalAccount{}).
		Where("id = ?", accountID).
		Updates(map[string]any{
			"password_hash":       passwordHash,
			"password_changed_at": changedAt,
		})
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return commonapi.ErrNotFound
	}
	return nil
}

func (r *Repository) IncrementPrincipalAuthorizationVersion(
	ctx context.Context,
	principalID int64,
) (int64, error) {
	var authorizationVersion int64
	if r.db.Dialector.Name() == "mysql" {
		err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			result := tx.Model(&Principal{}).Where("id = ?", principalID).
				Update("authorization_version", gorm.Expr("authorization_version + 1"))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return commonapi.ErrNotFound
			}
			return tx.Model(&Principal{}).Where("id = ?", principalID).
				Select("authorization_version").Row().Scan(&authorizationVersion)
		})
		return authorizationVersion, wrapRepositoryError(err)
	}
	err := r.db.WithContext(ctx).Raw(`
		UPDATE system.principals
		SET authorization_version = authorization_version + 1,
		    updated_at = now()
		WHERE id = ?
		RETURNING authorization_version
	`, principalID).Row().Scan(&authorizationVersion)
	if err != nil {
		return 0, wrapRepositoryError(err)
	}
	return authorizationVersion, nil
}

func (r *Repository) RevokeActiveTokenFamilies(
	ctx context.Context,
	principalID int64,
	revokedAt time.Time,
	reason string,
) (int64, error) {
	if reason == "" {
		return 0, fmt.Errorf("%w: token family revocation reason is required", commonapi.ErrBadRequest)
	}
	var revokedTime any = revokedAt
	if r.db.Dialector.Name() == "mysql" {
		// Token families are created using the MySQL session clock.
		revokedTime = gorm.Expr("CURRENT_TIMESTAMP(6)")
	}
	result := r.db.WithContext(ctx).
		Table("system.refresh_token_families").
		Where("principal_id = ? AND revoked_at IS NULL", principalID).
		Updates(map[string]any{
			"revoked_at":     revokedTime,
			"revoked_reason": reason,
		})
	return result.RowsAffected, wrapRepositoryError(result.Error)
}

func (r *Repository) LockTenantMembership(
	ctx context.Context,
	tenantID int64,
	principalID int64,
) (*TenantMembership, error) {
	var membership TenantMembership
	err := r.db.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id = ? AND principal_id = ?", tenantID, principalID).
		Take(&membership).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &membership, nil
}

func (r *Repository) UpdateTenantMembershipLifecycle(
	ctx context.Context,
	membershipID int64,
	status TenantMembershipStatus,
	endedAt *time.Time,
	expiresAt *time.Time,
) error {
	db := r.db.WithContext(ctx)
	if database.IsOceanBase(db) {
		return r.setOceanBaseMembershipLifecycle(ctx, membershipID, nil, status, endedAt, expiresAt)
	}
	result := db.
		Model(&TenantMembership{}).
		Where("id = ?", membershipID).
		Updates(map[string]any{
			"status":     status,
			"ended_at":   endedAt,
			"expires_at": expiresAt,
		})
	if result.Error != nil {
		return wrapRepositoryError(result.Error)
	}
	if result.RowsAffected != 1 {
		return commonapi.ErrNotFound
	}
	return nil
}

func (r *Repository) setOceanBaseMembershipLifecycle(ctx context.Context, membershipID int64, expected *TenantMembershipStatus, status TenantMembershipStatus, endedAt, expiresAt *time.Time) error {
	return wrapRepositoryError(r.db.WithContext(ctx).Exec("CALL system.set_tenant_membership_lifecycle(?, ?, ?, ?, ?)",
		membershipID, expected, status, endedAt, expiresAt).Error)
}

func (r *Repository) GetLocalUserIdentityByUsername(ctx context.Context, username string) (*LocalUserIdentity, error) {
	normalized, err := NormalizeUsername(username)
	if err != nil {
		return nil, err
	}

	var identity LocalUserIdentity
	query := r.db.WithContext(ctx).
		Table("system.local_accounts AS account").
		Select(`
			principal.id AS principal_id,
			principal.status AS principal_status,
			principal.authorization_version,
			user_profile.display_name,
			user_profile.primary_email,
			user_profile.locale,
			account.id AS account_id,
			account.username,
			account.normalized_username,
			account.password_hash,
			account.status AS account_status,
			account.locked_until,
			account.password_changed_at,
			account.last_authenticated_at
		`).
		Joins("JOIN system.users AS user_profile ON user_profile.id = account.user_id").
		Joins("JOIN system.principals AS principal ON principal.id = user_profile.id AND principal.principal_type = ?", PrincipalTypeUser)
	err = withLocalUsername(query, normalized).Take(&identity).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return &identity, nil
}

func (r *Repository) ListEffectiveTenantMemberships(
	ctx context.Context,
	principalID int64,
	at time.Time,
) ([]EffectiveTenantMembership, error) {
	var memberships []EffectiveTenantMembership
	err := r.db.WithContext(ctx).
		Table("system.tenant_memberships AS membership").
		Select(`
			membership.id AS membership_id,
			tenant.id AS tenant_id,
			tenant.code AS tenant_code,
			tenant.name AS tenant_name,
			membership.status AS membership_status,
			tenant.status AS tenant_status,
			membership.joined_at,
			membership.expires_at
		`).
		Joins("JOIN system.principals AS principal ON principal.id = membership.principal_id").
		Joins("JOIN system.tenants AS tenant ON tenant.id = membership.tenant_id").
		Where("membership.principal_id = ?", principalID).
		Where("principal.status = ?", PrincipalStatusActive).
		Where("membership.status = ?", TenantMembershipStatusActive).
		Where("tenant.status = ?", TenantStatusActive).
		Where("membership.joined_at <= ?", at).
		Where("membership.expires_at IS NULL OR membership.expires_at > ?", at).
		Order("tenant.code ASC, tenant.id ASC").
		Scan(&memberships).Error
	if err != nil {
		return nil, wrapRepositoryError(err)
	}
	return memberships, nil
}

func withLocalUsername(query *gorm.DB, normalized string) *gorm.DB {
	if query.Dialector.Name() == "mysql" {
		// Match the full identity even when the digest selects an index entry.
		query = query.Where("normalized_username_digest = UNHEX(SHA2(?, 256))", normalized)
	}
	return query.Where("normalized_username = ?", normalized)
}

func wrapRepositoryError(err error) error {
	if err == nil {
		return nil
	}
	mapped := commonrepo.WrapDBError(err)
	if errors.Is(mapped, commonapi.ErrNotFound) || errors.Is(mapped, commonapi.ErrConflict) {
		return mapped
	}
	if mysqlError := platformmysql.Diagnostic(err); mysqlError != nil {
		switch mysqlError.Number {
		case 30001:
			return fmt.Errorf("%w: %s", commonapi.ErrBadRequest, mysqlError.Message)
		case 1062, 30002:
			return commonapi.ErrConflict
		case 30004:
			return commonapi.ErrNotFound
		}
	}
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) {
		switch postgresError.Code {
		case "23505":
			return commonapi.ErrConflict
		case "23502", "23503", "23514":
			return fmt.Errorf("%w: database constraint %s", commonapi.ErrBadRequest, postgresError.ConstraintName)
		}
	}
	return err
}
