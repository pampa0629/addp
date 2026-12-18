//go:build cgo

package schema

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/addp/common/execution"
	"github.com/mattn/go-sqlite3"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type ddlDialect struct {
	gorm.Dialector
	oceanBase bool
}

func (ddlDialect) Name() string        { return "mysql" }
func (d ddlDialect) IsOceanBase() bool { return d.oceanBase }

// Keep the rendered FK, UNIQUE, generated column and CHECK expressions.
// SQLite serializes writers at database scope, not at OceanBase row scope.
func TestExecutionReferencesOffline(t *testing.T) {
	for _, product := range []string{"mysql", "oceanbase"} {
		t.Run(product, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "references.db") + "?_foreign_keys=on&_busy_timeout=5000&_journal_mode=WAL"
			db, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: logger.Discard})
			if err != nil {
				t.Fatal(err)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { pool.Close() })

			var definitions []string
			capture := db.Session(&gorm.Session{DryRun: true})
			capture.Dialector = ddlDialect{db.Dialector, product == "oceanbase"}
			err = capture.Callback().Raw().Before("gorm:raw").Register("capture:execution_constraints", func(stmt *gorm.DB) {
				definitions = append(definitions, stmt.Statement.SQL.String())
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := execution.EnsureStore(capture); err != nil || len(definitions) != 2 {
				t.Fatalf("captured %d definitions: %v", len(definitions), err)
			}
			indexes := regexp.MustCompile("(?m)^ +KEY [^\\n]+\\n")
			unique := regexp.MustCompile("UNIQUE KEY [a-z_]+ ")
			for _, ddl := range definitions {
				ddl, _, found := strings.Cut(ddl, ") ENGINE=")
				if !found {
					t.Fatal("unexpected execution DDL without engine clause")
				}
				ddl = strings.ReplaceAll(ddl, "common.", "")
				ddl = strings.ReplaceAll(ddl, "BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY", "INTEGER PRIMARY KEY AUTOINCREMENT")
				ddl = unique.ReplaceAllString(ddl, "UNIQUE ")
				ddl = strings.TrimSuffix(strings.TrimSpace(indexes.ReplaceAllString(ddl, "")), ",") + ")"
				if _, err := pool.ExecContext(t.Context(), ddl); err != nil {
					t.Fatalf("execution DDL: %v\n%s", err, ddl)
				}
			}
			runExecutionReferences(t, db, db, func(err error) int {
				var e sqlite3.Error
				if errors.As(err, &e) {
					switch e.ExtendedCode {
					case sqlite3.ErrConstraintForeignKey:
						return 1452
					case sqlite3.ErrConstraintUnique:
						return 1062
					case sqlite3.ErrConstraintCheck:
						return 3819
					}
				}
				return 0
			})
		})
	}
}
