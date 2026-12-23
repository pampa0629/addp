package migration

import (
	"database/sql"
	"slices"
	"testing"
)

func TestKnowledgeRegistryForwardMigrationAgainstPostgres(t *testing.T) {
	testAuthorizationFactsMigration(t, "000363_knowledge_registry.up.sql", 363, 0, func(db *sql.DB) func() {
		return knowledgeRegistryUpgrade(t, db)
	})
}

func knowledgeRegistryUpgrade(t *testing.T, db *sql.DB) func() {
	t.Helper()
	snapshot := func() (id int64, status string, assignments, memberships int) {
		if err := db.QueryRow(`SELECT service_principal_id,status,
            (SELECT COUNT(*) FROM system.role_assignments),
            (SELECT COUNT(*) FROM system.tenant_memberships)
            FROM system.oauth_clients WHERE client_id='addp-knowledge'`).Scan(&id, &status, &assignments, &memberships); err != nil {
			t.Fatal(err)
		}
		return
	}
	id, status, assignments, memberships := snapshot()
	return func() {
		t.Helper()
		if got, state, a, m := snapshot(); id != got || state != status || a != assignments+2 || m != memberships {
			t.Fatalf("unexpected runtime, credential state, assignments or memberships: %d %s %d %d", got, state, a, m)
		}
		rows, err := db.Query(`SELECT c.client_id,r.role_key,p.permission_key
            FROM system.oauth_clients c JOIN system.service_principals s ON s.id=c.service_principal_id AND s.name=c.client_id
            JOIN system.role_assignments a ON a.principal_id=s.id AND a.scope_type='platform' AND a.tenant_id IS NULL
            JOIN system.roles r ON r.id=a.role_id JOIN system.role_permissions b ON b.role_id=r.id
            JOIN system.permissions p ON p.id=b.permission_id
            WHERE c.client_id IN ('addp-knowledge','addp-knowledge-publisher') AND c.status='disabled'
            AND c.client_secret_hash IS NULL AND a.status='active' AND a.source_type='bootstrap'
            ORDER BY c.client_id,p.permission_key`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var client, role, permission string
			if err := rows.Scan(&client, &role, &permission); err != nil {
				t.Fatal(err)
			}
			got = append(got, client+"/"+role+"/"+permission)
		}
		want := []string{
			"addp-knowledge/platform.knowledge_runtime/system.runtime_registry.update",
			"addp-knowledge-publisher/platform.module_publisher/system.module_declaration.publish",
		}
		if rows.Err() != nil || !slices.Equal(got, want) {
			t.Fatalf("Knowledge platform bindings: %v %v", got, rows.Err())
		}
	}
}
