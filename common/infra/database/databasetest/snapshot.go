package databasetest

import (
	"path/filepath"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// SQLiteSnapshotPair opens independent sessions on one private WAL file.
// The caller provides a fixed schema name used by its models.
func SQLiteSnapshotPair(t testing.TB, schema string) (*gorm.DB, *gorm.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "snapshot.db")
	open := func() *gorm.DB {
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
		return db
	}
	return open(), open()
}
