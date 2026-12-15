package repository

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	commonAPI "github.com/addp/common/api"
	commonExecution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	qualityMigration "github.com/addp/quality/internal/migration"
	"github.com/addp/quality/internal/models"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestQualityExecutionEventsAreAtomicAndFenced(t *testing.T) {
	testQualityExecutionEvents(t, newPlanDeletionRepositoryTestDB(t), 71)
}

// The standard Quality PostgreSQL gate discovers this prefix in repository tests.
func TestIntegrationPostgresQualityExecutionEvents(t *testing.T) {
	if os.Getenv("ADDP_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set ADDP_POSTGRES_INTEGRATION=1 to run PostgreSQL integration test")
	}
	db, err := gorm.Open(postgres.Open(qualityRepositoryIntegrationDSN()), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := commonExecution.EnsureStore(db); err != nil {
		t.Fatal(err)
	}
	if err := qualityMigration.NewRunner(db).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	tenantID := time.Now().UnixNano()%100000000 + 950000000
	t.Cleanup(func() {
		for _, model := range []interface{}{&commonExecution.TaskExecution{}, &models.Issue{}, &models.QualityPlan{}} {
			if err := db.Where("tenant_id = ?", tenantID).Delete(model).Error; err != nil {
				t.Error(err)
			}
		}
	})
	testQualityExecutionEvents(t, db, tenantID)
}

func testQualityExecutionEvents(t *testing.T, db *gorm.DB, tenantID int64) {
	t.Helper()
	repo := NewPlanRepository(db)
	plan := createPlanRepositoryTestTask(t, db, tenantID)
	ctx := t.Context()
	t.Run("interrupted_manual_authorization", func(t *testing.T) {
		now := qualityEventDatabaseTime(t, db)
		old := newQualityRepositoryTestExecution(uuid.NewString(), int(tenantID), now.Add(-3*time.Minute))
		old.ActorPrincipalID, old.ActorTenantMembershipID, old.IssuedAuthorizationVersion = nil, nil, nil
		create := func(item *commonExecution.TaskExecution) error {
			_, err := repo.CreateExecution(ctx, plan.ID, tenantID, item, models.PlanRunRequest{})
			return err
		}
		if err := create(old); err != nil {
			t.Fatal(err)
		}
		next := newQualityRepositoryTestExecution(uuid.NewString(), int(tenantID), now)
		if err := create(next); !errors.Is(err, commonAPI.ErrConflict) {
			t.Fatalf("expected busy target: %v", err)
		}
		for i := 0; i < 2; i++ {
			if err := repo.RecoverInterruptedAuthorizations(ctx); err != nil {
				t.Fatal(err)
			}
		}
		var closed commonExecution.TaskExecution
		if err := db.Where("execution_id = ?", old.ExecutionID).First(&closed).Error; err != nil {
			t.Fatal(err)
		}
		if closed.Status != commonExecution.ExecutionStatusFailed || closed.ErrorDetails["code"] != "quality.authorization.issue_failed" ||
			closed.CompletedAt == nil || closed.Attempt != 0 || closed.StartedAt != nil || closed.ExecutionTimeMs != nil {
			t.Fatalf("unexpected closure: %+v", closed)
		}
		assertQualityEventKinds(t, db, old.ExecutionID)
		stored, err := repo.Get(ctx, tenantID, plan.ID)
		if err != nil || stored.LastExecutionStatus != commonExecution.ExecutionStatusFailed {
			t.Fatalf("summary: %#v %v", stored, err)
		}
		auth := qualityTestAuthorization(now.UnixNano(), now.Add(time.Hour))
		if err := repo.AttachPendingAuthorization(ctx, tenantID, old.ExecutionID, auth); err == nil {
			t.Fatal("late authorization resurrected closed execution")
		}
		if err := create(next); err != nil {
			t.Fatal(err)
		}
		if err := repo.AttachPendingAuthorization(ctx, tenantID, next.ExecutionID, auth); err != nil {
			t.Fatal(err)
		}
		got, _, err := repo.ClaimPendingExecution(ctx, "replacement-worker", time.Minute)
		if err != nil || got == nil || got.ExecutionID != next.ExecutionID {
			t.Fatalf("replacement claim: %v %v", got, err)
		}
		lease, err := commonExecution.LeaseFromExecution(*got)
		if err != nil {
			t.Fatal(err)
		}
		if err := repo.CompleteExecutionWithLease(ctx, plan.ID, tenantID, lease, commonExecution.ExecutionStatusSuccess, map[string]interface{}{"progress": 100}); err != nil {
			t.Fatal(err)
		}
	})
	for _, status := range []string{"success", "failed", "timeout", "cancelled"} {
		t.Run(status, func(t *testing.T) {
			now := qualityEventDatabaseTime(t, db)
			item := newQualityRepositoryTestExecution(uuid.NewString(), int(tenantID), now)
			item.ExecutionConfig = commonModels.JSONMap{"private": "quality-event-sensitive-sentinel"}
			if _, err := repo.CreateExecution(ctx, plan.ID, tenantID, item, models.PlanRunRequest{}); err != nil {
				t.Fatal(err)
			}
			if err := repo.AttachPendingAuthorization(ctx, tenantID, item.ExecutionID, qualityTestAuthorization(now.UnixNano(), now.Add(time.Hour))); err != nil {
				t.Fatal(err)
			}
			// Failure to persist the started event rolls back claim and owner summary.
			injected := errors.New("injected diagnostic write failure")
			callbackName := "quality_event_create_failure"
			if err := db.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
				if _, ok := tx.Statement.Model.(*commonExecution.Event); ok {
					tx.AddError(injected)
				}
			}); err != nil {
				t.Fatal(err)
			}
			_, _, err := repo.ClaimPendingExecution(ctx, "quality-events-worker", time.Hour)
			_ = db.Callback().Create().Remove(callbackName)
			if !errors.Is(err, injected) {
				t.Fatalf("claim did not report event storage failure: %v", err)
			}
			assertQualityEventKinds(t, db, item.ExecutionID)
			assertQualityExecutionState(t, db, item.ExecutionID, "pending", 0)
			claimed, _, err := repo.ClaimPendingExecution(ctx, "quality-events-worker", time.Hour)
			if err != nil || claimed == nil || claimed.Attempt != 1 {
				t.Fatalf("claim after rollback: %v", err)
			}
			lease, err := commonExecution.LeaseFromExecution(*claimed)
			if err != nil {
				t.Fatal(err)
			}
			assertQualityEventKinds(t, db, item.ExecutionID, "started")
			if err := repo.UpdateExecutionProgress(ctx, lease, 25); err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{"token", "owner", "attempt", "tenant"} {
				stale := lease
				switch field {
				case "token":
					stale.Token = uuid.NewString()
				case "owner":
					stale.Owner = "stale-worker"
				case "attempt":
					stale.Attempt++
				case "tenant":
					stale.TenantID++
				}
				if err := repo.UpdateExecutionProgress(ctx, stale, 75); !errors.Is(err, commonAPI.ErrConflict) {
					t.Fatalf("%s progress accepted: %v", field, err)
				}
				if err := repo.CompleteExecutionWithLease(ctx, plan.ID, tenantID, stale, status, nil); !errors.Is(err, commonAPI.ErrConflict) {
					t.Fatalf("%s completion accepted: %v", field, err)
				}
			}
			if err := db.Model(&commonExecution.TaskExecution{}).Where("execution_id = ?", item.ExecutionID).Update("lease_expires_at", now.Add(-time.Minute)).Error; err != nil {
				t.Fatal(err)
			}
			if err := repo.UpdateExecutionProgress(ctx, lease, 75); !errors.Is(err, commonAPI.ErrConflict) {
				t.Fatalf("expired progress accepted: %v", err)
			}
			if err := db.Model(&commonExecution.TaskExecution{}).Where("execution_id = ?", item.ExecutionID).Update("lease_expires_at", now.Add(time.Hour)).Error; err != nil {
				t.Fatal(err)
			}
			// A later owner-summary failure rolls back event, terminal state and issues.
			callbackName = "quality_summary_update_failure"
			if err := db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
				if tx.Statement.Schema != nil && tx.Statement.Schema.Table == (models.QualityPlan{}).TableName() {
					tx.AddError(injected)
				}
			}); err != nil {
				t.Fatal(err)
			}
			observation := models.IssueObservation{TargetKey: strings.Repeat("a", 64), PlanID: plan.ID,
				RuleKey: "00000000-0000-4000-8000-000000000001", RuleType: "not_null", Severity: "error",
				Table: "orders", SchemaName: "public", EngineID: 12, ColumnName: "id", FailedCount: 1, TotalCount: 2, PassRate: 50}
			err = repo.CompleteExecutionWithLease(ctx, plan.ID, tenantID, lease, status, nil, observation)
			_ = db.Callback().Update().Remove(callbackName)
			if !errors.Is(err, injected) {
				t.Fatalf("completion did not report owner failure: %v", err)
			}
			assertQualityEventKinds(t, db, item.ExecutionID, "started", "progress")
			assertQualityExecutionState(t, db, item.ExecutionID, "running", 25)
			var issueCount int64
			if err := db.Model(&models.Issue{}).Where("tenant_id = ?", tenantID).Count(&issueCount).Error; err != nil || issueCount != 0 {
				t.Fatalf("issue reconciliation escaped rollback: count=%d err=%v", issueCount, err)
			}
			if err := repo.CompleteExecutionWithLease(ctx, plan.ID, tenantID, lease, status, nil); err != nil {
				t.Fatal(err)
			}
			kind := status
			if kind == "success" {
				kind = "completed"
			}
			assertQualityEventKinds(t, db, item.ExecutionID, "started", "progress", kind)
			if err := repo.CompleteExecutionWithLease(ctx, plan.ID, tenantID, lease, status, nil); !errors.Is(err, commonAPI.ErrConflict) {
				t.Fatalf("duplicate completion accepted: %v", err)
			}
			allowed := commonExecution.WithReadScopes(ctx, []commonExecution.ReadScope{{Module: "quality", TenantID: int(tenantID), PrincipalID: 1, Grants: []commonExecution.ReadGrant{{TaskType: "quality_plan", TaskHistory: true}}}})
			reader := commonExecution.NewTaskExecutionRepository(db)
			page, err := reader.ListEvents(allowed, item.ExecutionID, int(tenantID), 0, 2)
			if err != nil || len(page.Items) != 2 || !page.HasMore || page.Items[1].Counters["progress"] != float64(25) {
				t.Fatalf("authorized event page: %+v, %v", page, err)
			}
			next, err := reader.ListEvents(allowed, item.ExecutionID, int(tenantID), page.NextCursor, 2)
			if err != nil || len(next.Items) != 1 || next.HasMore || next.Items[0].Kind != kind {
				t.Fatalf("event cursor: %+v, %v", next, err)
			}
			denied := commonExecution.WithReadScopes(ctx, []commonExecution.ReadScope{})
			if _, err := reader.ListEvents(denied, item.ExecutionID, int(tenantID), 0, 100); err == nil {
				t.Fatal("reader without Owner scope received events")
			}
			if _, err := reader.ListEvents(allowed, item.ExecutionID, int(tenantID)+1, 0, 100); err == nil {
				t.Fatal("cross-tenant reader received events")
			}
			raw, _ := json.Marshal(page)
			for _, private := range []string{"quality-event-sensitive-sentinel", lease.Token, "execution_config", "authorization", "fencing_token"} {
				if strings.Contains(string(raw), private) {
					t.Fatal("event response contains a private execution field")
				}
			}
		})
	}
	t.Run("retry_attempts", func(t *testing.T) {
		exerciseQualityLeaseTakeover(t, db, tenantID, plan.ID)
	})
	t.Run("recovered_pending_failure", func(t *testing.T) {
		now := qualityEventDatabaseTime(t, db)
		item := newQualityRepositoryTestExecution(uuid.NewString(), int(tenantID), now)
		item.MaxAttempts = 2
		if _, err := repo.CreateExecution(ctx, plan.ID, tenantID, item, models.PlanRunRequest{}); err != nil {
			t.Fatal(err)
		}
		if err := repo.AttachPendingAuthorization(ctx, tenantID, item.ExecutionID, qualityTestAuthorization(now.UnixNano(), now.Add(time.Hour))); err != nil {
			t.Fatal(err)
		}
		first, _, err := repo.ClaimPendingExecution(ctx, "pending-failure-worker", time.Hour)
		if err != nil || first == nil {
			t.Fatalf("claim before recovery: %v", err)
		}
		lease, err := commonExecution.LeaseFromExecution(*first)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&commonExecution.TaskExecution{}).Where("execution_id = ?", item.ExecutionID).Update("lease_expires_at", now.Add(-time.Minute)).Error; err != nil {
			t.Fatal(err)
		}
		if err := repo.RecoverExpiredExecutions(ctx); err != nil {
			t.Fatal(err)
		}
		if err := repo.FailPendingExecution(ctx, plan.ID, tenantID, item.ExecutionID, "quality.execution.authorization_failed"); err != nil {
			t.Fatal(err)
		}
		var failed commonExecution.TaskExecution
		if err := db.Where("execution_id = ?", item.ExecutionID).First(&failed).Error; err != nil {
			t.Fatal(err)
		}
		if failed.Status != "failed" || failed.StartedAt != nil || failed.ExecutionTimeMs != nil || failed.CompletedAt == nil || !failed.CreatedAt.Equal(now) || failed.Attempt != 1 {
			t.Fatalf("pending failure borrowed previous attempt timing: %#v", failed)
		}
		if err := repo.CompleteExecutionWithLease(ctx, plan.ID, tenantID, lease, "success", nil); !errors.Is(err, commonAPI.ErrConflict) {
			t.Fatalf("late completion after pending failure = %v", err)
		}
		var owner models.QualityPlan
		if err := db.First(&owner, plan.ID).Error; err != nil {
			t.Fatal(err)
		}
		if owner.LastExecutionStatus != "failed" {
			t.Fatalf("pending failure owner status = %s", owner.LastExecutionStatus)
		}
	})
}

func exerciseQualityLeaseTakeover(t *testing.T, db *gorm.DB, tenantID, planID int64) {
	t.Helper()
	ctx := t.Context()
	repo := NewPlanRepository(db)
	now := qualityEventDatabaseTime(t, db)
	item := newQualityRepositoryTestExecution(uuid.NewString(), int(tenantID), now)
	item.MaxAttempts = 2
	if _, err := repo.CreateExecution(ctx, planID, tenantID, item, models.PlanRunRequest{}); err != nil {
		t.Fatal(err)
	}
	if err := repo.AttachPendingAuthorization(ctx, tenantID, item.ExecutionID, qualityTestAuthorization(now.UnixNano(), now.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	first, _, err := repo.ClaimPendingExecution(ctx, "first-worker", time.Hour)
	if err != nil || first == nil {
		t.Fatalf("first claim: %v", err)
	}
	firstLease, err := commonExecution.LeaseFromExecution(*first)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateExecutionProgress(ctx, firstLease, 33); err != nil {
		t.Fatal(err)
	}
	expire := func() {
		t.Helper()
		if err := db.Model(&commonExecution.TaskExecution{}).Where("execution_id = ?", item.ExecutionID).Update("lease_expires_at", qualityEventDatabaseTime(t, db).Add(-time.Minute)).Error; err != nil {
			t.Fatal(err)
		}
		if err := repo.RecoverExpiredExecutions(ctx); err != nil {
			t.Fatal(err)
		}
	}
	expire()
	var pending commonExecution.TaskExecution
	if err := db.Where("execution_id = ?", item.ExecutionID).First(&pending).Error; err != nil {
		t.Fatal(err)
	}
	if pending.Status != commonExecution.ExecutionStatusPending || pending.StartedAt != nil || pending.LeaseToken != nil || pending.Attempt != 1 || !pending.CreatedAt.Equal(now) {
		t.Fatalf("recovered pending has stale attempt time or identity: %#v", pending)
	}
	var owner models.QualityPlan
	if err := db.First(&owner, planID).Error; err != nil {
		t.Fatal(err)
	}
	if owner.LastExecutionStatus != commonExecution.ExecutionStatusPending {
		t.Fatalf("owner recovery status = %s", owner.LastExecutionStatus)
	}
	// A replacement gets its own repository and lease identity.
	repo = NewPlanRepository(db)
	second, _, err := repo.ClaimPendingExecution(ctx, "replacement-worker", time.Hour)
	if err != nil || second == nil || second.ExecutionID != item.ExecutionID ||
		second.Attempt != 2 || second.LeaseOwner == nil || *second.LeaseOwner != "replacement-worker" || second.Progress != 0 || second.StartedAt == nil || !second.StartedAt.After(*first.StartedAt) || second.LeaseToken == nil || *second.LeaseToken == firstLease.Token {
		t.Fatalf("replacement did not reset progress: %v, %v", second, err)
	}
	if err := repo.UpdateExecutionProgress(ctx, firstLease, 66); !errors.Is(err, commonAPI.ErrConflict) {
		t.Fatalf("old attempt appended progress: %v", err)
	}
	if err := repo.CompleteExecutionWithLease(ctx, planID, tenantID, firstLease, commonExecution.ExecutionStatusSuccess, nil); !errors.Is(err, commonAPI.ErrConflict) {
		t.Fatalf("old attempt completed replacement execution: %v", err)
	}
	assertQualityExecutionState(t, db, item.ExecutionID, commonExecution.ExecutionStatusRunning, 0)
	assertQualityEventKinds(t, db, item.ExecutionID, "started", "progress", "started")
	expire()
	if err := repo.RecoverExpiredExecutions(ctx); err != nil {
		t.Fatal(err)
	}
	var failed commonExecution.TaskExecution
	if err := db.Where("execution_id = ?", item.ExecutionID).First(&failed).Error; err != nil {
		t.Fatal(err)
	}
	if failed.Status != commonExecution.ExecutionStatusFailed || failed.Attempt != 2 || failed.Progress != 0 ||
		failed.CompletedAt == nil || failed.LeaseOwner != nil || failed.LeaseToken != nil || failed.LeaseExpiresAt != nil {
		t.Fatalf("execution %s did not reach a failed terminal state with its lease cleared", item.ExecutionID)
	}
	if err := db.First(&owner, planID).Error; err != nil {
		t.Fatal(err)
	}
	if owner.LastExecutionID != item.ExecutionID || owner.LastExecutionStatus != commonExecution.ExecutionStatusFailed {
		t.Fatalf("failed execution summary = %s/%s", owner.LastExecutionID, owner.LastExecutionStatus)
	}
	assertQualityEventKinds(t, db, item.ExecutionID, "started", "progress", "started", "failed")
	var events []commonExecution.Event
	if err := db.Where("execution_id = ?", item.ExecutionID).Order("id").Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	for index, attempt := range []int{1, 1, 2, 2} {
		if events[index].Attempt != attempt {
			t.Fatalf("event %d lost attempt identity", index)
		}
	}
	t.Logf("execution=%s replacement=attempt_2 rejected_old_progress_and_completion=true terminal=failed failed_events=1", item.ExecutionID)
}

func qualityEventDatabaseTime(t *testing.T, db *gorm.DB) time.Time {
	t.Helper()
	now, err := commonExecution.DatabaseNow(db.WithContext(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	return now.Truncate(time.Microsecond)
}

func assertQualityExecutionState(t *testing.T, db *gorm.DB, id, status string, progress int) {
	t.Helper()
	var item commonExecution.TaskExecution
	if err := db.Where("execution_id = ?", id).First(&item).Error; err != nil {
		t.Fatal(err)
	}
	if item.Status != status || item.Progress != progress {
		t.Fatalf("execution state=%s progress=%d, want %s/%d", item.Status, item.Progress, status, progress)
	}
}
