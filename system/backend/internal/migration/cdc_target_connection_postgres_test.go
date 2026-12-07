package migration

import (
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/addp/system/internal/testsupport"
)

func TestTransferCDCTargetConnectionForwardMigrationAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("ADDP_SYSTEM_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("run the System IAM catalog-integrity PostgreSQL gate")
	}
	testsupport.RequireDisposablePostgresDSN(t, dsn)
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("DROP SCHEMA IF EXISTS system CASCADE; DROP SCHEMA IF EXISTS common CASCADE"); err != nil {
		t.Fatal(err)
	}
	before, through := migrationFilesBeforeAndThrough(t, "000335_transfer_cdc_target_connection.up.sql")
	if err := (&Runner{DSN: dsn, FS: before, Root: DefaultMigrationsRoot}).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, initializedTenant := seedInitializedMigrationTenant(t, db, "cdc-before-335", "CDC existing tenant")
	mapBinding := func() (int64, time.Time) {
		t.Helper()
		var permissionID int64
		var updatedAt time.Time
		if err := db.QueryRow(`SELECT p.id,p.updated_at FROM system.permissions p
			JOIN system.role_permissions b ON b.permission_id=p.id
			JOIN system.roles r ON r.id=b.role_id
			WHERE p.permission_key='service.definition.offline' AND r.role_key='tenant.service_publisher'`).Scan(&permissionID, &updatedAt); err != nil {
			t.Fatal(err)
		}
		return permissionID, updatedAt
	}
	permissionID, updatedAt := mapBinding()
	if err := (&Runner{DSN: dsn, FS: through, Root: DefaultMigrationsRoot}).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, changedAt := mapBinding(); got != permissionID || !updatedAt.Equal(changedAt) {
		t.Fatal("the existing map publication permission or binding changed")
	}
	var role, permissions, state string
	if err := db.QueryRow(`SELECT r.role_key,string_agg(p.permission_key, ',' ORDER BY p.permission_key),c.status
		FROM system.oauth_clients c
		JOIN system.tenant_memberships m ON m.principal_id=c.service_principal_id AND m.tenant_id=$1 AND m.status='active'
		JOIN system.role_assignments a ON a.principal_id=m.principal_id AND a.tenant_id=m.tenant_id AND a.status='active'
		JOIN system.roles r ON r.id=a.role_id
		JOIN system.role_permissions b ON b.role_id=r.id
		JOIN system.permissions p ON p.id=b.permission_id
		WHERE c.client_id='addp-transfer-continuous-worker' AND c.client_secret_hash IS NULL
		GROUP BY r.role_key,c.status`, initializedTenant).Scan(&role, &permissions, &state); err != nil {
		t.Fatal(err)
	}
	if role != "tenant.transfer_continuous_worker_runtime" || permissions != "system.transfer_cdc_target_connection.read" || state != "disabled" {
		t.Fatalf("unexpected CDC Worker catalog: role=%q permissions=%q client=%q", role, permissions, state)
	}
}
