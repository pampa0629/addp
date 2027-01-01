package iam

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	"github.com/addp/system/internal/testsupport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Only the isolated native installer gate creates both logins on the same database.
// The installer connection is for fixtures, fault injection and independent readback.
func TestSystemPreparedRuntime(t *testing.T) {
	if os.Getenv("ADDP_TEST_SYSTEM_PREPARED_RUNTIME") != "1" {
		t.Skip("requires the disposable native System installation")
	}
	dsn := os.Getenv("ADDP_SYSTEM_POSTGRES_TEST_DSN")
	testsupport.RequireDisposablePostgresDSN(t, dsn)
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	runtimeDB, err := bootstrap.OpenPlatformRuntime(database.Config{
		Host: "127.0.0.1", Port: os.Getenv("POSTGRES_PORT"), DBName: "addp_test", Schema: "system", SSLMode: "disable",
	}, "system", &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	for _, conn := range []*gorm.DB{db, runtimeDB} {
		pool, err := conn.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pool.Close() })
	}
	var restricted bool
	if err := runtimeDB.Raw(`SELECT current_user = 'addp_system_runtime' AND current_user=session_user
        AND NOT rolsuper AND NOT rolcreaterole AND NOT rolbypassrls
        AND NOT has_schema_privilege('system','CREATE')
        AND NOT has_any_column_privilege('system.audit_logs','UPDATE')
        AND NOT has_table_privilege('system.audit_logs','DELETE,TRUNCATE,TRIGGER')
        AND NOT has_any_column_privilege('common.task_executions','SELECT,INSERT,UPDATE')
        AND NOT has_table_privilege('common.task_executions','DELETE,TRUNCATE,TRIGGER')
        FROM pg_roles WHERE rolname=current_user`).Scan(&restricted).Error; err != nil || !restricted {
		t.Fatalf("expected independent restricted System login: %v", err)
	}

	ctx := t.Context()
	seed := NewRepository(db)
	identity := NewIdentityService(seed, nil)
	members := NewTenantMembershipService(seed, testFixtureDatabaseClock(t, db))
	audit := AuditMetadata{RequestID: stringPointer("private-runtime")}
	user := createContextSelectionUser(t, ctx, identity, "private-runtime-user", audit)
	actor := createContextSelectionUser(t, ctx, identity, "private-runtime-admin", audit)
	tenant := createContextSelectionTenant(t, ctx, members, "private-runtime", audit)
	membership := establishContextSelectionMembership(t, ctx, members, tenant.ID, user.PrincipalID, audit)
	establishContextSelectionMembership(t, ctx, members, tenant.ID, actor.PrincipalID, audit)
	start := time.Now().UTC().Add(-time.Minute)
	insertRoleAssignment(t, db, actor.PrincipalID, "tenant.administrator", "tenant", &tenant.ID, nil, nil, start, nil, "manual")
	assignment := insertRoleAssignment(t, db, user.PrincipalID, "tenant.data_engineer", "tenant", &tenant.ID, nil, nil, start, nil, "manual")
	engine := insertEngineFixture(t, db, tenant.ID, "Tenant Engine", "postgresql", map[string]interface{}{"host": "tenant-engine", "port": 5432, "database": "tenant"}, false)
	var develop int64
	if err := db.Raw("SELECT id FROM system.service_principals WHERE name='addp-develop'").Scan(&develop).Error; err != nil || develop <= 0 {
		t.Fatalf("develop principal: %v", err)
	}

	r := NewRepository(runtimeDB)
	token := loginPreparedRuntime(t, r, audit)
	auth, err := NewAuthContextService(r)
	if err != nil {
		t.Fatal(err)
	}
	before, err := auth.ResolveFirstPartyAccessToken(ctx, token)
	if err != nil || before.Context.TenantMembershipID == nil || *before.Context.TenantMembershipID != strconv.FormatInt(membership.Membership.ID, 10) {
		t.Fatalf("original membership: %v", err)
	}
	assertIAMEventCount(t, db, user.PrincipalID, "iam.authentication.succeeded", 1)
	service, err := NewExecutionAuthorizationService(r)
	if err != nil {
		t.Fatal(err)
	}
	execution := uuid.New()
	issued, err := service.Issue(ctx, IssueExecutionAuthorizationInput{
		SourceAccessToken: token, Audience: "develop", ExecutionID: execution,
		Accesses: executionAccessScopes([]int64{engine}, "read"), ExpiresIn: 10 * time.Minute, Audit: audit,
	})
	if err != nil || issued.TenantID != tenant.ID || issued.TenantMembershipID != membership.Membership.ID {
		t.Fatalf("issue authorization: %v", err)
	}
	serviceType, tenantContext := PrincipalTypeServicePrincipal, ContextTypeTenant
	consume := AuthorizeExecutionEngineAccessInput{
		AuthorizationID: issued.ID, ExecutionID: execution, EngineID: engine, RequiredEffects: []string{"read"},
		ServicePrincipalID: develop, ServiceClientID: "addp-develop", TenantID: tenant.ID,
		Audit: AuditMetadata{PrincipalID: &develop, PrincipalType: &serviceType, ContextType: &tenantContext, TenantID: &tenant.ID, RequestID: audit.RequestID},
	}
	if result, err := service.AuthorizeEngineAccess(ctx, consume); err != nil || result.EngineID != engine {
		t.Fatalf("consume authorization: %v", err)
	}
	checkAudit := func(event string, id, expected int64) {
		t.Helper()
		var count int64
		if err := db.Table("system.audit_logs").Where("request_id=? AND event_name=? AND entity_id=? AND result=?", *audit.RequestID, event, strconv.FormatInt(id, 10), AuditResultSucceeded).Count(&count).Error; err != nil || count != expected {
			t.Fatalf("%s: count=%d want=%d error=%v", event, count, expected, err)
		}
	}
	checkAudit("iam.execution_authorization.issued", issued.ID, 1)
	checkAudit("iam.execution_authorization.consumed", issued.ID, 1)
	t.Log("Restricted System password login, original membership, execution authorization issue and consumption audited")

	roles := NewTenantRoleService(r, nil)
	userType := PrincipalTypeUser
	input := RevokeTenantRoleAssignmentInput{
		TenantID: tenant.ID, AssignmentID: assignment, ActorPrincipalID: actor.PrincipalID, Reason: "private login test",
		Audit: AuditMetadata{PrincipalID: &actor.PrincipalID, PrincipalType: &userType, ContextType: &tenantContext, TenantID: &tenant.ID, RequestID: audit.RequestID},
	}
	checkState := func(status string, changed bool) {
		t.Helper()
		var ok bool
		version := before.Authorization.AuthorizationVersion
		if err := db.Raw(`SELECT a.status=? AND CASE WHEN ? THEN p.authorization_version > ? ELSE p.authorization_version = ? END
        FROM system.role_assignments a JOIN system.principals p ON p.id=a.principal_id WHERE a.id=?`, status, changed, version, version, assignment).Scan(&ok).Error; err != nil || !ok {
			t.Fatalf("assignment status/version after %s: %v", status, err)
		}
	}
	if err := db.Exec("REVOKE INSERT ON system.audit_logs FROM addp_system_runtime").Error; err != nil {
		t.Fatal(err)
	}
	_, err = roles.RevokeAssignment(ctx, input)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" || !strings.Contains(pgErr.Message, "audit_logs") {
		t.Fatalf("expected audit insert denial: %v", err)
	}
	checkState("active", false)
	checkAudit("iam.tenant_role_assignment.revoked", assignment, 0)
	if _, err := auth.ResolveFirstPartyAccessToken(ctx, token); err != nil {
		t.Fatalf("rollback invalidated token: %v", err)
	}
	t.Log("Audit INSERT denied, role and authorization version rolled back, original token still valid")
	if err := db.Exec("GRANT INSERT ON system.audit_logs TO addp_system_runtime").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := roles.RevokeAssignment(ctx, input); err != nil {
		t.Fatalf("revoke assignment: %v", err)
	}
	checkState("revoked", true)
	checkAudit("iam.tenant_role_assignment.revoked", assignment, 1)
	_, err = auth.ResolveFirstPartyAccessToken(ctx, token)
	assertCredentialValidationError(t, err, CredentialInvalidAuthorizationVersion)
	if _, err := service.AuthorizeEngineAccess(ctx, consume); !errors.Is(err, ErrExecutionAuthorizationUnavailable) {
		t.Fatalf("expected revoked execution authorization: %v", err)
	}
	checkAudit("iam.execution_authorization.consumed", issued.ID, 1)
	t.Log("Audited revocation invalidated both original token and execution authorization")
}

func loginPreparedRuntime(t *testing.T, r *Repository, audit AuditMetadata) string {
	t.Helper()
	ctx := t.Context()
	tokens, err := NewTokenFamilyService(r, BrowserSessionConfig{ResourceTicketOwners: []string{"manager"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := NewContextSelectionService(r, tokens)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := NewMFACredentialCipher([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	mfa, err := NewMFAService(r, cipher, MFAServiceConfig{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	login, err := NewBrowserLoginService(NewIdentityService(r, nil), mfa, selection)
	if err != nil {
		t.Fatal(err)
	}
	session, err := login.LoginLocalBrowser(ctx, LoginLocalBrowserInput{Username: "private-runtime-user", Password: "context-selection-password", Audit: audit})
	if err != nil || session.Session == nil {
		t.Fatalf("password login: %v", err)
	}
	return session.Session.AccessToken
}
