package repository

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/addp/common/cleanup"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/schema"
	"github.com/addp/service/internal/models"
	"gorm.io/gorm"
)

const SchemaVersion = 16

//go:embed tables.mysql.sql
var mysqlTables string

func PrepareDatabase(db *gorm.DB, validate func(*models.QueryService) error) error {
	if err := schema.Require(db, "common", schema.CommonVersion); err != nil {
		return err
	}
	if db.Dialector.Name() == "mysql" {
		if _, err := projectionstore.Migrate(db, "service", "service", nil); err != nil {
			return err
		}
		return schema.MigrateMySQL(db, "service", SchemaVersion, prepareMySQL)
	}
	return schema.Migrate(db, "service", SchemaVersion, func(tx *gorm.DB) error {
		// Historical PostgreSQL installs used the model index name for a
		// tenant-scoped constraint. Replace it in the revision transaction.
		if err := tx.Exec("ALTER TABLE IF EXISTS service.tile_services DROP CONSTRAINT IF EXISTS unique_tile_service_name, DROP COLUMN IF EXISTS public_access").Error; err != nil {
			return err
		}
		if tx.Migrator().HasColumn(&models.MapService{}, "workspace_item_id") {
			if err := tx.Exec("ALTER TABLE service.map_services RENAME COLUMN workspace_item_id TO source_item_id").Error; err != nil {
				return err
			}
		}
		if err := AutoMigrate(tx); err != nil {
			return err
		}
		if err := tx.Exec("UPDATE service.tile_services SET protocols = protocols - 'tms' WHERE jsonb_exists(protocols, 'tms')").Error; err != nil {
			return err
		}
		if _, err := projectionstore.Migrate(tx, "service", "service", nil); err != nil {
			return err
		}
		_, err := NewQueryServiceRepository(tx).MigrateInvalidQueryServiceConsumerContracts(validate)
		return err
	})
}

func prepareMySQL(db *gorm.DB) error {
	if err := cleanup.PrepareMySQLResultTable(db, "service"); err != nil {
		return err
	}
	ddl, err := database.RenderMySQLDDL(db, mysqlTables)
	if err != nil {
		return err
	}
	for _, stmt := range strings.Split(strings.TrimSuffix(strings.TrimSpace(ddl), ";"), ";") {
		if err := db.Exec(stmt).Error; err != nil {
			return err
		}
	}
	if db.Migrator().HasColumn("map_services", "workspace_item_id") {
		if err := db.Exec("ALTER TABLE map_services RENAME COLUMN workspace_item_id TO source_item_id").Error; err != nil {
			return err
		}
	}
	if !db.Migrator().HasColumn("map_services", "version") {
		if err := db.Exec("ALTER TABLE map_services ADD COLUMN version BIGINT NOT NULL DEFAULT 1 AFTER id, ADD CONSTRAINT chk_map_service_version CHECK (version > 0)").Error; err != nil {
			return err
		}
	}
	if !db.Migrator().HasColumn("map_services", "offline") {
		if err := db.Exec("ALTER TABLE map_services ADD COLUMN offline BOOLEAN NOT NULL DEFAULT FALSE").Error; err != nil {
			return err
		}
	}
	if !db.Migrator().HasColumn("map_services", "upstream_store") {
		if err := db.Exec("ALTER TABLE map_services ADD COLUMN upstream_store TEXT NOT NULL DEFAULT ('')").Error; err != nil {
			return err
		}
	}
	for _, col := range []struct{ table, name string }{
		{"map_services", "created_by"}, {"map_services", "owner_membership_id"}, {"query_services", "owner_membership_id"},
	} {
		if !db.Migrator().HasColumn(col.table, col.name) {
			if err := db.Exec("ALTER TABLE " + col.table + " ADD COLUMN " + col.name + " BIGINT UNSIGNED NOT NULL DEFAULT 0").Error; err != nil {
				return err
			}
		}
	}
	if !db.Migrator().HasColumn("tile_services", "serving_engine_id") {
		if err := db.Exec("ALTER TABLE tile_services ADD COLUMN serving_engine_id bigint unsigned NULL").Error; err != nil {
			return err
		}
	}
	if err := db.Exec("UPDATE tile_services SET protocols = JSON_REMOVE(protocols, '$.tms') WHERE JSON_CONTAINS_PATH(protocols, 'one', '$.tms')").Error; err != nil {
		return err
	}
	var legacyColumnCount int
	if err := db.Raw("SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'tile_services' AND column_name = 'public_access'").Scan(&legacyColumnCount).Error; err != nil {
		return err
	}
	if legacyColumnCount != 0 {
		if err := db.Exec("ALTER TABLE tile_services DROP COLUMN public_access").Error; err != nil {
			return err
		}
	}
	for _, table := range []string{"map_services", "query_services"} {
		if !db.Migrator().HasColumn(table, "source_revision") {
			if err := db.Exec("ALTER TABLE " + table + " ADD COLUMN source_revision VARCHAR(36) NOT NULL DEFAULT ''").Error; err != nil {
				return err
			}
		}
	}
	triggers := []string{cleanup.MySQLResultUpdateGuard}
	for _, event := range []string{"INSERT", "UPDATE", "DELETE"} {
		row, op := "NEW", "upsert"
		if event == "DELETE" {
			row, op = "OLD", "missing"
		}
		triggers = append(triggers, fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS catalog_query_service_%s
AFTER %s ON query_services FOR EACH ROW
INSERT INTO catalog_resource_changes(tenant_id,source_type,source_identity,operation,snapshot,observed_at)
VALUES (%[3]s.tenant_id,'query_service',%[3]s.id,'%[4]s',JSON_MERGE_PATCH(JSON_OBJECT(),JSON_OBJECT(
'name',%[3]s.title,'code',%[3]s.service_name,'object_kind','query_service','service_status',%[3]s.status,
'config_type',%[3]s.config_type,'access_mode',IF(%[3]s.public_access,'public','private'),
'engine_id',CAST(%[3]s.engine_id AS CHAR),'runtime_engine_id',CAST(%[3]s.runtime_engine_id AS CHAR))),CURRENT_TIMESTAMP(6))`, strings.ToLower(event), event, row, op))
	}
	if err := schema.PrepareMySQLCatalogFeed(db, "service"); err != nil {
		return err
	}
	return schema.CheckMySQLTriggers(db, schema.MySQLCatalogTriggers("service", triggers))
}
