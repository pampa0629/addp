// Package databasetest provides offline fixtures for platform database queries.
package databasetest

import (
	"testing"

	"github.com/go-sql-driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type mysqlName struct{ *sqlite.Dialector }

func (mysqlName) Name() string { return "mysql" }

// ConcurrentInsert models a peer committing an existing fixture between the
// initial miss and INSERT. It simulates the driver result, not lock scheduling.
func ConcurrentInsert(t testing.TB, db *gorm.DB, table, key string) {
	t.Helper()
	db.Dialector = mysqlName{db.Dialector.(*sqlite.Dialector)}
	InsertRace(t, db, table, key)
}

// InsertRace preserves the original dialect for owner-specific selection SQL.
func InsertRace(t testing.TB, db *gorm.DB, table, key string) {
	t.Helper()
	missed, collided := false, false
	t.Cleanup(func() {
		if !missed || !collided {
			t.Errorf("expected an initial miss and duplicate insert on %s", table)
		}
	})
	if err := db.Callback().Query().Before("gorm:query").Register("test:miss_once", func(q *gorm.DB) {
		if !missed && q.Statement.Table == table {
			missed = true
			q.Where("1=0")
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Create().Before("gorm:create").Register("test:concurrent_insert", func(q *gorm.DB) {
		if q.Statement.Table != table || collided {
			return
		}
		collided = true
		if _, ok := q.Statement.Clauses["ON CONFLICT"]; !ok {
			q.AddError(&mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'value' for key '" + key + "'\n[10.0.0.1:2882] [timestamp] [query]"})
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Create().After("gorm:create").Register("test:found_rows", func(q *gorm.DB) {
		if q.Statement.Table == table && q.Error == nil && q.RowsAffected == 0 {
			q.RowsAffected = 1
		}
	}); err != nil {
		t.Fatal(err)
	}
}
