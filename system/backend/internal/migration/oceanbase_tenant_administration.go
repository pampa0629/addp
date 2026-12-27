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
const oceanBaseTenantAdministrationVersion = 4

var oceanBaseTenantAdministrationProtectedTables = map[string]string{
	"iam_tenant_administration_guard": "tenant_id",
	"iam_bootstrap_state":             "singleton",
	"iam_tenant_context_slots":        "tenant_id",
	"principals":                      "id",
	"role_assignments":                "id",
	"roles":                           "id",
	"tenant_memberships":              "id",
	"tenants":                         "id",
}

//go:embed oceanbase_tenant_administration/[a-z]*.sql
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
		"create_iam_user_principal", "create_iam_tenant", "create_iam_initial_membership",
		"create_iam_tenant_role_assignment", "mark_iam_tenant_initialized",
		"lock_iam_membership_by_id", "lock_iam_role_assignment", "lock_iam_tenant_context_reader", "lock_iam_tenant_context_writer",
	}
	definitions := make([]string, len(procedures))
	for i, procedure := range procedures {
		ddl, err := oceanBaseTenantAdministrationSQL.ReadFile("oceanbase_tenant_administration/" + procedure + ".sql")
		if err != nil {
			return err
		}
		definitions[i] = string(ddl)
	}
	table, err := oceanBaseTenantAdministrationSQL.ReadFile("oceanbase_tenant_administration/tenant_context_slots.sql")
	if err != nil {
		return err
	}
	var triggers []string
	for _, path := range []string{"007_tenants_updated_at.sql", "020_tenants_require_administrator_after_insert.sql"} {
		sql, err := mysqlIAMFoundationSQL.ReadFile("mysql_iam/" + path)
		if err != nil {
			return err
		}
		statement, err := database.RenderMySQLDDL(deploy, string(sql))
		if err != nil {
			return err
		}
		triggers = append(triggers, statement)
	}
	for _, path := range []string{"guard_tenant_context.sql", "seed_tenant_context_slots.sql"} {
		sql, err := oceanBaseTenantAdministrationSQL.ReadFile("oceanbase_tenant_administration/" + path)
		if err != nil {
			return err
		}
		triggers = append(triggers, string(sql))
	}
	return schema.MigrateMySQLVerified(deploy, oceanBaseTenantAdministrationOwner, oceanBaseTenantAdministrationVersion, func(conn *gorm.DB) error {
		if err := conn.Exec(string(table)).Error; err != nil {
			return err
		}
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
		if err := checkSystemMySQLTriggers(conn, triggers); err != nil {
			return err
		}
		if err := conn.Exec(`INSERT INTO system.iam_tenant_context_slots (tenant_id,slot)
   SELECT tenant.id, slots.slot FROM system.tenants tenant CROSS JOIN JSON_TABLE(
     '[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31,32]',
     '$[*]' COLUMNS (slot INT PATH '$')
   ) slots WHERE NOT EXISTS (
      SELECT 1 FROM system.iam_tenant_context_slots present WHERE present.tenant_id=tenant.id AND present.slot=slots.slot
   )`).Error; err != nil {
			return err
		}
		var bootstrapWriteGrants []string
		if err := runtime.Raw(`SELECT privilege_type FROM information_schema.table_privileges
    WHERE table_schema='system' AND table_name='iam_bootstrap_state'
      AND privilege_type IN ('INSERT','UPDATE','DELETE')
      AND grantee=CONCAT(QUOTE(?),'@',QUOTE(?)) ORDER BY privilege_type`, account, host).
			Scan(&bootstrapWriteGrants).Error; err != nil {
			return err
		}
		if len(bootstrapWriteGrants) > 0 {
			return conn.Exec("REVOKE " + strings.Join(bootstrapWriteGrants, ", ") + " ON system.iam_bootstrap_state FROM " + grantee).Error
		}
		return nil
	}, func(conn *gorm.DB) error {
		if err := checkSystemMySQLTriggers(conn, triggers); err != nil {
			return err
		}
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
	var want []string
	if parameters := strings.ToLower(strings.Join(strings.Fields(parameters), " ")); parameters != "" {
		want = strings.Split(parameters, ", ")
	}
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
