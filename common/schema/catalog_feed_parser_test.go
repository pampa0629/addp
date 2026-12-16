//go:build cgo

package schema

import (
	"strings"
	"testing"

	my "github.com/dolthub/vitess/go/vt/sqlparser"
	pg "github.com/pganalyze/pg_query_go/v6"
)

func TestCatalogFeedSQLParses(t *testing.T) {
	for _, owner := range strings.Fields("meta model develop service standard workbench") {
		table, err := catalogLog(owner)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range postgresFeedDDL(owner, table) {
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
		q := strings.Replace(MySQLCatalogTriggers(owner, nil)[0], "TRIGGER IF NOT EXISTS", "TRIGGER", 1)
		if _, err := my.Parse(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}
