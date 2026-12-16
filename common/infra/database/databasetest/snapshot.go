package databasetest

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// SQLite does not implement the MySQL isolation options. Check what GORM
// actually passes to database/sql before forwarding to the test database.
type snapshotReader struct {
	*sql.DB
	t testing.TB
}

func (r snapshotReader) BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error) {
	if opts == nil || !opts.ReadOnly || opts.Isolation != sql.LevelRepeatableRead {
		r.t.Errorf("expected a read-only repeatable read transaction, got %+v", opts)
	}
	return r.DB.BeginTx(ctx, opts)
}

// SQLiteSnapshotPair opens independent sessions on one private WAL file.
// The caller provides a fixed schema name used by its models.
func SQLiteSnapshotPair(t testing.TB, schema string) (*gorm.DB, *gorm.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "snapshot.db")
	open := func(reader bool) *gorm.DB {
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pool.Close() })
		pool.SetMaxOpenConns(1)
		if err := db.Exec("ATTACH DATABASE ? AS ?", path, schema).Error; err != nil {
			t.Fatal(err)
		}
		var mode string
		if err := db.Raw("PRAGMA " + db.Statement.Quote(schema) + ".journal_mode=WAL").Row().Scan(&mode); err != nil || mode != "wal" {
			t.Fatalf("SQLite journal mode %q: %v", mode, err)
		}
		if reader {
			db.Statement.ConnPool = snapshotReader{pool, t}
		}
		return db
	}
	return open(true), open(false)
}
