package service

import (
	"strings"
	"testing"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/orchestrator/internal/models"
	"github.com/addp/orchestrator/internal/repository"
)

func TestBatchInsertFailureRollsBackPendingAndSchedule(t *testing.T) {
	db := newOrchestratorExecutionServiceTestDB(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(repository.PrepareVersions(db))
	actor := ExecutionActor{PrincipalID: 9, TenantMembershipID: 19, AuthorizationVersion: 3}
	subject := int64(29)
	due := time.Date(2026, 3, 1, 2, 0, 0, 0, time.UTC)
	o := models.Orchestration{ID: 15, TenantID: 7, Name: "atomic", Steps: models.Steps{}, Enabled: true, Online: true, Schedule: "0 * * * *", ReleaseNumber: 1, NextRunAt: &due, BusinessPeriod: "hour", BusinessTimezone: "UTC", AuthorizationSubjectID: &subject, AuthorizationPrincipalID: &actor.PrincipalID, AuthorizationMembershipID: &actor.TenantMembershipID, AuthorizationVersion: &actor.AuthorizationVersion}
	_, rev, release := scheduleReleaseFixture(t, o)
	o.AuthorizationDefinitionHash = &rev.Digest
	release.FirstDueAt = &due
	must(db.Create(&o).Error)
	must(db.Create(&rev).Error)
	must(db.Create(&release).Error)
	must(db.Exec("CREATE TRIGGER orchestrator.reject_batch BEFORE INSERT ON business_batches BEGIN SELECT RAISE(ABORT, 'batch insert failure'); END").Error)
	svc := NewExecutionService(db)
	item, err := svc.CreateScheduled(t.Context(), &o, due, actor)
	if err == nil || !strings.Contains(err.Error(), "batch insert failure") || item != nil {
		t.Fatalf("admission=%v err=%v", item, err)
	}
	var count int64
	must(db.Model(&execution.TaskExecution{}).Count(&count).Error)
	var stored models.Orchestration
	must(db.First(&stored, o.ID).Error)
	if count != 0 || stored.NextRunAt == nil || !stored.NextRunAt.Equal(due) {
		t.Fatal("partial schedule admission")
	}
	must(db.Exec("DROP TRIGGER orchestrator.reject_batch").Error)
	item, err = svc.CreateScheduled(t.Context(), &o, due, actor)
	must(err)
	if item == nil {
		t.Fatal("schedule not recoverable")
	}
}
