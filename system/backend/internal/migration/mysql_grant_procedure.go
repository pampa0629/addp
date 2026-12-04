package migration

import (
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/addp/common/infra/database"
	"github.com/addp/common/schema"
	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

const mysqlGrantProcedureOwner = "system_source_grant_procedure"
const mysqlGrantProcedureVersion = 2

//go:embed mysql_source_grant/persist_source_grant.sql
var grantProcedureDDL string

// PrepareMySQLSourceGrant configures the sole runtime write exception during deployment.
func PrepareMySQLSourceGrant(db, runtime *gorm.DB) error {
	if err := schema.RequireMySQL(db, mysqlSourceGrantCatalogOwner, mysqlSourceGrantCatalogVersion); err != nil {
		return err
	}
	account, host, err := mysqlRuntimeAccount(runtime)
	if err != nil {
		return err
	}
	grantee := mysqlQuoteIdentifier(account) + "@" + mysqlQuoteIdentifier(host)
	protected := map[string]string{
		"engine_access_grants":                 "tenant_id",
		"engine_access_initial_grant_outcomes": "tenant_id",
		"engine_access_upload_grant_outcomes":  "tenant_id",
	}
	if database.IsOceanBase(db) {
		for table, column := range oceanBaseTenantAdministrationProtectedTables {
			protected[table] = column
		}
	}
	var tables []string
	if err := db.Raw("SELECT table_name FROM information_schema.tables WHERE table_schema='system' AND table_type='BASE TABLE' ORDER BY table_name").Scan(&tables).Error; err != nil {
		return err
	}
	// Read the runtime account's own table grants. Repeated preparation must
	// not execute DCL for grants already installed on this database.
	var rows []struct{ TableName, PrivilegeType string }
	if err := runtime.Raw(`SELECT table_name, privilege_type FROM information_schema.table_privileges
		WHERE table_schema='system' AND grantee=CONCAT(QUOTE(?),'@',QUOTE(?))`, account, host).Scan(&rows).Error; err != nil {
		return err
	}
	granted := make(map[string][]string)
	for _, row := range rows {
		granted[row.TableName] = append(granted[row.TableName], row.PrivilegeType)
	}
	for _, table := range tables {
		required := []string{"SELECT", "INSERT", "UPDATE", "DELETE"}
		if _, ok := protected[table]; ok {
			required = []string{"SELECT"}
		}
		var missing []string
		for _, privilege := range required {
			if !slices.Contains(granted[table], privilege) {
				missing = append(missing, privilege)
			}
		}
		if len(missing) > 0 {
			if err := db.Exec("GRANT " + strings.Join(missing, ", ") + " ON `system`." + mysqlQuoteIdentifier(table) + " TO " + grantee).Error; err != nil {
				return err
			}
		}
	}
	return schema.MigrateMySQLVerified(db, mysqlGrantProcedureOwner, mysqlGrantProcedureVersion, func(conn *gorm.DB) error {
		if err := conn.Exec("DROP PROCEDURE IF EXISTS system.persist_source_grant").Error; err != nil {
			return err
		}
		return conn.Exec(grantProcedureDDL).Error
	}, func(conn *gorm.DB) error {
		if err := inspectMySQLGrantProcedure(conn); err != nil {
			return err
		}
		if err := requireMySQLRuntimeNoDirectWrites(runtime, protected); err != nil {
			return err
		}
		return grantMySQLRuntimeExecute(conn, runtime, "persist_source_grant", grantee)
	})
}

func mysqlRuntimeAccount(runtime *gorm.DB) (string, string, error) {
	var account string
	if err := runtime.Raw("SELECT CURRENT_USER()").Row().Scan(&account); err != nil {
		return "", "", err
	}
	at := strings.LastIndexByte(account, '@')
	if at <= 0 || at == len(account)-1 {
		return "", "", fmt.Errorf("invalid MySQL runtime account")
	}
	return account[:at], account[at+1:], nil
}

func mysqlQuoteIdentifier(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

func requireMySQLRuntimeNoDirectWrites(runtime *gorm.DB, protected map[string]string) error {
	for table, probeColumn := range protected {
		target := "`system`." + mysqlQuoteIdentifier(table)
		column := mysqlQuoteIdentifier(probeColumn)
		var writableColumns []string
		if err := runtime.Raw(`SELECT column_name FROM information_schema.columns
			WHERE table_schema='system' AND table_name=? AND COALESCE(generation_expression,'')=''
			ORDER BY ordinal_position`, table).Scan(&writableColumns).Error; err != nil {
			return err
		}
		for i, name := range writableColumns {
			writableColumns[i] = mysqlQuoteIdentifier(name)
		}
		columns := strings.Join(writableColumns, ", ")
		for _, stmt := range []string{"INSERT INTO " + target + " (" + columns + ") SELECT " + columns + " FROM " + target + " WHERE FALSE", "DELETE FROM " + target + " WHERE FALSE", "UPDATE " + target + " SET " + column + "=" + column + " WHERE FALSE"} {
			// EXPLAIN checks effective account privileges without executing DML.
			err := runtime.Exec("EXPLAIN " + stmt).Error
			var denied *mysqldriver.MySQLError
			if !errors.As(err, &denied) || denied.Number != 1142 {
				return fmt.Errorf("expected runtime write denial on system.%s, got %v", table, err)
			}
		}
	}
	return nil
}

func grantMySQLRuntimeExecute(conn, runtime *gorm.DB, procedure, grantee string) error {
	target := "`system`." + mysqlQuoteIdentifier(procedure)
	var grants []string
	if err := runtime.Raw("SHOW GRANTS").Scan(&grants).Error; err != nil {
		return err
	}
	for _, grant := range grants {
		list, _, matches := strings.Cut(grant, " ON PROCEDURE "+target+" TO ")
		if matches && slices.Contains(strings.Split(strings.TrimPrefix(list, "GRANT "), ", "), "EXECUTE") {
			return nil
		}
	}
	return conn.Exec("GRANT EXECUTE ON PROCEDURE " + target + " TO " + grantee).Error
}

func inspectMySQLGrantProcedure(db *gorm.DB) error {
	if database.IsOceanBase(db) {
		owner, host, err := mysqlRuntimeAccount(db)
		if err != nil {
			return err
		}
		return inspectOceanBaseSystemProcedure(db, owner, host, "persist_source_grant", grantProcedureDDL)
	}
	var body, security, access string
	var owned bool
	err := db.Raw(`SELECT routine_definition, definer=CURRENT_USER(), security_type, sql_data_access
FROM information_schema.routines WHERE routine_schema='system' AND routine_name='persist_source_grant'
AND routine_type='PROCEDURE'`).Row().Scan(&body, &owned, &security, &access)
	if err != nil {
		return fmt.Errorf("read System source Grant procedure as deployment DBA: %w", err)
	}
	header, wantBody, _ := strings.Cut(grantProcedureDDL, "\nBEGIN\n")
	if !owned || security != "DEFINER" || access != "MODIFIES SQL DATA" ||
		strings.TrimSpace(body) != "BEGIN\n"+strings.TrimRight(wantBody, "\n") {
		return fmt.Errorf("System source Grant procedure definition or security differs")
	}
	_, params, _ := strings.Cut(header, "persist_source_grant(")
	params, _, _ = strings.Cut(params, "\n)")
	want := strings.Split(strings.ToLower(strings.Join(strings.Fields(params), " ")), ", ")
	for i, param := range want {
		want[i] = strings.Replace(param, " boolean", " tinyint(1)", 1)
	}
	var actual []string
	if err := db.Raw(`SELECT LOWER(CONCAT(parameter_mode,' ',parameter_name,' ',dtd_identifier))
FROM information_schema.parameters WHERE specific_schema='system' AND specific_name='persist_source_grant'
ORDER BY ordinal_position`).Scan(&actual).Error; err != nil {
		return err
	}
	if !slices.Equal(want, actual) {
		return fmt.Errorf("System source Grant procedure signature differs")
	}
	return nil
}
