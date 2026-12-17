package database

import (
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// PrimaryBatch restricts a locking read or write to a known single-column primary
// key set. InnoDB can wait on unrelated records during a range or table scan
// before evaluating the remaining predicates, even at READ COMMITTED.
func PrimaryBatch[K ~uint | ~string](db *gorm.DB, model schema.Tabler, keys []K) *gorm.DB {
	q := db.Model(model).Where("? IN ?", clause.PrimaryColumn, keys)
	if db.Dialector.Name() == "mysql" && !IsOceanBase(db) {
		q = q.Table(model.TableName())
		q = q.Table(q.Statement.Quote(model.TableName()) + " FORCE INDEX (PRIMARY)")
	}
	return q
}

// BatchStatementTimeout scopes OceanBase's query budget to a single locking
// read or update. Never change a pooled session or the caller's deadline.
func BatchStatementTimeout(q *gorm.DB, budget time.Duration) *gorm.DB {
	if !IsOceanBase(q) {
		return q
	}
	hint := fmt.Sprintf("/*+ QUERY_TIMEOUT(%d) */", budget.Microseconds())
	for _, name := range []string{"SELECT", "UPDATE"} {
		c := q.Statement.Clauses[name]
		c.AfterNameExpression = clause.Expr{SQL: hint}
		q.Statement.Clauses[name] = c
	}
	return q
}
