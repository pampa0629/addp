package mysql

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/addp/common/infra/database"
	driver "github.com/go-sql-driver/mysql"
)

// Drive the production DSN, driver and database/sql pool over net.Pipe. The
// peer only acknowledges commands. Transaction effects are checked on the
// disposable engines, never inferred from this trace.
type sessionPeer struct {
	mu        sync.Mutex
	traces    [][]string
	done      sync.WaitGroup
	variables string
	fault     string // first physical connection only
	arrived   chan struct{}
}

func sessionPool(t *testing.T, provider, fault string) (*sql.DB, *sessionPeer) {
	t.Helper()
	t.Setenv("TZ", "Asia/Shanghai")
	d, err := dialector(database.Config{Host: "unused.invalid", Port: "3306", DBName: "common", ConnectTimeout: 5 * time.Second}, provider)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := driver.ParseDSN(d.DSN)
	if err != nil {
		t.Fatal(err)
	}
	variables := sessionVariables
	if provider == "oceanbase" {
		variables = strings.Replace(variables, ", time_zone", ", ob_read_consistency = 3, time_zone", 1)
	}
	if fault == sessionVariables {
		fault = variables
	}
	peer := &sessionPeer{variables: variables, fault: fault, arrived: make(chan struct{})}
	cfg.DialFunc = func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		peer.mu.Lock()
		n := len(peer.traces)
		peer.traces = append(peer.traces, nil)
		peer.mu.Unlock()
		peer.done.Add(1)
		go func() {
			defer peer.done.Done()
			defer server.Close()
			peer.serve(server, n)
		}()
		return client, nil
	}
	connector, err := driver.NewConnector(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pool := sql.OpenDB(connector)
	pool.SetMaxOpenConns(1)
	pool.SetMaxIdleConns(1)
	t.Cleanup(func() { pool.Close(); peer.done.Wait() })
	return pool, peer
}

func (p *sessionPeer) serve(c net.Conn, n int) {
	c.SetDeadline(time.Now().Add(10 * time.Second))
	send := func(seq byte, body string) { _, _ = c.Write(append([]byte{byte(len(body)), 0, 0, seq}, body...)) }
	read := func() string {
		var header [4]byte
		if _, err := io.ReadFull(c, header[:]); err != nil {
			return ""
		}
		size := int(header[0]) + int(header[1])<<8 + int(header[2])<<16
		buf := make([]byte, size)
		if _, err := io.ReadFull(c, buf); err != nil {
			return ""
		}
		return string(buf)
	}
	// Protocol 4.1 greeting, no credentials or external sockets.
	send(0, "\x0a5.7.25-OceanBase_CE-v4.4.2.1\x00\x01\x00\x00\x00"+
		"12345678\x00\x0d\x82\x2d\x02\x00\x08\x00\x15"+strings.Repeat("\x00", 10)+
		"123456789012\x00mysql_native_password\x00")
	if read() == "" {
		return
	}
	const ok = "\x00\x00\x00\x02\x00\x00\x00"
	send(2, ok)
	for {
		packet := read()
		if len(packet) < 2 || packet[0] != 3 {
			return
		} // COM_QUERY
		query := packet[1:]
		if strings.HasPrefix(query, "SET ") && strings.Contains(query, "collation_connection") {
			vars := strings.Split(query[4:], ", ")
			slices.Sort(vars) // driver iterates over a map
			query = "SET " + strings.Join(vars, ", ")
		}
		p.mu.Lock()
		p.traces[n] = append(p.traces[n], query)
		p.mu.Unlock()
		if n == 0 && query == p.fault {
			close(p.arrived)
			switch query {
			case p.variables:
				send(1, "\xff\xf9\x04#HY000session configuration rejected")
			case "DO 2":
				read() // no response until cancellation closes this connection
			case "DO 3":
				send(1, ok) // acknowledged, then disconnected while idle
			}
			return // No response for a lost COMMIT acknowledgement.
		}
		send(1, ok)
	}
}

const sessionVariables = "SET collation_connection = 'utf8mb4_0900_bin', time_zone = 'Asia/Shanghai', transaction_isolation = 'READ-COMMITTED'"

func (p *sessionPeer) check(t *testing.T, pool *sql.DB, commands ...[]string) {
	t.Helper()
	if stats := pool.Stats(); stats.InUse != 0 || stats.Idle != 1 {
		t.Fatalf("pool did not release its only slot: %+v", stats)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.traces) != len(commands) {
		t.Fatalf("unexpected physical connections: %v", p.traces)
	}
	for i, cmd := range commands {
		want := append([]string{"SET NAMES utf8mb4", p.variables}, cmd...)
		if !slices.Equal(p.traces[i], want) {
			t.Fatalf("connection %d: got %q, want %q", i, p.traces[i], want)
		}
	}
}

func TestPlatformSessionLifecycle(t *testing.T) {
	for _, provider := range []string{"mysql", "oceanbase"} {
		t.Run(provider, func(t *testing.T) { checkPlatformSessionLifecycle(t, provider) })
	}
}

func checkPlatformSessionLifecycle(t *testing.T, provider string) {
	ctx := t.Context()
	t.Run("reuse_after_rollback_and_commit", func(t *testing.T) {
		pool, peer := sessionPool(t, provider, "")
		tx, err := pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		tx, err = pool.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		peer.check(t, pool, []string{"SET TRANSACTION ISOLATION LEVEL REPEATABLE READ", "START TRANSACTION READ ONLY", "ROLLBACK", "START TRANSACTION", "COMMIT"})
	})
	t.Run("transaction_context_canceled", func(t *testing.T) {
		pool, peer := sessionPool(t, provider, "")
		owner, cancel := context.WithCancel(ctx)
		defer cancel()
		tx, err := pool.BeginTx(owner, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(owner, "DO 5"); err != nil {
			t.Fatal(err)
		}
		cancel()
		// The only slot remains occupied until database/sql rolls back.
		wait, stop := context.WithTimeout(ctx, 3*time.Second)
		defer stop()
		if _, err := pool.ExecContext(wait, "DO 1"); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); !errors.Is(err, sql.ErrTxDone) {
			t.Fatalf("old transaction reused: %v", err)
		}
		peer.check(t, pool, []string{"START TRANSACTION", "DO 5", "ROLLBACK", "DO 1"})
	})
	t.Run("pool_deadline", func(t *testing.T) {
		pool, peer := sessionPool(t, provider, "")
		conn, err := pool.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		wait, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		if _, err := pool.ExecContext(wait, "DO 99"); !errors.Is(err, context.DeadlineExceeded) || pool.Stats().WaitCount != 1 {
			t.Fatalf("wait=%v stats=%+v", err, pool.Stats())
		}
		if err := conn.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.ExecContext(ctx, "DO 1"); err != nil {
			t.Fatal(err)
		}
		peer.check(t, pool, []string{"DO 1"})
	})
	for _, name := range []string{"cancel_running", "deadline_running"} {
		t.Run(name, func(t *testing.T) {
			pool, peer := sessionPool(t, provider, "DO 2")
			tx, err := pool.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			limit := 5 * time.Second
			want := context.Canceled
			if name == "deadline_running" {
				limit = 250 * time.Millisecond
				want = context.DeadlineExceeded
			}
			active, cancel := context.WithTimeout(ctx, limit)
			defer cancel()
			result := make(chan error, 1)
			go func() { _, err := tx.ExecContext(active, "DO 2"); result <- err }()
			select {
			case <-peer.arrived:
				if name == "cancel_running" {
					cancel()
				}
			case err := <-result:
				t.Fatalf("statement did not block: %v", err)
			case <-active.Done():
				t.Fatal("command did not reach the driver peer")
			}
			if err := <-result; !errors.Is(err, want) {
				t.Fatalf("statement error=%v, want %v", err, want)
			}
			_ = tx.Rollback() // terminal even when the socket is already closed
			if err := tx.Commit(); !errors.Is(err, sql.ErrTxDone) {
				t.Fatalf("old transaction reused: %v", err)
			}
			if _, err := pool.ExecContext(ctx, "DO 1"); err != nil {
				t.Fatal(err)
			}
			peer.check(t, pool, []string{"START TRANSACTION", "DO 2"}, []string{"DO 1"})
		})
	}
	t.Run("pinned_writer_after_disconnect", func(t *testing.T) {
		// Match the cluster probe: a canceled query ends the underlying
		// connection. A stale writer must not borrow a new physical session.
		pool, peer := sessionPool(t, provider, "DO 2")
		held, err := pool.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Close()
		tx, err := held.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		wait, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		go func() {
			select {
			case <-peer.arrived:
				cancel()
			case <-wait.Done():
			}
		}()
		var ignored int
		if err := tx.QueryRowContext(wait, "DO 2").Scan(&ignored); !errors.Is(err, context.Canceled) {
			t.Fatalf("query interruption: %v", err)
		}
		_ = tx.Rollback()
		if _, err := held.ExecContext(ctx, "DO 4"); !errors.Is(err, sqldriver.ErrBadConn) && !errors.Is(err, sql.ErrConnDone) {
			t.Fatalf("stale writer: %v", err)
		}
		next, stop := context.WithTimeout(ctx, 3*time.Second)
		defer stop()
		if _, err := pool.ExecContext(next, "DO 1"); err != nil {
			t.Fatal(err)
		}
		peer.check(t, pool, []string{"START TRANSACTION", "DO 2"}, []string{"DO 1"})
	})
	t.Run("stale_idle", func(t *testing.T) {
		pool, peer := sessionPool(t, provider, "DO 3")
		if _, err := pool.ExecContext(ctx, "DO 3"); err != nil {
			t.Fatal(err)
		}
		peer.done.Wait()
		if _, err := pool.ExecContext(ctx, "DO 1"); err != nil {
			t.Fatal(err)
		}
		peer.check(t, pool, []string{"DO 3"}, []string{"DO 1"})
	})
	t.Run("commit_response_lost", func(t *testing.T) {
		pool, peer := sessionPool(t, provider, "COMMIT")
		tx, err := pool.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, "DO 4"); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err == nil {
			t.Fatal("lost reply treated as success")
		}
		if _, err := pool.ExecContext(ctx, "DO 1"); err != nil {
			t.Fatal(err)
		}
		peer.check(t, pool, []string{"START TRANSACTION", "DO 4", "COMMIT"}, []string{"DO 1"})
	})
	t.Run("reject_partial_initialization", func(t *testing.T) {
		pool, peer := sessionPool(t, provider, sessionVariables)
		var denied *driver.MySQLError
		if _, err := pool.ExecContext(ctx, "DO 99"); !errors.As(err, &denied) || denied.Number != 1273 {
			t.Fatalf("session initialization: %v", err)
		}
		if _, err := pool.ExecContext(ctx, "DO 1"); err != nil {
			t.Fatal(err)
		}
		peer.check(t, pool, nil, []string{"DO 1"})
	})
}
