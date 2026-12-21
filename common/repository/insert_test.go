package repository

import (
	"errors"
	"testing"

	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	"github.com/go-sql-driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type insertProbe struct {
	ID   uint
	Name string
}

func (insertProbe) TableName() string { return "probes" }

func TestInsertIfAbsent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.Exec("CREATE TABLE probes (id INTEGER PRIMARY KEY, name TEXT UNIQUE)").Error; err != nil {
		t.Fatal(err)
	}
	insert := func(tx *gorm.DB) (bool, error) {
		return InsertIfAbsent(tx, &insertProbe{Name: "one"}, "uq_name", "name")
	}
	if _, err := insert(db); !errors.Is(err, gorm.ErrInvalidTransaction) {
		t.Fatal(err)
	}
	abort := errors.New("intentional rollback")
	if err := db.Transaction(func(tx *gorm.DB) error {
		for _, want := range []bool{true, false} {
			if got, err := insert(tx); err != nil || got != want {
				t.Fatalf("insert=%t, want %t: %v", got, want, err)
			}
		}
		return abort
	}); !errors.Is(err, abort) {
		t.Fatal(err)
	}
	db.Dialector, err = platformmysql.Dialector(database.Config{DBName: "common"})
	if err != nil {
		t.Fatal(err)
	}
	var injected error
	if err := db.Callback().Create().Before("gorm:create").Register("probe:driver", func(q *gorm.DB) {
		if _, ok := q.Statement.Clauses["ON CONFLICT"]; ok {
			t.Fatal("cannot distinguish matched and inserted rows")
		}
		if !q.TranslateError {
			t.Fatal("insert bypassed platform error translation")
		}
		if injected != nil {
			q.AddError(injected)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if ok, err := insert(tx); err != nil || !ok {
			t.Fatalf("insert after rollback: %v, %v", ok, err)
		}
		injected = &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'one' for key 'probes.uq_name'"}
		if ok, err := insert(tx); err != nil || ok {
			t.Fatalf("matched insert: %v, %v", ok, err)
		}
		for _, e := range []error{errors.Join(injected, errors.New("connection lost")), &mysql.MySQLError{Number: 1062, Message: "Duplicate entry '1' for key 'PRIMARY'"}, &mysql.MySQLError{Number: 1213}, gorm.ErrDuplicatedKey, errors.New("connection lost")} {
			injected = e
			if ok, err := insert(tx); ok || !errors.Is(err, e) {
				t.Fatalf("wrong error propagated: %v, %v", ok, err)
			}
		}
		if !tx.TranslateError {
			t.Fatal("translation disabled outside insert")
		}
		var n int64
		if err := tx.Model(&insertProbe{}).Count(&n).Error; err != nil || n != 1 {
			t.Fatalf("count=%d: %v", n, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
