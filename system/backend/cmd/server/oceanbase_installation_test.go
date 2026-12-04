package main

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	"github.com/addp/system/internal/migration"
	mysqldriver "github.com/go-sql-driver/mysql"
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
	var denied *mysqldriver.MySQLError
	if err := runtime.Exec("CREATE TABLE addp_test_runtime_installation_denied (id BIGINT PRIMARY KEY)").Error; !errors.As(err, &denied) || denied.Number != 1142 {
		t.Fatalf("expected runtime DDL denial: %v", err)
	}
	t.Logf("%s system installation and repeat validation succeeded with restricted runtime", mode)
}
