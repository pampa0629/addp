package service

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	_ "github.com/addp/common/engine/plugins/postgresql"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/testsupport"
	"github.com/jackc/pgx/v5"
)

func TestTableWriteNativeIdentityAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("ADDP_SYSTEM_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable System PostgreSQL gate")
	}
	testsupport.RequireDisposablePostgresDSN(t, dsn)
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid disposable database configuration")
	}
	exerciseWriteIdentity(t, "postgresql", "schema", "public", models.ConnectionInfo{"host": cfg.Host, "port": int(cfg.Port), "user": cfg.User, "password": cfg.Password, "database": cfg.Database, "sslmode": "disable"})
}

func TestTableWriteNativeIdentityAgainstMySQL(t *testing.T) {
	if os.Getenv("ADDP_TEST_MYSQL_CDC_REGISTRATION") != "1" {
		t.Skip("requires disposable System MySQL gate")
	}
	exerciseWriteIdentity(t, "mysql", "database", "cdc_business", models.ConnectionInfo{
		"host": os.Getenv("ADDP_TEST_MYSQL_HOST"), "port": os.Getenv("ADDP_TEST_MYSQL_PORT"),
		"user": os.Getenv("ADDP_TEST_MYSQL_USER"), "password": os.Getenv("ADDP_TEST_MYSQL_PASSWORD"), "database": "cdc_business"})
}

func exerciseWriteIdentity(t *testing.T, kind, term, namespace string, info models.ConnectionInfo) {
	tenant := uint(7)
	e := &models.Engine{ID: 73001, TenantID: &tenant, LifecycleState: models.EngineLifecycleActive, EngineType: kind, Version: 3, ConnectionVersion: 1, ConnectionInfo: info}
	pool, err := dbbridge.GetOrCreatePool(e, dbbridge.DefaultPoolConfig())
	if err != nil {
		t.Fatal("disposable pool unavailable")
	}
	defer dbbridge.ClosePool(e.ID)
	v := &IndependentGrantTargetVerifier{engines: independentEngineLookup{engine: e}}
	const table = "iam_write_identity_probe"
	path := plugin.TabularItemPath(e.ID, term, namespace, table)
	const create = "CREATE TABLE iam_write_identity_probe (id BIGINT PRIMARY KEY)"
	const drop = "DROP TABLE iam_write_identity_probe"
	exec := func(stmt string) {
		t.Helper()
		if err := pool.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		t.Helper()
		version, hash, err := v.VerifyTableWriteTarget(context.Background(), int64(tenant), path, "binding")
		if err != nil || version != e.Version || len(hash) != 64 {
			t.Fatalf("missing original object identity: %v", err)
		}
		return hash
	}
	exec(create)
	defer pool.Exec("DROP TABLE IF EXISTS iam_write_identity_probe")
	first := read()
	exec("INSERT INTO iam_write_identity_probe VALUES (1)")
	if read() != first {
		t.Fatal("data changed identity")
	}
	exec(drop)
	if _, _, err := v.VerifyTableWriteTarget(context.Background(), int64(tenant), path, "binding"); !errors.Is(err, engineaccess.ErrIndependentGrantSourceUnavailable) {
		t.Fatalf("missing table: %v", err)
	}
	exec(create)
	if read() == first {
		t.Fatal("replacement table inherited original identity")
	}
}
