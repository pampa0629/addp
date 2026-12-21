package schema_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/addp/common/infra/database"
	"github.com/addp/common/repository"
	"github.com/addp/common/schema"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

// Use the already installed revision. Only the verifier may run, never DDL.
// The zero-wait peer uses the deployed lock name independently of the owner.
func checkMigrationLock(t *testing.T, owner, peer *gorm.DB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	check := func(db *gorm.DB, verify func(*gorm.DB) error) error {
		return schema.MigrateMySQLVerified(db.WithContext(ctx), "common", schema.CommonVersion, func(*gorm.DB) error {
			t.Fatal("unexpected reapplication of Common DDL")
			return nil
		}, verify)
	}
	visits := 0
	err := check(owner, func(tx *gorm.DB) error {
		visits++
		var id uint64
		if err := tx.Raw("SELECT CONNECTION_ID()").Row().Scan(&id); err != nil {
			return err
		}
		return peer.WithContext(ctx).Connection(func(other *gorm.DB) error {
			conn := other.Statement.ConnPool.(*sql.Conn)
			const name = "SHA2(CONCAT('addp.schema/', DATABASE(), '/', ?), 256)"
			acquired, err := database.AcquireSessionLock(ctx, conn, "SELECT GET_LOCK("+name+", 0)", "common")
			if err != nil {
				return err
			}
			if acquired {
				defer database.ReleaseSessionLock(conn, "SELECT RELEASE_LOCK("+name+")", "common", 2*time.Second)
				return errors.New("other node acquired the active migration lock")
			}
			t.Logf("migration holder=%d peer busy", id)
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := check(peer, func(*gorm.DB) error { visits++; return nil }); err != nil || visits != 2 {
		t.Fatalf("migration handoff visits=%d: %v", visits, err)
	}
}

// Cancel a blocked statement to close the holder's socket, without KILL or
// any administrative privileges. The other transaction owns a fixture row.
func disconnectHolder(ctx context.Context, holder *sql.Conn, peer *gorm.DB) error {
	return peer.WithContext(ctx).Transaction(func(blocker *gorm.DB) error {
		const lockRow = "SELECT label FROM string_order_probe WHERE shard=0 AND seq=0 FOR UPDATE"
		var value string
		if err := blocker.Raw(lockRow).Row().Scan(&value); err != nil {
			return err
		}
		tx, err := holder.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		wait, stop := context.WithTimeout(ctx, 500*time.Millisecond)
		defer stop()
		err = tx.QueryRowContext(wait, lockRow).Scan(&value)
		if !errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("expected holder statement deadline, got %v", err)
		}
		return nil
	})
}

// A lost peer connection before entering the callback is a gap in the
// observation series. No claim about lock ownership follows from it.
var errLockObservationDisconnected = errors.New("peer disconnected before writer callback")

// A false result with no error means the peer saw a busy lock.
type trySuccessor func() (bool, error)

// Observe an actual non-idempotent write, not just the number of successful
// callbacks. No retry of either writer is allowed, even on ambiguous errors.
func checkLockHandoff(ctx context.Context, owner, peer *gorm.DB, transition func(*sql.Conn, trySuccessor) error) (string, error) {
	const key = "common.lock-handoff"
	const row = " WHERE shard=3 AND seq=0 AND tenant_id=7"
	const write = "UPDATE string_order_probe SET label=CONCAT(label,'!')" + row
	const read = "SELECT label FROM string_order_probe" + row
	var before, after string
	if err := peer.WithContext(ctx).Raw(read).Row().Scan(&before); err != nil {
		return "", err
	}
	winner := ""
	err := repository.WithSessionLock(ctx, owner, key, func(held *sql.Conn) error {
		if err := repository.WithSessionLock(ctx, peer, key, func(*sql.Conn) error { return errors.New("two simultaneous lock holders before transition") }); err != nil {
			return err
		}
		probe := func() (bool, error) {
			if winner != "" {
				return true, nil
			}
			entered := false
			err := repository.WithSessionLock(ctx, peer, key, func(next *sql.Conn) error {
				entered = true
				if _, err := held.ExecContext(ctx, write); !errors.Is(err, driver.ErrBadConn) && !errors.Is(err, sql.ErrConnDone) {
					return fmt.Errorf("old writer not fenced after takeover: %v", err)
				}
				winner = "successor"
				_, err := next.ExecContext(ctx, write)
				return err
			})
			if !entered && (errors.Is(err, mysql.ErrInvalidConn) || errors.Is(err, driver.ErrBadConn) || errors.Is(err, sql.ErrConnDone)) {
				return false, errors.Join(errLockObservationDisconnected, err)
			}
			return winner != "", err
		}
		if err := transition(held, probe); err != nil {
			return err
		}
		if taken, err := probe(); err != nil || taken {
			return err
		}
		winner = "original"
		_, err := held.ExecContext(ctx, write)
		return err
	})
	if err != nil {
		return "", err
	}
	if winner == "" {
		return "", errors.New("initial writer skipped")
	}
	// Both lock paths must end with the key available to another session.
	verified := false
	verifier := peer
	if winner == "successor" {
		verifier = owner
	}
	err = repository.WithSessionLock(ctx, verifier, key, func(conn *sql.Conn) error {
		verified = true
		return conn.QueryRowContext(ctx, read).Scan(&after)
	})
	if err != nil {
		return "", err
	}
	if !verified || after != before+"!" {
		return "", fmt.Errorf("handoff winner=%s verified=%t before=%q after=%q", winner, verified, before, after)
	}
	return winner, nil
}
