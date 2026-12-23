package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/addp/common/datatype"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	mysqlprovider "github.com/addp/common/engine/plugins/mysql"
	"github.com/addp/common/engine/plugins/postgresql"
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
	p := &mysqlprovider.MySQLPlugin{}
	opts := plugin.TableWriteSessionOptions{Fields: []datatype.FieldInfo{{Name: "id", Type: datatype.FieldTypeBigInt, PrimaryKey: true}}}
	prepare := func() plugin.TableTargetPreparation {
		t.Helper()
		prep, err := p.PrepareTableTarget(t.Context(), plugin.ConnectionInfo(info), path, plugin.TableTargetPrepareOptions{Definition: plugin.TableWriteOptions{Fields: opts.Fields}})
		if err != nil {
			t.Fatal(err)
		}
		return prep
	}
	if kind == "mysql" {
		opts.TargetPreparation = prepare()
		if opts.TargetPreparation.Disposition != plugin.TableTargetCreated || opts.TargetPreparation.CreationWitness == "" {
			t.Fatal("missing new table witness")
		}
	} else {
		exec(create)
	}
	defer pool.Exec("DROP TABLE IF EXISTS iam_write_identity_probe")
	first := read()
	var native string
	query := `SELECT concat_ws('/',(pg_control_system()).system_identifier,d.oid,n.oid,c.oid)
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace JOIN pg_database d ON d.datname=current_database()
 WHERE n.nspname=? AND c.relname=?`
	if kind == "mysql" {
		query = `SELECT CONCAT(@@server_uuid,'/',table_id) FROM information_schema.innodb_tables WHERE BINARY name=BINARY CONCAT(?,'/',?)`
	}
	if err := pool.Raw(query, namespace, table).Row().Scan(&native); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(native)))
	if _, bound, err := v.VerifyCreatedTable(t.Context(), int64(tenant), path, "binding", digest); err != nil || bound != first {
		t.Fatal("original creation mismatch", err)
	}
	if kind == "mysql" {
		if reused := prepare(); reused.Disposition != plugin.TableTargetReused || reused.CreationWitness != "" {
			t.Fatal("adopted existing table")
		}
		for _, commit := range []bool{false, true} {
			session, err := p.OpenTableWriteSession(t.Context(), plugin.ConnectionInfo(info), path, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Abort(t.Context())
			evidence := session.(plugin.CreatedTableCommitEvidenceProvider)
			if err := session.WriteBatch(t.Context(), &plugin.BatchData{Rows: []map[string]any{{"id": int64(42)}}}); err != nil {
				t.Fatal(err)
			}
			if evidence.CreatedTableCommitted() || evidence.CommittedTableDigest() != "" {
				t.Fatal("premature proof")
			}
			if !commit {
				if err := session.Abort(t.Context()); err != nil || evidence.CreatedTableCommitted() || evidence.CommittedTableDigest() != "" {
					t.Fatal("aborted proof", err)
				}
				continue
			}
			if err := session.Close(t.Context()); err != nil || !evidence.CreatedTableCommitted() || evidence.CommittedTableDigest() != digest {
				t.Fatal("wrong commit proof", err)
			}
			var n int
			if err := pool.Raw("SELECT COUNT(*) FROM iam_write_identity_probe WHERE id=42").Row().Scan(&n); err != nil || n != 1 {
				t.Fatal("missing inserted row", err)
			}
		}
	}
	exec("INSERT INTO iam_write_identity_probe VALUES (1)")
	if read() != first {
		t.Fatal("data changed identity")
	}
	exec(drop)
	if _, _, err := v.VerifyTableWriteTarget(context.Background(), int64(tenant), path, "binding"); !errors.Is(err, engineaccess.ErrIndependentGrantSourceUnavailable) {
		t.Fatalf("missing table: %v", err)
	}
	exec(create)
	if _, bound, err := v.VerifyCreatedTable(t.Context(), int64(tenant), path, "binding", digest); !errors.Is(err, engineaccess.ErrAuthorizationBoundaryChanged) || bound != "" {
		t.Fatal("replaced table accepted original receipt", err)
	}
	if kind == "mysql" {
		if s, err := p.OpenTableWriteSession(t.Context(), plugin.ConnectionInfo(info), path, opts); err == nil {
			_ = s.Abort(t.Context())
			t.Fatal("opened replacement with stale preparation")
		}
	}
	if read() == first {
		t.Fatal("replacement table inherited original identity")
	}

	var provider interface {
		plugin.TableTargetPreparer
		plugin.TableWriteSessionProvider
		plugin.TableUpsertProvider
	} = p
	if kind == "postgresql" {
		provider = &postgresql.PostgreSQLPlugin{}
	}
	conn := plugin.ConnectionInfo(info)
	observe := func() string {
		_, _, native, err := v.ObserveTransferTable(t.Context(), int64(tenant), path, "binding")
		if err != nil {
			t.Fatal(err)
		}
		return native
	}
	var denied = errors.New("revoked before commit")
	allow := func(context.Context) error { return nil }
	w := &plugin.BoundedWrite{Target: path, Version: e.Version, OriginalDigest: digest, Mode: "replace", Recheck: allow}
	ctx := plugin.WithBoundedWrite(t.Context(), w)
	def := plugin.TableTargetPrepareOptions{Definition: plugin.TableWriteOptions{Fields: opts.Fields}, RecreateExisting: true}
	if _, err := provider.PrepareTableTarget(ctx, conn, path, def); err == nil {
		t.Fatal("stale drop accepted")
	}
	if observe() == "" {
		t.Fatal("replacement disappeared")
	}
	exec(drop)
	w.OriginalDigest = ""
	w.Mode = "append"
	def.RecreateExisting = false
	assertRows := func(want int) {
		t.Helper()
		var n int
		if err := pool.Raw("SELECT COUNT(*) FROM iam_write_identity_probe").Row().Scan(&n); err != nil || n != want {
			t.Fatalf("rows=%d want %d: %v", n, want, err)
		}
	}
	for _, mode := range []string{"create", "append", "replace"} {
		if mode != "create" {
			w.OriginalDigest = observe()
			w.CreatedDigest = ""
			w.Mode = mode
		}
		def.RecreateExisting = mode == "replace"
		prep, err := provider.PrepareTableTarget(ctx, conn, path, def)
		if err != nil {
			t.Fatal(mode, err)
		}
		if !w.MatchDigest(path, observe()) || (mode == "replace" && w.CreatedDigest == w.OriginalDigest) {
			t.Fatal("identity mismatch", mode)
		}
		base := 0
		if mode == "append" {
			base = 1
		}
		for _, revoke := range []bool{true, false} {
			writer, err := provider.OpenTableWriteSession(ctx, conn, path, plugin.TableWriteSessionOptions{Fields: opts.Fields, TargetPreparation: prep, Replace: def.RecreateExisting})
			if err != nil {
				t.Fatal(mode, err)
			}
			if err := writer.WriteBatch(ctx, &plugin.BatchData{Rows: []map[string]any{{"id": int64(base + 1)}}}); err != nil {
				writer.Abort(ctx)
				t.Fatal(err)
			}
			if revoke {
				w.Recheck = func(context.Context) error { return denied }
			}
			err = writer.Close(ctx)
			w.Recheck = allow
			if revoke {
				if !errors.Is(err, denied) {
					t.Fatal("missing denial", mode, err)
				}
				assertRows(base)
			} else {
				if err != nil {
					t.Fatal(mode, err)
				}
				assertRows(base + 1)
			}
		}
	}
	for _, missing := range []bool{false, true} {
		if missing {
			exec(drop)
		}
		w.Mode = "upsert"
		w.OriginalDigest = observe()
		w.CreatedDigest = ""
		up := plugin.TableUpsertOptions{Fields: opts.Fields, Keys: []string{"id"}}
		if err := provider.PrepareTableUpsert(ctx, conn, path, up); err != nil {
			t.Fatal(err)
		}
		w.Recheck = func(context.Context) error { return denied }
		batch := &plugin.BatchData{Fields: opts.Fields, Rows: []map[string]any{{"id": int64(22)}}}
		if err := provider.UpsertBatch(ctx, conn, path, batch, up); !errors.Is(err, denied) {
			t.Fatal("upsert denial", err)
		}
		base := 1
		if missing {
			base = 0
		}
		assertRows(base)
		w.Recheck = allow
		if err := provider.UpsertBatch(ctx, conn, path, batch, up); err != nil {
			t.Fatal(err)
		}
		assertRows(base + 1)
	}
}
