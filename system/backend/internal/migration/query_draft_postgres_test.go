package migration

import (
	"database/sql"
	"testing"
)

func TestQueryDraftForwardMigrationAgainstPostgres(t *testing.T) {
	testAuthorizationFactsMigration(t, "000377_copilot_query_draft_delegation.up.sql", 377, 0, func(db *sql.DB) func() {
		query := func(statement string, args ...any) int64 {
			t.Helper()
			var n int64
			if err := db.QueryRow(statement, args...).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		admin, tenant := seedInitializedMigrationTenant(t, db, "draft-review", "Draft review")
		ai := createMigrationUser(t, db, "AI user")
		if _, err := db.Exec("INSERT INTO system.tenant_memberships(tenant_id,principal_id,source_type,joined_at) VALUES($1,$2,'bootstrap',now())", tenant, ai); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO system.role_assignments(principal_id,role_id,scope_type,tenant_id,source_type)
 SELECT $1,id,'tenant',$2,'bootstrap' FROM system.roles WHERE role_key='tenant.ai_user' AND tenant_id IS NULL`, ai, tenant); err != nil {
			t.Fatal(err)
		}
		const version = "SELECT authorization_version FROM system.principals WHERE id=$1"
		const assignments = "SELECT COUNT(*) FROM system.role_assignments"
		const bindings = "SELECT COUNT(*) FROM system.role_permissions"
		const draft = "SELECT COUNT(*) FROM system.permissions WHERE permission_key='copilot.sql.execute' AND delegable"
		if query(draft) != 0 {
			t.Fatal("unexpected prior draft delegation")
		}
		beforeAI, beforeAdmin := query(version, ai), query(version, admin)
		a, b := query(assignments), query(bindings)
		return func() {
			if query(draft) != 1 || query(assignments) != a || query(bindings) != b {
				t.Fatal("unexpected draft catalog or role changes")
			}
			assertAuthorizationVersion(t, db, ai, beforeAI+1, "draft delegation")
			assertAuthorizationVersion(t, db, admin, beforeAdmin, "unrelated administrator")
		}
	})
}
