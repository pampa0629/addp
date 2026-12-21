package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/addp/common/infra/database"
	"gorm.io/gorm"
)

// WithSessionLock runs fn on the physical session that owns key. A busy lock
// returns immediately without running fn. The connection is scoped to fn.
func WithSessionLock(ctx context.Context, db *gorm.DB, key string, fn func(*sql.Conn) error) error {
	pool, err := db.DB()
	if err != nil {
		return err
	}
	conn, err := pool.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	acquire, release := "SELECT pg_try_advisory_lock(hashtextextended($1, 0))", "SELECT pg_advisory_unlock(hashtextextended($1, 0))"
	if db.Dialector.Name() == "mysql" {
		// MySQL named locks are server-wide and names are limited to 64 bytes.
		const lockName = "SHA2(CONCAT(DATABASE(), '/', ?), 256)"
		acquire, release = "SELECT GET_LOCK("+lockName+", 0)", "SELECT RELEASE_LOCK("+lockName+")"
	}
	locked, err := database.AcquireSessionLock(ctx, conn, acquire, key)
	if err != nil || !locked {
		return err
	}
	// The callback owns its result. A lost unlock reply retires the session,
	// but is not a request to repeat already published work.
	defer database.ReleaseSessionLock(conn, release, key, 2*time.Second)
	return fn(conn)
}
