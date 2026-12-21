package schema

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/addp/common/execution/executiontest"
	"github.com/mattn/go-sqlite3"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestExecutionResources(t *testing.T) {
	// Each connection gets a fresh session but sees the same committed rows.
	ledger := &resourceLedger{path: filepath.Join(t.TempDir(), "common.db")}
	pool := sql.OpenDB(ledger)
	defer pool.Close()
	db, err := gorm.Open(sqlite.New(sqlite.Config{Conn: pool}), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatal(err)
	}
	CheckExecutionResources(t, db, func() {
		ledger.check(t, 1)
		c, err := pool.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err = c.Raw(func(any) error { return driver.ErrBadConn }); !errors.Is(err, driver.ErrBadConn) {
			t.Fatal(err)
		}
		ledger.offline.Store(true)
		if err = pool.PingContext(t.Context()); !errors.Is(err, errOffline) || pool.Stats().OpenConnections != 0 {
			t.Fatalf("expected outage with no retained session: %+v err=%v", pool.Stats(), err)
		}
		ledger.offline.Store(false)
	})
	ledger.check(t, 2)
	if err := pool.Close(); err != nil || pool.Stats().OpenConnections != 0 || ledger.disconnected.Load() != 2 {
		t.Fatalf("pool did not drain: %+v released=%d err=%v", pool.Stats(), ledger.disconnected.Load(), err)
	}
}

// Expose only the mandatory driver interfaces. database/sql then uses the
// prepare path for each operation, including implicit statements and cursors.
type resourceLedger struct {
	path                      string
	offline                   atomic.Bool
	opened, disconnected      atomic.Int64
	prepared, closed          atomic.Int64
	queries, drained          atomic.Int64
	begun, commits, rollbacks atomic.Int64
}

var errOffline = errors.New("fixture database offline")

func (l *resourceLedger) check(t *testing.T, sessions int64) {
	t.Helper()
	t.Logf("sessions=%d released=%d statements=%d/%d rows=%d/%d transactions=%d commits=%d rollbacks=%d",
		l.opened.Load(), l.disconnected.Load(), l.prepared.Load(), l.closed.Load(), l.queries.Load(), l.drained.Load(),
		l.begun.Load(), l.commits.Load(), l.rollbacks.Load())
	if l.opened.Load() != sessions || l.disconnected.Load() != sessions-1 ||
		l.prepared.Load() == 0 || l.prepared.Load() != l.closed.Load() ||
		l.queries.Load() == 0 || l.queries.Load() != l.drained.Load() ||
		l.commits.Load() == 0 || l.rollbacks.Load() == 0 || l.begun.Load() != l.commits.Load()+l.rollbacks.Load() {
		t.Fatal("unbalanced execution resources")
	}
}

func (l *resourceLedger) Driver() driver.Driver { return &sqlite3.SQLiteDriver{} }

func (l *resourceLedger) Connect(context.Context) (driver.Conn, error) {
	if l.offline.Load() {
		return nil, errOffline
	}
	c, err := l.Driver().Open(":memory:")
	if err != nil {
		return nil, err
	}
	if _, err := c.(driver.Execer).Exec("ATTACH DATABASE ? AS common", []driver.Value{l.path}); err != nil {
		c.Close()
		return nil, err
	}
	l.opened.Add(1)
	return &countedConn{c, l}, nil
}

type countedConn struct {
	driver.Conn
	ledger *resourceLedger
}

func (c *countedConn) Close() error {
	err := c.Conn.Close()
	if err == nil {
		c.ledger.disconnected.Add(1)
	}
	return err
}

func (c *countedConn) Prepare(query string) (driver.Stmt, error) {
	s, err := c.Conn.Prepare(query)
	if err != nil {
		return nil, err
	}
	c.ledger.prepared.Add(1)
	return &countedStmt{s, c.ledger}, nil
}

func (c *countedConn) Begin() (driver.Tx, error) {
	tx, err := c.Conn.Begin()
	if err != nil {
		return nil, err
	}
	c.ledger.begun.Add(1)
	return &countedTx{tx, c.ledger}, nil
}

type countedTx struct {
	driver.Tx
	ledger *resourceLedger
}

func (tx *countedTx) Commit() error {
	err := tx.Tx.Commit()
	if err == nil {
		tx.ledger.commits.Add(1)
	}
	return err
}

func (tx *countedTx) Rollback() error {
	err := tx.Tx.Rollback()
	if err == nil {
		tx.ledger.rollbacks.Add(1)
	}
	return err
}

type countedStmt struct {
	driver.Stmt
	ledger *resourceLedger
}

func (s *countedStmt) Close() error {
	err := s.Stmt.Close()
	if err == nil {
		s.ledger.closed.Add(1)
	}
	return err
}

func (s *countedStmt) Query(args []driver.Value) (driver.Rows, error) {
	r, err := s.Stmt.Query(args)
	if err != nil {
		return nil, err
	}
	s.ledger.queries.Add(1)
	return &countedRows{r, s.ledger}, nil
}

type countedRows struct {
	driver.Rows
	ledger *resourceLedger
}

func (r *countedRows) Close() error {
	err := r.Rows.Close()
	if err == nil {
		r.ledger.drained.Add(1)
	}
	return err
}
