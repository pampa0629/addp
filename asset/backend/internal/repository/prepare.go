package repository

import (
	_ "embed"
	"slices"
	"strings"

	"github.com/addp/common/cleanup"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/schema"
	"gorm.io/gorm"
)

const SchemaVersion = 3

//go:embed tables.mysql.sql
var mysqlTables string

func PrepareDatabase(db *gorm.DB, seed func(*gorm.DB) error) error {
	if err := schema.Require(db, "common", schema.CommonVersion); err != nil {
		return err
	}
	if db.Dialector.Name() == "mysql" {
		return schema.MigrateMySQLWithData(db, "asset", SchemaVersion, prepareMySQL, func(tx *gorm.DB, _ int64) error { return seed(tx) })
	}
	return schema.Migrate(db, "asset", SchemaVersion, func(tx *gorm.DB) error {
		// Revision 2 already has the offering tables. Do not replay the legacy
		// catalog cleanup on published service assets without catalog components.
		var current int64
		if err := tx.Raw("SELECT version FROM asset.startup_schema_revision WHERE singleton").Scan(&current).Error; err != nil {
			return err
		}
		if current == 2 {
			return replacePostgresAuthorizationTarget(tx)
		}
		if err := Migrate(tx); err != nil {
			return err
		}
		return seed(tx)
	})
}

func prepareMySQL(db *gorm.DB) error {
	if err := cleanup.PrepareMySQLResultTable(db, "asset"); err != nil {
		return err
	}
	ddl, err := database.RenderMySQLDDL(db, mysqlTables)
	if err != nil {
		return err
	}
	for _, statement := range strings.Split(strings.TrimSuffix(strings.TrimSpace(ddl), ";"), ";") {
		if err := db.Exec(statement).Error; err != nil {
			return err
		}
	}
	if err := prepareMySQLAuthorizationTarget(db); err != nil {
		return err
	}
	return schema.CheckMySQLTriggers(db, []string{cleanup.MySQLResultUpdateGuard})
}

func prepareMySQLAuthorizationTarget(db *gorm.DB) error {
	const previous = "ck_asset_authorization_target"
	const current = "ck_asset_authorization_target_v3"
	var names []string
	if err := db.Raw(`SELECT constraint_name FROM information_schema.table_constraints
		WHERE constraint_schema = DATABASE() AND table_name = 'authorizations'
		AND constraint_type = 'CHECK' AND constraint_name IN (?, ?)`, previous, current).Scan(&names).Error; err != nil {
		return err
	}
	add := "ADD CONSTRAINT " + current + " " + authorizationTargetCheck("REGEXP")
	if slices.Contains(names, previous) {
		return schema.ReplaceMySQLCheck(db, "authorizations", previous, add, slices.Contains(names, current))
	}
	if !slices.Contains(names, current) {
		return db.Exec("ALTER TABLE authorizations " + add).Error
	}
	return nil
}
