package database

import (
	"strings"
	"text/template"

	"gorm.io/gorm"
)

// RenderMySQLDDL renders embedded table definitions that explicitly mark
// differences in MySQL and OceanBase DDL. Module owners
// retain control of the column types, constraints and default values.
func RenderMySQLDDL(db *gorm.DB, ddl string) (string, error) {
	if !strings.Contains(ddl, ".NativeMySQL") {
		return ddl, nil
	}
	definition, err := template.New("table").Parse(ddl)
	if err != nil {
		return "", err
	}
	var sql strings.Builder
	if err := definition.Execute(&sql, struct{ NativeMySQL bool }{!IsOceanBase(db)}); err != nil {
		return "", err
	}
	return sql.String(), nil
}

// IsOceanBase reports the database product through the platform dialector.
func IsOceanBase(db *gorm.DB) bool {
	dialect, ok := db.Dialector.(interface{ IsOceanBase() bool })
	return ok && dialect.IsOceanBase()
}
