package migration

import (
	"errors"

	"github.com/addp/common/schema"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

func isRetiredAdministratorModeTrigger(file string) bool {
	switch file {
	case "042_refresh_token_families_before_insert.sql", "070_context_selection_options_before_insert.sql", "113_iam_bootstrap_state_before_update.sql":
		return true
	}
	return false
}

func installMySQLAdministratorMode(db *gorm.DB, triggers, retired []string) error {
	if !db.Migrator().HasColumn("iam_bootstrap_state", "administrator_mode") {
		if err := db.Exec(`ALTER TABLE iam_bootstrap_state
			ADD COLUMN administrator_mode VARCHAR(8) NOT NULL DEFAULT 'standard'
			CHECK (administrator_mode IN ('standard', 'simple'))`).Error; err != nil {
			return err
		}
	}
	names := []string{
		"trg_refresh_token_families_before_insert",
		"trg_context_selection_options_before_insert",
		"trg_iam_bootstrap_state_before_update",
	}
	// In an upgraded database, the old guards are first for their respective
	// events. Keep them in the installed set until replacements are verified.
	withRetired := make([]string, 0, len(retired)+len(triggers))
	var drop []string
	for i, name := range names {
		var exists bool
		if err := db.Raw(`SELECT EXISTS (SELECT 1 FROM information_schema.triggers
			WHERE trigger_schema=DATABASE() AND trigger_name=?)`, name).Row().Scan(&exists); err != nil {
			return err
		}
		if exists {
			withRetired = append(withRetired, retired[i])
			drop = append(drop, "DROP TRIGGER "+name)
		}
	}
	if err := checkSystemMySQLTriggers(db, append(withRetired, triggers...)); err != nil {
		return err
	}
	for i, statement := range drop {
		if err := db.Exec(statement).Error; err != nil {
			var denied *mysqlDriver.MySQLError
			if errors.As(err, &denied) && denied.Number == 1419 {
				return &schema.PendingMySQLTriggers{Statements: drop[i:]}
			}
			return err
		}
	}
	return checkSystemMySQLTriggers(db, triggers)
}
