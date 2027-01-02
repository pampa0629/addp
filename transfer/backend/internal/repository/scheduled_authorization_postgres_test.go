package repository

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/addp/common/engine/plugins/postgresql"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/testpg"
	"github.com/google/uuid"
	postgresdriver "gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestIntegrationPostgresScheduledAuthorizationClaim(t *testing.T) {
	if os.Getenv("ADDP_POSTGRES_INTEGRATION") != "1" {
		t.Skip("requires standard Transfer PostgreSQL gate")
	}
	dsn, err := (&postgresql.PostgreSQLPlugin{}).BuildDSN(testpg.ConnInfoFromEnv(t))
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(postgresdriver.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	defer pool.Close()
	if err := db.Exec("CREATE SCHEMA IF NOT EXISTS transfer").Error; err != nil {
		t.Fatal(err)
	}
	if err := commonExecution.EnsureStore(db); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.TransferTask{}, &models.SyncState{}); err != nil {
		t.Fatal(err)
	}
	t.Run("startup_backfill_preserves_newer_schedule", func(t *testing.T) {
		exerciseScheduleStartupBackfill(t, db)
	})
	for _, scenario := range []string{"concurrent", "changed_definition", "changed_actor", "reauthorized", "revoked"} {
		t.Run(scenario, func(t *testing.T) {
			due := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
			task := models.TransferTask{TenantID: 999999, Name: "schedule-" + uuid.NewString(), TaskType: "sync", Config: models.JSONMap{"runtime": map[string]interface{}{"boundary": "bounded"}, "load": map[string]interface{}{"mode": "snapshot"}}, Schedule: "0 */5 * * * *", Enabled: true, NextRunAt: &due, Status: models.TaskStatusIdle}
			if err := db.Create(&task).Error; err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = db.Where("module=? AND source_task_id=?", "transfer", fmt.Sprint(task.ID)).Delete(&commonExecution.TaskExecution{}).Error
				_ = db.Unscoped().Delete(&models.TransferTask{}, task.ID).Error
			})
			authorizeScheduledRepositoryTask(t, db, &task)
			if scenario == "changed_definition" {
				if err := db.Model(&task).Update("auto_scan_metadata", true).Error; err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "changed_actor" {
				if err := db.Model(&task).Update("authorization_principal_id", 42).Error; err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "reauthorized" || scenario == "revoked" {
				if scenario == "reauthorized" {
					if err := db.Model(&models.TransferTask{}).Where("id=?", task.ID).Update("authorized_at", task.AuthorizedAt.Add(time.Second)).Error; err != nil {
						t.Fatal(err)
					}
				}
				err := NewTaskRepository(db).StopRevokedSchedule(context.Background(), &task, time.Now())
				if (err != nil) != (scenario == "reauthorized") {
					t.Fatalf("revoke: %v", err)
				}
				var current models.TransferTask
				if err := db.First(&current, task.ID).Error; err != nil {
					t.Fatal(err)
				}
				if current.Enabled != (scenario == "reauthorized") || (current.AuthorizationSubjectID != nil) != current.Enabled || !current.NextRunAt.Equal(due) {
					t.Fatal("revocation changed the wrong schedule")
				}
			}
			claim := func() (bool, error) {
				record := claimTestExecution(task, uuid.NewString())
				record.TriggerType = "scheduled"
				next := time.Now().UTC().Add(time.Hour)
				claimed, _, err := NewTaskRepository(db).ClaimDueScheduledExecution(context.Background(), &task, *task.AuthorizationVersion, time.Now(), &next, &record, "")
				return claimed != nil, err
			}
			if scenario == "concurrent" {
				start := make(chan struct{})
				var wg sync.WaitGroup
				results := make(chan bool, 2)
				errors := make(chan error, 2)
				for i := 0; i < 2; i++ {
					wg.Add(1)
					go func() { defer wg.Done(); <-start; claimed, err := claim(); results <- claimed; errors <- err }()
				}
				close(start)
				wg.Wait()
				close(results)
				close(errors)
				winners := 0
				for result := range results {
					if result {
						winners++
					}
				}
				for err := range errors {
					if err != nil {
						t.Fatal(err)
					}
				}
				if winners != 1 {
					t.Fatalf("claim winners=%d", winners)
				}
			} else if scenario == "revoked" {
				if ok, err := claim(); ok || err != nil {
					t.Fatalf("revoked schedule claimed: %v %v", ok, err)
				}
			} else {
				if _, err := claim(); err == nil {
					t.Fatal("stale authorization claimed")
				}
			}
			var stored models.TransferTask
			if err := db.First(&stored, task.ID).Error; err != nil {
				t.Fatal(err)
			}
			var records []commonExecution.TaskExecution
			if err := db.Where("module=? AND source_task_id=?", "transfer", fmt.Sprint(task.ID)).Find(&records).Error; err != nil {
				t.Fatal(err)
			}
			if scenario != "concurrent" {
				if len(records) != 0 || !stored.NextRunAt.Equal(due) {
					t.Fatal("rejected claim left execution or advanced schedule")
				}
				return
			}
			if len(records) != 1 || records[0].ActorPrincipalID == nil || *records[0].ActorPrincipalID != 9 || *records[0].ActorTenantMembershipID != 19 || *records[0].IssuedAuthorizationVersion != 1 || records[0].TriggerType != "scheduled" || !stored.NextRunAt.After(due) {
				t.Fatal("scheduled transaction failed to freeze source and advance exactly once")
			}
			t.Run("progress rechecks lease after waiting for task lock", func(t *testing.T) {
				checkDelayedScheduledProgress(t, db, stored, records[0])
			})
		})
	}
}

func checkDelayedScheduledProgress(t *testing.T, db *gorm.DB, task models.TransferTask, item commonExecution.TaskExecution) {
	t.Helper()
	// Claim only the execution produced by the concurrent scheduler above.
	_, lease, err := commonExecution.ClaimPending(t.Context(), db, commonExecution.PendingIdentity{
		TenantID: item.TenantID, ExecutionID: item.ExecutionID, Module: item.Module, TaskType: item.TaskType, Source: item.Source,
	}, commonExecution.ClaimOptions{Module: item.Module, TaskType: item.TaskType, WorkerID: "progress", LeaseDuration: time.Minute}, nil)
	if err != nil || lease == nil {
		t.Fatalf("claim scheduled execution: %v", err)
	}
	if err := db.Model(&task).Updates(map[string]any{
		"status": models.TaskStatusRunning, "last_execution_status": commonExecution.ExecutionStatusRunning,
	}).Error; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(commonExecution.ContextWithLease(t.Context(), *lease), 5*time.Second)
	defer cancel()
	repo := NewTaskRepository(db)
	if err := repo.UpdateProgress(ctx, task.ID, 17); err != nil {
		t.Fatal(err)
	}
	blocker := db.WithContext(ctx).Begin()
	if blocker.Error != nil {
		t.Fatal(blocker.Error)
	}
	defer blocker.Rollback()
	var pid int
	if err := blocker.Raw("SELECT pg_backend_pid() FROM transfer.transfer_tasks WHERE id=? FOR UPDATE", task.ID).Row().Scan(&pid); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- repo.UpdateProgress(ctx, task.ID, 71) }()
	// Keep the summary unchanged. Only the execution token changes while the
	// callback waits, so an EXISTS evaluated before acquiring the lock is stale.
	for {
		var waiting bool
		if err := blocker.Raw("SELECT EXISTS (SELECT FROM pg_locks WHERE NOT granted AND ? = ANY(pg_blocking_pids(pid)))", pid).Row().Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("progress returned before task lock released: %v", err)
		case <-time.After(5 * time.Millisecond):
		}
	}
	if err := blocker.Model(&item).Update("lease_token", uuid.NewString()).Error; err != nil {
		t.Fatal(err)
	}
	if err := blocker.Commit().Error; err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&task, task.ID).Error; err != nil || task.Progress != 17 {
		t.Fatalf("progress after lease change = %v, err=%v", task.Progress, err)
	}
}
