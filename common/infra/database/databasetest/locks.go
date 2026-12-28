package databasetest

import (
	"errors"
	"testing"

	"github.com/addp/common/infra/database"
	mysql "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

// SetLockWait is only for a pinned, disposable test connection. Give the
// deadlock detector time to run before the ordinary statement wait expires.
func SetLockWait(conn *gorm.DB, cycle bool) error {
	short, long := "SET lock_timeout = '1s'", "SET lock_timeout = '15s'"
	if database.IsOceanBase(conn) {
		const prefix = "SET SESSION ob_trx_timeout=60000000, ob_query_timeout=30000000, ob_trx_lock_timeout="
		short, long = prefix+"1000000", prefix+"15000000"
	} else if conn.Dialector.Name() == "mysql" {
		short, long = "SET SESSION innodb_lock_wait_timeout=1", "SET SESSION innodb_lock_wait_timeout=15"
	}
	if cycle {
		return conn.Exec(long).Error
	}
	return conn.Exec(short).Error
}

func lockError(err error, number uint16, state string) bool {
	var my *mysql.MySQLError
	if errors.As(err, &my) {
		return my.Number == number
	}
	var pg interface{ SQLState() string }
	return errors.As(err, &pg) && pg.SQLState() == state
}

func LockTimeout(err error) bool { return lockError(err, 1205, "55P03") }
func Deadlock(err error) bool    { return lockError(err, 1213, "40P01") }

// OceanBase reports a bounded transaction/query timeout as 4012 when a
// deliberate reverse-order lock cycle is aborted. Treat it as the same
// expected wait outcome as MySQL 1205 and PostgreSQL 55P03.

// LogLockWait records the actual OceanBase session budgets for an ordinary
// write, independently of the preceding injected conflicts.
func LogLockWait(t testing.TB, conn *gorm.DB) error {
	if !database.IsOceanBase(conn) {
		return nil
	}
	var lock, query, transaction int64
	if err := conn.Raw("SELECT @@session.ob_trx_lock_timeout, @@session.ob_query_timeout, @@session.ob_trx_timeout").Row().Scan(&lock, &query, &transaction); err != nil {
		return err
	}
	t.Logf("ordinary session lock=%d query=%d transaction=%d (us)", lock, query, transaction)
	return nil
}
