package migration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	"github.com/addp/common/schema"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
	passwordutils "github.com/addp/system/pkg/utils"
	"github.com/google/uuid"
	"github.com/pquerna/otp/totp"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestMySQLIAMFoundation(t *testing.T) {
	if os.Getenv("ADDP_TEST_MYSQL_SYSTEM_IAM_FOUNDATION") != "1" {
		t.Skip("run the disposable platform-system-iam-foundation MySQL gate")
	}
	dialector, err := platformmysql.Dialector(database.Config{
		Host: "127.0.0.1", Port: os.Getenv("ADDP_TEST_MYSQL_PORT"),
		User: os.Getenv("ADDP_TEST_MYSQL_USER"), Password: os.Getenv("ADDP_TEST_MYSQL_PASSWORD"),
		DBName: "system", ConnectTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(dialector, &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })

	// Build revision 6 with the native MySQL definitions before testing an upgrade.
	applyDDL := func(conn *gorm.DB, files ...string) error {
		for _, file := range files {
			ddl, err := mysqlIAMFoundationSQL.ReadFile("mysql_iam/" + file)
			if err != nil {
				return err
			}
			statement, err := database.RenderMySQLDDL(conn, string(ddl))
			if err != nil {
				return fmt.Errorf("render historical IAM migration %s: %w", file, err)
			}
			if err := conn.Exec(statement).Error; err != nil {
				return fmt.Errorf("apply historical IAM migration %s: %w", file, err)
			}
		}
		return nil
	}
	err = schema.MigrateMySQL(db, mysqlIAMFoundationOwner, 6, func(conn *gorm.DB) error {
		files, err := fs.ReadDir(mysqlIAMFoundationSQL, "mysql_iam")
		if err != nil {
			return err
		}
		for _, file := range files {
			if file.Name() > "052_refresh_tokens_before_delete.sql" {
				break
			}
			if err := applyDDL(conn, file.Name()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	mustExec := func(query string, args ...any) {
		t.Helper()
		if err := db.Exec(query, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	mustExec("ALTER TABLE principals AUTO_INCREMENT=1000")
	mustExec("INSERT INTO principals (id, principal_type) VALUES (100, 'user'), (101, 'service_principal'), (103, 'user')")
	mustExec("INSERT INTO users (id, display_name) VALUES (100, ?), (103, 'Another user')", "验证用户 🧪")

	mustExec("INSERT INTO tenants (id, code, name) VALUES (1, 'before-upgrade', 'Before upgrade')")
	interrupted := errors.New("fixture interrupt after audit log DDL")
	err = schema.MigrateMySQL(db, mysqlIAMFoundationOwner, 33, func(conn *gorm.DB) error {
		if err := applyDDL(conn, "053_audit_logs.sql"); err != nil {
			return err
		}
		return interrupted
	})
	if !errors.Is(err, interrupted) {
		t.Fatalf("upgrade did not reach the interruption: %v", err)
	}
	if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 6); err == nil {
		t.Fatal("pending upgrade passed the previous revision check")
	}
	if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 33); err == nil {
		t.Fatal("partial upgrade passed the new revision check")
	}
	bindingState := os.Getenv("ADDP_TEST_MYSQL_REV33_BINDING")
	switch bindingState {
	case "binding_already_exists", "binding_skipped_by_the_old_upgrade":
	default:
		t.Fatalf("missing or unknown revision 33 map publication fixture: %q", bindingState)
	}
	// Build the two known revision 33 catalogs before any later permissions exist.
	if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 33, "mysql_iam", func(tx *gorm.DB, from int64) error {
		if err := installMySQLIAMCatalogThrough34(tx, from); err != nil {
			return err
		}
		if bindingState == "binding_skipped_by_the_old_upgrade" {
			result := tx.Exec(`
						DELETE binding FROM role_permissions binding
						JOIN roles role ON role.id = binding.role_id
						JOIN permissions permission ON permission.id = binding.permission_id
						WHERE role.role_key = 'tenant.service_publisher'
						  AND role.tenant_id IS NULL
						  AND permission.permission_key = 'service.definition.publish'
					`)
			if result.Error != nil || result.RowsAffected != 1 {
				return fmt.Errorf("prepare missing map publication binding: changed=%d error=%v", result.RowsAffected, result.Error)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 33); err != nil {
		t.Fatal(err)
	}
	t.Run("revision 33 map publication", func(t *testing.T) {
		t.Run(bindingState, func(t *testing.T) {
			var originalUpdatedAt time.Time
			if err := db.Raw("SELECT updated_at FROM permissions WHERE permission_key='service.definition.publish'").Row().Scan(&originalUpdatedAt); err != nil {
				t.Fatal(err)
			}
			var cdcSourcePermissions int
			if err := db.Raw("SELECT COUNT(*) FROM permissions WHERE permission_key='transfer.cdc_source.read'").Row().Scan(&cdcSourcePermissions); err != nil || cdcSourcePermissions != 0 {
				t.Fatalf("revision 33 contains %d revision 35 CDC source permissions: %v", cdcSourcePermissions, err)
			}
			if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 37, "mysql_iam", installMySQLIAMCatalogThrough37); err != nil {
				t.Fatal(err)
			}
			if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 37); err != nil {
				t.Fatal(err)
			}
			if !t.Run("revision 37 to 38 keeps WMS permission and backfills CDC worker", func(t *testing.T) {
				assertCDCWorkerUpgradeFromMySQL37(t, db)
			}) {
				t.FailNow()
			}
			var updatedAt time.Time
			if err := db.Raw("SELECT updated_at FROM permissions WHERE permission_key='service.definition.publish'").Row().Scan(&updatedAt); err != nil {
				t.Fatal(err)
			}
			if !updatedAt.Equal(originalUpdatedAt) {
				t.Fatal("the already active map publication permission was rewritten")
			}
			assertInstalledMachineCatalog(t, pool)
			assertManifestCatalog(t, pool, "mysql", manifestRepositoryRoot)
		})
	})
	var existingCode string
	if err := db.Raw("SELECT code FROM tenants WHERE id=1").Row().Scan(&existingCode); err != nil || existingCode != "before-upgrade" {
		t.Fatalf("upgrade did not retain the existing tenant: %q, %v", existingCode, err)
	}
	for _, invalid := range []struct{ name, query string }{
		{"missing principal", "INSERT INTO users (id, display_name) VALUES (999, 'User')"},
		{"different principal subtype", "INSERT INTO users (id, display_name) VALUES (101, 'User')"},
		{"existing subtype changes type", "UPDATE principals SET principal_type='service_principal' WHERE id=100"},
		{"inactive principal without time", "UPDATE principals SET status='deactivated' WHERE id=100"},
		{"nonpositive version", "UPDATE principals SET authorization_version=0 WHERE id=100"},
		{"empty display name", "UPDATE users SET display_name=' ' WHERE id=100"},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			if err := db.Exec(invalid.query).Error; err == nil {
				t.Fatal("schema accepted the invalid IAM fact")
			}
		})
	}

	mustExec("UPDATE principals SET authorization_version=authorization_version+1, updated_at='2000-01-01' WHERE id=100")
	mustExec("UPDATE users SET updated_at='2000-01-01' WHERE id=100")
	if err := MigrateMySQLIAMFoundation(db); err != nil {
		t.Fatal(err)
	}
	var display string
	var version int64
	var principalUpdated, userUpdated time.Time
	err = db.Raw(`SELECT u.display_name, p.authorization_version, p.updated_at, u.updated_at
		FROM principals p JOIN users u ON u.id=p.id WHERE p.id=100`).Row().Scan(&display, &version, &principalUpdated, &userUpdated)
	if err != nil || display != "验证用户 🧪" || version != 2 || principalUpdated.Year() <= 2000 || userUpdated.Year() <= 2000 {
		t.Fatalf("restarted schema returned wrong persisted data or timestamps: %q %d %v %v %v", display, version, principalUpdated, userUpdated, err)
	}

	rollback := errors.New("fixture rollback after identity writes")
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("INSERT INTO principals (id, principal_type) VALUES (102, 'user')").Error; err != nil {
			return err
		}
		if err := tx.Exec("INSERT INTO users (id, display_name) VALUES (102, 'Rollback')").Error; err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("identity transaction did not reach the rollback: %v", err)
	}
	var leftovers int
	if err := db.Raw("SELECT COUNT(*) FROM principals WHERE id=102").Scan(&leftovers).Error; err != nil || leftovers != 0 {
		t.Fatalf("identity rollback left a principal: %d, %v", leftovers, err)
	}

	t.Run("tenant audit summary and day trend", func(t *testing.T) {
		ctx := t.Context()
		const eventName = "system.audit_report_test"
		mustExec(`INSERT INTO audit_logs (event_name,module_name,result,risk_level,context_type,tenant_id,created_at) VALUES
			(?,'system','succeeded','low','tenant',1,'2026-01-01 23:59:59'),
			(?,'system','failed','high','tenant',1,'2026-01-02 00:00:00'),
			(?,'system','denied','critical','tenant',1,'2026-01-02 00:00:01'),
			(?,'system','ignored','low','tenant',1,'2026-01-02 00:00:02'),
			(?,'system','succeeded','high','platform',NULL,'2026-01-01 23:59:59')`, eventName, eventName, eventName, eventName, eventName)
		repo := iam.NewRepository(db)
		tenant := int64(1)
		q := iam.AuditQuery{TenantID: &tenant, EventName: eventName}
		summary, err := repo.GetAuditSummary(ctx, q)
		want := iam.AuditSummary{Total: 4, Succeeded: 1, Failed: 1, Denied: 1, Ignored: 1, HighRisk: 2}
		if err != nil || *summary != want {
			t.Fatalf("summary=%+v err=%v", summary, err)
		}
		points, err := repo.GetAuditTrends(ctx, q)
		if err != nil || len(points) != 2 {
			t.Fatalf("trends=%+v err=%v", points, err)
		}
		if points[0].Date.Format("2006-01-02") != "2026-01-01" || points[0].Total != 1 || points[0].Succeeded != 1 ||
			points[1].Date.Format("2006-01-02") != "2026-01-02" || points[1].Total != 3 || points[1].Failed != 1 || points[1].Denied != 1 {
			t.Fatalf("daily counts=%+v", points)
		}
		q.EventName = "system.audit_report_empty"
		summary, err = repo.GetAuditSummary(ctx, q)
		if err != nil || *summary != (iam.AuditSummary{}) {
			t.Fatalf("empty summary=%+v err=%v", summary, err)
		}
	})
	t.Run("tenant membership and authorization version", func(t *testing.T) {
		testMySQLIAMMembership(t, db)
	})
	t.Run("local password credential", func(t *testing.T) {
		testMySQLIAMLocalAccount(t, db)
	})
	t.Run("TOTP credential", func(t *testing.T) {
		testMySQLIAMMFACredential(t, db)
	})
	t.Run("browser session", func(t *testing.T) {
		testMySQLBrowserSession(t, db)
	})
	t.Run("concurrent tenant administrator revocations", func(t *testing.T) {
		testMySQLTenantAdministrator(t, db)
	})
	t.Run("oauth service credential", func(t *testing.T) {
		testMySQLOAuthServiceCredential(t, db)
	})
	t.Run("oauth service token session", func(t *testing.T) {
		testMySQLTokenSession(t, db)
	})
	t.Run("refresh token linkage and rollback", func(t *testing.T) {
		testMySQLRefreshTokenLinkage(t, db)
	})
	t.Run("effective role permission projection", func(t *testing.T) {
		testMySQLRolePermissionProjection(t, db)
	})
	t.Run("service credential provisioning and audit rollback", func(t *testing.T) {
		testMySQLServiceProvisioner(t, db)
	})
	t.Run("offline bootstrap state", func(t *testing.T) {
		ctx := context.Background()
		repo := iam.NewRepository(db)
		now, err := repo.CurrentDatabaseTime(ctx)
		if err != nil {
			t.Fatal(err)
		}
		hash := strings.Repeat("a", 64)
		state := iam.IAMBootstrapState{Singleton: true, Status: iam.IAMBootstrapStatusPrepared, SecretHash: &hash, PreparedAt: now, ExpiresAt: now.Add(time.Hour)}
		if err := repo.CreateIAMBootstrapState(ctx, &state); err != nil {
			t.Fatal(err)
		}
		if err := repo.CreateIAMBootstrapState(ctx, &state); err == nil {
			t.Fatal("created a second bootstrap preparation")
		}
		if err := db.Exec("UPDATE iam_bootstrap_state SET expires_at=DATE_ADD(expires_at,INTERVAL 1 HOUR)").Error; err == nil {
			t.Fatal("extended bootstrap preparation")
		}
		rollback := errors.New("roll back bootstrap completion")
		if err := repo.Transaction(ctx, func(tx *iam.Repository) error {
			if err := tx.CompleteIAMBootstrap(ctx, now); err != nil {
				return err
			}
			return rollback
		}); !errors.Is(err, rollback) {
			t.Fatal(err)
		}
		saved, err := repo.LockIAMBootstrapState(ctx)
		if err != nil || saved.Status != iam.IAMBootstrapStatusPrepared || saved.SecretHash == nil || *saved.SecretHash != hash {
			t.Fatalf("preparation was not restored after rollback: %v", err)
		}
		if err := repo.CompleteIAMBootstrap(ctx, now); err != nil {
			t.Fatal(err)
		}
		saved, err = repo.LockIAMBootstrapState(ctx)
		if err != nil || saved.Status != iam.IAMBootstrapStatusCompleted || saved.SecretHash != nil || saved.CompletedAt == nil {
			t.Fatalf("unexpected completed state: %v", err)
		}
		if err := repo.CompleteIAMBootstrap(ctx, now); !errors.Is(err, commonapi.ErrConflict) {
			t.Fatalf("second completion: %v", err)
		}
		for _, query := range []string{"UPDATE iam_bootstrap_state SET status='prepared',secret_hash=REPEAT('b',64),completed_at=NULL", "DELETE FROM iam_bootstrap_state"} {
			if err := db.Exec(query).Error; err == nil {
				t.Fatal("removed or reopened completed bootstrap")
			}
		}
	})
	t.Run("tenant initialization with installed roles", func(t *testing.T) {
		service := iam.NewPlatformTenantService(iam.NewRepository(db), nil)
		tenant, err := service.Create(context.Background(), iam.CreateTenantInput{
			Code: "runtime-install", Name: "Runtime install", ActorPrincipalID: 100, InitialAdministratorPrincipalID: 103,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !tenant.Initialized {
			t.Fatal("new tenant is not initialized")
		}
		// Compare with the published roles, independently of the tenant bootstrap list.
		runtimes := assertMySQLTenantRuntimes(t, db, tenant.ID, mysqlIAMTenantCatalogV15, mysqlIAMTransferCDCWorkerV38, mysqlIAMSemanticV45, mysqlIAMKnowledgeV50)
		var admins, assignments, members, audits int
		if err := db.Raw(`SELECT COUNT(CASE WHEN r.role_key='tenant.administrator' AND a.principal_id=103 THEN 1 END),
			COUNT(*),
			(SELECT COUNT(*) FROM tenant_memberships WHERE tenant_id=? AND status='active'),
			(SELECT COUNT(*) FROM audit_logs WHERE entity_type='tenant' AND entity_id=CAST(? AS CHAR) AND event_name='iam.tenant.created')
			FROM role_assignments a JOIN roles r ON r.id=a.role_id
			WHERE a.tenant_id=? AND a.scope_type='tenant' AND a.status='active'`, tenant.ID, tenant.ID, tenant.ID).Row().Scan(&admins, &assignments, &members, &audits); err != nil {
			t.Fatal(err)
		}
		if admins != 1 || assignments != runtimes+1 || members != runtimes+1 || audits != 1 {
			t.Fatalf("administrators=%d runtimes=%d assignments=%d memberships=%d creation audits=%d", admins, runtimes, assignments, members, audits)
		}
		testMySQLScanIdentity(t, db, tenant.ID, 103)
		t.Run("task authorization subjects", func(t *testing.T) {
			ctx := t.Context()
			var memberID int64
			if err := db.Table("tenant_memberships").Select("id").Where("tenant_id=? AND principal_id=103", tenant.ID).Take(&memberID).Error; err != nil {
				t.Fatal(err)
			}
			repo := iam.NewRepository(db)
			subject := iam.TaskAuthorizationSubject{OwnerModule: "orchestrator", TaskType: "orchestration", TaskRef: uuid.New(),
				DefinitionHash: strings.Repeat("a", 64), TenantID: tenant.ID, PrincipalID: 103, TenantMembershipID: memberID, AuthorizationVersion: 1, AuthorizedAt: time.Now().UTC()}
			if err := repo.CreateTaskAuthorizationSubject(ctx, &subject); err != nil {
				t.Fatal(err)
			}
			stored, err := repo.GetTaskAuthorizationSubject(ctx, subject.ID)
			if err != nil || stored.TaskRef != subject.TaskRef || stored.DefinitionHash != subject.DefinitionHash {
				t.Fatalf("read task subject: %v", err)
			}
			subject.ID = 0
			if err := repo.CreateTaskAuthorizationSubject(ctx, &subject); !errors.Is(err, commonapi.ErrConflict) {
				t.Fatalf("duplicate subject: %v", err)
			}
			subject.OwnerModule = "transfer"
			if err := repo.CreateTaskAuthorizationSubject(ctx, &subject); err == nil {
				t.Fatal("accepted a mismatched owner and task type")
			}
			subject.TaskType = "sync"
			if err := repo.CreateTaskAuthorizationSubject(ctx, &subject); err != nil {
				t.Fatal(err)
			}
		})
	})
}

func testMySQLIAMMembership(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx := context.Background()
	repo := iam.NewRepository(db)
	longCode := strings.Repeat("租", 1100)
	lab := iam.Tenant{ID: 10, Code: " " + longCode + " ", Name: "Lab"}
	if err := repo.CreateTenant(ctx, &lab); err != nil || lab.Code != longCode {
		t.Fatalf("create normalized tenant: %v", err)
	}
	other := iam.Tenant{ID: 11, Code: longCode + "x", Name: "Other"}
	if err := repo.CreateTenant(ctx, &other); err != nil {
		t.Fatal(err)
	}
	duplicateTenant := iam.Tenant{Code: longCode, Name: "Duplicate"}
	if err := repo.CreateTenant(ctx, &duplicateTenant); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("duplicate tenant code returned %v", err)
	}
	if err := db.Exec("UPDATE tenants SET initialized_at = NOW() WHERE id = 10").Error; err == nil {
		t.Fatal("schema accepted an incomplete tenant initialization fact")
	}
	if err := db.Exec("INSERT INTO tenants (code, name) VALUES ('UPPER', 'Invalid')").Error; err == nil {
		t.Fatal("schema accepted an unnormalized tenant code")
	}

	version := func(expected int64) {
		t.Helper()
		var actual int64
		if err := db.Raw("SELECT authorization_version FROM principals WHERE id = 100").Row().Scan(&actual); err != nil || actual != expected {
			t.Fatalf("authorization version = %d, want %d: %v", actual, expected, err)
		}
	}
	initial := int64(2)
	version(initial)
	membership := iam.TenantMembership{
		TenantID: 10, PrincipalID: 100, SourceType: "invitation", JoinedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
	if err := repo.CreateTenantMembership(ctx, &membership); err != nil {
		t.Fatal(err)
	}
	version(initial + 1)
	duplicate := membership
	duplicate.ID = 0
	if err := repo.CreateTenantMembership(ctx, &duplicate); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("duplicate membership returned %v", err)
	}
	for _, invalid := range []string{
		"UPDATE tenant_memberships SET tenant_id = 11 WHERE tenant_id = 10",
		"UPDATE tenant_memberships SET principal_id = 101 WHERE tenant_id = 10",
		"UPDATE tenant_memberships SET status = 'ended' WHERE tenant_id = 10",
		"UPDATE tenant_memberships SET expires_at = joined_at WHERE tenant_id = 10",
		"UPDATE tenant_memberships SET source_type = 'unknown' WHERE tenant_id = 10",
		"INSERT INTO tenant_memberships (tenant_id, principal_id, source_type, joined_at) VALUES (99, 100, 'manual', NOW())",
	} {
		if err := db.Exec(invalid).Error; err == nil {
			t.Fatalf("accepted invalid member change: %s", invalid)
		}
	}
	version(initial + 1)

	rollback := errors.New("rollback membership")
	err := repo.Transaction(ctx, func(tx *iam.Repository) error {
		locked, err := tx.LockTenantMembership(ctx, 10, 100)
		if err != nil {
			return err
		}
		if err := tx.UpdateTenantMembershipLifecycle(ctx, locked.ID, "suspended", nil, nil); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("membership transaction did not reach rollback: %v", err)
	}
	version(initial + 1)
	restored, err := repo.LockTenantMembership(ctx, 10, 100)
	if err != nil || restored.Status != "active" {
		t.Fatalf("rollback did not restore active membership: %+v, %v", restored, err)
	}
	ended := time.Now().UTC()
	if err := repo.UpdateTenantMembershipLifecycle(ctx, membership.ID, "ended", &ended, nil); err != nil {
		t.Fatal(err)
	}
	version(initial + 2)
	if err := db.Exec("DELETE FROM tenant_memberships WHERE id = ?", membership.ID).Error; err != nil {
		t.Fatal(err)
	}
	version(initial + 3)
}

func testMySQLIAMLocalAccount(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx := context.Background()
	repo := iam.NewRepository(db)
	const password = "fixture-only-pw-2026"
	hash, err := passwordutils.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	username := "ＡÉ" + strings.Repeat("用户名", 400)
	normalized := "aé" + strings.Repeat("用户名", 400)
	now := time.Now().UTC().Truncate(time.Microsecond)
	account := iam.LocalAccount{UserID: 100, Username: username, PasswordHash: hash, PasswordChangedAt: now}
	if err := repo.CreateLocalAccount(ctx, &account); err != nil {
		t.Fatal(err)
	}
	identity, err := repo.GetLocalUserIdentityByUsername(ctx, " "+normalized+" ")
	if err != nil || identity.AccountID != account.ID || identity.NormalizedUsername != normalized ||
		!passwordutils.CheckPassword(password, identity.PasswordHash) ||
		passwordutils.CheckPassword("wrong-password", identity.PasswordHash) {
		t.Fatalf("username or password lookup failed: %v", err)
	}
	lookup, err := repo.GetLocalAccountByNormalizedUsername(ctx, normalized)
	if err != nil || lookup.ID != account.ID {
		t.Fatalf("normalized username lookup failed: %v", err)
	}
	if _, err := repo.GetLocalUserIdentityByUsername(ctx, strings.Replace(normalized, "é", "e", 1)); !errors.Is(err, commonapi.ErrNotFound) {
		t.Fatalf("distinct normalized username returned %v", err)
	}
	duplicate := iam.LocalAccount{UserID: 103, Username: normalized, PasswordHash: hash, PasswordChangedAt: now}
	if err := repo.CreateLocalAccount(ctx, &duplicate); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("equivalent normalized username returned %v", err)
	}
	for _, change := range []string{"password_hash = ''", "locked_until = NOW()", "status = 'other'"} {
		if err := db.Exec("UPDATE local_accounts SET "+change+" WHERE id = ?", account.ID).Error; err == nil {
			t.Fatalf("invalid account change succeeded: %s", change)
		}
	}

	replacement, err := passwordutils.HashPassword("new-fixture-password")
	if err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("rollback credential")
	err = repo.Transaction(ctx, func(tx *iam.Repository) error {
		if err := tx.UpdateLocalAccountPassword(ctx, account.ID, replacement, now.Add(time.Minute)); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("password change did not reach rollback: %v", err)
	}
	lookup, err = repo.GetLocalAccountByUserID(ctx, account.UserID)
	if err != nil || lookup.PasswordHash != hash || !lookup.PasswordChangedAt.Equal(now) {
		t.Fatalf("rollback changed the original password credential: %v", err)
	}
	if err := repo.UpdateLocalAccountPassword(ctx, account.ID, replacement, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	lookup, err = repo.GetLocalAccountByUserID(ctx, account.UserID)
	if err != nil || !passwordutils.CheckPassword("new-fixture-password", lookup.PasswordHash) {
		t.Fatalf("committed password change could not be verified: %v", err)
	}
}

func testMySQLIAMMFACredential(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx := context.Background()
	repo := iam.NewRepository(db)
	cipher, err := iam.NewMFACredentialCipher(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	const secret = "JBSWY3DPEHPK3PXP"
	ciphertext, nonce, version, err := cipher.EncryptTOTPSecret(100, secret)
	if err != nil {
		t.Fatal(err)
	}
	credential := iam.MFACredential{
		UserID: 100, Method: "totp", Status: iam.MFACredentialStatusActive,
		SecretCiphertext: ciphertext, SecretNonce: nonce, KeyVersion: version,
	}
	if err := repo.CreateMFACredential(ctx, &credential); err != nil {
		t.Fatal(err)
	}
	replacement := credential
	replacement.ID = 0
	if err := repo.CreateMFACredential(ctx, &replacement); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("duplicate active TOTP credential returned %v", err)
	}
	if err := repo.Transaction(ctx, func(tx *iam.Repository) error {
		stored, err := tx.LockActiveMFACredential(ctx, 100)
		if err != nil {
			return err
		}
		decrypted, err := cipher.DecryptTOTPSecret(stored)
		if err != nil || decrypted != secret {
			return errors.New("stored TOTP ciphertext failed round-trip")
		}
		return tx.UpdateMFALastAcceptedCounter(ctx, stored.ID, 10)
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateMFALastAcceptedCounter(ctx, credential.ID, 10); !errors.Is(err, commonapi.ErrUnauthorized) {
		t.Fatalf("replayed TOTP counter returned %v", err)
	}
	if err := repo.DisableMFACredential(ctx, credential.ID); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		"UPDATE mfa_credentials SET status = 'active' WHERE id = ?",
		"UPDATE mfa_credentials SET last_accepted_counter = NULL WHERE id = ?",
		"UPDATE mfa_credentials SET user_id = 103 WHERE id = ?",
		"DELETE FROM mfa_credentials WHERE id = ?",
	} {
		if err := db.Exec(invalid, credential.ID).Error; err == nil {
			t.Fatalf("invalid MFA credential change succeeded: %s", invalid)
		}
	}
	if err := repo.CreateMFACredential(ctx, &replacement); err != nil {
		t.Fatal(err)
	}
	active, err := repo.LockActiveMFACredential(ctx, 100)
	if err != nil || active.ID != replacement.ID || active.LastAcceptedCounter != nil {
		t.Fatalf("replacement MFA credential could not be read: %v", err)
	}
	t.Run("login challenge and one-time verification", func(t *testing.T) {
		service, err := iam.NewMFAService(repo, cipher, iam.MFAServiceConfig{}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		user, err := repo.GetPrincipal(ctx, credential.UserID)
		if err != nil {
			t.Fatal(err)
		}
		now, err := repo.CurrentDatabaseTime(ctx)
		if err != nil {
			t.Fatal(err)
		}
		challenge, err := service.BeginChallenge(ctx, &iam.AuthenticatedLocalUser{
			PrincipalID: user.ID, AuthorizationVersion: user.AuthorizationVersion, AuthenticatedAt: now,
		}, iam.AuditMetadata{})
		if err != nil {
			t.Fatal(err)
		}
		code, err := totp.GenerateCode(secret, now)
		if err != nil {
			t.Fatal(err)
		}
		input := iam.VerifyMFAChallengeInput{ChallengeToken: challenge.ChallengeToken, Code: code}
		verified, err := service.VerifyChallenge(ctx, input)
		if err != nil || verified.PrincipalID != user.ID || verified.Authentication.AssuranceLevel != iam.AssuranceLevelAAL2 {
			t.Fatalf("login challenge was not verified at AAL2: %v", err)
		}
		if _, err := service.VerifyChallenge(ctx, input); !errors.Is(err, commonapi.ErrUnauthorized) {
			t.Fatalf("consumed challenge returned %v", err)
		}
		var consumed int
		if err := db.Raw("SELECT COUNT(*) FROM mfa_challenges WHERE principal_id=? AND consumed_at IS NOT NULL AND authentication_methods=JSON_ARRAY('password')", user.ID).Row().Scan(&consumed); err != nil || consumed != 1 {
			t.Fatalf("expected one consumed password challenge: %d, %v", consumed, err)
		}
	})

}

func testMySQLBrowserSession(t *testing.T, db *gorm.DB) {
	ctx := context.Background()
	repo := iam.NewRepository(db)
	now, err := repo.CurrentDatabaseTime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	member := iam.TenantMembership{PrincipalID: 103, TenantID: 1, SourceType: "invitation", JoinedAt: now}
	if err := repo.CreateTenantMembership(ctx, &member); err != nil {
		t.Fatal(err)
	}
	prepareMySQLBrowserOrganization(t, db, member)
	tokens, err := iam.NewTokenFamilyService(repo, iam.BrowserSessionConfig{
		ResourceTicketOwners: models.BrowserResourceAccessOwners,
	}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	service, err := iam.NewContextSelectionService(repo, tokens)
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.BeginContextSelection(ctx, iam.BeginContextSelectionInput{
		PrincipalID:    member.PrincipalID,
		Authentication: iam.SessionAuthentication{Methods: []string{"password"}, AssuranceLevel: iam.AssuranceLevelAAL1, AuthenticatedAt: now},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.NextAction != iam.ContextSelectionNextActionSessionIssued || result.Session == nil {
		t.Fatal("single tenant context did not issue a session")
	}
	session := result.Session
	verifyMySQLBrowserOrganization(t, db, member, session.AccessToken)
	t.Run("tenant invitation lifecycle", func(t *testing.T) { checkMySQLTenantInvitation(t, db, repo, tokens, member) })
	if len(session.ResourceAccessTickets) != len(models.BrowserResourceAccessOwners) || session.AccessToken == "" || session.RefreshToken == "" {
		t.Fatal("incomplete first-party browser credentials")
	}
	for _, owner := range models.BrowserResourceAccessOwners {
		hash := fmt.Sprintf("%x", sha256.Sum256([]byte(session.ResourceAccessTickets[owner])))
		snapshot, err := repo.GetResourceAccessTicketAuthSnapshot(ctx, hash)
		if err != nil {
			t.Fatalf("get %s credential snapshot: %v", owner, err)
		}
		if snapshot.CredentialOwner == nil || *snapshot.CredentialOwner != owner || snapshot.FamilyPrincipalID != member.PrincipalID ||
			snapshot.TenantMembershipID == nil || *snapshot.TenantMembershipID != member.ID ||
			snapshot.CredentialRevokedAt != nil || !snapshot.CredentialExpiresAt.After(snapshot.DatabaseTime) {
			t.Fatalf("%s ticket has wrong owner, principal, membership, or validity", owner)
		}
	}
	revoked, err := repo.CurrentDatabaseTime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.RevokeTokenFamily(ctx, session.FamilyID, revoked, "browser_logout"); err != nil {
		t.Fatal(err)
	}
	for table, want := range map[string]int{"access_tokens": 1, "refresh_tokens": 1, "resource_access_tickets": len(models.BrowserResourceAccessOwners)} {
		var count int
		if err := db.Raw("SELECT COUNT(*) FROM "+table+" WHERE family_id=? AND revoked_at=?", session.FamilyID, revoked).Row().Scan(&count); err != nil || count != want {
			t.Fatalf("family revocation marked %d of %d %s: %v", count, want, table, err)
		}
	}
	t.Run("multiple tenant choices", func(t *testing.T) {
		second := iam.TenantMembership{PrincipalID: member.PrincipalID, TenantID: 11, SourceType: "invitation", JoinedAt: now}
		if err := repo.CreateTenantMembership(ctx, &second); err != nil {
			t.Fatal(err)
		}
		other := iam.TenantMembership{PrincipalID: 100, TenantID: second.TenantID, SourceType: "invitation", JoinedAt: now}
		if err := repo.CreateTenantMembership(ctx, &other); err != nil {
			t.Fatal(err)
		}
		result, err := service.BeginContextSelection(ctx, iam.BeginContextSelectionInput{
			PrincipalID:    member.PrincipalID,
			Authentication: iam.SessionAuthentication{Methods: []string{"password"}, AssuranceLevel: iam.AssuranceLevelAAL1, AuthenticatedAt: now},
		})
		if err != nil {
			t.Fatal(err)
		}
		if result.NextAction != iam.ContextSelectionNextActionSelectContext || result.Session != nil || result.Challenge == nil || len(result.Challenge.Contexts) != 2 {
			t.Fatal("expected the two available memberships and no session before selection")
		}
		choice := iam.ConsumeContextSelectionInput{SelectionTicket: result.Challenge.SelectionTicket,
			Choice: iam.ContextSelectionChoice{Type: iam.ContextTypeTenant, TenantMembershipID: &other.ID}}
		if _, err := service.ConsumeContextSelection(ctx, choice); !errors.Is(err, commonapi.ErrBadRequest) {
			t.Fatalf("unoffered membership returned %v", err)
		}
		choice.Choice.TenantMembershipID = &second.ID
		session, err := service.ConsumeContextSelection(ctx, choice)
		if err != nil {
			t.Fatal(err)
		}
		if session.Context.TenantID == nil || *session.Context.TenantID != second.TenantID || session.Context.TenantMembershipID == nil || *session.Context.TenantMembershipID != second.ID {
			t.Fatal("session context differs from the chosen membership")
		}
		if _, err := service.ConsumeContextSelection(ctx, choice); !errors.Is(err, commonapi.ErrConflict) {
			t.Fatalf("consumed ticket returned %v", err)
		}
	})

}

// Match each active service membership and its tenant role to the immutable
// releases installed for this fixture. A duplicate must not mask an omission.
func assertMySQLTenantRuntimes(t *testing.T, db *gorm.DB, tenantID int64, releases ...[]byte) int {
	t.Helper()
	var want, got []string
	for _, raw := range releases {
		var catalog machineCatalog
		if err := json.Unmarshal(raw, &catalog); err != nil {
			t.Fatal(err)
		}
		for _, role := range catalog.Roles {
			if strings.HasPrefix(role.Key, "tenant.") && strings.HasSuffix(role.Key, "_runtime") {
				name := strings.TrimSuffix(strings.TrimPrefix(role.Key, "tenant."), "_runtime")
				want = append(want, "addp-"+strings.ReplaceAll(name, "_", "-")+"="+role.Key)
			}
		}
	}
	if err := db.Raw(`SELECT CONCAT(s.name,'=',r.role_key)
        FROM tenant_memberships m JOIN service_principals s ON s.id=m.principal_id AND s.owner_scope='platform'
        JOIN role_assignments a ON a.principal_id=m.principal_id AND a.tenant_id=m.tenant_id
        JOIN roles r ON r.id=a.role_id AND r.tenant_id IS NULL AND r.role_type='tenant_builtin' AND r.status='active'
        WHERE m.tenant_id=? AND m.status='active' AND m.source_type='bootstrap'
          AND a.scope_type='tenant' AND a.status='active' AND a.source_type='bootstrap' AND a.valid_until IS NULL`, tenantID).Scan(&got).Error; err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("tenant runtime bindings=%v, want %v", got, want)
	}
	return len(want)
}

func assertCDCWorkerUpgradeFromMySQL37(t *testing.T, db *gorm.DB) {
	t.Helper()
	repo := iam.NewRepository(db)
	administrator := iam.Principal{PrincipalType: iam.PrincipalTypeUser, Status: iam.PrincipalStatusActive}
	if err := repo.CreatePrincipal(t.Context(), &administrator); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateUser(t.Context(), &iam.User{ID: administrator.ID, DisplayName: "CDC Migration Administrator"}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO tenants (code,name) VALUES ('cdc-before-38','CDC existing tenant')`).Error; err != nil {
		t.Fatal(err)
	}
	var tenantID int64
	if err := db.Raw("SELECT id FROM tenants WHERE code='cdc-before-38'").Row().Scan(&tenantID); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO tenant_memberships (tenant_id,principal_id,source_type,joined_at)
		VALUES (?,?,'bootstrap',CURRENT_TIMESTAMP(6))`, tenantID, administrator.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO role_assignments (principal_id,role_id,scope_type,tenant_id,valid_from,source_type)
		SELECT ?,id,'tenant',?,CURRENT_TIMESTAMP(6),'bootstrap'
		FROM roles WHERE role_key='tenant.administrator' AND tenant_id IS NULL`, administrator.ID, tenantID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`UPDATE tenants SET initialized_at=CURRENT_TIMESTAMP(6),initialized_by_principal_id=?
		WHERE id=?`, administrator.ID, tenantID).Error; err != nil {
		t.Fatal(err)
	}
	wmsPermission := func() (int64, time.Time) {
		t.Helper()
		var id int64
		var updatedAt time.Time
		if err := db.Raw(`SELECT p.id,p.updated_at FROM permissions p
			JOIN role_permissions b ON b.permission_id=p.id
			JOIN roles r ON r.id=b.role_id
			WHERE p.permission_key='service.definition.offline' AND r.role_key='tenant.service_publisher'`).Row().Scan(&id, &updatedAt); err != nil {
			t.Fatal(err)
		}
		return id, updatedAt
	}
	id, updatedAt := wmsPermission()
	if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 38, "mysql_iam", installMySQLIAMCatalogThrough38); err != nil {
		t.Fatal(err)
	}
	if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 38); err != nil {
		t.Fatal(err)
	}
	var pluginPermissions int
	if err := db.Raw("SELECT COUNT(*) FROM permissions WHERE permission_key IN ('system.format_release.update','system.format_activation.update')").Row().Scan(&pluginPermissions); err != nil || pluginPermissions != 0 {
		t.Fatalf("revision 38 contains %d format plugin permissions: %v", pluginPermissions, err)
	}
	t.Run("revision 38 to 40 preserves the format and administrator releases", func(t *testing.T) {
		if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 40, "mysql_iam", installMySQLIAMCatalogThrough40); err != nil {
			t.Fatal(err)
		}
		if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 40); err != nil {
			t.Fatal(err)
		}
		if err := db.Raw("SELECT COUNT(*) FROM permissions WHERE permission_key IN ('system.format_release.update','system.format_activation.update')").Row().Scan(&pluginPermissions); err != nil || pluginPermissions != 2 {
			t.Fatalf("revision 40 contains %d format plugin permissions: %v", pluginPermissions, err)
		}
		var count int
		if err := db.Raw("SELECT count(*) FROM roles WHERE tenant_id IS NULL AND role_key = 'platform.simple_administrator'").Row().Scan(&count); err != nil || count != 1 {
			t.Fatalf("revision 40 administrator roles=%d err=%v", count, err)
		}
		if err := db.Raw("SELECT count(*) FROM permissions WHERE permission_key IN ('service.map_access.update', 'system.service_map_access.execute')").Row().Scan(&count); err != nil || count != 0 {
			t.Fatalf("revision 40 unexpectedly has WMS access permissions=%d err=%v", count, err)
		}
	})
	t.Run("revision 40 to 41 installs exactly the new WMS bindings", func(t *testing.T) {
		if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 41, "mysql_iam", installMySQLIAMCatalogThrough41); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := db.Raw("SELECT count(*) FROM permissions WHERE permission_key IN ('service.application_access.update','system.service_application_access.execute')").Row().Scan(&count); err != nil || count != 0 {
			t.Fatalf("revision 41 has application permissions=%d err=%v", count, err)
		}
		if err := db.Raw("SELECT count(*) FROM permissions WHERE permission_key IN ('service.map_access.update','system.service_map_access.execute')").Row().Scan(&count); err != nil || count != 2 {
			t.Fatalf("revision 41 WMS permissions=%d err=%v", count, err)
		}
	})
	t.Run("revision 41 to 42 preserves WMS and installs application bindings", func(t *testing.T) {
		// Retry is expected to preserve the installed bindings.
		for range 2 {
			if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 42, "mysql_iam", installMySQLIAMCatalogThrough42); err != nil {
				t.Fatal(err)
			}
		}
		if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 42); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := db.Raw(`SELECT COUNT(*) FROM role_permissions rp
			JOIN roles r ON r.id = rp.role_id AND r.tenant_id IS NULL
			JOIN permissions p ON p.id = rp.permission_id
			WHERE p.status='active' AND NOT p.delegable AND p.allowed_scope_types=JSON_ARRAY('tenant')
			  AND ((r.role_key='tenant.service_publisher' AND p.permission_key IN ('service.map_access.update','service.application_access.update'))
			       OR (r.role_key='tenant.service_runtime' AND p.permission_key IN ('system.service_map_access.execute','system.service_application_access.execute')))`).Row().Scan(&count); err != nil || count != 4 {
			t.Fatalf("revision 42 WMS and application access bindings=%d err=%v", count, err)
		}
	})
	t.Run("revision 42 to 43 preserves existing users and restricts security locks", func(t *testing.T) {
		for range 2 {
			if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 43, "mysql_iam", installMySQLIAMCatalogThrough43); err != nil {
				t.Fatal(err)
			}
		}
		if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 43); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := db.Raw("SELECT count(*) FROM principals WHERE security_locked OR security_locked IS NULL").Row().Scan(&n); err != nil || n != 0 {
			t.Fatalf("unexpected locked principals %d: %v", n, err)
		}
		if err := db.Exec("INSERT INTO principals(principal_type,security_locked) VALUES ('service_principal',true)").Error; err == nil || !strings.Contains(err.Error(), "security_lock_user_only") {
			t.Fatalf("expected security_lock_user_only rejection: %v", err)
		}
		if err := db.Raw(`SELECT COUNT(*) FROM role_permissions rp JOIN roles r ON rp.role_id=r.id JOIN permissions p ON rp.permission_id=p.id
            WHERE p.permission_key IN ('iam.user_security_lock.create','iam.user_security_lock.release') AND r.role_key='platform.security_administrator'`).Row().Scan(&n); err != nil || n != 2 {
			t.Fatalf("security assignments %d: %v", n, err)
		}
	})
	t.Run("revision 43 to 44 adds only a disabled platform AI Workflow client", func(t *testing.T) {
		for range 2 {
			if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 44, "mysql_iam", installMySQLIAMCatalogThrough44); err != nil {
				t.Fatal(err)
			}
		}
		if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 44); err != nil {
			t.Fatal(err)
		}
		var state, role, permission string
		var memberships int
		err := db.Raw(`SELECT c.status, r.role_key, p.permission_key,
                (SELECT COUNT(*) FROM tenant_memberships m WHERE m.principal_id=c.service_principal_id)
            FROM oauth_clients c JOIN role_assignments a ON a.principal_id=c.service_principal_id
            JOIN roles r ON r.id=a.role_id JOIN role_permissions b ON b.role_id=r.id
            JOIN permissions p ON p.id=b.permission_id
            WHERE c.client_id='addp-ai-workflow' AND c.client_secret_hash IS NULL AND a.scope_type='platform'`).Row().Scan(&state, &role, &permission, &memberships)
		if err != nil || state != "disabled" || role != "platform.ai_workflow_runtime" || permission != "system.runtime_registry.update" || memberships != 0 {
			t.Fatalf("AI Workflow client=%q role=%q permission=%q memberships=%d err=%v", state, role, permission, memberships, err)
		}
	})
	t.Run("revision 44 to 45 grants only scoped inference and execution reads", func(t *testing.T) {
		for range 2 {
			if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 45, "mysql_iam", installMySQLIAMCatalogThrough45); err != nil {
				t.Fatal(err)
			}
		}
		if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 45); err != nil {
			t.Fatal(err)
		}
		// The v37 fixture starts with only its administrator. The v38 and v45
		// migrations backfill exactly their own runtimes on initialized tenants.
		assertMySQLTenantRuntimes(t, db, tenantID, mysqlIAMTransferCDCWorkerV38, mysqlIAMSemanticV45)
		var count int
		if err := db.Raw(`SELECT COUNT(*) FROM tenant_memberships m JOIN service_principals s ON s.id=m.principal_id
            JOIN tenants t ON t.id=m.tenant_id WHERE t.initialized_at IS NULL
            AND s.name IN ('addp-ai-workflow','addp-inference')`).Row().Scan(&count); err != nil || count != 0 {
			t.Fatalf("semantic memberships on uninitialized tenants=%d err=%v", count, err)
		}
	})
	t.Run("revision 45 to 46 adds only detection grants", func(t *testing.T) {
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		verify := detectionUpgrade(t, pool)
		if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 47, "mysql_iam", installMySQLIAMCatalogThrough47); err != nil {
			t.Fatal(err)
		}
		verify()
	})
	t.Run("revision 47 to 48 adds only the publisher query access binding", func(t *testing.T) {
		var n int
		if err := db.Raw("SELECT COUNT(*) FROM permissions WHERE permission_key='service.query_access.update'").Row().Scan(&n); err != nil || n != 0 {
			t.Fatalf("unexpected query access before upgrade: %d %v", n, err)
		}
		for range 2 {
			if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 48, "mysql_iam", installMySQLIAMCatalogThrough48); err != nil {
				t.Fatal(err)
			}
		}
		if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 48); err != nil {
			t.Fatal(err)
		}
		var role string
		if err := db.Raw(`SELECT COUNT(*),MIN(r.role_key) FROM role_permissions rp JOIN roles r ON r.id=rp.role_id
        JOIN permissions p ON p.id=rp.permission_id WHERE p.permission_key='service.query_access.update'`).Row().Scan(&n, &role); err != nil || n != 1 || role != "tenant.service_publisher" {
			t.Fatalf("query access binding: %d %q %v", n, role, err)
		}
		assertMySQLTenantRuntimes(t, db, tenantID, mysqlIAMTransferCDCWorkerV38, mysqlIAMSemanticV45)
	})
	t.Run("revision 48 to 49 adds unassigned write approval and preserves publisher", func(t *testing.T) {
		if err := RequireMySQLIAMFoundation(db); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("database=48 process=%d", MySQLIAMFoundationVersion)) {
			t.Fatalf("startup must reject the clean pre-approval catalog: %v", err)
		}
		var n int
		if err := db.Raw("SELECT COUNT(*) FROM permissions WHERE permission_key='system.engine_access_grant.approve'").Row().Scan(&n); err != nil || n != 0 {
			t.Fatalf("early write approval: %d %v", n, err)
		}
		for range 2 {
			if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 49, "mysql_iam", installMySQLIAMCatalogThrough49); err != nil {
				t.Fatal(err)
			}
			if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 49); err != nil {
				t.Fatal(err)
			}
			var bindings int
			if err := db.Raw(`SELECT COUNT(*),COUNT(rp.role_id) FROM permissions p LEFT JOIN role_permissions rp ON rp.permission_id=p.id
          WHERE p.permission_key='system.engine_access_grant.approve' AND p.status='active' AND p.tenant_customizable AND NOT p.delegable`).Row().Scan(&n, &bindings); err != nil || n != 1 || bindings != 0 {
				t.Fatalf("write approval: %d permissions, %d bindings, %v", n, bindings, err)
			}
			var role string
			if err := db.Raw(`SELECT COUNT(*),MIN(r.role_key) FROM role_permissions rp JOIN roles r ON r.id=rp.role_id
          JOIN permissions p ON p.id=rp.permission_id WHERE p.permission_key='service.query_access.update'`).Row().Scan(&n, &role); err != nil || n != 1 || role != "tenant.service_publisher" {
				t.Fatalf("lost publisher binding: %d %q %v", n, role, err)
			}
		}
	})
	version := func(t *testing.T, id int64) int64 {
		t.Helper()
		var v int64
		if err := db.Raw("SELECT authorization_version FROM principals WHERE id=?", id).Row().Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	adminAt49 := version(t, administrator.ID)
	t.Run("revision 49 to 50 grants knowledge runtime no source access", func(t *testing.T) {
		for range 2 {
			if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 50, "mysql_iam", installMySQLIAMCatalogThrough50); err != nil {
				t.Fatal(err)
			}
			if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 50); err != nil {
				t.Fatal(err)
			}
			assertMySQLTenantRuntimes(t, db, tenantID, mysqlIAMTransferCDCWorkerV38, mysqlIAMSemanticV45, mysqlIAMKnowledgeV50)
			var count int
			if err := db.Raw(`SELECT COUNT(*) FROM permissions p JOIN role_permissions rp ON rp.permission_id=p.id
 WHERE p.owner_module='knowledge'`).Row().Scan(&count); err != nil || count != 0 {
				t.Fatalf("unexpected Knowledge user grants: %d %v", count, err)
			}
		}
	})
	t.Run("revision 50 to 51 adds only prompt grants", func(t *testing.T) {
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		verify := promptUpgrade(t, pool)
		for range 2 {
			if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 51, "mysql_iam", installMySQLIAMCatalogThrough51); err != nil {
				t.Fatal(err)
			}
			if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 51); err != nil {
				t.Fatal(err)
			}
			verify()
		}
	})
	migrateThrough55 := func(t *testing.T) {
		t.Helper()
		if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 55, "mysql_iam", installMySQLIAMCatalogThrough55); err != nil {
			t.Fatal(err)
		}
		if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 55); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("revision 51 to 52 separates Knowledge runtime and declaration publisher", func(t *testing.T) {
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		verify := knowledgeRegistryUpgrade(t, pool)
		for range 2 {
			migrateThrough55(t)
			verify()
		}
	})
	t.Run("revision 52 to 53 grants Knowledge protection projection runtime permissions", func(t *testing.T) {
		for range 2 {
			migrateThrough55(t)
			var count int
			if err := db.Raw(`SELECT COUNT(*) FROM role_permissions rp
                JOIN roles r ON r.id=rp.role_id
                JOIN permissions p ON p.id=rp.permission_id
                WHERE r.role_key='tenant.knowledge_runtime'
                  AND p.permission_key IN ('security.protection_projection.read','security.protection_projection.update')`).Scan(&count).Error; err != nil || count != 2 {
				t.Fatalf("Knowledge protection permissions: %d %v", count, err)
			}
		}
	})
	t.Run("revision 53 to 54 grants tenant administrators asset entry read", func(t *testing.T) {
		for range 2 {
			migrateThrough55(t)
			var count int
			if err := db.Raw(`SELECT COUNT(*) FROM role_permissions rp
                JOIN roles r ON r.id=rp.role_id
                JOIN permissions p ON p.id=rp.permission_id
                WHERE r.tenant_id IS NULL AND r.role_key='tenant.administrator'
                  AND p.permission_key='asset.entry.read'`).Scan(&count).Error; err != nil || count != 1 {
				t.Fatalf("tenant administrator asset entry read permission: %d %v", count, err)
			}
		}
	})
	t.Run("revision 55 to 56 binds API consumer credential update only to tenant administrators", func(t *testing.T) {
		if err := RequireMySQLIAMFoundation(db); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("database=55 process=%d", MySQLIAMFoundationVersion)) {
			t.Fatalf("unexpected revision 55 admission result: %v", err)
		}
		var count int
		if err := db.Raw("SELECT COUNT(*) FROM permissions WHERE permission_key='iam.api_consumer_credential.update'").Row().Scan(&count); err != nil || count != 0 {
			t.Fatalf("revision 55 credential update permissions: %d, %v", count, err)
		}
		adminBefore, otherBefore := version(t, administrator.ID), version(t, 100)
		if adminBefore != adminAt49+1 {
			t.Fatalf("administrator authorization version after asset.entry.read: got %d want %d", adminBefore, adminAt49+1)
		}
		for range 2 {
			if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 56, "mysql_iam", installMySQLIAMCatalogThrough56); err != nil {
				t.Fatal(err)
			}
			var valid int
			if err := db.Raw(`SELECT COUNT(*),COUNT(CASE WHEN r.tenant_id IS NULL AND r.role_key='tenant.administrator'
				AND r.role_type='tenant_builtin' AND r.status='active' AND rp.source_type='product' THEN 1 END)
				FROM role_permissions rp JOIN roles r ON r.id=rp.role_id
				JOIN permissions p ON p.id=rp.permission_id WHERE p.permission_key='iam.api_consumer_credential.update'`).Row().Scan(&count, &valid); err != nil || count != 1 || valid != 1 {
				t.Fatalf("credential update bindings: total=%d valid=%d err=%v", count, valid, err)
			}
			if got := version(t, administrator.ID); got != adminBefore+1 {
				t.Fatalf("administrator authorization version: got %d want %d", got, adminBefore+1)
			}
			if got := version(t, 100); got != otherBefore {
				t.Fatalf("unrelated principal authorization version: got %d want %d", got, otherBefore)
			}
		}
	})
	t.Run("revision 56 to 57 grants only Knowledge runtime execution", func(t *testing.T) {
		if err := RequireMySQLIAMFoundation(db); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("database=56 process=%d", MySQLIAMFoundationVersion)) {
			t.Fatal("stale IAM admitted", err)
		}
		var holder int64
		if err := db.Raw("SELECT id FROM service_principals WHERE name='addp-knowledge'").Row().Scan(&holder); err != nil {
			t.Fatal(err)
		}
		before, admin := version(t, holder), version(t, administrator.ID)
		for range 2 {
			if err := migrateSystemMySQL(db, mysqlIAMFoundationOwner, 57, "mysql_iam", installMySQLIAMCatalogThrough57); err != nil {
				t.Fatal(err)
			}
			if err := schema.RequireMySQL(db, mysqlIAMFoundationOwner, 57); err != nil {
				t.Fatal(err)
			}
			var count int
			if err := db.Raw("SELECT COUNT(*) FROM role_permissions b JOIN roles r ON r.id=b.role_id JOIN permissions p ON p.id=b.permission_id WHERE r.tenant_id IS NULL AND r.role_key='tenant.knowledge_runtime' AND p.permission_key='system.execution_authorization.execute' AND b.source_type='product'").Row().Scan(&count); err != nil || count != 1 {
				t.Fatal("knowledge execution binding", count, err)
			}
			if got := version(t, holder); got != before+1 || version(t, administrator.ID) != admin {
				t.Fatalf("Knowledge version %d -> %d; administrator %d -> %d", before, got, admin, version(t, administrator.ID))
			}
		}
	})
	t.Run("revision 57 to 58 publishes the AI role without assigning it", func(t *testing.T) {
		if err := RequireMySQLIAMFoundation(db); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("database=57 process=%d", MySQLIAMFoundationVersion)) {
			t.Fatal("stale IAM admitted", err)
		}
		count := func(query string) int64 {
			t.Helper()
			var n int64
			if err := db.Raw(query).Row().Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		const permissions = "SELECT COUNT(*) FROM permissions"
		const assignments = "SELECT COUNT(*) FROM role_assignments"
		const roles = "SELECT COUNT(*) FROM roles"
		const bindings = "SELECT COUNT(*) FROM role_permissions"
		p, a, r, b := count(permissions), count(assignments), count(roles), count(bindings)
		admin := version(t, administrator.ID)
		for range 2 {
			if err := MigrateMySQLIAMFoundation(db); err != nil {
				t.Fatal(err)
			}
			if err := RequireMySQLIAMFoundation(db); err != nil {
				t.Fatal(err)
			}
			if count(permissions) != p+1 || count(roles) != r+1 || count(bindings) != b+12 || count(assignments) != a || version(t, administrator.ID) != admin {
				t.Fatal("AI catalog affected assignments, an existing principal or unexpected bindings")
			}
			if count("SELECT COUNT(*) FROM role_assignments a JOIN roles r ON a.role_id=r.id WHERE r.tenant_id IS NULL AND r.role_key='tenant.ai_user'") != 0 {
				t.Fatal("AI role assigned at installation")
			}
		}
	})
	if got, changedAt := wmsPermission(); got != id || !changedAt.Equal(updatedAt) {
		t.Fatal("the existing WMS permission or binding changed")
	}
	var role, permissions, state string
	if err := db.Raw(`SELECT r.role_key,GROUP_CONCAT(p.permission_key ORDER BY p.permission_key),c.status
		FROM oauth_clients c
		JOIN tenant_memberships m ON m.principal_id=c.service_principal_id AND m.tenant_id=? AND m.status='active'
		JOIN role_assignments a ON a.principal_id=m.principal_id AND a.tenant_id=m.tenant_id AND a.status='active'
		JOIN roles r ON r.id=a.role_id
		JOIN role_permissions b ON b.role_id=r.id
		JOIN permissions p ON p.id=b.permission_id
		WHERE c.client_id='addp-transfer-continuous-worker' AND c.client_secret_hash IS NULL
		GROUP BY r.role_key,c.status`, tenantID).Row().Scan(&role, &permissions, &state); err != nil {
		t.Fatal(err)
	}
	if role != "tenant.transfer_continuous_worker_runtime" || permissions != "system.transfer_cdc_target_connection.read" || state != "disabled" {
		t.Fatalf("unexpected CDC Worker catalog: role=%q permissions=%q client=%q", role, permissions, state)
	}
}

type iamDDLDialect struct {
	gorm.Dialector
	oceanBase bool
}

func (d iamDDLDialect) IsOceanBase() bool { return d.oceanBase }

func TestIAMDigestUniqueKeys(t *testing.T) {
	// Check the rendered physical keys, including the scope and NULL release
	// predicates. A unique digest alone would merge separate tenants or families.
	for _, tc := range []struct{ file, column, expression, key, scope string }{
		{"005_tenants", "code_digest", "UNHEX(SHA2(code,256))", "UNIQUE KEY uq_tenants_code_digest (code_digest)", ""},
		{"012_local_accounts", "normalized_username_digest", "UNHEX(SHA2(normalized_username,256))", "UNIQUE KEY uq_local_accounts_username_digest (normalized_username_digest)", ""},
		{"017_roles", "role_key_digest", "UNHEX(SHA2(role_key,256))", "UNIQUE KEY uq_roles_tenant_role_key (tenant_key,role_key_digest)", "tenant_key BIGINT GENERATED ALWAYS AS (COALESCE(tenant_id,0)) STORED NOT NULL"},
		{"032_service_principals", "name_digest", "UNHEX(SHA2(CASE WHEN owner_scope='tenant' THEN LOWER(TRIM(name)) ELSE name END,256))", "UNIQUE KEY uq_service_principals_owner_name (owner_key,name_digest)", "owner_key BIGINT GENERATED ALWAYS AS (COALESCE(owner_tenant_id,0)) STORED NOT NULL"},
		{"060_resource_access_tickets", "active_owner_hash", "CASE WHEN revoked_at IS NULL THEN UNHEX(SHA2(owner,256)) END", "UNIQUE KEY uq_resource_ticket_active_owner (family_id,active_owner_hash)", ""},
		{"073_permissions", "permission_key_digest", "UNHEX(SHA2(permission_key,256))", "", ""},
		{"089_departments", "code_digest", "UNHEX(SHA2(code,256))", "UNIQUE (tenant_id,code_digest)", ""},
		{"090_project_groups", "code_digest", "UNHEX(SHA2(code,256))", "UNIQUE (tenant_id,code_digest)", ""},
		{"119_tenant_invitations", "pending_email_digest", "CASE WHEN status='pending' THEN UNHEX(SHA2(normalized_email,256)) END", "UNIQUE KEY uq_tenant_invitations_pending_email (tenant_id,pending_email_digest)", ""},
	} {
		for _, oceanBase := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/oceanbase=%t", tc.file, oceanBase), func(t *testing.T) {
				raw, err := mysqlIAMFoundationSQL.ReadFile("mysql_iam/" + tc.file + ".sql")
				if err != nil {
					t.Fatal(err)
				}
				db := &gorm.DB{Config: &gorm.Config{Dialector: iamDDLDialect{oceanBase: oceanBase}}}
				ddl, err := database.RenderMySQLDDL(db, string(raw))
				if err != nil {
					t.Fatal(err)
				}
				column := tc.column + " BINARY(32) GENERATED ALWAYS AS (" + tc.expression + ") STORED"
				if !strings.HasPrefix(tc.expression, "CASE WHEN") {
					column += " NOT NULL"
				}
				if tc.key == "" {
					column += " UNIQUE"
				}
				compact := func(s string) string { return strings.Join(strings.Fields(s), "") }
				for _, part := range []string{column + ",", tc.key, tc.scope} {
					if part != "" && !strings.Contains(compact(ddl), compact(part)) {
						t.Errorf("missing IAM uniqueness contract: %s", part)
					}
				}
			})
		}
	}
}
