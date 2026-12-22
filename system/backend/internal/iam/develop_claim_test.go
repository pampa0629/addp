package iam

import (
	"testing"
	"time"

	"github.com/addp/common/execution"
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
	pool.SetMaxOpenConns(1)
	exec := func(q string, args ...any) {
		t.Helper()
		if err := db.Exec(q, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec("ATTACH DATABASE ':memory:' AS common")
	exec(`CREATE TABLE common.task_executions (execution_id text, parent_execution_id text, tenant_id integer, module text, task_type text, status text, execution_authorization_id integer, attempt integer, lease_token text, lease_expires_at datetime, actor_principal_id integer, actor_tenant_membership_id integer, issued_authorization_version integer)`)
	now := time.Now().UTC().Truncate(time.Second)
	token, parent, child := uuid.New(), uuid.New(), uuid.New()
	attempt := 2
	a := &ExecutionAuthorization{ID: 11, ExecutionID: child, TenantID: 1, ActorPrincipalID: 4, TenantMembershipID: 5, IssuedAuthorizationVersion: 6, SourceExecutionAttempt: &attempt, SourceExecutionLeaseToken: &token}
	exec("INSERT INTO common.task_executions VALUES (?,NULL,1,'orchestrator','workflow','running',10,1,NULL,?,4,5,6)", parent, now.Add(time.Second))
	exec("INSERT INTO common.task_executions VALUES (?,?,1,'develop','query','running',11,2,?,?,4,5,6)", child, parent, token, now.Add(time.Minute))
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
