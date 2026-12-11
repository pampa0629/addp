package repository

import (
	_ "embed"
	"strings"

	"github.com/addp/common/infra/database"
	"gorm.io/gorm"
)

//go:embed security.mysql.sql
var securityMySQLSchema string

func migrateMySQL(db *gorm.DB) error {
	ddl, err := database.RenderMySQLDDL(db, securityMySQLSchema)
	if err != nil {
		return err
	}
	for _, statement := range strings.Split(strings.TrimSpace(ddl), ";") {
		if statement = strings.TrimSpace(statement); statement != "" {
			if err := db.Exec(statement).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
