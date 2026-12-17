package repository

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/addp/common/infra/database/databasetest"
	"github.com/addp/quality/internal/models"
	"github.com/google/uuid"
)

func TestQualityPlanCommitRecovery(t *testing.T) {
	for _, outcome := range []string{"rolled_back", "committed"} {
		t.Run(outcome, func(t *testing.T) {
			durable := outcome == "committed"
			ctx := t.Context()
			db := newPlanDeletionRepositoryTestDB(t)
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { pool.Close() })
			repo := NewPlanRepository(db)
			fault := func() *PlanRepository { return NewPlanRepository(databasetest.LoseCommitReply(t, db, 1, durable)) }
			plan := createPlanRepositoryTestTask(t, db, 9)
			now := qualityEventDatabaseTime(t, db)
			parent := newQualityRepositoryTestExecution(uuid.NewString(), 9, now)
			parent.Module = execution.ModuleOrchestrator
			parent.Source = parent.Module
			parent.Status = execution.ExecutionStatusRunning
			if err := db.Create(parent).Error; err != nil {
				t.Fatal(err)
			}
			child := newQualityRepositoryTestExecution(uuid.NewString(), 9, now)
			child.MaxAttempts = 2
			child.Source = execution.ModuleOrchestrator
			child.ParentExecutionID = &parent.ExecutionID
			if _, err := repo.CreateExecution(ctx, plan.ID, 9, child, models.PlanRunRequest{}); err != nil {
				t.Fatal(err)
			}
			check := func(status string, attempt int, ref int64, kinds ...string) {
				t.Helper()
				var owner models.QualityPlan
				if err := db.First(&owner, plan.ID).Error; err != nil || owner.LastExecutionStatus != status || owner.LastExecutionID != child.ExecutionID {
					t.Fatalf("plan and execution differ: %s %v", owner.LastExecutionStatus, err)
				}
				row, err := execution.NewTaskExecutionRepository(db).GetByExecutionID(ctx, child.ExecutionID, 9)
				if err != nil || row.Status != status || row.Attempt != attempt || row.ParentExecutionID == nil || *row.ParentExecutionID != parent.ExecutionID ||
					row.ActorPrincipalID == nil || *row.ActorPrincipalID != 1 || row.ActorTenantMembershipID == nil || *row.ActorTenantMembershipID != 1 || row.IssuedAuthorizationVersion == nil || *row.IssuedAuthorizationVersion != 1 {
					t.Fatalf("child or actor changed: %v", err)
				}
				if ref == 0 && (row.ExecutionAuthorizationID != nil || row.AuthorizationExpiresAt != nil) ||
					ref != 0 && (row.ExecutionAuthorizationID == nil || *row.ExecutionAuthorizationID != ref || row.AuthorizationExpiresAt == nil || !row.AuthorizationExpiresAt.Equal(now.Add(time.Hour))) {
					t.Fatalf("expected authorization reference %d", ref)
				}
				assertQualityEventKinds(t, db, child.ExecutionID, kinds...)
				var issues []models.Issue
				if err := db.Where("tenant_id=? AND plan_id=?", 9, plan.ID).Find(&issues).Error; err != nil {
					t.Fatal(err)
				}
				if status == "success" {
					if len(issues) != 1 || issues[0].ExecutionID != child.ExecutionID || issues[0].LastExecutionID != child.ExecutionID || issues[0].Version != 1 {
						t.Fatalf("expected one original issue, got %d", len(issues))
					}
				} else if len(issues) != 0 {
					t.Fatal("issue escaped before completion")
				}
			}
			claim := func(worker string, attempt int) execution.Lease {
				t.Helper()
				row, task, err := repo.ClaimPendingExecution(ctx, worker, time.Minute)
				if err != nil || row == nil || task == nil || task.ID != plan.ID || row.ExecutionID != child.ExecutionID || row.Attempt != attempt {
					t.Fatalf("claim %d: %v", attempt, err)
				}
				lease, err := execution.LeaseFromExecution(*row)
				if err != nil {
					t.Fatal(err)
				}
				return lease
			}
			first := claim("first", 1)
			auth := func(id int64) map[string]any { return qualityTestAuthorization(id, now.Add(time.Hour)) }
			if err := repo.AttachExecutionAuthorization(ctx, first, auth(41)); err != nil {
				t.Fatal(err)
			}
			if err := db.Model(child).Update("lease_expires_at", now.Add(-time.Minute)).Error; err != nil {
				t.Fatal(err)
			}
			if err := fault().RecoverExpiredExecutions(ctx); !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("recovery reply: %v", err)
			}
			if durable {
				check("pending", 1, 0, "started")
			} else {
				check("running", 1, 41, "started")
			}
			if err := repo.RecoverExpiredExecutions(ctx); err != nil {
				t.Fatal(err)
			}
			check("pending", 1, 0, "started")
			current := claim("second", 2)
			if current.Token == first.Token {
				t.Fatal("lease token reused")
			}
			if err := repo.RenewLease(ctx, first, time.Hour); !errors.Is(err, commonapi.ErrConflict) {
				t.Fatalf("late renewal: %v", err)
			}
			if err := repo.AttachExecutionAuthorization(ctx, first, auth(41)); !errors.Is(err, commonapi.ErrConflict) {
				t.Fatalf("old attempt restored authorization: %v", err)
			}
			if err := repo.AttachExecutionAuthorization(ctx, current, auth(42)); err != nil {
				t.Fatal(err)
			}
			check("running", 2, 42, "started", "started")
			observation := models.IssueObservation{TargetKey: strings.Repeat("a", 64), PlanID: plan.ID, RuleKey: "00000000-0000-4000-8000-000000000001", RuleType: "not_null", Severity: "error", Table: "orders", SchemaName: "public", EngineID: 12, ColumnName: "id", FailedCount: 1, TotalCount: 2, PassRate: 50}
			complete := func(r *PlanRepository, l execution.Lease) error {
				return r.CompleteExecutionWithLease(ctx, plan.ID, 9, l, execution.ExecutionStatusSuccess, map[string]any{"progress": 100}, observation)
			}
			if err := complete(repo, first); !errors.Is(err, commonapi.ErrConflict) {
				t.Fatalf("old completion: %v", err)
			}
			if err := complete(fault(), current); !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("completion reply: %v", err)
			}
			done, err := execution.AttemptIsTerminal(ctx, db, current)
			if err != nil || done != durable {
				t.Fatalf("terminal=%t: %v", done, err)
			}
			if !done {
				check("running", 2, 42, "started", "started")
				if err := complete(repo, current); err != nil {
					t.Fatal(err)
				}
			}
			if err := complete(repo, current); !errors.Is(err, commonapi.ErrConflict) {
				t.Fatalf("duplicate completion: %v", err)
			}
			check("success", 2, 42, "started", "started", "completed")
		})
	}
}
