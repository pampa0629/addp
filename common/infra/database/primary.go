package database

import (
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// PrimaryBatch restricts a locking read or write to known numeric primary
// keys. InnoDB can wait on unrelated records during a range or table scan
// before evaluating the remaining predicates, even at READ COMMITTED.
func PrimaryBatch(db *gorm.DB, model schema.Tabler, ids []uint) *gorm.DB {
	q := db.Model(model).Where("id IN ?", ids)
	if db.Dialector.Name() == "mysql" && !IsOceanBase(db) {
		q = q.Table(model.TableName())
		q = q.Table(q.Statement.Quote(model.TableName()) + " FORCE INDEX (PRIMARY)")
	}
	return q
}
