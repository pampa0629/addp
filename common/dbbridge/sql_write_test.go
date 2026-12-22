package dbbridge

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/models"
	_ "github.com/mattn/go-sqlite3"
)

type transactionProbe struct{ plugin.SQLWriteProvider }

func (transactionProbe) LockSQLWrite(context.Context, *sql.Tx, plugin.EngineCatalogPath) error {
	return nil
}

// The second check is after Exec. Verify the database, not just the returned error.
func TestSQLWriteCommitFence(t *testing.T) {
	for _, deny := range []int{0, 1, 2} {
		pool, err := sql.Open("sqlite3", ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		pool.SetMaxOpenConns(1)
		if _, err := pool.Exec("CREATE TABLE dst(v INTEGER)"); err != nil {
			t.Fatal(err)
		}
		calls := 0
		ctx := plugin.WithBoundedWrite(t.Context(), &plugin.BoundedWrite{Recheck: func(context.Context) error {
			calls++
			if calls == deny {
				return plugin.ErrBoundedTargetChanged
			}
			return nil
		}})
		count, err := transactSQLWrite(ctx, pool, transactionProbe{}, plugin.EngineCatalogPath{}, "INSERT INTO dst(v) VALUES (?)", []any{1})
		var rows int
		if e := pool.QueryRow("SELECT count(*) FROM dst").Scan(&rows); e != nil {
			t.Fatal(e)
		}
		pool.Close()
		if deny == 0 {
			if calls != 2 || err != nil || rows != 1 || count != 1 {
				t.Fatal(calls, err, rows, count)
			}
		} else if calls != deny || !errors.Is(err, plugin.ErrBoundedTargetChanged) || rows != 0 || count != 0 {
			t.Fatal(deny, calls, err, rows, count)
		}
	}
}

func TestSQLWriteRejectsMissingOrDifferentTargetBeforePool(t *testing.T) {
	for _, kind := range []string{"postgresql", "mysql"} {
		engine := &models.Engine{ID: 5, EngineType: kind, Version: 3, ConnectionInfo: models.ConnectionInfo{"database": "biz"}}
		term := "schema"
		if kind == "mysql" {
			term = "database"
		}
		wrong := &plugin.BoundedWrite{Target: plugin.TabularItemPath(5, term, "biz", "other"), Version: 3, Mode: "update", Recheck: func(context.Context) error { return nil }}
		for _, ctx := range []context.Context{t.Context(), plugin.WithBoundedWrite(t.Context(), wrong)} {
			if _, err := ExecuteStatement(ctx, engine, "UPDATE biz.dst SET v=1", nil); !errors.Is(err, plugin.ErrBoundedTargetChanged) {
				t.Fatal(kind, err)
			}
		}
	}
}
