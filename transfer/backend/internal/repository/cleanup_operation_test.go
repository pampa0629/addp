package repository

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/infra/database/databasetest"
	"github.com/addp/transfer/internal/models"
	"gorm.io/gorm"
)

func TestCleanupOperationNeverReplaysAndBlocksLateProducer(t *testing.T) {
	for _, outcome := range []string{"success", "unknown", "prepare_rollback"} {
		t.Run(outcome, func(t *testing.T) {
			db := newTaskResourceRepositoryTestDB(t)
			task := models.TransferTask{ID: 11, TenantID: 7, Name: "cleanup", Status: models.TaskStatusIdle, DesiredState: models.TaskDesiredStateStopped}
			if err := db.Table("transfer.transfer_tasks").Create(map[string]any{"id": task.ID, "tenant_id": task.TenantID, "config": "{}", "status": task.Status, "desired_state": task.DesiredState}).Error; err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			if outcome == "prepare_rollback" {
				ctx = WithCleanupAdmission(ctx, func(ctx context.Context, prepare func(*gorm.DB) error) (context.Context, context.CancelFunc, error) {
					err := db.Transaction(func(tx *gorm.DB) error {
						if err := prepare(tx); err != nil {
							return err
						}
						return errors.New("registration failed")
					})
					return nil, nil, err
				})
			}
			calls := 0
			invoke := func(context.Context) error {
				calls++
				if outcome == "unknown" {
					return context.DeadlineExceeded
				}
				return nil
			}
			target := struct{ Topic string }{"exact-topic"}
			firstErr := ExecuteCleanupOperation(ctx, db, 7, 11, "dead_letter_topic", nil, target, invoke)
			if outcome == "success" && firstErr != nil || outcome != "success" && firstErr == nil {
				t.Fatal("wrong outcome", firstErr)
			}
			secondErr := ExecuteCleanupOperation(ctx, db, 7, 11, "dead_letter_topic", nil, target, invoke)
			expected := 1
			if outcome == "prepare_rollback" {
				expected = 0
			}
			if calls != expected {
				t.Fatal("operation replayed", calls)
			}
			if outcome == "unknown" && !errors.Is(secondErr, ErrCleanupOperationUnresolved) {
				t.Fatal("unknown operation accepted", secondErr)
			}
			if outcome != "prepare_rollback" {
				if err := RequireNoCleanupOperations(t.Context(), db, 7, 11); !errors.Is(err, ErrCleanupOperationUnresolved) {
					t.Fatal("new producer ignored operation", err)
				}
				if err := RequireNoCleanupOperations(t.Context(), db, 8, 11); err != nil {
					t.Fatal("other Tenant incorrectly fenced", err)
				}
				var operation models.CleanupOperation
				if err := db.First(&operation).Error; err != nil {
					t.Fatal(err)
				}
				if operation.Target != "{\"Topic\":\"exact-topic\"}" || operation.OperationID == "" || operation.CreatedAt.IsZero() {
					t.Fatal("target evidence incomplete", operation)
				}
			}
		})
	}
}

func TestRuntimeStopRequiresAllInvocationsNotLeaseExpiry(t *testing.T) {
	db := newTaskResourceRepositoryTestDB(t)
	task := models.TransferTask{ID: 11, TenantID: 7, Name: "stopping", Status: models.TaskStatusIdle, DesiredState: models.TaskDesiredStateStopped}
	if err := db.Table("transfer.transfer_tasks").Create(map[string]any{"id": task.ID, "tenant_id": task.TenantID, "config": "{}", "status": task.Status, "desired_state": task.DesiredState}).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i, id := range []string{"old", "current"} {
		if err := db.Create(&models.RuntimeSession{TaskID: 11, TenantID: 7, ExecutionID: id, OwnerInstanceID: id, FencingToken: uint64(i + 1), StartedAt: now.Add(-time.Hour)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Table("transfer.runtime_leases").Create(map[string]any{"task_id": 11, "execution_id": "current", "owner_instance_id": "current", "fencing_token": 2, "lease_until": now.Add(-time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	repo := NewRuntimeLeaseRepository(db, ContinuousRecoveryPolicy{})
	claim := func(id string, token uint64) RuntimeLeaseClaim {
		return RuntimeLeaseClaim{Task: task, Execution: commonExecution.TaskExecution{ExecutionID: id}, Lease: models.RuntimeLease{TaskID: 11, ExecutionID: id, OwnerInstanceID: id, FencingToken: token}}
	}
	if err := RequireRuntimeStopped(t.Context(), db, 7, 11); !errors.Is(err, ErrTaskDeletionRuntimeActive) {
		t.Fatal("expiry became stop evidence", err)
	}
	if err := repo.AcknowledgeStopped(t.Context(), claim("current", 2)); err != nil {
		t.Fatal(err)
	}
	if err := RequireRuntimeStopped(t.Context(), db, 7, 11); !errors.Is(err, ErrTaskDeletionRuntimeActive) {
		t.Fatal("old lost invocation ignored", err)
	}
	if err := repo.AcknowledgeStopped(t.Context(), claim("old", 99)); !errors.Is(err, ErrRuntimeLeaseLost) {
		t.Fatal("wrong generation acknowledged", err)
	}
	if err := repo.AcknowledgeStopped(t.Context(), claim("old", 1)); err != nil {
		t.Fatal(err)
	}
	if err := RequireRuntimeStopped(t.Context(), db, 7, 11); err != nil {
		t.Fatal(err)
	}
	var lease models.RuntimeLease
	if err := db.First(&lease).Error; err != nil {
		t.Fatal(err)
	}
	if lease.ExecutionID != "current" || lease.FencingToken != 2 {
		t.Fatal("late acknowledgement rewrote current lease")
	}
}

func TestCleanupLostCommitReply(t *testing.T) {
	for _, tc := range []struct {
		name    string
		commit  int
		durable bool
		status  string
		calls   int
	}{
		{"intent rolled back", 1, false, "", 0},
		{"intent committed", 1, true, "issued", 0},
		{"receipt rolled back", 2, false, "issued", 1},
		{"receipt committed", 2, true, "succeeded", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newTaskResourceRepositoryTestDB(t)
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { pool.Close() })
			if err := db.Exec("INSERT INTO transfer.transfer_tasks (id, tenant_id, config, status, desired_state) VALUES (1, 7, '{}', ?, ?)", models.TaskStatusIdle, models.TaskDesiredStateStopped).Error; err != nil {
				t.Fatal(err)
			}
			calls := 0
			run := func(session *gorm.DB) error {
				return ExecuteCleanupOperation(t.Context(), session, 7, 1, "dead_letter_topic", nil, "owned-topic", func(context.Context) error { calls++; return nil })
			}
			read := func(status string) string {
				t.Helper()
				var rows []models.CleanupOperation
				if err := db.Find(&rows).Error; err != nil {
					t.Fatal(err)
				}
				if status == "" && len(rows) == 0 {
					return ""
				}
				if len(rows) != 1 || rows[0].Status != status || rows[0].OperationID == "" || (rows[0].CompletedAt != nil) != (status == "succeeded") {
					t.Fatalf("expected %q, got %+v", status, rows)
				}
				return rows[0].OperationID
			}
			if err := run(databasetest.LoseCommitReply(t, db, tc.commit, tc.durable)); !errors.Is(err, io.ErrUnexpectedEOF) || calls != tc.calls {
				t.Fatalf("expected lost response, err=%v calls=%d", err, calls)
			}
			id := read(tc.status)
			// Only a confirmed rollback of intent permits a first dispatch.
			replay := run(db)
			if tc.status == "issued" {
				if !errors.Is(replay, ErrCleanupOperationUnresolved) || calls != tc.calls || read("issued") != id {
					t.Fatalf("unresolved cleanup was retried: %v calls=%d", replay, calls)
				}
			} else {
				got := read("succeeded")
				if replay != nil || calls != 1 || (id != "" && got != id) {
					t.Fatalf("unexpected replay: %v calls=%d", replay, calls)
				}
			}
		})
	}
}
