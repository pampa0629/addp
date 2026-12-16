package schema

import (
	"errors"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// CheckMySQLExecutionErrors runs against the installed tables with an existing
// pending execution. Use a separate transaction for each deliberate failure.
func CheckMySQLExecutionErrors(t *testing.T, db *gorm.DB, id string) {
	t.Helper()
	session := db.Session(&gorm.Session{NewDB: true, Context: t.Context()})
	session.Config.TranslateError = true
	const task = "INSERT INTO common.task_executions (execution_id,tenant_id,module,task_type,status,trigger_type,created_at,updated_at) VALUES (?,7,'meta','scan','pending','manual',NOW(6),NOW(6))"
	const orphan = "INSERT INTO common.execution_events (execution_id,tenant_id,module,task_type,attempt,occurred_at,kind,counters) VALUES (?,7,'meta','scan',1,NOW(6),'started',JSON_OBJECT())"
	for _, tc := range []struct {
		name, statement, key string
		number               uint16
		state                string
		category             error
	}{
		{"duplicate", task, id, 1062, "23000", gorm.ErrDuplicatedKey},
		{"missing_parent", orphan, uuid.NewString(), 1452, "23000", gorm.ErrForeignKeyViolated},
		{"null", "UPDATE common.task_executions SET tenant_id=NULL WHERE execution_id=?", id, 1048, "23000", nil},
		{"check", "UPDATE common.task_executions SET status='invalid' WHERE execution_id=?", id, 3819, "HY000", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := session.Begin()
			if tx.Error != nil {
				t.Fatal(tx.Error)
			}
			err := tx.Exec(tc.statement, tc.key).Error
			if rollbackErr := tx.Rollback().Error; rollbackErr != nil {
				t.Fatal(rollbackErr)
			}
			var e *mysql.MySQLError
			if !errors.As(err, &e) {
				t.Fatalf("expected driver diagnostic %d, got %T", tc.number, err)
			}
			t.Logf("errno=%d SQLSTATE=%s", e.Number, e.SQLState[:])
			if e.Number != tc.number || string(e.SQLState[:]) != tc.state {
				t.Fatalf("want errno=%d SQLSTATE=%s", tc.number, tc.state)
			}
			if tc.category == nil {
				if err != e {
					t.Fatal("unexpected translation of unclassified constraint")
				}
			} else if !errors.Is(err, tc.category) || err.Error() != tc.category.Error() {
				t.Fatal("expected only the GORM category in formatted output")
			}
		})
	}
}
