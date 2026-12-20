package schema_test

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/addp/common/schema"
	"github.com/mattn/go-sqlite3"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Run the pinned MySQL Migrator against an in-memory catalog. SQLite supplies
// rows only; this does not emulate OceanBase DDL, distributed locks or commits.
func TestMySQLCatalogDiscoveryOffline(t *testing.T) {
	pool, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	pool.SetMaxOpenConns(1)
	conn, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	err = conn.Raw(func(raw any) error {
		// The current-version path uses the lock protocol but no MySQL upsert.
		// Supply the SQL functions without simulating lock contention.
		for name, fn := range map[string]any{
			"DATABASE":     func() string { return "common" },
			"CONCAT":       func(parts ...string) string { return strings.Join(parts, "") },
			"SHA2":         func(key string, _ int) string { return key },
			"GET_LOCK":     func(string, int) int { return 1 },
			"RELEASE_LOCK": func(string) int { return 1 },
		} {
			if err := raw.(*sqlite3.SQLiteConn).RegisterFunc(name, fn, true); err != nil {
				return err
			}
		}
		return nil
	})
	conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true}), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`
	ATTACH DATABASE ':memory:' AS information_schema;
	CREATE TABLE ob_schema_probe(id INTEGER, label TEXT, revision INTEGER);
	CREATE TABLE startup_schema_revision(owner TEXT PRIMARY KEY, version INTEGER, pending_version INTEGER);
	INSERT INTO startup_schema_revision VALUES ('ob_schema_probe',2,0);
	CREATE TABLE information_schema.schemata(schema_name TEXT);
	INSERT INTO information_schema.schemata VALUES('common_other'),('common');
	CREATE TABLE information_schema.tables(table_schema TEXT,table_name TEXT,table_type TEXT);
	INSERT INTO information_schema.tables VALUES ('common','ob_schema_probe','BASE TABLE'),('common','startup_schema_revision','BASE TABLE');
	CREATE TABLE information_schema.columns(
		table_schema TEXT, table_name TEXT, ordinal_position INTEGER, column_name TEXT,
		data_type TEXT, column_type TEXT, column_default TEXT, is_nullable TEXT,
		character_maximum_length INTEGER, column_key TEXT, extra TEXT DEFAULT '', column_comment TEXT,
		numeric_precision INTEGER, numeric_scale INTEGER, datetime_precision INTEGER,
		collation_name TEXT, generation_expression TEXT);
	INSERT INTO information_schema.columns(table_schema,table_name,ordinal_position,column_name,
		data_type,column_type,column_default,is_nullable,character_maximum_length,column_key) VALUES
		('common','ob_schema_probe',3,'revision','int','int','7','NO',NULL,''),
		('common','ob_schema_probe',1,'id','bigint','bigint',NULL,'NO',NULL,'PRI'),
		('common','ob_schema_probe',2,'label','varchar','varchar(32)',NULL,'NO',32,'MUL'),
		('common_other','ob_schema_probe',1,'extra','int','int',NULL,'YES',NULL,'');
	CREATE TABLE information_schema.statistics(TABLE_SCHEMA TEXT,TABLE_NAME TEXT,INDEX_NAME TEXT,
		SEQ_IN_INDEX INTEGER,COLUMN_NAME TEXT,NON_UNIQUE INTEGER);
	INSERT INTO information_schema.statistics VALUES
		('common','ob_schema_probe','uq_probe_revision',2,'revision',0),
		('common','ob_schema_probe','PRIMARY',1,'id',0),
		('common','ob_schema_probe','uq_probe_revision',1,'label',0),
		('common_other','ob_schema_probe','PRIMARY',1,'other_id',0);`).Error; err != nil {
		t.Fatal(err)
	}
	check := func(db *gorm.DB) error {
		catalog, err := readCatalog(db, probe)
		if err != nil {
			return err
		}
		return verifyProbe(catalog)
	}
	if err := check(db); err != nil {
		t.Fatal(err)
	}
	if !db.Migrator().HasColumn(probe, "revision") || !db.Migrator().HasIndex(probe, revisionIndex) || db.Migrator().HasColumn(probe, "extra") {
		t.Fatal("Migrator failed to isolate the selected database")
	}
	for _, tc := range []struct{ name, change, want string }{
		{"missing table", "DELETE FROM information_schema.tables", "cannot see"},
		{"wrong type", "UPDATE information_schema.columns SET data_type='varchar' WHERE column_name='revision'", "upgrade columns"},
		{"wrong primary", "UPDATE information_schema.statistics SET COLUMN_NAME='label' WHERE INDEX_NAME='PRIMARY'", "unexpected primary key"},
		{"default lost", "UPDATE information_schema.columns SET column_default=NULL", "upgrade columns"},
		{"nullability", "UPDATE information_schema.columns SET is_nullable='YES' WHERE column_name='revision'", "upgrade columns"},
		{"width", "UPDATE information_schema.columns SET character_maximum_length=31 WHERE column_name='label'", "upgrade columns"},
		{"reversed key", "UPDATE information_schema.statistics SET seq_in_index=3-seq_in_index WHERE index_name='uq_probe_revision'", "unexpected uq_probe_revision"},
		{"nonunique", "UPDATE information_schema.statistics SET non_unique=1 WHERE index_name='uq_probe_revision'", "unexpected uq_probe_revision"},
		{"missing second key", "DELETE FROM information_schema.statistics WHERE seq_in_index=2", "unexpected uq_probe_revision"},
		{"sequence gap", "UPDATE information_schema.statistics SET seq_in_index=3 WHERE seq_in_index=2", "inconsistent index metadata"},
		{"read error", "DROP TABLE information_schema.statistics", "no such table"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := db.Begin()
			defer tx.Rollback()
			if err := tx.Exec(tc.change).Error; err != nil {
				t.Fatal(err)
			}
			if err := check(tx); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %s, got %v", tc.want, err)
			}
		})
	}
	if err := check(db); err != nil {
		t.Fatal(err)
	}
	t.Run("current revision still checks live structure", func(t *testing.T) {
		noDDL := func(*gorm.DB) error { t.Fatal("current revision ran DDL"); return nil }
		if err := schema.MigrateMySQLVerified(db, probe, 2, noDDL, check); err != nil {
			t.Fatal(err)
		}
		if err := schema.RequireMySQL(db, probe, 2); err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("DELETE FROM information_schema.statistics WHERE index_name='uq_probe_revision'").Error; err != nil {
			t.Fatal(err)
		}
		if err := schema.MigrateMySQLVerified(db, probe, 2, noDDL, check); err == nil || !strings.Contains(err.Error(), "index count") {
			t.Fatalf("undetected schema drift: %v", err)
		}
		if err := schema.RequireMySQL(db, probe, 2); err == nil || !strings.Contains(err.Error(), "unfinished MySQL migration to version 2") {
			t.Fatalf("missing pending barrier: %v", err)
		}
	})
}
