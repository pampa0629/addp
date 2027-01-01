package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	"github.com/addp/system/internal/config"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/infraconfig"
	"github.com/addp/system/internal/migration"
	"github.com/addp/system/internal/models"
	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestOceanBaseSystemInstallation(t *testing.T) {
	mode := os.Getenv("ADDP_TEST_OCEANBASE_SYSTEM_INSTALL")
	if mode == "" {
		t.Skip("requires an empty System database in a disposable OceanBase cluster")
	}
	if mode != "clean" && mode != "resume" {
		t.Fatalf("unexpected installation test mode %q", mode)
	}
	deploy, err := platformmysql.OpenInstallation("system")
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := bootstrap.OpenPlatformRuntime(database.Config{}, "system", &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	for _, db := range []*gorm.DB{deploy, runtime} {
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pool.Close() })
	}
	if !database.IsOceanBase(deploy) || !database.IsOceanBase(runtime) {
		t.Fatal("installation gate requires OceanBase for both accounts")
	}
	var initialTables int
	if err := deploy.Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='system'").Row().Scan(&initialTables); err != nil || initialTables != 0 {
		t.Fatalf("expected empty System database: tables=%d, %v", initialTables, err)
	}
	if err := prepareDatabase("common", io.Discard, false); err != nil {
		t.Fatal(err)
	}
	if mode == "resume" {
		for _, statement := range []string{
			`CREATE TABLE startup_schema_revision (owner VARCHAR(64) NOT NULL PRIMARY KEY,
				version BIGINT NOT NULL, pending_version BIGINT NOT NULL) ENGINE=InnoDB`,
			`CREATE TRIGGER addp_test_interrupt_iam_revision BEFORE UPDATE ON startup_schema_revision FOR EACH ROW
			 BEGIN
				IF NEW.owner='system_iam_foundation' AND NEW.pending_version=0 THEN
					SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='test interrupted IAM installation';
				END IF;
			 END`,
		} {
			if err := deploy.Exec(statement).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := prepareDatabase("system", io.Discard, false); err == nil || !strings.Contains(err.Error(), "test interrupted IAM installation") {
			t.Fatalf("expected intentional failure before committing IAM revision: %v", err)
		}
		var version, pending, catalogRows int
		if err := deploy.Raw("SELECT version,pending_version FROM startup_schema_revision WHERE owner='system_iam_foundation'").Row().Scan(&version, &pending); err != nil || version != 0 || pending == 0 {
			t.Fatalf("unexpected interrupted revision: %d/%d, %v", version, pending, err)
		}
		if err := deploy.Raw("SELECT COUNT(*) FROM oauth_clients").Row().Scan(&catalogRows); err != nil || catalogRows != 0 {
			t.Fatalf("interrupted IAM catalog was not rolled back: rows=%d, %v", catalogRows, err)
		}
		if err := migration.CheckMySQLSystemStartup(runtime); err == nil || !strings.Contains(err.Error(), "unfinished MySQL migration") {
			t.Fatalf("runtime startup accepted an interrupted installation: %v", err)
		}
		t.Logf("runtime rejected interrupted IAM at %d/pending %d with %d OAuth catalog rows", version, pending, catalogRows)
		// Leave the exact column-only state after the first OceanBase ALTER.
		if err := deploy.Exec("ALTER TABLE principals DROP CONSTRAINT security_lock_user_only").Error; err != nil {
			t.Fatal(err)
		}
		if err := deploy.Exec("ALTER TABLE iam_security_policy DROP CONSTRAINT ck_iam_login_rate_limit").Error; err != nil {
			t.Fatal(err)
		}
		if err := deploy.Exec("DROP TRIGGER addp_test_interrupt_iam_revision").Error; err != nil {
			t.Fatal(err)
		}
		// Simulate an interruption between adding the new action check and
		// dropping the old one. Both must be enforced until resumption.
		if err := deploy.Exec(`CREATE TRIGGER addp_test_interrupt_grant_revision BEFORE UPDATE ON startup_schema_revision FOR EACH ROW
			BEGIN
				IF NEW.owner='system_source_grant_catalog' AND NEW.pending_version=0 THEN
					SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='test interrupted grant installation';
				END IF;
			END`).Error; err != nil {
			t.Fatal(err)
		}
		if err := prepareDatabase("system", io.Discard, false); err == nil || !strings.Contains(err.Error(), "test interrupted grant installation") {
			t.Fatalf("expected intentional failure before committing source grant revision: %v", err)
		}
		if err := runtime.Raw("SELECT version,pending_version FROM startup_schema_revision WHERE owner='system_source_grant_catalog'").Row().Scan(&version, &pending); err != nil || version != 0 || pending == 0 {
			t.Fatalf("unexpected interrupted grant revision: %d/%d, %v", version, pending, err)
		}
		if err := migration.CheckMySQLSystemStartup(runtime); err == nil || !strings.Contains(err.Error(), "system_source_grant_catalog has unfinished MySQL migration") {
			t.Fatalf("expected runtime rejection for unfinished source grants: %v", err)
		}
		t.Logf("runtime rejected interrupted source grants at %d/pending %d", version, pending)
		if !deploy.Migrator().HasConstraint("engine_access_grants", "ck_creator_write_action") {
			t.Fatal("missing replacement action check")
		}
		if err := deploy.Exec(`ALTER TABLE engine_access_grants ADD CONSTRAINT ck_source_grant_action CHECK ((operator_authorization_version>0 AND
 (action IN ('read','metadata_read') OR
 (action='create' AND approval_mode='independent' AND recipient_type='user'
 AND expiry_mode='at_time' AND node_recursive=0
 AND JSON_UNQUOTE(JSON_EXTRACT(catalog_path,'$.segments[last].kind'))='directory'))) IS TRUE)`).Error; err != nil {
			t.Fatal(err)
		}
		if err := deploy.Exec("DROP TRIGGER addp_test_interrupt_grant_revision").Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := prepareDatabase("system", io.Discard, false); err != nil {
		t.Fatal(err)
	}
	if err := migration.CheckMySQLSystemStartup(runtime); err != nil {
		t.Fatal(err)
	}
	if err := prepareDatabase("system", io.Discard, false); err != nil {
		t.Fatalf("repeat installation: %v", err)
	}
	if err := migration.CheckMySQLSystemStartup(runtime); err != nil {
		t.Fatal(err)
	}
	checkAdministratorBindings(t, runtime)
	settings := infraconfig.New(&config.Config{InfraDatabaseProvider: os.Getenv("ADDP_INFRA_DATABASE_PROVIDER")}, runtime)
	component := settings.Read(t.Context())[0]
	if component.Provider != "oceanbase" || component.Status != "available" || len(component.Parameters) != 3 {
		t.Fatalf("OceanBase configuration unavailable: %+v", component)
	}
	for _, param := range component.Parameters {
		if _, err := settings.Apply(t.Context(), "database", param.Name, param.Value, nil); param.Editable || !errors.Is(err, infraconfig.ErrReadOnly) {
			t.Fatalf("unexpected write access to %s: %v", param.Name, err)
		}
	}
	if !deploy.Migrator().HasConstraint("principals", "security_lock_user_only") || !deploy.Migrator().HasConstraint("engines", "ck_engine_pool_version") {
		t.Fatal("missing security lock or engine pool version check after installation")
	}
	var checks []string
	if err := deploy.Raw(`SELECT constraint_name FROM information_schema.table_constraints
		WHERE constraint_schema='system' AND table_name='engine_access_grants' AND constraint_type='CHECK'
		AND constraint_name IN ('ck_creator_grant_origin','ck_creator_write_action','ck_table_write_grant_action','ck_source_grant_action')
		ORDER BY constraint_name`).Scan(&checks).Error; err != nil || !slices.Equal(checks, []string{"ck_creator_grant_origin", "ck_creator_write_action"}) {
		t.Fatalf("unexpected source grant checks %v: %v", checks, err)
	}
	var columns, fullUnique int
	if err := deploy.Raw(`SELECT COUNT(*), COALESCE(SUM(non_unique=0 AND sub_part IS NULL AND
		((seq_in_index=1 AND column_name='creator_origin_id') OR (seq_in_index=2 AND column_name='action'))),0)
		FROM information_schema.statistics WHERE table_schema='system' AND table_name='engine_access_grants'
		AND index_name='uq_creator_grant_action'`).Row().Scan(&columns, &fullUnique); err != nil || columns != 2 || fullUnique != 2 {
		t.Fatalf("creator grant unique index columns=%d matched=%d: %v", columns, fullUnique, err)
	}
	var approvals, bindings int
	if err := runtime.Raw(`SELECT COUNT(*),COUNT(rp.role_id) FROM permissions p LEFT JOIN role_permissions rp ON rp.permission_id=p.id
		WHERE p.permission_key='system.engine_access_grant.approve' AND p.status='active' AND p.tenant_customizable AND NOT p.delegable`).Row().Scan(&approvals, &bindings); err != nil || approvals != 1 || bindings != 0 {
		t.Fatalf("write approval: %d permissions, %d bindings, %v", approvals, bindings, err)
	}
	t.Log("source grant replacement checks, creator unique index and unassigned write approval verified")
	// OceanBase reports 3819 without a check name. Vary only the guarded
	// field on the same connection, and roll back the positive control.
	tx := deploy.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	const insertPrincipal = "INSERT INTO principals(principal_type,security_locked) VALUES ('service_principal',?)"
	if err := tx.Exec(insertPrincipal, false).Error; err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	err = tx.Exec(insertPrincipal, true).Error
	if rollback := tx.Rollback().Error; rollback != nil {
		t.Fatal(rollback)
	}
	var denied *mysqldriver.MySQLError
	if !errors.As(err, &denied) || denied.Number != 3819 {
		t.Fatalf("expected security_lock_user_only rejection: %v", err)
	}
	t.Log("security_lock_user_only allowed unlocked service principal and rejected locked one with 3819")
	var limit int
	if err := deploy.Raw("SELECT login_rate_limit_per_minute FROM iam_security_policy WHERE id=1").Row().Scan(&limit); err != nil || limit != 60 {
		t.Fatalf("unexpected login rate limit default: %d, %v", limit, err)
	}
	for _, value := range []int{1, 10000, 0, 10001} {
		tx := deploy.Begin()
		result := tx.Exec("UPDATE iam_security_policy SET login_rate_limit_per_minute=? WHERE id=1", value)
		if err := tx.Rollback().Error; err != nil {
			t.Fatal(err)
		}
		if value == 1 || value == 10000 {
			if result.Error != nil || result.RowsAffected != 1 {
				t.Fatalf("login rate limit %d should be allowed: %v", value, result.Error)
			}
		} else if !errors.As(result.Error, &denied) || denied.Number != 3819 {
			t.Fatalf("login rate limit %d should violate check: %v", value, result.Error)
		}
	}
	t.Log("login rate limit default 60, accepted 1/10000 and rejected 0/10001 with 3819")
	if err := runtime.Exec("CREATE TABLE addp_test_runtime_installation_denied (id BIGINT PRIMARY KEY)").Error; !errors.As(err, &denied) || denied.Number != 1142 {
		t.Fatalf("expected runtime DDL denial: %v", err)
	}
	t.Run("registry_restrict", func(t *testing.T) { verifyRegistryRestrict(t, runtime) })
	t.Run("registry_queries", func(t *testing.T) { checkRegistryQueries(t, runtime) })
	t.Logf("%s system installation and repeat validation succeeded with restricted runtime", mode)
	if mode == "clean" {
		t.Run("simple_platform_administrator", func(t *testing.T) { verifyOceanBaseSimpleAdmin(t, deploy, runtime) })
	}
}

func verifyOceanBaseSimpleAdmin(t *testing.T, deploy, runtime *gorm.DB) {
	t.Helper()
	t.Setenv("ADDP_PLATFORM_ADMIN_MODE", "simple")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cipher, err := iam.NewMFACredentialCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	installer := iam.NewRepository(deploy)
	bootstrap, err := iam.NewBootstrapService(installer, iam.NewIdentityService(installer, nil), cipher, time.Hour, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	bootstrap.SetPlatformAdministratorMode(iam.PlatformAdministratorModeSimple)
	secret, _, err := bootstrap.Prepare(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const password = "Disposable-platform-password!"
	if _, err := bootstrap.Apply(ctx, iam.BootstrapApplyInput{
		BootstrapSecret: secret,
		Administrators: []iam.BootstrapAdministratorInput{{
			RoleKey: iam.PlatformSimpleAdministratorRole, Username: "simple-admin",
			Password: password, DisplayName: "Simple administrator",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	service := iam.NewRepository(runtime)
	token, err := iam.NewTokenFamilyService(service, iam.BrowserSessionConfig{ResourceTicketOwners: models.BrowserResourceAccessOwners}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := iam.NewContextSelectionService(service, token)
	if err != nil {
		t.Fatal(err)
	}
	mfa, err := iam.NewMFAService(service, cipher, iam.MFAServiceConfig{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	login, err := iam.NewBrowserLoginService(iam.NewIdentityService(service, nil), mfa, selection)
	if err != nil {
		t.Fatal(err)
	}
	signIn := func(password string) string {
		t.Helper()
		session, err := login.LoginLocalBrowser(ctx, iam.LoginLocalBrowserInput{Username: "simple-admin", Password: password})
		if err != nil || session.Session == nil || session.MFA != nil {
			t.Fatalf("simple login against restricted runtime failed: %v", err)
		}
		return session.Session.AccessToken
	}
	// Lookup must use the canonical digest and the full normalized value.
	identity, err := service.GetLocalUserIdentityByUsername(ctx, "　ＳＩＭＰＬＥ-Admin　")
	if err != nil || identity.NormalizedUsername != "simple-admin" {
		t.Fatalf("normalized bootstrap username: %v", err)
	}
	var columns, uniqueDigest int
	if err := deploy.Raw(`SELECT COUNT(*), SUM(non_unique=0 AND column_name='normalized_username_digest' AND sub_part IS NULL)
        FROM information_schema.statistics
        WHERE table_schema='system' AND table_name='local_accounts' AND index_name='uq_local_accounts_username_digest'`).Row().Scan(&columns, &uniqueDigest); err != nil || columns != 1 || uniqueDigest != 1 {
		t.Fatalf("username digest index columns=%d unique=%d: %v", columns, uniqueDigest, err)
	}
	for _, name := range []string{"simplé-admin", "simple- admin", "simple-admin🧭"} {
		if _, err := service.GetLocalUserIdentityByUsername(ctx, name); !errors.Is(err, commonapi.ErrNotFound) {
			t.Fatalf("distinct username %q: %v", name, err)
		}
	}
	access := signIn(password)
	resolve, err := iam.NewAuthContextService(service)
	if err != nil {
		t.Fatal(err)
	}
	current, err := resolve.ResolveFirstPartyAccessToken(ctx, access)
	if err != nil || current.Context.Type != "platform" || current.Authentication.AssuranceLevel != "aal1" {
		t.Fatalf("simple login assurance projection failed: %v", err)
	}

	// In this installation gate the dedicated offline installer owns the schema.
	// The production recovery CLI uses its separately configured recovery account.
	recovery, err := iam.NewRecoveryService(installer, cipher, time.Hour, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	recovery.SetPlatformAdministratorMode(iam.PlatformAdministratorModeSimple)
	attempt, err := recovery.Prepare(ctx)
	if err != nil {
		t.Fatal(err)
	}
	targets, err := recovery.Validate(ctx, attempt.AttemptID, attempt.Secret)
	if err != nil || len(targets.Targets) != 1 {
		t.Fatalf("validate recovery: %v", err)
	}
	// Query the original bootstrap grant through the restricted runtime.
	// Rebind its local DATETIME(6) as a UTC instant across the lower bound.
	principalID := targets.Targets[0].PrincipalID
	var validFrom time.Time
	if err := runtime.WithContext(ctx).Raw("SELECT valid_from FROM system.role_assignments WHERE principal_id = ? AND scope_type = 'platform' AND status = 'active'", principalID).Row().Scan(&validFrom); err != nil {
		t.Fatal(err)
	}
	for _, delta := range []time.Duration{-time.Microsecond, 0, time.Microsecond} {
		rows, err := service.ListEffectiveRoleAssignmentPermissions(ctx, principalID, iam.PrincipalTypeUser, iam.ContextTypePlatform, nil, nil, validFrom.UTC().Add(delta))
		if err != nil || (len(rows) > 0) != (delta >= 0) {
			t.Fatalf("bootstrap grant at %s: permissions=%d err=%v", delta, len(rows), err)
		}
		for _, row := range rows {
			if row.RoleKey != iam.PlatformSimpleAdministratorRole || !row.ValidFrom.Equal(validFrom) || row.ValidUntil != nil {
				t.Fatal("bootstrap grant identity or validity changed")
			}
		}
	}
	t.Log("bootstrap grant excluded before valid_from, included at and after valid_from")
	submissionID := uuid.New()
	const newPassword = "Recovered-platform-password!"
	if _, err := recovery.Apply(ctx, iam.RecoveryApplyInput{
		AttemptID: attempt.AttemptID, SubmissionID: submissionID, Targets: targets.Targets, RecoverySecret: attempt.Secret,
		Administrators: []iam.RecoveryAdministratorInput{{
			PrincipalID: targets.Targets[0].PrincipalID, RoleKey: iam.PlatformSimpleAdministratorRole, Password: newPassword,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	receipt, err := recovery.Resolve(ctx, attempt.AttemptID, submissionID)
	if err != nil || receipt.State != iam.RecoveryResolutionCompletedThis {
		t.Fatalf("resolve recovery: %v", err)
	}
	if _, err := resolve.ResolveFirstPartyAccessToken(ctx, access); err == nil {
		t.Fatal("old platform access survived password recovery")
	}
	signIn(newPassword)
	t.Run("identity_integrity", func(t *testing.T) {
		checkIdentityIntegrity(t, targets.Targets[0].PrincipalID, token)
	})
}

func oceanBaseIAMNodes(t *testing.T) [3]*gorm.DB {
	t.Helper()
	initialHost := os.Getenv("ADDP_MYSQL_HOST")
	hosts := strings.Split(os.Getenv("ADDP_TEST_OCEANBASE_IAM_HOSTS"), ",")
	if len(hosts) != 3 {
		t.Fatal("require three IAM nodes")
	}
	var nodes [3]*gorm.DB
	seen := map[string]bool{}
	for i, endpoint := range hosts {
		host, port, err := net.SplitHostPort(endpoint)
		if err != nil || net.ParseIP(host) == nil || port != "2881" || seen[host] {
			t.Fatal("require distinct OBServer addresses")
		}
		seen[host] = true
		t.Setenv("ADDP_MYSQL_HOST", host)
		db, err := bootstrap.OpenPlatformRuntime(database.Config{}, "system", &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pool.Close() })
		if !database.IsOceanBase(db) {
			t.Fatal("expected an OceanBase runtime connection")
		}
		nodes[i] = db
	}
	t.Setenv("ADDP_MYSQL_HOST", initialHost)
	return nodes
}

// Use separate pools so the account race cannot be serialized by one connection.
// The clean installation (including its simple admin) is discarded after this test.
func checkIdentityIntegrity(t *testing.T, platformID int64, tokens *iam.TokenFamilyService) {
	nodes := oceanBaseIAMNodes(t)
	ctx := t.Context()
	read := nodes[2]
	counts := func() [4]int {
		t.Helper()
		var c [4]int
		if err := read.Raw(`SELECT (SELECT COUNT(*) FROM principals),(SELECT COUNT(*) FROM users),
 (SELECT COUNT(*) FROM local_accounts),(SELECT COUNT(*) FROM audit_logs WHERE event_name='iam.identity.created')`).Row().Scan(&c[0], &c[1], &c[2], &c[3]); err != nil {
			t.Fatal(err)
		}
		return c
	}
	before := counts()
	adminID := raceLocalAccount(t, nodes[0], nodes[1])
	after := counts()
	for i := range before {
		if after[i] != before[i]+1 {
			t.Fatalf("principal/user/account/audit before=%v after=%v", before, after)
		}
	}
	verifyDigest := func(query string, id int64, value string) {
		t.Helper()
		var stored string
		var digest []byte
		want := sha256.Sum256([]byte(value))
		if err := read.Raw(query, id).Row().Scan(&stored, &digest); err != nil || stored != value || !bytes.Equal(digest, want[:]) {
			t.Fatalf("canonical value or digest mismatch for %s: %v", query, err)
		}
	}
	verifyDigest("SELECT normalized_username,normalized_username_digest FROM local_accounts WHERE user_id=?", adminID, "strasse数据")
	// The machine catalog and simple administrator sign-in provide real
	// rows. Compare bytes outside SQL, independently of the generated column.
	for _, query := range []string{
		"SELECT role_key,role_key_digest FROM roles",
		"SELECT permission_key,permission_key_digest FROM permissions",
		"SELECT name,name_digest FROM service_principals WHERE owner_scope='platform'",
		"SELECT owner,active_owner_hash FROM resource_access_tickets WHERE revoked_at IS NULL",
	} {
		rows, err := read.Raw(query).Rows()
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for rows.Next() {
			var value string
			var digest []byte
			if err := rows.Scan(&value, &digest); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			want := sha256.Sum256([]byte(value))
			if !bytes.Equal(digest, want[:]) {
				rows.Close()
				t.Fatalf("wrong stored SHA-256: %s", query)
			}
			n++
		}
		rows.Close()
		if n == 0 || rows.Err() != nil {
			t.Fatalf("%s: rows=%d err=%v", query, n, rows.Err())
		}
	}
	repo := iam.NewRepository(nodes[0])
	tenants := iam.NewPlatformTenantService(repo, nil)
	input := iam.CreateTenantInput{ActorPrincipalID: platformID, InitialAdministratorPrincipalID: adminID, Name: "Identity", Code: " Identity-A "}
	first, err := tenants.Create(ctx, input)
	if err != nil || !first.Initialized {
		t.Fatalf("first tenant: %v", err)
	}
	verifyDigest("SELECT code,code_digest FROM tenants WHERE id=?", first.ID, "identity-a")
	input.Code = "identity-a"
	if _, err := iam.NewPlatformTenantService(iam.NewRepository(nodes[1]), nil).Create(ctx, input); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("duplicate tenant: %v", err)
	}
	input.Code = "identity-b"
	second, err := tenants.Create(ctx, input)
	if err != nil || !second.Initialized || second.ID == first.ID {
		t.Fatalf("second tenant: %v", err)
	}
	org := iam.NewOrganizationService(repo, nil)
	for _, tenantID := range []int64{first.ID, second.ID} {
		dept, err := org.CreateDepartment(ctx, iam.CreateDepartmentInput{TenantID: tenantID, ActorPrincipalID: adminID, Code: "Identity_Dept", Name: "Department"})
		if err != nil {
			t.Fatal(err)
		}
		verifyDigest("SELECT code,code_digest FROM departments WHERE id=?", dept.ID, "identity_dept")
		group, err := org.CreateProjectGroup(ctx, iam.CreateProjectGroupInput{TenantID: tenantID, ActorPrincipalID: adminID, Code: "Identity_Group", Name: "Group"})
		if err != nil {
			t.Fatal(err)
		}
		verifyDigest("SELECT code,code_digest FROM project_groups WHERE id=?", group.ID, "identity_group")
	}
	if _, err := org.CreateDepartment(ctx, iam.CreateDepartmentInput{TenantID: first.ID, ActorPrincipalID: adminID, Code: "identity_dept", Name: "Duplicate"}); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("duplicate department: %v", err)
	}
	if _, err := org.CreateProjectGroup(ctx, iam.CreateProjectGroupInput{TenantID: first.ID, ActorPrincipalID: adminID, Code: "identity_group", Name: "Duplicate"}); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("duplicate project group: %v", err)
	}
	invites, err := iam.NewTenantInvitationService(repo, iam.NewIdentityService(repo, nil), tokens, iam.TenantInvitationServiceConfig{InvitationTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	invitation := iam.CreateTenantInvitationInput{TenantID: first.ID, CreatedByPrincipalID: adminID, Email: "Identity@example.test"}
	initial, err := invites.Create(ctx, invitation)
	if err != nil {
		t.Fatal(err)
	}
	const pending = "SELECT normalized_email,pending_email_digest FROM tenant_invitations WHERE id=?"
	invitation.Email = "identity@example.test"
	verifyDigest(pending, initial.Invitation.ID, invitation.Email)
	if _, err := invites.Create(ctx, invitation); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("pending invitation duplicate: %v", err)
	}
	if _, err := invites.Revoke(ctx, first.ID, initial.Invitation.ID, adminID, iam.AuditMetadata{}); err != nil {
		t.Fatal(err)
	}
	next, err := invites.Create(ctx, invitation)
	if err != nil || next.Invitation.ID == initial.Invitation.ID {
		t.Fatalf("new invitation: %v", err)
	}
	verifyDigest(pending, next.Invitation.ID, invitation.Email)
	var released int
	if err := read.Raw("SELECT COUNT(*) FROM tenant_invitations WHERE id=? AND status='revoked' AND pending_email_digest IS NULL", initial.Invitation.ID).Row().Scan(&released); err != nil || released != 1 {
		t.Fatalf("revoked invitation retained digest: %v", err)
	}
	t.Log("one committed account and audit, tenant and scoped organization digests, invitation release and reuse verified")
	checkRoleRegrant(t, nodes[0], nodes[1], read, first.ID, adminID)
}

func raceLocalAccount(t *testing.T, first, second *gorm.DB) int64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	// Meet inside both transactions before create_iam_user_principal takes
	// the bootstrap singleton lock. Waiting after that lock would deadlock.
	var arrived, inserts atomic.Int32
	ready := make(chan struct{})
	now := func(ctx context.Context, tx *iam.Repository) (time.Time, error) {
		if arrived.Add(1) == 2 {
			close(ready)
		}
		select {
		case <-ready:
			return tx.CurrentDatabaseTime(ctx)
		case <-ctx.Done():
			return time.Time{}, ctx.Err()
		}
	}
	type outcome struct {
		user *iam.CreatedLocalUser
		err  error
	}
	results := make(chan outcome, 2)
	for i, db := range []*gorm.DB{first, second} {
		if err := db.Callback().Create().Before("gorm:create").Register("test:account_overlap", func(tx *gorm.DB) {
			if _, ok := tx.Statement.Dest.(*iam.LocalAccount); ok {
				inserts.Add(1)
			}
		}); err != nil {
			t.Fatal(err)
		}
		name := []string{" Ｓtraße数据 ", "STRASSE数据"}[i]
		go func() {
			user, err := iam.NewIdentityService(iam.NewRepository(db), now).CreateLocalUser(ctx, iam.CreateLocalUserInput{Username: name, Password: rand.Text(), DisplayName: "Identity"})
			results <- outcome{user, err}
		}()
	}

	var id int64
	conflicts := 0
	for range 2 {
		result := <-results
		if errors.Is(result.err, commonapi.ErrConflict) && result.user == nil {
			conflicts++
			continue
		}
		if result.err != nil || result.user == nil {
			t.Errorf("account race: %v", result.err)
			cancel()
			continue
		}
		id = result.user.PrincipalID
	}
	if id <= 0 || conflicts != 1 || inserts.Load() != 2 {
		t.Fatalf("account winner=%d conflicts=%d attempts=%d", id, conflicts, inserts.Load())
	}
	return id
}

func checkRoleRegrant(t *testing.T, first, second, read *gorm.DB, tenantID, principalID int64) {
	t.Helper()
	ctx := t.Context()
	var membership int64
	if err := read.Raw("SELECT id FROM tenant_memberships WHERE tenant_id=? AND principal_id=? AND status='active'", tenantID, principalID).Row().Scan(&membership); err != nil {
		t.Fatal(err)
	}
	// Self-assignment requires step-up for high-risk roles. Pick ordinary user
	// roles from the installed catalog, never alter risk or grant a test role.
	var roles []int64
	if err := read.Raw(`SELECT r.id FROM roles r
 WHERE r.tenant_id IS NULL AND r.status='active' AND r.role_type='tenant_builtin'
 AND r.role_key<>'tenant.administrator' AND JSON_CONTAINS(r.allowed_scope_types,JSON_QUOTE('tenant'))
 AND JSON_CONTAINS(r.allowed_principal_types,JSON_QUOTE('user'))
 AND EXISTS (SELECT 1 FROM role_permissions b JOIN permissions p ON b.permission_id=p.id
 WHERE b.role_id=r.id AND p.status='active')
 AND NOT EXISTS (SELECT 1 FROM role_permissions b JOIN permissions p ON b.permission_id=p.id
 WHERE b.role_id=r.id AND p.status='active' AND p.risk_level IN ('high','critical'))
 ORDER BY r.id LIMIT 2`).Scan(&roles).Error; err != nil || len(roles) != 2 {
		t.Fatalf("two low-risk roles required: %v %v", roles, err)
	}
	var version int64
	var initialCreates int
	if err := read.Raw(`SELECT authorization_version,(SELECT COUNT(*) FROM audit_logs WHERE tenant_id=? AND event_name='iam.tenant_role_assignment.created') FROM principals WHERE id=?`, tenantID, principalID).Row().Scan(&version, &initialCreates); err != nil {
		t.Fatal(err)
	}
	actor, scope := iam.PrincipalTypeUser, iam.ContextTypeTenant
	audit := iam.AuditMetadata{PrincipalID: &principalID, PrincipalType: &actor, TenantID: &tenantID, ContextType: &scope}
	issue := func(node *gorm.DB, ids ...int64) ([]iam.ManagedTenantRoleAssignment, error) {
		return iam.NewTenantRoleService(iam.NewRepository(node), nil).CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{
			TenantID: tenantID, MembershipID: membership, RoleIDs: ids, ActorPrincipalID: principalID, Reason: "identity integrity check", Audit: audit,
		})
	}
	// Read authorization through the same projection as auth context. The
	// tenant administrator can have overlapping permissions via other roles.
	var roleKey string
	var expected []string
	if err := read.Raw("SELECT role_key FROM roles WHERE id=?", roles[1]).Row().Scan(&roleKey); err != nil {
		t.Fatal(err)
	}
	if err := read.Raw(`SELECT p.permission_key FROM permissions p JOIN role_permissions b ON b.permission_id=p.id
 WHERE b.role_id=? AND p.status='active' ORDER BY p.permission_key`, roles[1]).Scan(&expected).Error; err != nil || len(expected) == 0 {
		t.Fatalf("role permissions: %v", err)
	}
	reader := iam.NewRepository(read)
	check := func(delta int64, activeID int64, revoked int) {
		active := 0
		if activeID != 0 {
			active = 1
		}
		t.Helper()
		var gotVersion int64
		var gotActive, gotRevoked, other, creates, revokes int
		err := read.Raw(`SELECT
  (SELECT authorization_version FROM principals WHERE id=?),
  (SELECT COUNT(*) FROM role_assignments WHERE tenant_id=? AND principal_id=? AND role_id=? AND status='active'),
  (SELECT COUNT(*) FROM role_assignments WHERE tenant_id=? AND principal_id=? AND role_id=? AND status='revoked'),
  (SELECT COUNT(*) FROM role_assignments WHERE tenant_id=? AND principal_id=? AND role_id=?),
  (SELECT COUNT(*) FROM audit_logs WHERE tenant_id=? AND event_name='iam.tenant_role_assignment.created'),
  (SELECT COUNT(*) FROM audit_logs WHERE tenant_id=? AND event_name='iam.tenant_role_assignment.revoked')`,
			principalID, tenantID, principalID, roles[1], tenantID, principalID, roles[1], tenantID, principalID, roles[0], tenantID, tenantID).
			Row().Scan(&gotVersion, &gotActive, &gotRevoked, &other, &creates, &revokes)
		if err != nil || gotVersion != version+delta || gotActive != active || gotRevoked != revoked || other != 0 || creates != initialCreates+active+revoked || revokes != revoked {
			t.Fatalf("version %d want %d active=%d revoked=%d partial=%d audits=%d/%d: %v", gotVersion, version+delta, gotActive, gotRevoked, other, creates, revokes, err)
		}
		at, err := reader.CurrentDatabaseTime(ctx)
		if err != nil {
			t.Fatal(err)
		}
		effective, err := reader.ListEffectiveRoleAssignmentPermissions(ctx, principalID, actor, scope, &tenantID, &membership, at)
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, row := range effective {
			if row.RoleKey != roleKey {
				continue
			}
			if activeID == 0 || row.AssignmentID != activeID {
				t.Fatalf("unexpected effective assignment %d", row.AssignmentID)
			}
			keys = append(keys, row.PermissionKey)
		}
		if activeID != 0 && !slices.Equal(keys, expected) {
			t.Fatal("effective permissions differ from catalog")
		}
	}
	check(0, 0, 0)
	grant, err := issue(first, roles[1])
	if err != nil || len(grant) != 1 || grant[0].EffectiveState != "effective" {
		t.Fatalf("grant: %v", err)
	}
	check(1, grant[0].ID, 0)
	// The service inserts in ascending ID order. The second row conflicts
	// after the first assignment, trigger and audit have executed.
	var partialAudits int
	if err := second.Callback().Create().After("gorm:create").Register("test:partial_assignment", func(tx *gorm.DB) {
		if entry, ok := tx.Statement.Dest.(*iam.AuditLog); ok && entry.EventName == "iam.tenant_role_assignment.created" && tx.Error == nil && tx.RowsAffected == 1 {
			partialAudits++
		}
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := issue(second, roles...); !errors.Is(err, iam.ErrTenantRoleAssignmentAlreadyExists) || len(got) != 0 {
		t.Fatalf("batch overlap: %v", err)
	}
	if partialAudits != 1 {
		t.Fatalf("expected one successful audit insert before conflict, got %d", partialAudits)
	}
	check(1, grant[0].ID, 0)
	old := grant[0].ID
	revoked, err := iam.NewTenantRoleService(iam.NewRepository(second), nil).RevokeAssignment(ctx, iam.RevokeTenantRoleAssignmentInput{TenantID: tenantID, ActorPrincipalID: principalID, AssignmentID: old, Reason: "reissue", Audit: audit})
	if err != nil || revoked.EffectiveState != "revoked" {
		t.Fatalf("revoke: %v", err)
	}
	check(2, 0, 1)
	fresh, err := issue(first, roles[1])
	if err != nil || len(fresh) != 1 || fresh[0].ID == old || fresh[0].EffectiveState != "effective" {
		t.Fatalf("regrant: %v", err)
	}
	check(3, fresh[0].ID, 1)
	prior, err := iam.NewTenantRoleService(iam.NewRepository(read), nil).GetAssignment(ctx, tenantID, old)
	if err != nil || prior.EffectiveState != "revoked" || prior.SameScopeActiveAssignmentID == nil || *prior.SameScopeActiveAssignmentID != fresh[0].ID {
		t.Fatalf("old assignment lost revocation or replacement: %v", err)
	}
	t.Logf("assignment %d revoked, replacement %d, version %d -> %d, batch rollback verified", old, fresh[0].ID, version, version+3)
}

// Both clean installation and resumption must enforce the installed
// definition -> instance RESTRICT key with the standard runtime grants.
func verifyRegistryRestrict(t *testing.T, runtime *gorm.DB) {
	pool, err := runtime.DB()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	name := "probe-" + uuid.NewString()
	if _, err := tx.ExecContext(ctx, "INSERT INTO module_definitions(module_name,route_prefix) VALUES (?,?)", name, "/"+name); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := tx.QueryRowContext(ctx, "SELECT id FROM module_definitions WHERE module_name=?", name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO module_runtime_instances
   (module_definition_id,instance_id,role,last_heartbeat,lease_expires_at,registered_at,host_node_ips)
   VALUES (?,?,'worker',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'[]')`, id, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	const remove = "DELETE FROM module_definitions WHERE id=?"
	var denied *mysqldriver.MySQLError
	if _, err := tx.ExecContext(ctx, remove, id); !errors.As(err, &denied) || denied.Number != 1451 {
		t.Fatalf("expected referenced definition delete to fail with 1451: %v", err)
	}
	for _, query := range []string{"DELETE FROM module_runtime_instances WHERE module_definition_id=?", remove} {
		result, err := tx.ExecContext(ctx, query, id)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			t.Fatalf("expected one row for %s: n=%d err=%v", query, n, err)
		}
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
}

// TestOceanBaseIAM49Upgrade consumes the two tenants and the administrator
// created by the previous release, before the disposable schema is dropped.
func TestOceanBaseIAM49Upgrade(t *testing.T) {
	if os.Getenv("ADDP_TEST_OCEANBASE_SYSTEM_INSTALL") != "upgrade" {
		t.Skip("requires the completed OceanBase v49 installation fixture")
	}
	deploy, err := platformmysql.OpenInstallation("system")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := deploy.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if !database.IsOceanBase(deploy) {
		t.Fatal("expected OceanBase installer")
	}
	nodes := oceanBaseIAMNodes(t)
	const target = migration.MySQLIAMFoundationVersion
	revision := func(db *gorm.DB, want, pending int64) {
		t.Helper()
		var v, p int64
		if err := db.Raw("SELECT version,pending_version FROM startup_schema_revision WHERE owner='system_iam_foundation'").Row().Scan(&v, &p); err != nil || v != want || p != pending {
			t.Fatalf("IAM revision %d/%d, expected %d/%d: %v", v, p, want, pending, err)
		}
	}
	type admin struct {
		Code                                               string
		Tenant, Principal, Membership, Assignment, Version int64
	}
	admins := func(db *gorm.DB) []admin {
		t.Helper()
		var rows []admin
		if err := db.Raw(`SELECT t.code,t.id AS tenant,p.id AS principal,m.id AS membership,a.id AS assignment,p.authorization_version AS version
 FROM tenants t JOIN tenant_memberships m ON m.tenant_id=t.id AND m.status='active'
 JOIN principals p ON p.id=m.principal_id AND p.status='active' AND p.principal_type='user'
 JOIN role_assignments a ON a.tenant_id=t.id AND a.principal_id=p.id AND a.status='active'
 JOIN roles r ON r.id=a.role_id AND r.role_key='tenant.administrator' AND r.status='active'
 WHERE t.initialized_at IS NOT NULL ORDER BY t.code`).Scan(&rows).Error; err != nil || len(rows) != 2 || rows[0].Code != "identity-a" || rows[1].Code != "identity-b" || rows[0].Tenant == rows[1].Tenant {
			t.Fatalf("unexpected original tenant administrators: %v %v", rows, err)
		}
		return rows
	}
	noUpgradeRows := func(db *gorm.DB) {
		t.Helper()
		var found int
		if err := db.Raw(`SELECT
 (SELECT COUNT(*) FROM service_principals WHERE name IN ('addp-knowledge','addp-knowledge-publisher'))+
 (SELECT COUNT(*) FROM oauth_clients WHERE client_id IN ('addp-knowledge','addp-knowledge-publisher'))+
 (SELECT COUNT(*) FROM roles WHERE role_key IN ('tenant.knowledge_runtime','platform.knowledge_runtime'))+
 (SELECT COUNT(*) FROM permissions WHERE owner_module='knowledge' OR permission_key IN
 ('develop.prompt_execution.read','inference.prompt_profile.read','inference.prompt_segment.execute','iam.api_consumer_credential.update'))`).Row().Scan(&found); err != nil || found != 0 {
			t.Fatalf("unexpected upgrade catalog rows: %d %v", found, err)
		}
	}
	revision(nodes[0], 49, 0)
	original := admins(nodes[0])
	noUpgradeRows(nodes[0])
	if err := deploy.Exec(`CREATE TRIGGER addp_test_interrupt_iam_upgrade BEFORE UPDATE ON startup_schema_revision FOR EACH ROW
 BEGIN
 IF NEW.owner='system_iam_foundation' AND OLD.version=49 AND OLD.pending_version>49 AND NEW.version=OLD.pending_version AND NEW.pending_version=0 THEN
 SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='test interrupted IAM upgrade';
 END IF;
 END`).Error; err != nil {
		t.Fatal(err)
	}
	if err := prepareDatabase("system", io.Discard, false); err == nil || !strings.Contains(err.Error(), "test interrupted IAM upgrade") {
		t.Fatalf("missing IAM completion interruption: %v", err)
	}
	for _, db := range nodes {
		revision(db, 49, target)
		noUpgradeRows(db)
		if !slices.Equal(original, admins(db)) {
			t.Fatal("interrupted upgrade changed tenant administrators")
		}
		if err := migration.CheckMySQLSystemStartup(db); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("system_iam_foundation has unfinished MySQL migration to version %d", target)) {
			t.Fatalf("runtime must refuse incomplete IAM upgrade: %v", err)
		}
	}
	t.Logf("IAM 49/0 -> 49/%d: all three nodes rejected startup, no upgrade rows, administrators unchanged", target)
	if err := deploy.Exec("DROP TRIGGER addp_test_interrupt_iam_upgrade").Error; err != nil {
		t.Fatal(err)
	}
	// Revisions 54 and 56 each insert one administrator binding. The role
	// trigger bumps a principal once per binding, even across two tenants.
	upgraded := slices.Clone(original)
	for i := range upgraded {
		upgraded[i].Version += 2
	}
	var stable []knowledgeBinding
	for pass := 1; pass <= 2; pass++ {
		if err := prepareDatabase("system", io.Discard, false); err != nil {
			t.Fatal(err)
		}
		for _, db := range nodes {
			revision(db, target, 0)
			if err := migration.CheckMySQLSystemStartup(db); err != nil {
				t.Fatal(err)
			}
			if got := admins(db); !slices.Equal(upgraded, got) {
				t.Fatalf("unexpected administrators after upgrade: got %v want %v", got, upgraded)
			}
			checkAdministratorBindings(t, db)
			bindings := checkKnowledgeRuntime(t, db, []int64{original[0].Tenant, original[1].Tenant})
			var prompts []string
			if err := db.Raw(`SELECT CONCAT(r.role_key,'/',p.permission_key,'/',rp.source_type)
 FROM permissions p JOIN role_permissions rp ON rp.permission_id=p.id JOIN roles r ON r.id=rp.role_id
 WHERE p.permission_key IN ('develop.prompt_execution.read','inference.prompt_profile.read','inference.prompt_segment.execute')
 ORDER BY r.role_key`).Scan(&prompts).Error; err != nil || !slices.Equal(prompts, []string{
				"tenant.ai_workflow_runtime/inference.prompt_segment.execute/product",
				"tenant.develop_runtime/inference.prompt_profile.read/product",
				"tenant.inference_runtime/develop.prompt_execution.read/product",
			}) {
				t.Fatalf("unexpected prompt grants: %v %v", prompts, err)
			}
			if stable == nil {
				stable = bindings
			}
			if !slices.Equal(stable, bindings) {
				t.Fatal("Knowledge identity or binding changed across nodes or repeat installation")
			}
		}
		t.Logf("IAM %d/0 pass %d: three nodes, two existing tenants, restricted Knowledge role, disabled client, no default library grants, exact prompt grants", target, pass)
	}
}

func checkAdministratorBindings(t *testing.T, db *gorm.DB) {
	t.Helper()
	var keys []string
	if err := db.Raw(`SELECT p.permission_key FROM role_permissions b
		JOIN roles r ON r.id=b.role_id JOIN permissions p ON p.id=b.permission_id
		WHERE b.source_type='product' AND r.tenant_id IS NULL AND r.role_key='tenant.administrator'
		  AND r.status='active' AND p.status='active'
		  AND p.permission_key IN ('asset.entry.read','iam.api_consumer_credential.update')
		ORDER BY p.permission_key`).Scan(&keys).Error; err != nil || !slices.Equal(keys, []string{"asset.entry.read", "iam.api_consumer_credential.update"}) {
		t.Fatalf("tenant administrator upgrade bindings: %v %v", keys, err)
	}
}

type knowledgeBinding struct{ Tenant, Principal, Membership, Assignment int64 }

func checkKnowledgeRuntime(t *testing.T, db *gorm.DB, tenants []int64) []knowledgeBinding {
	t.Helper()
	var permissions []string
	if err := db.Raw(`SELECT permission_key FROM permissions WHERE owner_module='knowledge' AND status='active' ORDER BY permission_key`).Scan(&permissions).Error; err != nil || !slices.Equal(permissions, []string{"knowledge.library.create", "knowledge.library.read", "knowledge.library.update"}) {
		t.Fatalf("unexpected Knowledge library permissions: %v %v", permissions, err)
	}
	var grants int
	if err := db.Raw(`SELECT COUNT(*) FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id WHERE p.owner_module='knowledge'`).Row().Scan(&grants); err != nil || grants != 0 {
		t.Fatalf("unexpected library grants: %d %v", grants, err)
	}
	var bindings []knowledgeBinding
	if err := db.Raw(`SELECT t.id AS tenant, s.id AS principal, m.id AS membership,a.id AS assignment
 FROM service_principals s JOIN principals p ON p.id=s.id AND p.status='active'
 JOIN oauth_clients c ON c.service_principal_id=s.id AND c.client_id='addp-knowledge' AND c.status='disabled' AND c.client_secret_hash IS NULL
 JOIN tenant_memberships m ON m.principal_id=s.id AND m.status='active' AND m.source_type='bootstrap'
 JOIN tenants t ON t.id=m.tenant_id AND t.initialized_at=m.joined_at AND t.initialized_by_principal_id=m.created_by_principal_id
 JOIN role_assignments a ON a.principal_id=s.id AND a.tenant_id=t.id AND a.scope_type='tenant' AND a.status='active'
 JOIN roles r ON r.id=a.role_id AND r.tenant_id IS NULL AND r.role_type='tenant_builtin' AND r.role_key='tenant.knowledge_runtime'
 WHERE s.name='addp-knowledge' AND s.owner_scope='platform' AND a.source_type='bootstrap' AND a.valid_until IS NULL
 AND a.valid_from=t.initialized_at ORDER BY t.code`).Scan(&bindings).Error; err != nil || len(bindings) != len(tenants) {
		t.Fatalf("unexpected Knowledge bindings: %v %v", bindings, err)
	}
	repo := iam.NewRepository(db)
	for i, b := range bindings {
		if b.Tenant != tenants[i] || b.Principal != bindings[0].Principal {
			t.Fatal("incorrect tenant or service identity")
		}
		rows, err := repo.ListEffectiveRoleAssignmentPermissions(t.Context(), b.Principal, iam.PrincipalTypeServicePrincipal, iam.ContextTypeTenant, &b.Tenant, &b.Membership, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, row := range rows {
			if row.AssignmentID != b.Assignment || row.RoleKey != "tenant.knowledge_runtime" {
				t.Fatal("unrelated Knowledge assignment")
			}
			keys = append(keys, row.PermissionKey)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, []string{"inference.runtime.execute", "security.protection_projection.read", "security.protection_projection.update", "system.engine_descriptor.read"}) {
			t.Fatalf("unexpected Knowledge role permissions: %v", keys)
		}
	}
	var platform []string
	if err := db.Raw(`SELECT CONCAT(c.client_id,'/',r.role_key,'/',p.permission_key)
        FROM oauth_clients c JOIN role_assignments a ON a.principal_id=c.service_principal_id
        JOIN roles r ON r.id=a.role_id JOIN role_permissions b ON b.role_id=r.id JOIN permissions p ON p.id=b.permission_id
        WHERE c.client_id IN ('addp-knowledge','addp-knowledge-publisher') AND c.status='disabled' AND c.client_secret_hash IS NULL
        AND a.status='active' AND a.scope_type='platform' AND a.tenant_id IS NULL ORDER BY c.client_id`).Scan(&platform).Error; err != nil ||
		!slices.Equal(platform, []string{"addp-knowledge/platform.knowledge_runtime/system.runtime_registry.update", "addp-knowledge-publisher/platform.module_publisher/system.module_declaration.publish"}) {
		t.Fatalf("unexpected Knowledge platform grants: %v %v", platform, err)
	}
	var total int
	if err := db.Raw("SELECT COUNT(*) FROM role_assignments a JOIN oauth_clients c ON c.service_principal_id=a.principal_id WHERE c.client_id IN ('addp-knowledge','addp-knowledge-publisher')").Row().Scan(&total); err != nil || total != len(tenants)+2 {
		t.Fatalf("unexpected Knowledge assignments: %d %v", total, err)
	}
	var denied *mysqldriver.MySQLError
	if err := db.Exec("UPDATE role_assignments SET status=status WHERE id=?", bindings[0].Assignment).Error; !errors.As(err, &denied) || denied.Number != 1142 {
		t.Fatalf("expected restricted runtime write denial: %v", err)
	}
	return bindings
}
