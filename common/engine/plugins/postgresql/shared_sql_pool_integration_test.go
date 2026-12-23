package postgresql

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"gorm.io/gorm"
)

func TestIntegrationPostgresSharedSQLPool(t *testing.T) {
	db, provider, info := openPostgresPrepareIntegration(t, true)
	t.Cleanup(func() { _ = db.Close() })
	t.Run("bounded target preparation respects the shared pool and engine version", func(t *testing.T) {
		const id = 8414
		t.Cleanup(func() { _ = plugin.ClosePool(id) })
		settings := maps.Clone(info)
		settings["pool_max_open_conns"] = 1
		settings["pool_max_idle_conns"] = 1
		pool, err := plugin.GetOrCreatePoolFromFactory(&plugin.Engine{ID: id, Version: 2, EngineType: provider.Type(), ConnectionInfo: settings}, nil)
		if err != nil {
			t.Fatal(err)
		}
		native, err := pool.DB()
		if err != nil {
			t.Fatal(err)
		}
		held, err := native.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer held.Close()
		path := plugin.TabularItemPath(id, "schema", "pg_catalog", "pg_class")
		opts := plugin.TableTargetPrepareOptions{Definition: plugin.TableWriteOptions{Fields: []datatype.FieldInfo{{Name: "oid", Type: datatype.FieldTypeBigInt}}}}
		write := &plugin.BoundedWrite{Target: path, Version: 2, OriginalDigest: "existing", Mode: "append"}
		ctx := plugin.WithBoundedWrite(t.Context(), write)
		waiting, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		if _, err := provider.PrepareTableTarget(waiting, settings, path, opts); !errors.Is(err, context.DeadlineExceeded) ||
			plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeConnectionAcquisitionTimeout || native.Stats().WaitCount != 1 {
			t.Fatalf("preparation bypassed occupied pool: %v", err)
		}
		if err := held.Close(); err != nil {
			t.Fatal(err)
		}
		result, err := provider.PrepareTableTarget(ctx, settings, path, opts)
		if err != nil || result.Disposition != plugin.TableTargetReused || native.Stats().Idle != 1 {
			t.Fatalf("reuse: %+v err=%v stats=%+v", result, err, native.Stats())
		}
		write.Version = 0
		if _, err := provider.PrepareTableTarget(ctx, settings, path, opts); !errors.Is(err, plugin.ErrBoundedTargetChanged) {
			t.Fatalf("missing target version: %v", err)
		}
		write.Version = 1
		if _, err := provider.PrepareTableTarget(ctx, settings, path, opts); !errors.Is(err, plugin.ErrStalePoolConfiguration) {
			t.Fatalf("stale target: %v", err)
		}
	})
	t.Run("prewarm keeps two PostgreSQL sessions before a borrow", func(t *testing.T) {
		const id = 8412
		t.Cleanup(func() { _ = plugin.ClosePool(id) })
		settings := maps.Clone(info)
		settings["pool_initial_conns"] = 2
		settings["pool_prewarm_validation"] = "select_1"
		engine := &plugin.Engine{ID: id, Version: 1, EngineType: provider.Type(), ConnectionInfo: settings}
		if err := plugin.PrewarmSharedSQLPool(t.Context(), engine); err != nil {
			t.Fatal(err)
		}
		pool, err := plugin.GetOrCreatePoolFromFactory(engine, nil)
		if err != nil {
			t.Fatal(err)
		}
		native, err := pool.DB()
		if err != nil || native.Stats().Idle != 2 {
			t.Fatalf("prewarm did not retain two idle sessions: %v", err)
		}
	})
	t.Run("guarded query borrows and returns the registered native connection", func(t *testing.T) {
		const id = 8411
		t.Cleanup(func() { _ = plugin.ClosePool(id) })
		settings := make(plugin.ConnectionInfo, len(info))
		for key, value := range info {
			settings[key] = value
		}
		settings["pool_max_open_conns"] = 1
		settings["pool_max_idle_conns"] = 1
		ctx := plugin.WithPoolEngineVersion(t.Context(), id, 1)
		pool, err := plugin.GetOrCreatePoolFromFactory(&plugin.Engine{ID: id, Version: 1, EngineType: provider.Type(), ConnectionInfo: settings}, nil)
		if err != nil {
			t.Fatal(err)
		}
		native, err := pool.DB()
		if err != nil {
			t.Fatal(err)
		}
		var before, during, after int
		if err := native.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&before); err != nil {
			t.Fatal(err)
		}
		prepared, err := provider.PrepareQuery(ctx, settings, plugin.QueryRequest{EngineID: id, Language: "sql", Query: "SELECT 42 AS answer", Options: plugin.QueryOptions{ReadOnly: true}})
		if err != nil {
			t.Fatal(err)
		}
		authorized := false
		session, err := provider.OpenGuardedQueryReadSession(ctx, prepared, func(_ context.Context, set *plugin.QueryReadSet) error {
			authorized = set != nil && len(set.Paths) == 0
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close(ctx)
		if err := session.(*postgresQueryReadSession).tx.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&during); err != nil {
			t.Fatal(err)
		}
		if before != during || !authorized {
			t.Fatalf("guarded cursor native PID=%d, pool PID=%d, authorized=%t", during, before, authorized)
		}
		batch, err := session.ReadBatch(ctx, 1)
		if err != nil || len(batch.Rows) != 1 {
			t.Fatalf("guarded read: %v, %v", batch, err)
		}
		if err := session.Close(ctx); err != nil {
			t.Fatal(err)
		}
		if err := native.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&after); err != nil || after != during {
			t.Fatalf("returned PID=%d, want %d: %v", after, during, err)
		}
	})
	t.Run("pooled query cursors describe their own columns", func(t *testing.T) {
		const id = 8413
		t.Cleanup(func() { _ = plugin.ClosePool(id) })
		settings := maps.Clone(info)
		settings["pool_max_open_conns"] = 1
		settings["pool_max_idle_conns"] = 1
		ctx := plugin.WithPoolEngineVersion(t.Context(), id, 1)
		pool, err := plugin.GetOrCreatePoolFromFactory(&plugin.Engine{ID: id, Version: 1, EngineType: provider.Type(), ConnectionInfo: settings}, nil)
		if err != nil {
			t.Fatal(err)
		}
		native, err := pool.DB()
		if err != nil {
			t.Fatal(err)
		}
		var poolPID int
		if err := native.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&poolPID); err != nil {
			t.Fatal(err)
		}

		for _, width := range []int{15, 7, 15} {
			columns := make([]string, width)
			for i := range columns {
				columns[i] = fmt.Sprintf("%d AS c%d", i+1, i+1)
			}
			prepared, err := provider.PrepareQuery(ctx, settings, plugin.QueryRequest{
				EngineID: id, Language: "sql", Query: "SELECT " + strings.Join(columns, ", "),
				Options: plugin.QueryOptions{ReadOnly: true},
			})
			if err != nil {
				t.Fatal(err)
			}
			session, err := provider.OpenGuardedQueryReadSession(ctx, prepared, func(context.Context, *plugin.QueryReadSet) error { return nil })
			if err != nil {
				t.Fatalf("describe %d columns: %v", width, err)
			}
			t.Cleanup(func() { _ = session.Close(context.Background()) })
			var cursorPID int
			if err := session.(*postgresQueryReadSession).tx.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&cursorPID); err != nil || cursorPID != poolPID {
				t.Fatalf("cursor PID = %d, want pooled PID %d: %v", cursorPID, poolPID, err)
			}
			batch, err := session.ReadBatch(ctx, 10)
			if err != nil {
				t.Fatalf("fetch %d columns: %v", width, err)
			}
			lastColumn := fmt.Sprintf("c%d", width)
			if len(batch.Fields) != width || len(batch.Rows) != 1 ||
				batch.Fields[width-1].Name != lastColumn || batch.Rows[0][lastColumn] != int64(width) {
				t.Fatalf("cursor with %d columns returned %+v", width, batch)
			}
			if err := session.Close(ctx); err != nil {
				t.Fatal(err)
			}
		}
	})
	const engineID = 8410
	t.Cleanup(func() { _ = plugin.ClosePool(engineID) })
	info["pool_max_open_conns"] = 1
	info["pool_max_idle_conns"] = 0
	first := &plugin.Engine{ID: engineID, Version: 1, EngineType: provider.Type(), ConnectionInfo: info}
	pool, err := plugin.GetOrCreatePoolFromFactory(first, nil)
	if err != nil {
		t.Fatal(err)
	}
	native, err := pool.DB()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	borrowed, err := native.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer borrowed.Close()
	run := func(ctx context.Context, version int64, info plugin.ConnectionInfo) (*plugin.QueryResult, error) {
		ctx = plugin.WithPoolEngineVersion(ctx, engineID, version)
		query, err := provider.PrepareQuery(ctx, info, plugin.QueryRequest{
			EngineID: engineID, Language: "sql", Query: "SELECT 42 AS answer",
			Options: plugin.QueryOptions{ReadOnly: true, Limit: 1},
		})
		if err != nil {
			return nil, err
		}
		return query.Execute(ctx)
	}
	blocked, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	if _, err := run(blocked, 1, info); !errors.Is(err, context.DeadlineExceeded) ||
		plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeConnectionAcquisitionTimeout || native.Stats().WaitCount != 1 {
		t.Fatalf("bounded query did not wait on the configured pool: %v, stats=%+v", err, native.Stats())
	}
	t.Run("bounded catalog facts", func(t *testing.T) {
		blocked, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
		defer cancel()
		blocked = plugin.WithPoolEngineVersion(blocked, engineID, 1)
		_, err := provider.DescribeEngineCatalogFacts(blocked, info, plugin.TabularItemPath(engineID, "schema", "public", "pool_sample"), plugin.EngineCatalogFactsOptions{})
		if !errors.Is(err, context.DeadlineExceeded) ||
			plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeConnectionAcquisitionTimeout || native.Stats().WaitCount != 2 {
			t.Fatalf("catalog facts did not wait on the configured pool: %v, stats=%+v", err, native.Stats())
		}
	})
	next := make(plugin.ConnectionInfo, len(info))
	for key, value := range info {
		next[key] = value
	}
	next["pool_max_open_conns"] = 2
	next["pool_max_idle_conns"] = 1
	result, err := run(ctx, 2, next)
	if err != nil || result == nil || len(result.Rows) != 1 || result.Rows[0]["answer"] != int64(42) {
		t.Fatalf("query did not use the replacement pool: %+v, %v", result, err)
	}
	t.Run("bounded native SQL", func(t *testing.T) {
		blocked, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		defer cancel()
		blocked = plugin.WithPoolEngineVersion(blocked, engineID, 2)
		prepared, err := provider.PrepareQuery(blocked, next, plugin.QueryRequest{
			EngineID: engineID, Language: "sql", Query: "SELECT 42 AS answer FROM pg_sleep(2)",
			Options: plugin.QueryOptions{ReadOnly: true, Limit: 1},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := prepared.Execute(blocked); !errors.Is(err, context.DeadlineExceeded) ||
			plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeSQLExecutionTimeout {
			t.Fatalf("native query deadline lost its phase: %v (code %q)", err, plugin.QueryErrorCodeOf(err))
		}
	})
	t.Run("native catalog cancellation and recovery", func(t *testing.T) {
		// The previous canceled native query can discard its physical
		// connection. Establish a warm one before the SQL-stage deadline.
		if _, err := run(ctx, 2, next); err != nil {
			t.Fatalf("prepare acquired catalog SQL control: %v", err)
		}
		callbacks := provider.tabularCatalogCallbacks()
		callbacks.GetTable = func(ctx context.Context, db *gorm.DB, _, name string) (*datatype.TableInfo, error) {
			var ignored any
			err := db.WithContext(ctx).Raw("SELECT pg_sleep(2)").Scan(&ignored).Error
			return nil, err
		}
		blocked, stop := context.WithTimeout(plugin.WithPoolEngineVersion(ctx, engineID, 2), 150*time.Millisecond)
		defer stop()
		_, err := plugin.DescribeTabularCatalogFacts(blocked, callbacks,
			&plugin.Engine{ID: engineID, Version: 2, EngineType: provider.Type(), ConnectionInfo: next},
			plugin.TabularItemPath(engineID, "schema", "public", "pool_sample"), plugin.EngineCatalogFactsOptions{})
		if !errors.Is(err, context.DeadlineExceeded) || plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeSQLExecutionTimeout {
			t.Fatalf("native catalog deadline lost acquired SQL phase: %v", err)
		}
		if _, err := run(ctx, 2, next); err != nil {
			t.Fatalf("query did not recover after native catalog cancellation: %v", err)
		}
	})
	t.Run("catalog spatial facts after pool replacement", func(t *testing.T) {
		schema := fmt.Sprintf("pool_spatial_%d", time.Now().UnixNano())
		createPostgresPrepareBaseTable(t, ctx, db, schema, "pool_sample", "id integer PRIMARY KEY, geom geometry(Point, 4326)")
		t.Cleanup(func() {
			if _, err := db.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
				t.Errorf("drop catalog fixture: %v", err)
			}
		})
		ctx := plugin.WithPoolEngineVersion(ctx, engineID, 2)
		path := plugin.TabularItemPath(engineID, "schema", schema, "pool_sample")
		facts, err := provider.DescribeEngineCatalogFacts(ctx, next, path, plugin.EngineCatalogFactsOptions{IncludeSpatialFacts: true})
		if err != nil {
			t.Fatal(err)
		}
		spatial := plugin.EngineCatalogFactsSpatialInfo(facts)
		if spatial == nil || spatial.PrimaryGeometryColumn != "geom" || spatial.PrimarySRIDValue() != 4326 || spatial.PrimaryCRSRef() != "EPSG:4326" {
			t.Fatalf("PostgreSQL catalog lost spatial facts: %+v", spatial)
		}
	})
	if err := native.PingContext(ctx); err == nil {
		t.Fatal("old pool still accepts new connections")
	}
	var answer int
	if err := borrowed.QueryRowContext(ctx, "SELECT 42").Scan(&answer); err != nil || answer != 42 {
		t.Fatalf("borrowed PostgreSQL connection did not finish: %d, %v", answer, err)
	}
	if err := borrowed.Close(); err != nil || native.Stats().OpenConnections != 0 {
		t.Fatalf("closed pool retained a physical connection: %+v, %v", native.Stats(), err)
	}
	if _, err := run(ctx, 1, info); !errors.Is(err, plugin.ErrStalePoolConfiguration) {
		t.Fatalf("stale query snapshot was accepted: %v", err)
	}
}
