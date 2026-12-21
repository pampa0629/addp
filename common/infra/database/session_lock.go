package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"time"
)

// AcquireSessionLock executes the caller's lock query on its pinned session.
// Only an explicit false is a known miss. An unreadable reply can leave a
// live session owning a reentrant lock, so it must not go back to the pool.
func AcquireSessionLock(ctx context.Context, conn *sql.Conn, query, key string) (bool, error) {
	var acquired bool
	if err := conn.QueryRowContext(ctx, query, key).Scan(&acquired); err != nil {
		discardSession(conn)
		return false, err
	}
	return acquired, nil
}

// ReleaseSessionLock uses the same session even when the caller's context
// expired. Discard on uncertainty without retrying the unlock or the work.
func ReleaseSessionLock(conn *sql.Conn, query, key string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var released bool
	err := conn.QueryRowContext(ctx, query, key).Scan(&released)
	if err != nil || !released {
		discardSession(conn)
		if err == nil {
			return errors.New("session lock was not held")
		}
	}
	return err
}

func discardSession(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}
