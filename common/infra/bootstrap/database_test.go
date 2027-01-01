package bootstrap

import (
	"database/sql"
	"os"
	"testing"

	"github.com/addp/common/infra/database"
	"github.com/lib/pq"
	driver "gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestBackgroundConnectionsReuseBurstsWithoutLimitingActiveWork(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	if err := ReuseBackgroundConnections(db); err != nil {
		t.Fatal(err)
	}
	if pool.Stats().MaxOpenConnections != 0 {
		t.Fatal("active connection limit changed")
	}
	var conns [5]*sql.Conn
	for i := range conns {
		conns[i], err = pool.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, conn := range conns {
		if err := conn.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if stats := pool.Stats(); stats.Idle != 4 || stats.MaxIdleClosed != 1 {
		t.Fatalf("unexpected pool reuse: %+v", stats)
	}
}

func TestDatabaseSelection(t *testing.T) {
	for _, name := range []string{"", "postgres", "mysql"} {
		t.Run("provider_"+name, func(t *testing.T) {
			t.Setenv("ADDP_INFRA_DATABASE_PROVIDER", name)
			db, err := OpenDatabase(database.Config{Host: "localhost", Port: "5432"}, &gorm.Config{DisableAutomaticPing: true})
			dsn, nativeErr := PostgreSQLDSN(database.Config{Host: "localhost", Port: "5432"})
			if name == "mysql" {
				if nativeErr == nil || dsn != "" {
					t.Fatal("unimplemented provider accepted for native migration")
				}
				if err == nil || db != nil {
					t.Fatal("unimplemented provider accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if nativeErr != nil {
				t.Fatal(nativeErr)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			if db.Dialector.Name() != "postgres" {
				t.Fatal("incorrect driver selected")
			}
		})
	}
}

func TestOpenPostgreSQLDSN(t *testing.T) {
	const keyword = "host=db.invalid port=6543 user=operator dbname=platform sslmode=require search_path=manager"
	const uri = "postgresql://operator@db.invalid:6543/platform?sslmode=require&search_path=manager"
	for _, tc := range []struct {
		name, provider, dsn string
		wantErr             bool
	}{
		{"keyword", "postgres", keyword, false},
		{"url", "", uri, false},
		{"blank", "postgres", "  ", true},
		{"mysql", "mysql", keyword, true},
		{"oceanbase", "oceanbase", uri, true},
		{"unknown", "other", keyword, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ADDP_INFRA_DATABASE_PROVIDER", tc.provider)
			db, err := OpenPostgreSQLDSN(tc.dsn, &gorm.Config{DisableAutomaticPing: true})
			if tc.wantErr {
				if db != nil || err == nil {
					t.Fatal("expected refusal before opening a database")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			d, ok := db.Dialector.(*driver.Dialector)
			if !ok || d.DSN != tc.dsn {
				t.Fatal("explicit PostgreSQL connection settings changed")
			}
		})
	}
}

func TestBoundConnectionAgainstPostgres(t *testing.T) {
	name := os.Getenv("ADDP_TEST_POSTGRES_DATABASE")
	if name == "" {
		t.Skip("run make test-common-postgres")
	}
	t.Setenv("TZ", "Asia/Shanghai")
	cfg := database.Config{Host: os.Getenv("ADDP_TEST_POSTGRES_HOST"), Port: os.Getenv("ADDP_TEST_POSTGRES_PORT"),
		User: os.Getenv("ADDP_TEST_POSTGRES_USER"), Password: os.Getenv("ADDP_TEST_POSTGRES_PASSWORD"),
		DBName: name, Schema: "meta", SSLMode: os.Getenv("ADDP_TEST_POSTGRES_SSLMODE")}
	db, err := OpenDatabase(cfg, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var dbName, path, zone string
	if err := db.Raw("SELECT current_database(), current_setting('search_path'), current_setting('TimeZone')").Row().Scan(&dbName, &path, &zone); err != nil {
		t.Fatal(err)
	}
	if dbName != name || path != cfg.Schema || zone != "Asia/Shanghai" {
		t.Fatalf("connection bound to %q, %q, %q", dbName, path, zone)
	}

	// System's existing migration runner consumes Common's DSN through lib/pq.
	// Develop's composite search path must be installed on every connection.
	cfg.Schema = "develop,public"
	dsn, err := PostgreSQLDSN(cfg)
	if err != nil {
		t.Fatal(err)
	}
	connector, err := pq.NewConnector(dsn)
	if err != nil {
		t.Fatal(err)
	}
	native := sql.OpenDB(connector)
	defer native.Close()
	for range 2 {
		conn, err := native.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		err = conn.QueryRowContext(t.Context(), "SELECT current_database(), current_setting('search_path'), current_setting('TimeZone')").Scan(&dbName, &path, &zone)
		if err != nil || dbName != name || path != cfg.Schema || zone != "Asia/Shanghai" {
			t.Fatalf("native connection bound to %q, %q, %q, error=%v", dbName, path, zone, err)
		}
	}
}

func TestRuntimeDatabaseRequiresProcessCredentials(t *testing.T) {
	t.Setenv("ADDP_INFRA_DATABASE_PROVIDER", "mysql")
	t.Setenv("ADDP_MYSQL_HOST", "127.0.0.1")
	t.Setenv("ADDP_MYSQL_PORT", "1")
	t.Setenv("ADDP_MYSQL_INSTALL_USER", "installer")
	t.Setenv("ADDP_MYSQL_INSTALL_PASSWORD", "fixture")
	t.Setenv("ADDP_MYSQL_META_WORKER_USER", "worker")
	t.Setenv("ADDP_MYSQL_META_WORKER_PASSWORD", "fixture")
	t.Setenv("ADDP_MYSQL_SYSTEM_USER", "")
	t.Setenv("ADDP_MYSQL_SYSTEM_PASSWORD", "")
	pg := database.Config{Host: "localhost", Port: "5432", User: "pg", Password: "fixture"}
	db, err := OpenRuntimeDatabase(pg, "system", "ADDP_MYSQL_SYSTEM", &gorm.Config{})
	if db != nil || err == nil || err.Error() != "MySQL system startup requires explicit host, port and ADDP_MYSQL_SYSTEM credentials" {
		t.Fatalf("missing System credentials: %v", err)
	}
}
