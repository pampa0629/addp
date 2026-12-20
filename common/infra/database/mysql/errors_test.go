package mysql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/addp/common/infra/database"
	mysql "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestPlatformErrorTranslation(t *testing.T) {
	d, err := Dialector(database.Config{DBName: "common"})
	if err != nil {
		t.Fatal(err)
	}
	translate := func(err error) error {
		db := &gorm.DB{Config: &gorm.Config{Dialector: d, TranslateError: true}}
		return db.AddError(err)
	}
	for _, tc := range []struct {
		number   uint16
		state    string
		category error
	}{
		{1062, "23000", gorm.ErrDuplicatedKey},
		{1451, "23000", gorm.ErrForeignKeyViolated},
		{1452, "23000", gorm.ErrForeignKeyViolated},
		{1048, "23000", nil}, // Same SQLSTATE as the conflicts above.
		{3819, "HY000", nil},
		{1644, "45000", nil},
		{1205, "HY000", nil},
		{1213, "40001", nil},
		{3572, "HY000", nil},
	} {
		t.Run(fmt.Sprint(tc.number), func(t *testing.T) {
			raw := &mysql.MySQLError{Number: tc.number, SQLState: [5]byte([]byte(tc.state)),
				Message: "Duplicate entry 'private-value' for key 'uq_test'\n[10.0.0.1:2882]"}
			for _, input := range []error{raw, fmt.Errorf("statement: %w", raw)} {
				if got := (&gorm.DB{Config: &gorm.Config{Dialector: d}}).AddError(input); got != input {
					t.Fatal("translation disabled but input changed")
				}
				got := translate(input)
				var diagnostic *mysql.MySQLError
				if !errors.As(got, &diagnostic) || diagnostic != raw || !errors.Is(got, input) ||
					diagnostic.Number != tc.number || string(diagnostic.SQLState[:]) != tc.state {
					t.Fatalf("lost driver diagnostic or wrapper for %T", input)
				}
				if tc.category == nil {
					if got != input {
						t.Fatal("unmapped driver error changed")
					}
					continue
				}
				if !errors.Is(got, tc.category) || got.Error() != tc.category.Error() {
					t.Fatal("wrong GORM category or exposed driver detail")
				}
				if translate(got) != got {
					t.Fatal("already translated error wrapped twice")
				}
			}
		})
	}
}

func TestPlatformErrorTranslationKeepsAmbiguousFailures(t *testing.T) {
	d, err := Dialector(database.Config{DBName: "common"})
	if err != nil {
		t.Fatal(err)
	}
	translator := d.(gorm.ErrorTranslator)
	duplicate := &mysql.MySQLError{Number: 1062}
	for _, input := range []error{
		nil, gorm.ErrRecordNotFound, context.Canceled, context.DeadlineExceeded,
		driver.ErrBadConn, mysql.ErrInvalidConn, io.EOF, fmt.Errorf("commit: %w", io.ErrUnexpectedEOF),
		errors.New("Error 1062 (23000): Duplicate entry"), errors.Join(duplicate, io.ErrUnexpectedEOF),
		fmt.Errorf("transaction: %w", errors.Join(context.DeadlineExceeded, duplicate)),
	} {
		got := translator.Translate(input)
		if got != input || errors.Is(got, gorm.ErrDuplicatedKey) || errors.Is(got, gorm.ErrForeignKeyViolated) {
			t.Fatalf("changed non-conflict or ambiguous failure %T", input)
		}
	}
}

// Exercise GORM's actual begin/exec/commit callbacks without a database.
// Only the transport result is injected. A lost COMMIT reply says nothing
// about durability, so neither rollback nor success may be inferred from it.
type faultPool struct {
	gorm.ConnPool
	tx     faultTx
	begins int
}

type faultTx struct {
	gorm.ConnPool
	statementErr, commitErr    error
	writes, commits, rollbacks int
}

func (p *faultPool) BeginTx(context.Context, *sql.TxOptions) (gorm.ConnPool, error) {
	p.begins++
	return &p.tx, nil
}

func (tx *faultTx) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	tx.writes++
	return driver.RowsAffected(1), tx.statementErr
}

func (tx *faultTx) Commit() error {
	tx.commits++
	return tx.commitErr
}

func (tx *faultTx) Rollback() error {
	tx.rollbacks++
	if tx.commits != 0 {
		return sql.ErrTxDone
	}
	return nil
}

func TestPlatformTransactionErrors(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		statementErr, commitErr error
	}{
		{"lock_wait", &mysql.MySQLError{Number: 1205}, nil},
		{"deadlock", &mysql.MySQLError{Number: 1213}, nil},
		{"cancelled", context.Canceled, nil},
		{"commit_reply_lost", nil, io.ErrUnexpectedEOF},
		{"commit_timeout", nil, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := Dialector(database.Config{DBName: "common"})
			if err != nil {
				t.Fatal(err)
			}
			pool := &faultPool{tx: faultTx{statementErr: tc.statementErr, commitErr: tc.commitErr}}
			dialect := d.(*platformDialector)
			dialect.Conn = pool
			dialect.SkipInitializeWithVersion = true
			db, err := gorm.Open(d, &gorm.Config{TranslateError: true, DisableAutomaticPing: true, Logger: logger.Discard})
			if err != nil {
				t.Fatal(err)
			}
			got := db.Transaction(func(tx *gorm.DB) error {
				return tx.Exec("UPDATE task_executions SET progress=? WHERE id=?", 1, 7).Error
			})
			want, commits := tc.statementErr, 0
			if tc.commitErr != nil {
				want, commits = tc.commitErr, 1
			} else if pool.tx.rollbacks != 1 {
				t.Fatalf("statement failure: rollbacks=%d", pool.tx.rollbacks)
			}
			if got != want || pool.begins != 1 || pool.tx.writes != 1 || pool.tx.commits != commits {
				t.Fatalf("got %v; begin=%d write=%d commit=%d", got, pool.begins, pool.tx.writes, pool.tx.commits)
			}
		})
	}
}
