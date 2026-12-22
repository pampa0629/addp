package plugin

import (
	"context"
	"database/sql"
	"errors"
)

// SQLWriteProvider resolves one bound DML statement. The same provider locks
// the target on the transaction which will execute the statement.
type SQLWriteProvider interface {
	SQLWriteTarget(statement, database string, engineID uint) (EngineCatalogPath, string, error)
	LockSQLWrite(context.Context, *sql.Tx, EngineCatalogPath) error
}

var ErrSQLWriteScope = errors.New("SQL write requires one verifiable existing table and one DML action")
