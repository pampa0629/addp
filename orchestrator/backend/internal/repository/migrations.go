package repository

import (
	_ "embed"
	"fmt"
	"io/fs"
	"log"
	"sort"
	"strings"

	"github.com/addp/common/infra/database"
	"github.com/addp/orchestrator/internal/models"
	orchestratorMigrations "github.com/addp/orchestrator/migrations"
	"gorm.io/gorm"
)

//go:embed orchestrations.mysql.sql
var mysqlOrchestrationsDDL string

func ApplySQLMigrations(db *gorm.DB) error {
	if db.Dialector.Name() == "mysql" {
		ddl, err := database.RenderMySQLDDL(db, mysqlOrchestrationsDDL)
		if err != nil {
			return err
		}
		if err := db.Exec(ddl).Error; err != nil {
			return err
		}
		var migrated int
		if err := db.Raw("SELECT COUNT(*) FROM information_schema.columns WHERE table_schema='orchestrator' AND table_name='orchestrations' AND column_name='version'").Scan(&migrated).Error; err != nil {
			return err
		}
		if migrated == 0 {
			if err := db.Exec(`ALTER TABLE orchestrator.orchestrations ADD COLUMN version BIGINT NOT NULL DEFAULT 1,
 ADD COLUMN base_revision BIGINT NOT NULL DEFAULT 0, ADD COLUMN release_number BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN online BOOLEAN NOT NULL DEFAULT FALSE, ADD COLUMN draft_enabled BOOLEAN NOT NULL DEFAULT FALSE, ADD COLUMN draft_schedule VARCHAR(128)`).Error; err != nil {
				return err
			}
		}
		if err := db.Raw("SELECT COUNT(*) FROM information_schema.columns WHERE table_schema='orchestrator' AND table_name='orchestrations' AND column_name='business_period'").Scan(&migrated).Error; err != nil {
			return err
		}
		if migrated == 0 {
			if err := db.Exec("ALTER TABLE orchestrator.orchestrations ADD COLUMN business_period VARCHAR(8), ADD COLUMN business_timezone VARCHAR(64)").Error; err != nil {
				return err
			}
		}
		return PrepareVersions(db)
	}
	return db.Transaction(func(tx *gorm.DB) error { return applySQLMigrations(tx) })
}

func applySQLMigrations(db *gorm.DB) error {
	if err := ensureMigrationTable(db); err != nil {
		return err
	}

	names, err := migrationNames(orchestratorMigrations.FS, ".")
	if err != nil {
		return err
	}

	for _, name := range names {
		applied, err := migrationApplied(db, name)
		if err != nil {
			return err
		}
		if applied {
			continue
		}

		content, err := fs.ReadFile(orchestratorMigrations.FS, name)
		if err != nil {
			return fmt.Errorf("failed to read orchestrator migration %s: %w", name, err)
		}

		log.Printf("[Orchestrator Migration] ▶ Applying SQL migration: %s", name)
		sql := strings.TrimSpace(string(content))
		sql = strings.TrimSpace(strings.TrimPrefix(sql, "BEGIN;"))
		sql = strings.TrimSpace(strings.TrimSuffix(sql, "COMMIT;"))
		if err := db.Exec(sql).Error; err != nil {
			return fmt.Errorf("failed to apply orchestrator migration %s: %w", name, err)
		}
		if err := recordMigration(db, name); err != nil {
			return err
		}
		log.Printf("[Orchestrator Migration] ✅ Applied: %s", name)
	}

	return nil
}

func ensureMigrationTable(db *gorm.DB) error {
	if err := db.Exec(`
		CREATE SCHEMA IF NOT EXISTS orchestrator;
		CREATE TABLE IF NOT EXISTS orchestrator.schema_migrations (
			version VARCHAR(255) PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`).Error; err != nil {
		return fmt.Errorf("failed to ensure orchestrator.schema_migrations: %w", err)
	}
	return nil
}

func migrationNames(migrationFS fs.FS, dir string) ([]string, error) {
	entries, err := fs.ReadDir(migrationFS, dir)
	if err != nil {
		return nil, fmt.Errorf("failed to read orchestrator migrations directory: %w", err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".sql") || strings.HasSuffix(name, "_down.sql") {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func migrationApplied(db *gorm.DB, version string) (bool, error) {
	var applied bool
	if err := db.Raw(`
		SELECT EXISTS (
			SELECT 1
			FROM orchestrator.schema_migrations
			WHERE version = ?
		)
	`, version).Scan(&applied).Error; err != nil {
		return false, fmt.Errorf("failed to check orchestrator migration %s: %w", version, err)
	}
	return applied, nil
}

func recordMigration(db *gorm.DB, version string) error {
	if err := db.Exec(`
		INSERT INTO orchestrator.schema_migrations(version)
		VALUES (?)
		ON CONFLICT (version) DO NOTHING
	`, version).Error; err != nil {
		return fmt.Errorf("failed to record orchestrator migration %s: %w", version, err)
	}
	return nil
}

// Only called inside the deployment schema revision. The predicate also makes
// a MySQL deployment interrupted after an implicit DDL commit safe to repeat.
func PrepareVersions(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.Revision{}, &models.Release{}, &models.BusinessBatch{}, &ReleaseDependency{}); err != nil {
		return err
	}
	// SQLite qualifies the index rather than the table in an attached database.
	indexSQL := "CREATE INDEX IF NOT EXISTS idx_incoming_owner ON orchestrator.release_dependencies(tenant_id,owner_id)"
	switch db.Dialector.Name() {
	case "sqlite":
		indexSQL = "CREATE INDEX IF NOT EXISTS orchestrator.idx_incoming_owner ON release_dependencies(tenant_id,owner_id)"
	case "mysql":
		if db.Migrator().HasIndex(&ReleaseDependency{}, "idx_incoming_owner") {
			indexSQL = ""
		} else {
			indexSQL = "CREATE INDEX idx_incoming_owner ON orchestrator.release_dependencies(tenant_id,owner_id)"
		}
	}
	if indexSQL != "" {
		if err := db.Exec(indexSQL).Error; err != nil {
			return err
		}
	}
	if err := db.Exec(`UPDATE orchestrator.orchestrations SET draft_schedule=schedule, draft_enabled=false,
 enabled=false,schedule=NULL,next_run_at=NULL,authorization_ref=NULL,authorization_subject_id=NULL,
 authorization_definition_hash=NULL,authorization_principal_id=NULL,authorization_membership_id=NULL,
 authorization_version=NULL,authorized_at=NULL WHERE release_number=0 AND version=1 AND draft_schedule IS NULL`).Error; err != nil {
		return err
	}
	return rebuildDependencies(db)
}
