package migration

import "testing"

func TestManagerParquetContentRuntimeForwardMigrationAgainstPostgres(t *testing.T) {
	testRuntimePermissionMigration(t, "addp-manager", "tenant.manager_runtime", "000330_manager_parquet_content.up.sql", 330, 1,
		"system.manager_parquet_content.execute", []string{"tenant.manager_runtime"})
}
