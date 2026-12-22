package iam

import (
	"testing"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDevelopClaimParentBoundary(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if err := db.Exec(q, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	token, parent, child := uuid.New(), uuid.New(), uuid.New()
	attempt := 2
	a := &ExecutionAuthorization{ID: 11, ExecutionID: child, TenantID: 1, ActorPrincipalID: 4, TenantMembershipID: 5, IssuedAuthorizationVersion: 6, SourceExecutionAttempt: &attempt, SourceExecutionLeaseToken: &token}
	const insert = `INSERT INTO common.task_executions (
 execution_id, parent_execution_id, tenant_id, module, task_type, status,
 execution_authorization_id, attempt, lease_token, lease_expires_at,
 actor_principal_id, actor_tenant_membership_id, issued_authorization_version,
 trigger_type, created_at, updated_at
 ) VALUES (?,?,1,?,?,'running',?,?,?,?,4,5,6,'manual',?,?)`
	exec(insert, parent, nil, "orchestrator", "workflow", 10, 1, nil, now.Add(time.Second), now, now)
	exec(insert, child, parent, "develop", "query", 11, 2, token, now.Add(time.Minute), now, now)
	check := func(at time.Time, want time.Time) {
		t.Helper()
		got, err := NewRepository(db).DevelopClaimDeadline(t.Context(), a, attempt, token.String(), []string{execution.TaskTypeQuery}, at)
		if !got.Equal(want) || (err != nil) != want.IsZero() {
			t.Fatalf("deadline=%v error=%v want %v", got, err, want)
		}
	}
	check(now, now.Add(time.Second))
	check(now.Add(time.Second), time.Time{})
	exec("UPDATE common.task_executions SET lease_expires_at=? WHERE execution_id=?", now.Add(time.Hour), parent)
	check(now, now.Add(time.Minute))
	exec("UPDATE common.task_executions SET actor_principal_id=7 WHERE execution_id=?", parent)
	check(now, time.Time{})
	exec("UPDATE common.task_executions SET parent_execution_id=NULL WHERE execution_id=?", child)
	check(now, time.Time{})
}
