package schema_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/repository"
	"github.com/addp/common/schema"
	driverMySQL "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// A lost reply need not produce driver.ErrBadConn. Leave the physical
// connection usable so that a missing discard is observable on the next borrow.
type lockPeer struct {
	fault          string
	opened, closed int
	trace          []string
	completed      bool
	state          *lockState
}

// Two one-slot pools can share this state. The tests interleave their
// callbacks synchronously, without using a scheduler or a database.
type lockState struct {
	held  *lockConn
	label string
}

func (p *lockPeer) open(t *testing.T) *gorm.DB {
	t.Helper()
	pool := sql.OpenDB(p)
	t.Cleanup(func() { pool.Close() })
	pool.SetMaxOpenConns(1)
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

type lockConn struct {
	driver.Conn
	peer *lockPeer
	id   int
}

func (p *lockPeer) Driver() driver.Driver { return nil }
func (p *lockPeer) Connect(context.Context) (driver.Conn, error) {
	p.opened++
	return &lockConn{peer: p, id: p.opened}, nil
}
func (c *lockConn) Close() error {
	c.peer.closed++
	if state := c.peer.state; state != nil && state.held == c {
		state.held = nil
	}
	return nil
}

type revisionTx struct{ peer *lockPeer }

func (c *lockConn) Begin() (driver.Tx, error) {
	return revisionTx{c.peer}, nil
}
func (tx revisionTx) Commit() error {
	tx.peer.trace = append(tx.peer.trace, "commit")
	tx.peer.completed = true
	return nil
}
func (tx revisionTx) Rollback() error { return nil }

func (c *lockConn) ExecContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
	switch {
	case strings.HasPrefix(q, "INSERT INTO startup_schema_revision "):
		c.peer.trace = append(c.peer.trace, "pending")
		return driver.RowsAffected(1), nil
	case strings.HasPrefix(q, "UPDATE startup_schema_revision SET version ="):
		c.peer.trace = append(c.peer.trace, "finish")
		return driver.RowsAffected(1), nil
	}
	if !strings.HasPrefix(q, "UPDATE string_order_probe SET label=") {
		return nil, fmt.Errorf("unexpected exec %q", q)
	}
	c.peer.state.label += "!"
	switch c.peer.fault {
	case "double":
		c.peer.state.label += "!"
	case "write_disconnect":
		return nil, driverMySQL.ErrInvalidConn
	case "write_lost":
		return nil, lostReply
	}
	return driver.RowsAffected(1), nil
}

type lockRows struct {
	columns []string
	values  []driver.Value
}

func (r *lockRows) Columns() []string { return r.columns }
func (r *lockRows) Close() error      { return nil }
func (r *lockRows) Next(v []driver.Value) error {
	if r.values == nil {
		return io.EOF
	}
	copy(v, r.values)
	r.values = nil
	return nil
}

var lostReply = errors.New("lock reply lost")

func (c *lockConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	p := c.peer
	row := &lockRows{[]string{"result"}, []driver.Value{int64(1)}}
	switch {
	case strings.HasPrefix(q, "SELECT label FROM string_order_probe"):
		row.values[0] = p.state.label
	case q == "SELECT CONNECTION_ID()":
		row.values[0] = int64(c.id)
	case strings.HasPrefix(q, "SELECT EXISTS"):
		p.trace = append(p.trace, "exists")
	case strings.Contains(q, "pending_version"):
		p.trace = append(p.trace, "current")
		version := schema.CommonVersion
		if p.completed {
			version++
		}
		return &lockRows{[]string{"version", "pending_version"}, []driver.Value{version, int64(0)}}, nil
	default:
		phase := "get"
		if strings.HasPrefix(q, "SELECT RELEASE_LOCK(") {
			phase = "release"
			if until, ok := ctx.Deadline(); !ok || time.Until(until) <= 0 || ctx.Err() != nil {
				return nil, errors.New("invalid unlock context")
			}
		} else if !strings.HasPrefix(q, "SELECT GET_LOCK(") {
			return nil, fmt.Errorf("unexpected query %s", q)
		}
		if len(args) != 1 || (args[0].Value != "common" && args[0].Value != "common.lock-handoff") {
			return nil, fmt.Errorf("unexpected lock args %v", args)
		}
		p.trace = append(p.trace, phase)
		if state := p.state; state != nil {
			if phase == "get" {
				if state.held != nil && state.held != c {
					row.values[0] = int64(0)
				} else {
					state.held = c
				}
			} else if state.held == c {
				state.held = nil
			} else {
				row.values[0] = nil
			}
		}
		switch p.fault {
		case phase + "_disconnect":
			return nil, driverMySQL.ErrInvalidConn
		case phase + "_lost":
			return nil, lostReply
		case phase + "_null":
			row.values[0] = nil
		case phase + "_empty":
			row.values = nil
		case phase + "_zero":
			row.values[0] = int64(0)
		case phase + "_invalid":
			row.values[0] = int64(2)
		}
	}
	return row, nil
}

func TestSessionLockReplies(t *testing.T) {
	for _, migration := range []bool{false, true} {
		for _, fault := range []string{"none", "get_zero", "get_lost", "get_null", "get_empty", "get_invalid", "release_lost", "release_null", "release_empty", "release_zero", "release_invalid", "cancel"} {
			t.Run(fmt.Sprintf("migration_%t/%s", migration, fault), func(t *testing.T) {
				p := &lockPeer{fault: fault}
				db := p.open(t)
				pool, err := db.DB()
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				work := func(conn *sql.Conn) error {
					p.trace = append(p.trace, "work")
					var id int
					if err := conn.QueryRowContext(ctx, "SELECT CONNECTION_ID()").Scan(&id); err != nil || id != 1 {
						t.Fatalf("wrong holder %d: %v", id, err)
					}
					if fault == "cancel" {
						cancel()
					}
					return nil
				}
				if migration {
					err = schema.MigrateMySQLVerified(db.WithContext(ctx), "common", schema.CommonVersion, func(*gorm.DB) error {
						t.Fatal("replayed completed migration")
						return nil
					}, func(tx *gorm.DB) error { return work(tx.Statement.ConnPool.(*sql.Conn)) })
				} else {
					err = repository.WithSessionLock(ctx, db, "common", work)
				}
				acquired := !strings.HasPrefix(fault, "get_")
				want := []string{"get"}
				if acquired {
					if migration {
						want = append(want, "exists", "current")
					}
					want = append(want, "work", "release")
				}
				if !slices.Equal(p.trace, want) {
					t.Fatalf("trace=%v want=%v err=%v", p.trace, want, err)
				}
				// Busy runtime elections skip work. A failed release cannot undo it.
				discard := fault != "none" && fault != "cancel" && fault != "get_zero"
				wantErr := !acquired && fault != "get_zero"
				if migration {
					wantErr = !acquired || discard
				}
				if (err != nil) != wantErr || wantErr && strings.HasSuffix(fault, "_lost") && !errors.Is(err, lostReply) {
					t.Fatalf("result=%v wantError=%t", err, wantErr)
				}
				var next int
				if err := pool.QueryRowContext(t.Context(), "SELECT CONNECTION_ID()").Scan(&next); err != nil {
					t.Fatal(err)
				}
				if discard && (next != 2 || p.closed != 1) || !discard && (next != 1 || p.closed != 0) {
					t.Fatalf("subsequent session=%d closed=%d wantDiscard=%t", next, p.closed, discard)
				}
			})
		}
	}
}

// The first attempt commits its revision before losing the unlock response.
// A new operator invocation must read that revision rather than replay work.
func TestMigrationUnlockAfterCommit(t *testing.T) {
	p := &lockPeer{fault: "release_lost"}
	db := p.open(t)
	migrate := func() error {
		return schema.MigrateMySQLWithData(db, "common", schema.CommonVersion+1, func(*gorm.DB) error {
			p.trace = append(p.trace, "ddl")
			return nil
		}, func(_ *gorm.DB, previous int64) error {
			if previous != schema.CommonVersion {
				t.Fatalf("previous=%d", previous)
			}
			p.trace = append(p.trace, "data")
			return nil
		})
	}
	if err := migrate(); !errors.Is(err, lostReply) || !p.completed || p.closed != 1 {
		t.Fatalf("first result: %v trace=%v closed=%d", err, p.trace, p.closed)
	}
	p.fault = ""
	if err := migrate(); err != nil {
		t.Fatal(err)
	}
	want := []string{"get", "exists", "current", "pending", "ddl", "data", "finish", "commit", "release", "get", "exists", "current", "release"}
	if p.opened != 2 || !slices.Equal(p.trace, want) {
		t.Fatalf("sessions=%d trace=%v", p.opened, p.trace)
	}
}

func TestLockHandoffOffline(t *testing.T) {
	for _, tc := range []struct{ scenario, winner, marker, wantErr string }{
		{"retained", "original", "!", ""},
		{"disconnected", "successor", "!", ""},
		{"lost_without_disconnect", "", "!", "old writer not fenced"},
		{"double", "", "!!", "after="},
		{"write_lost", "", "!", "lock reply lost"},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			state := &lockState{}
			owner := &lockPeer{state: state}
			a, b := owner.open(t), (&lockPeer{state: state}).open(t)
			checkMigrationLock(t, a, b)
			owner.fault = tc.scenario
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			winner, err := checkLockHandoff(ctx, a, b, func(held *sql.Conn, probe trySuccessor) error {
				if taken, err := probe(); taken || err != nil {
					return fmt.Errorf("early takeover: %t %v", taken, err)
				}
				switch tc.scenario {
				case "disconnected":
					if err := held.Raw(func(any) error { return driver.ErrBadConn }); !errors.Is(err, driver.ErrBadConn) {
						return fmt.Errorf("discard: %v", err)
					}
				case "lost_without_disconnect":
					// Simulate a proxy that silently reconnects a former lock holder.
					state.held = nil
				}
				_, err := probe()
				return err
			})
			if (err == nil) != (tc.wantErr == "") || err != nil && !strings.Contains(err.Error(), tc.wantErr) ||
				winner != tc.winner || state.label != tc.marker || state.held != nil {
				t.Fatalf("winner=%q marker=%q locked=%t error=%v", winner, state.label, state.held != nil, err)
			}
		})
	}
}

func TestLockObservationDisconnect(t *testing.T) {
	for _, fault := range []string{"get_disconnect", "write_disconnect"} {
		t.Run(fault, func(t *testing.T) {
			state := &lockState{}
			peer := &lockPeer{state: state}
			a, b := (&lockPeer{state: state}).open(t), peer.open(t)
			winner, err := checkLockHandoff(t.Context(), a, b, func(held *sql.Conn, probe trySuccessor) error {
				if err := held.Raw(func(any) error { return driver.ErrBadConn }); !errors.Is(err, driver.ErrBadConn) {
					t.Fatal(err)
				}
				peer.fault = fault
				taken, err := probe()
				if !errors.Is(err, driverMySQL.ErrInvalidConn) {
					t.Fatal(err)
				}
				if fault == "write_disconnect" {
					return err
				}
				if taken || !errors.Is(err, errLockObservationDisconnected) || state.held != nil || peer.closed != 1 || state.label != "" {
					t.Fatalf("unexpected gap: taken=%v err=%v closed=%d state=%+v", taken, err, peer.closed, state)
				}
				peer.fault = ""
				return nil
			})
			if fault == "write_disconnect" {
				if !errors.Is(err, driverMySQL.ErrInvalidConn) || errors.Is(err, errLockObservationDisconnected) || winner != "" {
					t.Fatalf("ambiguous write: %q %v", winner, err)
				}
			} else if err != nil || winner != "successor" || peer.opened != 2 {
				t.Fatalf("winner=%q opened=%d error=%v", winner, peer.opened, err)
			}
			if state.label != "!" || state.held != nil {
				t.Fatalf("final state=%+v", state)
			}
		})
	}
}
