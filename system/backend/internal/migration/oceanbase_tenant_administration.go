package migration

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"github.com/addp/common/infra/database"
	"github.com/addp/common/schema"
	"gorm.io/gorm"
)

const oceanBaseTenantAdministrationOwner = "system_tenant_administration"
const oceanBaseTenantAdministrationVersion = 1
const oceanBaseRevokeTenantRoleProcedure = "revoke_tenant_role_assignment"

var oceanBaseTenantAdministrationProtectedTables = map[string]string{
	"iam_tenant_administration_guard": "tenant_id",
	"principals":                      "id",
	"role_assignments":                "id",
	"roles":                           "id",
	"tenant_memberships":              "id",
	"tenants":                         "id",
}

//go:embed oceanbase_tenant_administration/revoke_tenant_role_assignment.sql
var oceanBaseRevokeTenantRoleDDL string

// PrepareOceanBaseTenantAdministration installs the checked runtime mutation.
// The runtime role has table reads and procedure execution on protected facts.
func PrepareOceanBaseTenantAdministration(deploy, runtime *gorm.DB) error {
	if !database.IsOceanBase(deploy) {
		return nil
	}
	account, host, err := mysqlRuntimeAccount(runtime)
	if err != nil {
		return err
	}
	grantee := mysqlQuoteIdentifier(account) + "@" + mysqlQuoteIdentifier(host)
	return schema.MigrateMySQLVerified(deploy, oceanBaseTenantAdministrationOwner, oceanBaseTenantAdministrationVersion, func(conn *gorm.DB) error {
		if err := conn.Exec(`CREATE TABLE IF NOT EXISTS system.iam_tenant_administration_guard (
			tenant_id BIGINT NOT NULL PRIMARY KEY,
			generation BIGINT NOT NULL CHECK (generation > 0)
		)`).Error; err != nil {
			return err
		}
		if err := conn.Exec(`INSERT INTO system.iam_tenant_administration_guard (tenant_id,generation)
			SELECT id,1 FROM system.tenants
			ON DUPLICATE KEY UPDATE generation=iam_tenant_administration_guard.generation`).Error; err != nil {
			return err
		}
		if err := conn.Exec("DROP PROCEDURE IF EXISTS system." + oceanBaseRevokeTenantRoleProcedure).Error; err != nil {
			return err
		}
		return conn.Exec(oceanBaseRevokeTenantRoleDDL).Error
	}, func(conn *gorm.DB) error {
		owner, ownerHost, err := mysqlRuntimeAccount(conn)
		if err != nil {
			return err
		}
		var body, security, access string
		var owned bool
		if err := conn.Raw(`SELECT routine_definition,definer=CONCAT(QUOTE(?),'@',QUOTE(?)),security_type,sql_data_access
			FROM information_schema.routines WHERE routine_schema='system' AND routine_name=?
			AND routine_type='PROCEDURE'`, owner, ownerHost, oceanBaseRevokeTenantRoleProcedure).Row().Scan(&body, &owned, &security, &access); err != nil {
			return err
		}
		_, expected, _ := strings.Cut(oceanBaseRevokeTenantRoleDDL, "\nBEGIN\n")
		if !owned || security != "DEFINER" || access != "MODIFIES_SQL_DATA" || strings.TrimSpace(body) != strings.TrimSpace("BEGIN\n"+expected) {
			return fmt.Errorf("System OceanBase tenant role revocation procedure definition or security differs")
		}
		var parameters []string
		if err := conn.Raw(`SELECT LOWER(CONCAT(parameter_mode,' ',parameter_name,' ',REPLACE(dtd_identifier,'bigint(20)','bigint')))
			FROM information_schema.parameters WHERE specific_schema='system' AND specific_name=?
			ORDER BY ordinal_position`, oceanBaseRevokeTenantRoleProcedure).Scan(&parameters).Error; err != nil {
			return err
		}
		if !slices.Equal(parameters, []string{"in assignment_id bigint", "in actor_id bigint", "in reason text", "in revoked_at_value datetime(6)"}) {
			return fmt.Errorf("System OceanBase tenant role revocation procedure signature differs")
		}
		if err := requireMySQLRuntimeNoDirectWrites(runtime, oceanBaseTenantAdministrationProtectedTables); err != nil {
			return err
		}
		return grantMySQLRuntimeExecute(conn, runtime, oceanBaseRevokeTenantRoleProcedure, grantee)
	})
}
