package database

import (
	"context"
	"database/sql"

	"gorm.io/gorm"
)

// ReadSnapshot keeps related reads in a single repeatable-read view. An existing
// transaction owns its isolation level and must see its own uncommitted writes.
func ReadSnapshot(ctx context.Context, db *gorm.DB, read func(*gorm.DB) error) error {
	session := db.WithContext(ctx)
	if _, inTx := session.Statement.ConnPool.(gorm.TxCommitter); inTx {
		return read(session)
	}
	return session.Transaction(read, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
}
