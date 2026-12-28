package migration

import (
	"database/sql"
	"testing"
)

func TestTenantAdministratorAssetEntryReadForwardMigrationAgainstPostgres(t *testing.T) {
	var administratorID int64
	var beforeVersion int64
	var otherRoleBindings int64

	testAuthorizationFactsMigration(t, "000369_tenant_administrator_asset_entry_read.up.sql", 369, 0, func(db *sql.DB) func() {
		var tenantID int64
		administratorID, tenantID = seedInitializedMigrationTenant(t, db, "onemap-tenant-admin", "OneMap tenant administrator")
		if err := db.QueryRow(`SELECT authorization_version FROM system.principals WHERE id=$1`, administratorID).Scan(&beforeVersion); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(`SELECT count(*)
			FROM system.role_permissions binding
			JOIN system.roles role ON role.id=binding.role_id
			JOIN system.permissions permission ON permission.id=binding.permission_id
			WHERE permission.permission_key='asset.entry.read'
			  AND role.role_key <> 'tenant.administrator'`).Scan(&otherRoleBindings); err != nil {
			t.Fatal(err)
		}
		if tenantID == 0 {
			t.Fatal("migration tenant was not created")
		}
		return func() {
			var count int64
			if err := db.QueryRow(`SELECT count(*)
				FROM system.role_permissions binding
				JOIN system.roles role ON role.id=binding.role_id
				JOIN system.permissions permission ON permission.id=binding.permission_id
				WHERE role.tenant_id IS NULL
				  AND role.role_key='tenant.administrator'
				  AND permission.permission_key='asset.entry.read'`).Scan(&count); err != nil || count != 1 {
				t.Fatalf("tenant administrator asset entry read binding=%d err=%v", count, err)
			}
			if err := db.QueryRow(`SELECT count(*)
				FROM system.role_permissions binding
				JOIN system.roles role ON role.id=binding.role_id
				JOIN system.permissions permission ON permission.id=binding.permission_id
				WHERE permission.permission_key='asset.entry.read'
				  AND role.role_key <> 'tenant.administrator'`).Scan(&count); err != nil || count != otherRoleBindings {
				t.Fatalf("other asset entry read bindings changed from %d to %d: %v", otherRoleBindings, count, err)
			}
			if err := db.QueryRow(`SELECT authorization_version FROM system.principals WHERE id=$1`, administratorID).Scan(&count); err != nil || count <= beforeVersion {
				t.Fatalf("tenant administrator authorization version was not invalidated: before=%d after=%d err=%v", beforeVersion, count, err)
			}
		}
	})
}
