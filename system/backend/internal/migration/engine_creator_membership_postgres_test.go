package migration

import (
	"database/sql"
	"testing"
)

func TestEngineCreatorMembershipForwardMigrationAgainstPostgres(t *testing.T) {
	testAuthorizationFactsMigration(t, "000364_engine_creator_membership.up.sql", 364, 0, func(db *sql.DB) func() {
		return func() {
			var columnCount, foreignKeyCount, checkCount, legacyBindings int
			if err := db.QueryRow(`SELECT count(*) FROM information_schema.columns
				WHERE table_schema='system' AND table_name='engines' AND column_name='created_by_membership_id'`).Scan(&columnCount); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRow(`SELECT count(*) FROM information_schema.table_constraints
				WHERE constraint_schema='system' AND table_name='engines' AND constraint_name='fk_engines_creator_membership' AND constraint_type='FOREIGN KEY'`).Scan(&foreignKeyCount); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRow(`SELECT count(*) FROM information_schema.table_constraints
				WHERE constraint_schema='system' AND table_name='engines' AND constraint_name='ck_engines_creator_membership_tenant' AND constraint_type='CHECK'`).Scan(&checkCount); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRow(`SELECT count(*) FROM system.engines WHERE created_by_membership_id IS NOT NULL`).Scan(&legacyBindings); err != nil {
				t.Fatal(err)
			}
			if columnCount != 1 || foreignKeyCount != 1 || checkCount != 1 || legacyBindings != 0 {
				t.Fatalf("creator membership migration: column=%d foreign_key=%d check=%d legacy_bindings=%d", columnCount, foreignKeyCount, checkCount, legacyBindings)
			}
		}
	})
}
