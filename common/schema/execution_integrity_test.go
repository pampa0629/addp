package schema

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	parentInsert = "INSERT INTO task_executions (execution_id,tenant_id,module,task_type,status,trigger_type,created_at,updated_at) VALUES (?,7,'meta','scan','success','manual',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)"
	parentDelete = "DELETE FROM task_executions WHERE execution_id=?"
	childInsert  = "INSERT INTO execution_events (execution_id,tenant_id,module,task_type,attempt,occurred_at,kind,counters) VALUES (?,7,'meta','scan',1,CURRENT_TIMESTAMP,'progress','{}')"
)

// CheckExecutionReferences is shared by the MySQL and OceanBase disposable
// gates. Use database/sql so GORM's TranslateError cannot hide the errno.
func CheckExecutionReferences(t *testing.T, writer, reader *gorm.DB) {
	t.Helper()
	runExecutionReferences(t, writer, reader, func(err error) int {
		var e *mysql.MySQLError
		if errors.As(err, &e) {
			return int(e.Number)
		}
		return 0
	})
}

func runExecutionReferences(t *testing.T, writer, reader *gorm.DB, code func(error) int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	reserve := func(db *gorm.DB) *sql.Conn {
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		c, err := pool.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	a, b := reserve(writer), reserve(reader)
	exec := func(t *testing.T, c *sql.Conn, q, id string, want int) {
		t.Helper()
		result, err := c.ExecContext(ctx, q, id)
		if (err != nil) != (want != 0) || code(err) != want {
			t.Fatalf("%s: want errno %d, got %v", q, want, err)
		}
		if err == nil {
			requireOne(t, result)
		}
	}
	counts := func(t *testing.T, id string, parents, children int) {
		t.Helper()
		for _, c := range []*sql.Conn{a, b} {
			var p, n int
			err := c.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM task_executions WHERE execution_id=?),(SELECT COUNT(*) FROM execution_events WHERE execution_id=?)", id, id).Scan(&p, &n)
			if err != nil || p != parents || n != children {
				t.Fatalf("%s parent/child=%d/%d want %d/%d: %v", id, p, n, parents, children, err)
			}
		}
	}
	// The generated cleanup key is unique only for the same parent and
	// module. Unrelated owners and ordinary tasks remain independent.
	tx, err := a.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	parentID := uuid.NewString()
	for _, item := range []struct {
		module, kind string
		want         int
	}{
		{"meta", "cleanup_executor", 0}, {"meta", "cleanup_executor", 1062},
		{"manager", "cleanup_executor", 0}, {"meta", "scan", 0}, {"meta", "scan", 0},
	} {
		result, err := tx.ExecContext(ctx, `INSERT INTO task_executions
	   (execution_id,tenant_id,module,task_type,parent_execution_id,status,trigger_type,created_at,updated_at)
	   VALUES (?,7,?,?,?,'success','manual',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`,
			uuid.NewString(), item.module, item.kind, parentID)
		if code(err) != item.want || (err != nil) != (item.want != 0) {
			t.Fatalf("generated key %+v: %v", item, err)
		}
		if err == nil {
			requireOne(t, result)
		}
	}
	// A complete authorization may be used by only one execution.
	for _, want := range []int{0, 1062} {
		r, err := tx.ExecContext(ctx, `INSERT INTO task_executions
		(execution_id,tenant_id,module,task_type,parent_execution_id,status,trigger_type,
		 actor_principal_id,actor_tenant_membership_id,issued_authorization_version,
		 execution_authorization_id,authorization_expires_at,created_at,updated_at)
		VALUES (?,7,'meta','scan',?,'success','manual',1,2,3,4,
		 '2026-01-02 00:00:00','2026-01-01 00:00:00','2026-01-01 00:00:00')`, uuid.NewString(), parentID)
		if code(err) != want || (err != nil) != (want != 0) {
			t.Fatalf("authorization reuse: expected errno %d, got %v", want, err)
		}
		if err == nil {
			requireOne(t, r)
		}
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := b.QueryRowContext(ctx, "SELECT COUNT(*) FROM task_executions WHERE parent_execution_id=?", parentID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("rollback left %d children: %v", left, err)
	}

	control := uuid.NewString()
	exec(t, a, childInsert, control, 1452)
	exec(t, a, parentInsert, control, 0)
	exec(t, b, parentInsert, control, 1062)
	exec(t, a, childInsert, control, 0)
	for _, q := range []string{
		"UPDATE task_executions SET status='unknown' WHERE execution_id=?",
		"UPDATE task_executions SET trigger_type='unknown' WHERE execution_id=?",
		"UPDATE task_executions SET actor_principal_id=1 WHERE execution_id=?",
		"UPDATE execution_events SET attempt=0 WHERE execution_id=?",
		"UPDATE execution_events SET tenant_id=0 WHERE execution_id=?",
		"UPDATE execution_events SET kind='unknown' WHERE execution_id=?",
	} {
		exec(t, b, q, control, 3819)
	}
	counts(t, control, 1, 1)
	completed := 0
	for _, firstDelete := range []bool{true, false} {
		for _, commit := range []bool{true, false} {
			t.Run(fmt.Sprintf("delete_first_%t_commit_%t", firstDelete, commit), func(t *testing.T) {
				id := uuid.NewString()
				exec(t, a, parentInsert, id, 0)
				exec(t, a, childInsert, id, 0)
				counts(t, id, 1, 1)
				first, second := childInsert, parentDelete
				if firstDelete {
					first, second = parentDelete, childInsert
				}
				err := raceReferenceWrites(ctx, t, a, b, id, first, second, commit)
				if firstDelete && commit {
					if code(err) != 1452 {
						t.Fatalf("post-delete insert must be rejected by FK, got %v", err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
				if firstDelete && !commit {
					// The rollback restores the first event, then the second is committed.
					counts(t, id, 1, 2)
					exec(t, b, parentDelete, id, 0)
				}
				counts(t, id, 0, 0)
				counts(t, control, 1, 1)
				completed++
			})
		}
	}
	if completed != 4 {
		t.Errorf("completed %d of 4 reference write orderings", completed)
	}
	exec(t, b, parentDelete, control, 0)
	counts(t, control, 0, 0)
}

func requireOne(t *testing.T, r sql.Result) {
	t.Helper()
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("affected rows=%d: %v", n, err)
	}
}

// Start from two reserved sessions. Prepare the second statement before
// starting the overlap window so pool checkout and prepare cannot mimic a wait.
func raceReferenceWrites(ctx context.Context, t *testing.T, a, b *sql.Conn, id, first, second string, commit bool) error {
	t.Helper()
	stmt, err := b.PrepareContext(ctx, second)
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	tx, err := a.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	r, err := tx.ExecContext(ctx, first, id)
	if err != nil {
		t.Fatal(err)
	}
	requireOne(t, r)
	started, done := make(chan struct{}), make(chan error, 1)
	go func() {
		close(started)
		result, err := stmt.ExecContext(ctx, id)
		if err == nil {
			var n int64
			n, err = result.RowsAffected()
			if err == nil && n != 1 {
				err = fmt.Errorf("second write affected %d rows", n)
			}
		}
		done <- err
	}()
	<-started
	select {
	case err := <-done:
		t.Fatalf("second statement completed before first resolved: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if commit {
		err = tx.Commit()
	} else {
		err = tx.Rollback()
	}
	if err != nil {
		t.Fatal(err)
	}
	return <-done
}
