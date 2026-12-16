package databasetest

import (
	"context"
	"database/sql"
	"io"
	"testing"

	"gorm.io/gorm"
)

// LoseCommitReply intercepts only the nth commit of a sequential test session.
// Other sessions (in particular the independent reader) keep the original pool.
func LoseCommitReply(t testing.TB, db *gorm.DB, nth int, durable bool) *gorm.DB {
	t.Helper()
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	fault := &lostReplyPool{DB: pool, nth: nth, durable: durable}
	t.Cleanup(func() {
		if fault.commits != nth {
			t.Errorf("expected %d commits including the lost reply, got %d", nth, fault.commits)
		}
	})
	session := db.WithContext(t.Context())
	session.Statement.ConnPool = fault
	return session
}

// Return the same transport failure on either side of the commit boundary.
// Only the outer transaction is intercepted. All SQL and savepoints are real.
type lostReplyPool struct {
	*sql.DB
	durable bool
	commits int
	nth     int
}

func (p *lostReplyPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := p.DB.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &lostReplyTx{tx, p}, nil
}

type lostReplyTx struct {
	*sql.Tx
	pool *lostReplyPool
}

func (tx *lostReplyTx) Commit() error {
	tx.pool.commits++
	if tx.pool.commits != tx.pool.nth {
		return tx.Tx.Commit()
	}
	end := tx.Tx.Rollback
	if tx.pool.durable {
		end = tx.Tx.Commit
	}
	if err := end(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}
