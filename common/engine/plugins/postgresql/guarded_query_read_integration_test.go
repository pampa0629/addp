package postgresql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/addp/common/engine/plugin"
)

func guardedQueryFixture(t *testing.T) (context.Context, *sql.DB, *PostgreSQLPlugin, string, string, func(string) plugin.PreparedQuery) {
	t.Helper()
	db, provider, info := openPostgresPrepareIntegration(t, false)
	t.Cleanup(func() { _ = db.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	name := fmt.Sprintf("guard_query_%d", time.Now().UnixNano())
	qualified := `"common_pg_it"."` + name + `"`
	createPostgresPrepareBaseTable(t, ctx, db, "common_pg_it", name, `id bigint NOT NULL`)
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := db.ExecContext(cleanup, `DROP TABLE IF EXISTS `+qualified+` CASCADE`); err != nil {
			t.Error("fixture cleanup", err)
		}
		if _, err := db.ExecContext(cleanup, `DROP FUNCTION IF EXISTS "common_pg_it"."`+name+`_hidden"() CASCADE`); err != nil {
			t.Error("function cleanup", err)
		}
	})
	if _, err := db.ExecContext(ctx, `INSERT INTO `+qualified+` VALUES (101),(202)`); err != nil {
		t.Fatal(err)
	}
	prepare := func(query string) plugin.PreparedQuery {
		t.Helper()
		prepared, err := provider.PrepareQuery(ctx, info, plugin.QueryRequest{EngineID: 91, Language: "sql", Query: query, Options: plugin.QueryOptions{ReadOnly: true}})
		if err != nil {
			t.Fatal(err)
		}
		return prepared
	}
	return ctx, db, provider, name, qualified, prepare
}

func TestIntegrationPostgresQueryReadSessionGuardedSources(t *testing.T) {
	ctx, db, provider, name, qualified, prepare := guardedQueryFixture(t)
	if _, err := db.ExecContext(ctx, `CREATE INDEX ON `+qualified+` (id) WHERE id > 0`); err != nil {
		t.Fatal(err)
	}
	t.Run("denial precedes content execution", func(t *testing.T) {
		denied := errors.New("fixture source denied")
		calls := 0
		session, err := provider.OpenGuardedQueryReadSession(ctx, prepare(`SELECT 1/0 FROM `+qualified), func(_ context.Context, set *plugin.QueryReadSet) error {
			calls++
			if len(set.Paths) != 1 || set.Paths[0].Segments[2].Name != name {
				t.Fatal("wrong actual sources", set)
			}
			return denied
		})
		if session != nil {
			_ = session.Close(ctx)
		}
		if !errors.Is(err, denied) || calls != 1 {
			t.Fatalf("read happened before denial: %v calls=%d", err, calls)
		}
		// Denial must release native locks and its connection.
		if _, err := db.ExecContext(ctx, `ALTER TABLE `+qualified+` ADD COLUMN marker integer`); err != nil {
			t.Fatal("denial leaked lock", err)
		}
	})
	t.Run("positive bound source", func(t *testing.T) {
		session, err := provider.OpenGuardedQueryReadSession(ctx, prepare(`SELECT id FROM `+qualified+` ORDER BY id`), func(context.Context, *plugin.QueryReadSet) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close(ctx)
		batch, err := session.ReadBatch(ctx, 3)
		if err != nil || len(batch.Rows) != 2 || fmt.Sprint(batch.Rows[0]["id"]) != "101" || fmt.Sprint(batch.Rows[1]["id"]) != "202" {
			t.Fatalf("actual rows=%+v err=%v", batch, err)
		}
	})
	t.Run("join requires both sources before reading", func(t *testing.T) {
		other := name + "_other"
		target := `"common_pg_it"."` + other + `"`
		createPostgresPrepareBaseTable(t, ctx, db, "common_pg_it", other, `id bigint NOT NULL`)
		t.Cleanup(func() {
			clean, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := db.ExecContext(clean, "DROP TABLE "+target); err != nil {
				t.Error(err)
			}
		})
		denied := errors.New("fixture second source denied")
		calls := 0
		session, err := provider.OpenGuardedQueryReadSession(ctx, prepare("WITH a AS (SELECT id FROM "+qualified+") SELECT 1/0 FROM a JOIN "+target+" b ON a.id=b.id"), func(_ context.Context, set *plugin.QueryReadSet) error {
			calls++
			want, err := plugin.NewQueryReadSet(plugin.TabularItemPath(91, "schema", "common_pg_it", name), plugin.TabularItemPath(91, "schema", "common_pg_it", other))
			if err != nil || !reflect.DeepEqual(want, set) {
				t.Fatalf("incorrect business sources: %+v", set)
			}
			return denied
		})
		if session != nil {
			_ = session.Close(ctx)
		}
		if !errors.Is(err, denied) || calls != 1 {
			t.Fatalf("expected joint authorization before execution, got %v, %d calls", err, calls)
		}
	})
}

// Retained stronger oracle for untrusted source DDL. Run via the explicit
// query-untrusted-ddl diagnostic; its failure remains recorded separately.
func TestDiagnosticPostgresQueryUntrustedDDL(t *testing.T) {
	ctx, db, provider, name, qualified, prepare := guardedQueryFixture(t)
	t.Run("catalog changes cannot introduce hidden planner reads", func(t *testing.T) {
		function := `"common_pg_it"."` + name + `_hidden"()`
		if _, err := db.ExecContext(ctx, `CREATE FUNCTION `+function+` RETURNS boolean LANGUAGE plpgsql IMMUTABLE AS $$ BEGIN IF current_setting('transaction_read_only')='on' THEN RAISE EXCEPTION 'guarded_query_hidden_index_evaluated'; END IF; RETURN true; END $$`); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := db.ExecContext(context.Background(), `DROP INDEX IF EXISTS "common_pg_it"."`+name+`_idx"`); err != nil {
				t.Error("index cleanup", err)
			}
		})
		var changed bool
		session, err := provider.OpenGuardedQueryReadSession(ctx, prepare(`SELECT id FROM `+qualified+` WHERE id=101`), func(context.Context, *plugin.QueryReadSet) error {
			changeCtx, stop := context.WithTimeout(ctx, time.Second)
			defer stop()
			_, changeErr := db.ExecContext(changeCtx, `CREATE INDEX "`+name+`_idx" ON `+qualified+` (id) WHERE `+function)
			changed = changeErr == nil
			return nil
		})
		if session != nil {
			defer session.Close(ctx)
		}
		if err != nil && strings.Contains(err.Error(), "guarded_query_hidden_index_evaluated") {
			t.Fatal("unproven user function reached native planning after source authorization", err)
		}
		if changed {
			if !errors.Is(err, plugin.ErrQueryReadSetUnresolved) {
				t.Fatalf("changed native dependency was not refused before use: %v", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
	})
	t.Run("candidate DDL fence then read-only transaction", func(t *testing.T) {
		// Technical admission only, not the product execution path. The source
		// role here already owns this disposable table; no privilege is added.
		tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `LOCK TABLE ONLY `+qualified+` IN SHARE UPDATE EXCLUSIVE MODE`); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `SET TRANSACTION READ ONLY`); err != nil {
			t.Fatal("candidate cannot preserve read-only payload boundary", err)
		}
		var readOnly string
		if err := tx.QueryRowContext(ctx, `SHOW transaction_read_only`).Scan(&readOnly); err != nil || readOnly != "on" {
			t.Fatal("payload is not read-only", readOnly, err)
		}
		if _, err := provider.proveGuardedNonSpatialTable(ctx, tx, plugin.TabularItemPath(91, "schema", "common_pg_it", name)); err != nil {
			t.Fatal(err)
		}
		changeCtx, stop := context.WithTimeout(ctx, 100*time.Millisecond)
		_, changeErr := db.ExecContext(changeCtx, `CREATE INDEX "`+name+`_candidate_idx" ON `+qualified+` (id) WHERE "common_pg_it"."`+name+`_hidden"()`)
		stop()
		if changeErr == nil {
			t.Fatal("candidate failed to fence index DDL")
		}
		var id int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM ONLY `+qualified+` WHERE id=101`).Scan(&id); err != nil || id != 101 {
			t.Fatal("candidate read failed", id, err)
		}
		t.Log("candidate held the DDL fence and executed its payload in a read-only transaction; concurrency/privilege admission remains separate")
	})
	t.Run("candidate requires more than native SELECT", func(t *testing.T) {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		// The built-in read role is a transaction-local identity switch. This
		// creates no role, membership, account or native Grant.
		if _, err := tx.ExecContext(ctx, `SET LOCAL ROLE pg_read_all_data`); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `LOCK TABLE ONLY `+qualified+` IN ACCESS SHARE MODE`); err != nil {
			t.Fatal("SELECT-only source cannot take its ordinary read lock", err)
		}
		var id int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM ONLY `+qualified+` WHERE id=101`).Scan(&id); err != nil || id != 101 {
			t.Fatal(id, err)
		}
		_, err = tx.ExecContext(ctx, `LOCK TABLE ONLY `+qualified+` IN SHARE UPDATE EXCLUSIVE MODE`)
		var state interface{ SQLState() string }
		if !errors.As(err, &state) || state.SQLState() != "42501" {
			t.Fatal("candidate unexpectedly works with SELECT-only authority", err)
		}
		t.Log("ordinary read passed; candidate fence refused with SQLSTATE 42501 under the existing built-in read role")
	})
	t.Run("candidate native cost probe", func(t *testing.T) {
		// Two-row, warm-connection primitive probe only. It excludes System,
		// Meta, Security, new connections and real production query workloads.
		read := func(fenced bool) (elapsed, acquired time.Duration, err error) {
			start := time.Now()
			tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted, ReadOnly: !fenced})
			if err != nil {
				return 0, 0, err
			}
			defer tx.Rollback()
			if fenced {
				lockStart := time.Now()
				if _, err := tx.ExecContext(ctx, `LOCK TABLE ONLY `+qualified+` IN SHARE UPDATE EXCLUSIVE MODE`); err != nil {
					return 0, 0, err
				}
				acquired = time.Since(lockStart)
				if _, err := tx.ExecContext(ctx, `SET TRANSACTION READ ONLY`); err != nil {
					return 0, 0, err
				}
			}
			if _, err := provider.proveGuardedNonSpatialTable(ctx, tx, plugin.TabularItemPath(91, "schema", "common_pg_it", name)); err != nil {
				return 0, 0, err
			}
			var id int64
			if err := tx.QueryRowContext(ctx, `SELECT id FROM ONLY `+qualified+` WHERE id=101`).Scan(&id); err != nil {
				return 0, 0, err
			}
			if id != 101 {
				return 0, 0, fmt.Errorf("wrong probe row: %d", id)
			}
			if err := tx.Commit(); err != nil {
				return 0, 0, err
			}
			return time.Since(start), acquired, nil
		}
		type cost struct {
			Fenced      bool    `json:"fenced"`
			Concurrency int     `json:"concurrency"`
			Samples     int     `json:"samples"`
			P50         float64 `json:"operation_p50_ms"`
			P95         float64 `json:"operation_p95_ms"`
			FenceP50    float64 `json:"ddl_fence_acquire_p50_ms,omitempty"`
			FenceP95    float64 `json:"ddl_fence_acquire_p95_ms,omitempty"`
		}
		var report []cost
		for _, concurrency := range []int{1, 4} {
			for _, fenced := range []bool{false, true} {
				for i := 0; i < 4; i++ {
					if _, _, err := read(fenced); err != nil {
						t.Fatal(err)
					}
				}
				var wait sync.WaitGroup
				var mutex sync.Mutex
				var elapsed, acquired []time.Duration
				errorsFound := make(chan error, concurrency)
				for worker := 0; worker < concurrency; worker++ {
					wait.Add(1)
					go func() {
						defer wait.Done()
						for i := 0; i < 32/concurrency; i++ {
							duration, lockDuration, err := read(fenced)
							if err != nil {
								errorsFound <- err
								return
							}
							mutex.Lock()
							elapsed = append(elapsed, duration)
							acquired = append(acquired, lockDuration)
							mutex.Unlock()
						}
					}()
				}
				wait.Wait()
				close(errorsFound)
				for err := range errorsFound {
					t.Error(err)
				}
				if len(elapsed) != 32 {
					t.Fatal("incomplete native probe", len(elapsed))
				}
				sort.Slice(elapsed, func(i, j int) bool { return elapsed[i] < elapsed[j] })
				sort.Slice(acquired, func(i, j int) bool { return acquired[i] < acquired[j] })
				report = append(report, cost{fenced, concurrency, 32, float64(elapsed[15]) / float64(time.Millisecond), float64(elapsed[30]) / float64(time.Millisecond), float64(acquired[15]) / float64(time.Millisecond), float64(acquired[30]) / float64(time.Millisecond)})
			}
		}
		encoded, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		t.Log("NATIVE_FENCE_COST " + string(encoded))
	})
}
