package engineaccess

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestClickHouseTableIdentityUsesExactCatalogParameters(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("stop before native execution")
	if err := db.Callback().Row().Before("gorm:row").Register("assert_clickhouse_table_identity", func(tx *gorm.DB) {
		query := tx.Statement.SQL.String()
		for _, fragment := range []string{"system.tables", "database=?", "name=?", "engine NOT IN"} {
			if !strings.Contains(query, fragment) {
				t.Errorf("catalog query missing %q: %s", fragment, query)
			}
		}
		if strings.Contains(query, "business") || strings.Contains(query, "sales_data") {
			t.Error("catalog identifiers must remain bound parameters")
		}
		if !reflect.DeepEqual(tx.Statement.Vars, []interface{}{"business", "sales_data"}) {
			t.Errorf("catalog parameters=%#v", tx.Statement.Vars)
		}
		tx.AddError(sentinel)
	}); err != nil {
		t.Fatal(err)
	}
	identity, err := clickHouseTableIdentity(t.Context(), db, "business", "sales_data")
	if identity != "" || !errors.Is(err, sentinel) {
		t.Fatalf("identity=%q err=%v, want query to stop before execution", identity, err)
	}
}
