package migration

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	"github.com/addp/common/schema"
	"github.com/addp/system/internal/iam"
	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestOceanBaseTenantRoleRevocation(t *testing.T) {
	if os.Getenv("ADDP_TEST_OCEANBASE_TENANT_REVOKE") != "1" {
		t.Skip("requires three disposable OceanBase endpoints with IAM fixture")
	}
	addresses := strings.Split(os.Getenv("ADDP_TEST_OCEANBASE_IAM_HOSTS"), ",")
	if len(addresses) != 3 || addresses[0] == addresses[1] || addresses[1] == addresses[2] || addresses[0] == addresses[2] {
		t.Fatal("expected three distinct OceanBase endpoints")
	}
	open := func(address, identity string) *gorm.DB {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			t.Fatal(err)
		}
		dialector, err := platformmysql.Dialector(database.Config{
			Host: host, Port: port, DBName: "system",
			User: os.Getenv(identity + "_USER"), Password: os.Getenv(identity + "_PASSWORD"),
		})
		if err != nil {
			t.Fatal(err)
		}
		db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatal(err)
		}
		if !database.IsOceanBase(db) {
			t.Fatal("expected OceanBase")
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pool.Close() })
		return db.WithContext(t.Context())
	}
	deploy := open(addresses[0], "ADDP_DATABASE_DEPLOY")
	var runtime [3]*gorm.DB
	for i, address := range addresses {
		runtime[i] = open(address, "ADDP_DATABASE_RUNTIME")
	}
	account, host, err := mysqlRuntimeAccount(runtime[0])
	if err != nil {
		t.Fatal(err)
	}
	grantee := mysqlQuoteIdentifier(account) + "@" + mysqlQuoteIdentifier(host)
	if err := deploy.Exec("GRANT UPDATE ON system.role_assignments TO " + grantee).Error; err != nil {
		t.Fatal(err)
	}
	if err := PrepareOceanBaseTenantAdministration(deploy, runtime[0]); err == nil || !strings.Contains(err.Error(), "expected runtime write denial on system.role_assignments") {
		t.Fatalf("expected overprivileged runtime to block installation: %v", err)
	}
	var version, pending int
	if err := runtime[2].Raw(`SELECT version,pending_version FROM startup_schema_revision WHERE owner=?`,
		oceanBaseTenantAdministrationOwner).Row().Scan(&version, &pending); err != nil || version != 0 || pending != 1 {
		t.Fatalf("interrupted installation: version=%d pending=%d error=%v", version, pending, err)
	}
	if err := schema.RequireMySQL(runtime[2], oceanBaseTenantAdministrationOwner, oceanBaseTenantAdministrationVersion); err == nil {
		t.Fatal("incomplete installation was accepted")
	}
	if err := deploy.Exec("REVOKE UPDATE ON system.role_assignments FROM " + grantee).Error; err != nil {
		t.Fatal(err)
	}
	if err := PrepareOceanBaseTenantAdministration(deploy, runtime[0]); err != nil {
		t.Fatal(err)
	}
	if err := PrepareOceanBaseTenantAdministration(deploy, runtime[0]); err != nil {
		t.Fatal(err)
	}
	if err := schema.RequireMySQL(runtime[2], oceanBaseTenantAdministrationOwner, oceanBaseTenantAdministrationVersion); err != nil {
		t.Fatal(err)
	}

	var mysqlErr *mysqldriver.MySQLError
	err = runtime[1].Exec("UPDATE role_assignments SET status='revoked' WHERE id=1").Error
	if !errors.As(err, &mysqlErr) || mysqlErr.Number != 1142 {
		t.Fatalf("expected direct runtime writes to be rejected: %v", err)
	}
	revocationTime := time.Now().UTC().Truncate(time.Microsecond)
	revoke := func(db *gorm.DB, assignmentID, actorID int64) error {
		return iam.NewRepository(db).RevokeTenantRoleAssignment(t.Context(), assignmentID, actorID, "gate", revocationTime)
	}
	if err := revoke(runtime[1], 1, 10); !errors.As(err, &mysqlErr) || mysqlErr.Number != 1305 {
		t.Fatalf("expected autocommit invocation to fail: %v", err)
	}

	first := runtime[0].Begin()
	if first.Error != nil {
		t.Fatal(first.Error)
	}
	defer first.Rollback()
	if err := revoke(first, 1, 10); err != nil {
		t.Fatal(err)
	}

	second := runtime[1].Begin()
	if second.Error != nil {
		t.Fatal(second.Error)
	}
	defer second.Rollback()
	entered := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		close(entered)
		result <- revoke(second, 2, 10)
	}()
	<-entered
	select {
	case err := <-result:
		t.Fatalf("revoke finished before the first transaction committed: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := runtime[2].Transaction(func(tx *gorm.DB) error { return revoke(tx, 3, 20) }); err != nil {
		t.Fatalf("unrelated tenant revocation: %v", err)
	}
	if err := first.Commit().Error; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, commonapi.ErrBadRequest) || !strings.Contains(err.Error(), "tenant must retain an effective tenant administrator") {
			t.Fatalf("expected last-administrator denial: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("second revocation did not complete")
	}
	if err := second.Commit().Error; err != nil {
		t.Fatal(err)
	}

	for i, expected := range []string{"revoked/2", "active/1", "revoked/2", "active/1"} {
		var state string
		err := runtime[2].Raw(`SELECT CONCAT(a.status,'/',p.authorization_version)
			FROM role_assignments a JOIN principals p ON p.id=a.principal_id WHERE a.id=?`, i+1).Row().Scan(&state)
		if err != nil || state != expected {
			t.Fatalf("assignment %d: state=%q want=%q error=%v", i+1, state, expected, err)
		}
	}
	rollback := fmt.Errorf("roll back revocation after audit failure")
	if err := runtime[0].Transaction(func(tx *gorm.DB) error {
		if err := revoke(tx, 6, 20); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatalf("rollback path: %v", err)
	}
	var state string
	if err := runtime[2].Raw(`SELECT CONCAT(a.status,'/',p.authorization_version,'/',g.generation)
		FROM role_assignments a JOIN principals p ON p.id=a.principal_id
		JOIN iam_tenant_administration_guard g ON g.tenant_id=a.tenant_id WHERE a.id=6`).Row().Scan(&state); err != nil || state != "active/1/1" {
		t.Fatalf("rolled-back assignment, subject version or tenant generation: %q, %v", state, err)
	}
}
