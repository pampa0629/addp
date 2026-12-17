//go:build cgo

package catalogfeedtest

import (
	"strings"
	"testing"

	"github.com/addp/common/schema"
	my "github.com/dolthub/vitess/go/vt/sqlparser"
	pg "github.com/pganalyze/pg_query_go/v6"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestCatalogFeedSQLParses(t *testing.T) {
	for _, owner := range strings.Fields("meta model develop service standard workbench") {
		db, err := gorm.Open(postgres.New(postgres.Config{}), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pool.Close() })
		var sql []string
		if err := db.Callback().Raw().After("gorm:raw").Register("test:capture", func(tx *gorm.DB) { sql = append(sql, tx.Statement.SQL.String()) }); err != nil {
			t.Fatal(err)
		}
		if err := schema.PreparePostgresCatalogFeed(db, owner); err != nil || len(sql) == 0 {
			t.Fatalf("%s DDL: %v", owner, err)
		}
		for _, q := range sql {
			if _, err := pg.Parse(q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
			if strings.HasPrefix(q, "CREATE OR REPLACE FUNCTION") {
				if _, err := pg.ParsePlPgSqlToJSON(q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
		}
		// The Vitess grammar predates MySQL's CREATE TRIGGER IF NOT EXISTS.
		q := strings.Replace(schema.MySQLCatalogTriggers(owner, nil)[0], "TRIGGER IF NOT EXISTS", "TRIGGER", 1)
		if _, err := my.Parse(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}
