// Package mysqlcdctest provisions isolated business databases for CDC integration tests.
package mysqlcdctest

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"github.com/google/uuid"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func quoted(s string) string { return "`" + strings.ReplaceAll(s, "`", "``") + "`" }

// Install substitutes only the private staging namespace and locked DEFINER
// in the DBA installer. Each fixture owns its objects even on a shared test server.
func Install(t *testing.T, db *sql.DB, directory, database string, targets ...string) func() {
	t.Helper()
	ctx := context.Background()
	sum := sha256.Sum256([]byte(database))
	stage := fmt.Sprintf("addp_cdc_s_%x", sum[:8])
	owner := fmt.Sprintf("addp_cdc_o_%x", sum[:8])
	account := "'" + owner + "'@'localhost'"
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE DATABASE " + quoted(stage))
	exec("CREATE USER " + account + " ACCOUNT LOCK")
	exec("GRANT PROCESS ON *.* TO " + account)
	exec("GRANT CREATE, DROP, ALTER, INSERT, SELECT ON " + quoted(stage) + ".* TO " + account)
	exec("USE " + quoted(database))
	for _, file := range []string{"cdc_target_registration.sql", "cdc_target_routines.sql"} {
		data, err := os.ReadFile(filepath.Join(directory, file))
		if err != nil {
			t.Fatal(err)
		}
		source := strings.ReplaceAll(strings.ReplaceAll(string(data), "addp_transfer_cdc_stage", stage), "'addp_cdc_owner'@'localhost'", account)
		if file == "cdc_target_registration.sql" {
			exec(source)
			continue
		}
		_, source, ok := strings.Cut(source, "DELIMITER //\n")
		if !ok {
			t.Fatal("missing procedure delimiter")
		}
		source, _, _ = strings.Cut(source, "DELIMITER ;")
		for _, stmt := range strings.Split(source, "//\n") {
			if strings.TrimSpace(stmt) != "" {
				exec(stmt)
			}
		}
	}
	exec("GRANT SELECT,UPDATE(innodb_table_id,innodb_name) ON " + quoted(database) + "._addp_transfer_cdc_approvals TO " + account)
	for _, name := range targets {
		exec("GRANT CREATE,INSERT ON " + quoted(database) + "." + quoted(name) + " TO " + account)
	}
	for _, proc := range []string{"_addp_transfer_cdc_prepare", "_addp_transfer_cdc_filename", "_addp_transfer_cdc_check"} {
		exec("GRANT EXECUTE ON PROCEDURE " + quoted(database) + "." + quoted(proc) + " TO " + account)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	return func() {
		// A DEFINER cannot be removed while stored routines still use it.
		for _, p := range []string{"_addp_transfer_cdc_prepare", "_addp_transfer_cdc_check", "_addp_transfer_cdc_filename"} {
			if _, err := db.Exec("DROP PROCEDURE IF EXISTS " + quoted(database) + "." + quoted(p)); err != nil {
				t.Error(err)
			}
		}
		if _, err := db.Exec("DROP USER " + account); err != nil {
			t.Error(err)
		}
		if _, err := db.Exec("DROP DATABASE " + quoted(stage)); err != nil {
			t.Error(err)
		}
	}
}

// SchemaApprover creates the API-only table-scoped account used by the DDL test.
func SchemaApprover(t *testing.T, db *sql.DB, database, table string) (user, password string, cleanup func()) {
	t.Helper()
	user = "cdc_a_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:20]
	password = uuid.NewString()
	account := "'" + user + "'@'%'"
	target := quoted(database) + "." + quoted(table)
	for _, q := range []string{
		"CREATE USER " + account + " IDENTIFIED BY '" + password + "'",
		"GRANT LOCK TABLES ON " + quoted(database) + ".* TO " + account,
		"GRANT CREATE,SELECT,ALTER ON " + target + " TO " + account,
		"REVOKE CREATE ON " + target + " FROM " + account,
		"GRANT EXECUTE ON PROCEDURE " + quoted(database) + "._addp_transfer_cdc_check TO " + account,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return user, password, func() {
		if _, err := db.Exec("DROP USER " + account); err != nil {
			t.Error(err)
		}
	}
}
