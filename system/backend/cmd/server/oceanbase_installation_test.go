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
		if err := deploy.Exec("DROP TRIGGER addp_test_interrupt_iam_revision").Error; err != nil {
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
	var denied *mysqldriver.MySQLError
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
