package migration

import (
	"database/sql"
	"slices"
	"testing"
)

func detectionUpgrade(t *testing.T, db *sql.DB) func() {
	t.Helper()
	counts := func() [2]int {
		var n [2]int
		if err := db.QueryRow("SELECT (SELECT count(*) FROM system.role_assignments),(SELECT count(*) FROM system.tenant_memberships)").Scan(&n[0], &n[1]); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := counts()
	return func() {
		if after := counts(); before != after {
			t.Fatalf("assignment or membership count changed: %v -> %v", before, after)
		}
		rows, err := db.Query(`SELECT r.role_key,p.permission_key,b.source_type FROM system.role_permissions b
 JOIN system.roles r ON r.id=b.role_id JOIN system.permissions p ON p.id=b.permission_id
 WHERE p.permission_key IN ('develop.detection_execution.read','inference.detection_profile.read','inference.oriented_detection.execute')
 ORDER BY r.role_key`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var role, permission, source string
			if err := rows.Scan(&role, &permission, &source); err != nil {
				t.Fatal(err)
			}
			got = append(got, role+"/"+permission+"/"+source)
		}
		want := []string{"tenant.ai_workflow_runtime/inference.oriented_detection.execute/product", "tenant.develop_runtime/inference.detection_profile.read/product", "tenant.inference_runtime/develop.detection_execution.read/product"}
		if rows.Err() != nil || !slices.Equal(got, want) {
			t.Fatalf("unexpected detection grants: %v %v", got, rows.Err())
		}
	}
}

func TestDetectionWorkflowForwardMigrationAgainstPostgres(t *testing.T) {
	testAuthorizationFactsMigration(t, "000352_detection_workflow.up.sql", 352, 3, func(db *sql.DB) func() { return detectionUpgrade(t, db) })
}
