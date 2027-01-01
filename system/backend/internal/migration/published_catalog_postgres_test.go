package migration

import (
	"database/sql"
	"testing"
)

// Compare a freshly migrated database before any test identities are created.
func assertPublishedRoleBindingsAndRisks(t *testing.T, db *sql.DB) {
	t.Helper()
	assertInstalledMachineCatalog(t, db)
	assertManifestCatalog(t, db, "postgres", manifestRepositoryRoot)
	t.Run("Service map publication stays tenant scoped", func(t *testing.T) {
		var count int
		if err := db.QueryRow(`
			SELECT count(*)
			FROM system.role_permissions binding
			JOIN system.roles role ON role.id = binding.role_id
			JOIN system.permissions permission ON permission.id = binding.permission_id
			WHERE binding.source_type = 'product'
			  AND role.tenant_id IS NULL
			  AND role.role_key = 'tenant.service_publisher'
			  AND role.allowed_scope_types = ARRAY['tenant']::text[]
			  AND role.allowed_principal_types = ARRAY['user']::text[]
			  AND permission.permission_key IN ('service.definition.publish', 'service.definition.offline')
			  AND permission.status = 'active'
			  AND permission.allowed_scope_types = ARRAY['tenant']::text[]
			  AND permission.delegable = false
		`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 2 {
			t.Fatalf("tenant User Service map publication and offline bindings = %d, want 2", count)
		}
	})
}
