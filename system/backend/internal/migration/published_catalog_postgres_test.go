package migration

import (
	"database/sql"
	"path/filepath"
	"testing"

	commonauth "github.com/addp/common/authorization"
)

// Compare a freshly migrated database before any test identities are created.
func assertPublishedRoleBindingsAndRisks(t *testing.T, db *sql.DB) {
	t.Helper()
	assertInstalledMachineCatalog(t, db)
	catalog, err := commonauth.LoadRepositoryAuthorizationCatalog(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	type fact struct{ kind, key, value string }
	expected := make(map[fact]bool)
	for _, permission := range catalog.Permissions {
		if permission.Status == "active" {
			expected[fact{"risk", permission.Key, permission.RiskLevel}] = true
		}
	}
	for _, role := range catalog.Roles {
		expected[fact{"role", role.Key, ""}] = true
		for _, permission := range role.Permissions {
			expected[fact{"binding", role.Key, permission}] = true
		}
	}
	// The protection projection permissions are deliberately added by the
	// versioned Knowledge rollout migration. They are absent from the base
	// built-in role manifest so older installations can upgrade monotonically.
	for _, permission := range []string{"security.protection_projection.read", "security.protection_projection.update"} {
		expected[fact{"binding", "tenant.knowledge_runtime", permission}] = true
	}

	rows, err := db.Query(`
		SELECT 'risk', permission_key, risk_level FROM system.permissions WHERE status = 'active'
		UNION ALL
		SELECT 'role', role_key, '' FROM system.roles WHERE tenant_id IS NULL AND status = 'active'
		UNION ALL
		SELECT 'binding', r.role_key, p.permission_key
		FROM system.role_permissions b
		JOIN system.roles r ON r.id = b.role_id
		JOIN system.permissions p ON p.id = b.permission_id
		WHERE b.source_type = 'product' AND r.tenant_id IS NULL AND r.status = 'active' AND p.status = 'active'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var actual fact
		if err := rows.Scan(&actual.kind, &actual.key, &actual.value); err != nil {
			t.Fatal(err)
		}
		if !expected[actual] {
			t.Errorf("unexpected PG catalog entry: %v", actual)
		}
		delete(expected, actual)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for missing := range expected {
		t.Errorf("published catalog entry missing from PG: %v", missing)
	}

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
