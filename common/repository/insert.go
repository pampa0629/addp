package repository

import (
	"strings"

	platformmysql "github.com/addp/common/infra/database/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// InsertIfAbsent distinguishes the creator from a concurrent winner. Callers
// must lock and read the winner by its logical identity in the same transaction.
// MySQL with CLIENT_FOUND_ROWS can report one row even for a no-op upsert.
func InsertIfAbsent(tx *gorm.DB, row schema.Tabler, mysqlKey string, columns ...string) (bool, error) {
	if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return false, gorm.ErrInvalidTransaction
	}
	if tx.Dialector.Name() == "mysql" {
		err := tx.Create(row).Error
		table := row.TableName()
		if platformmysql.IsDuplicateKey(err, table[strings.LastIndexByte(table, '.')+1:], mysqlKey) {
			return false, nil
		}
		return err == nil, err
	}
	conflict := clause.OnConflict{DoNothing: true}
	for _, column := range columns {
		conflict.Columns = append(conflict.Columns, clause.Column{Name: column})
	}
	result := tx.Clauses(conflict).Create(row)
	return result.RowsAffected == 1 && result.Error == nil, result.Error
}
