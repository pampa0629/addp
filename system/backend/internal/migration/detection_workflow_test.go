package migration

import (
	"database/sql"
	"slices"
	"strings"
	"testing"
)

func recognitionUpgrade(t *testing.T, db *sql.DB, keys [3]string) func() {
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
		query := `SELECT r.role_key,p.permission_key,b.source_type FROM system.role_permissions b
 JOIN system.roles r ON r.id=b.role_id JOIN system.permissions p ON p.id=b.permission_id
 WHERE p.permission_key IN ('` + strings.Join(keys[:], "','") + `') ORDER BY r.role_key`
		rows, err := db.Query(query)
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
		want := []string{"tenant.ai_workflow_runtime/" + keys[2] + "/product", "tenant.develop_runtime/" + keys[1] + "/product", "tenant.inference_runtime/" + keys[0] + "/product"}
		if rows.Err() != nil || !slices.Equal(got, want) {
			t.Fatalf("unexpected recognition grants: %v %v", got, rows.Err())
		}
	}
}

func TestDetectionWorkflowForwardMigrationAgainstPostgres(t *testing.T) {
	testAuthorizationFactsMigration(t, "000352_detection_workflow.up.sql", 352, 3, func(db *sql.DB) func() { return detectionUpgrade(t, db) })
}
func detectionUpgrade(t *testing.T, db *sql.DB) func() {
	return recognitionUpgrade(t, db, [3]string{"develop.detection_execution.read", "inference.detection_profile.read", "inference.oriented_detection.execute"})
}
func promptUpgrade(t *testing.T, db *sql.DB) func() {
	return recognitionUpgrade(t, db, [3]string{"develop.prompt_execution.read", "inference.prompt_profile.read", "inference.prompt_segment.execute"})
}
func TestPromptWorkflowForwardMigrationAgainstPostgres(t *testing.T) {
	testAuthorizationFactsMigration(t, "000362_prompt_workflow.up.sql", 362, 3, func(db *sql.DB) func() { return promptUpgrade(t, db) })
}
