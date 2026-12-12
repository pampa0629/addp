// Package databasetest provides offline fixtures for platform database queries.
package databasetest

import (
	"fmt"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type oceanBaseQueue struct{ *sqlite.Dialector }

func (oceanBaseQueue) IsOceanBase() bool { return true }

type QueueLocks struct{ Busy []any }

// SimulateOceanBaseLocks keeps busy keys visible to the page scan and hides
// them only on SKIP LOCKED reads. SQLite itself has no row locks.
func SimulateOceanBaseLocks(t testing.TB, db *gorm.DB, busy ...any) *QueueLocks {
	t.Helper()
	locks := &QueueLocks{Busy: busy}
	db.Dialector = oceanBaseQueue{db.Dialector.(*sqlite.Dialector)}
	if err := db.Callback().Query().Before("gorm:query").Register("test:busy_queue_rows", func(q *gorm.DB) {
		lock, _ := q.Statement.Clauses["FOR"].Expression.(clause.Locking)
		if lock.Options != "SKIP LOCKED" {
			return
		}
		if _, limited := q.Statement.Clauses["LIMIT"]; limited {
			q.AddError(fmt.Errorf("OceanBase limits rows before skipping locked keys"))
			return
		}
		if len(locks.Busy) > 0 {
			q.Statement.AddClause(clause.Where{Exprs: []clause.Expression{clause.Not(clause.IN{
				Column: q.Statement.Schema.PrioritizedPrimaryField.DBName, Values: locks.Busy,
			})}})
		}
	}); err != nil {
		t.Fatal(err)
	}
	return locks
}
