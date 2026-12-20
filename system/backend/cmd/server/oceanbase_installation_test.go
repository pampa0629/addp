package main

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	"github.com/addp/system/internal/iam"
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
		if !deploy.Migrator().HasConstraint("engine_access_grants", "ck_source_grant_action") {
			t.Fatal("missing replacement action check")
		}
		if err := deploy.Exec(`ALTER TABLE engine_access_grants ADD CONSTRAINT test_old_action CHECK (action IN ('read','metadata_read') AND operator_authorization_version>0)`).Error; err != nil {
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
	if !deploy.Migrator().HasConstraint("principals", "security_lock_user_only") || !deploy.Migrator().HasConstraint("engines", "ck_engine_pool_version") {
		t.Fatal("missing security lock or engine pool version check after installation")
	}
	if !deploy.Migrator().HasConstraint("engine_access_grants", "ck_source_grant_action") || deploy.Migrator().HasConstraint("engine_access_grants", "test_old_action") {
		t.Fatal("expected only the replacement action check after installation")
	}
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
}
