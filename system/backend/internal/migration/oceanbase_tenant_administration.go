package migration

import (
	"embed"
	"fmt"
	"slices"
	"strings"

	"github.com/addp/common/infra/database"
	"github.com/addp/common/schema"
	"gorm.io/gorm"
)

const oceanBaseTenantAdministrationOwner = "system_tenant_administration"
const oceanBaseTenantAdministrationVersion = 2

var oceanBaseTenantAdministrationProtectedTables = map[string]string{
	"iam_tenant_administration_guard": "tenant_id",
	"principals":                      "id",
	"role_assignments":                "id",
	"roles":                           "id",
	"tenant_memberships":              "id",
	"tenants":                         "id",
}

//go:embed oceanbase_tenant_administration/*.sql
var oceanBaseTenantAdministrationSQL embed.FS

// PrepareOceanBaseTenantAdministration installs the checked runtime mutations.
func PrepareOceanBaseTenantAdministration(deploy, runtime *gorm.DB) error {
	if !database.IsOceanBase(deploy) {
		return nil
	}
	account, host, err := mysqlRuntimeAccount(runtime)
	if err != nil {
		return err
	}
	grantee := mysqlQuoteIdentifier(account) + "@" + mysqlQuoteIdentifier(host)
	procedures := []string{
		"protect_tenant_administrator", "revoke_tenant_role_assignment",
		"set_tenant_membership_lifecycle", "set_iam_principal_status",
	}
	definitions := make([]string, len(procedures))
	for i, procedure := range procedures {
		ddl, err := oceanBaseTenantAdministrationSQL.ReadFile("oceanbase_tenant_administration/" + procedure + ".sql")
		if err != nil {
			return err
		}
		definitions[i] = string(ddl)
	}
	return schema.MigrateMySQLVerified(deploy, oceanBaseTenantAdministrationOwner, oceanBaseTenantAdministrationVersion, func(conn *gorm.DB) error {
		if err := conn.Exec(`INSERT INTO system.iam_tenant_administration_guard (tenant_id,generation)
			SELECT id,1 FROM system.tenants
			ON DUPLICATE KEY UPDATE generation=iam_tenant_administration_guard.generation`).Error; err != nil {
			return err
		}
		for i, procedure := range procedures {
			if err := conn.Exec("DROP PROCEDURE IF EXISTS system." + procedure).Error; err != nil {
				return err
			}
			if err := conn.Exec(definitions[i]).Error; err != nil {
				return fmt.Errorf("install System OceanBase procedure %s: %w", procedure, err)
			}
		}
		return nil
	}, func(conn *gorm.DB) error {
		owner, ownerHost, err := mysqlRuntimeAccount(conn)
		if err != nil {
			return err
		}
		for i, procedure := range procedures {
			if err := inspectOceanBaseSystemProcedure(conn, owner, ownerHost, procedure, definitions[i]); err != nil {
				return err
			}
		}
		if err := requireMySQLRuntimeNoDirectWrites(runtime, oceanBaseTenantAdministrationProtectedTables); err != nil {
			return err
		}
		for _, procedure := range procedures[1:] {
			if err := grantMySQLRuntimeExecute(conn, runtime, procedure, grantee); err != nil {
				return err
			}
		}
		return nil
	})
}

func inspectOceanBaseSystemProcedure(conn *gorm.DB, owner, ownerHost, procedure, ddl string) error {
	var body, security, access string
	var owned bool
	if err := conn.Raw(`SELECT routine_definition,definer=CONCAT(QUOTE(?),'@',QUOTE(?)),security_type,sql_data_access
		FROM information_schema.routines WHERE routine_schema='system' AND routine_name=?
		AND routine_type='PROCEDURE'`, owner, ownerHost, procedure).Row().Scan(&body, &owned, &security, &access); err != nil {
		return err
	}
	header, expected, _ := strings.Cut(ddl, "\nBEGIN\n")
	expectedAccess := "MODIFIES_SQL_DATA"
	if strings.HasSuffix(header, "READS SQL DATA") {
		expectedAccess = "READS_SQL_DATA"
	}
	if !owned || security != "DEFINER" || access != expectedAccess || strings.TrimSpace(body) != strings.TrimSpace("BEGIN\n"+expected) {
		return fmt.Errorf("System OceanBase procedure %s definition or security differs", procedure)
	}
	_, parameters, _ := strings.Cut(header, procedure+"(")
	parameters, _, _ = strings.Cut(parameters, "\n)")
	want := strings.Split(strings.ToLower(strings.Join(strings.Fields(parameters), " ")), ", ")
	for i, param := range want {
		want[i] = strings.Replace(param, " boolean", " tinyint(1)", 1)
	}
	var actual []string
	if err := conn.Raw(`SELECT LOWER(CONCAT(parameter_mode,' ',parameter_name,' ',REPLACE(dtd_identifier,'bigint(20)','bigint')))
		FROM information_schema.parameters WHERE specific_schema='system' AND specific_name=?
		ORDER BY ordinal_position`, procedure).Scan(&actual).Error; err != nil {
		return err
	}
	if !slices.Equal(actual, want) {
		return fmt.Errorf("System OceanBase procedure %s signature differs", procedure)
	}
	return nil
}
