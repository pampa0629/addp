package service

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/client"
	"github.com/addp/common/execution"
	"github.com/addp/common/infra/database/databasetest"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/repository"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type cdcApprovalScopeFixture struct {
	observation authorization.CDCTargetApprovalScope
}

func (f *cdcApprovalScopeFixture) GetCDCTargetApprovalScope(_ context.Context, engine uint, token string) (*authorization.CDCTargetApprovalScope, error) {
	if engine != 20 || token != "addp_at_fixture" {
		return nil, errors.New("unexpected engine or bearer")
	}
	return &f.observation, nil
}

func TestCDCTargetApprovalUsesCurrentHumanAndReviewedTable(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	if err := db.AutoMigrate(&models.CDCTargetApproval{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE transfer.capture_resources (id INTEGER PRIMARY KEY, tenant_id INTEGER NOT NULL, task_id INTEGER NOT NULL, generation INTEGER NOT NULL DEFAULT 1, source_identity TEXT)").Error; err != nil {
		t.Fatal(err)
	}
	checkCDCTargetApprovalAndClaim(t, db)
}

func checkCDCTargetApprovalAndClaim(t *testing.T, db *gorm.DB) {
	t.Helper()
	creator := uint(9)
	task := models.TransferTask{TenantID: 7, CreatedBy: &creator, Name: "CDC", TaskType: execution.TaskTypeSync, Config: validPostgreSQLCDCTaskConfig()}
	if err := db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, object := range []any{&models.CleanupOperation{}, &models.RuntimeSession{}, &models.RuntimeLease{}, &models.CDCTargetApproval{}} {
			if err := db.Where("task_id = ?", task.ID).Delete(object).Error; err != nil {
				t.Error(err)
			}
		}
		if err := db.Where("tenant_id = ? AND module = ? AND source_task_id = ?", task.TenantID, execution.ModuleTransfer, *execution.NewSourceTaskIDFromUint(task.ID)).Delete(&execution.TaskExecution{}).Error; err != nil {
			t.Error(err)
		}
		if err := db.Unscoped().Delete(&task).Error; err != nil {
			t.Error(err)
		}
	})
	s := NewTaskService(db, nil, nil)
	f := &cdcApprovalScopeFixture{authorization.CDCTargetApprovalScope{EngineAccessHandlingScope: authorization.EngineAccessHandlingScope{TenantID: 7, EngineID: 20, Operator: authorization.SharingFulfillmentOperator{PrincipalID: 9, MembershipID: 1, AuthorizationVersion: 1}}, EngineVersion: 2}}
	s.SetCDCTargetApprovalScope(f)
	facts := authtest.NewTenantUserAuthContext("7", "9", []string{"transfer.cdc_target.approve"})
	ctx := WithTaskAuthorizationToken(WithProtectionAuthContext(context.Background(), facts), "addp_at_fixture")
	review, err := s.ReviewCDCTarget(ctx, task.ID, 7, nil)
	if err != nil || review.Approval != nil || review.Target.TableName != "orders_cdc" || review.Target.EngineVersion != 2 {
		t.Fatalf("review=%+v err=%v", review, err)
	}
	until := time.Now().UTC().Add(time.Hour)
	decision := models.CDCTargetDecision{Target: review.Target, Decision: "approve", ExpiresAt: &until}
	f.observation.Operator.PrincipalID = 8
	if _, err := s.ReviewCDCTarget(ctx, task.ID, 7, &decision); !errors.Is(err, commonapi.ErrForbidden) {
		t.Fatalf("different actor: %v", err)
	}
	f.observation.Operator.PrincipalID = 9
	decision.Target.TableName = "another"
	if _, err := s.ReviewCDCTarget(ctx, task.ID, 7, &decision); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("different target: %v", err)
	}
	decision.Target = review.Target
	review, err = s.ReviewCDCTarget(ctx, task.ID, 7, &decision)
	if err != nil || review.Approval == nil || review.Approval.ApproverID != 9 {
		t.Fatalf("creator approval: %+v %v", review, err)
	}
	if _, err = s.ReviewCDCTarget(ctx, task.ID, 7, &decision); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("stale approval: %v", err)
	}
	ownerRead := func(want bool) {
		t.Helper()
		got, err := s.ReadApprovedCDCTarget(ctx, 7, task.ID)
		if !want {
			if got != nil || !errors.Is(err, commonapi.ErrForbidden) {
				t.Fatalf("invalid approval returned %v, %v", got, err)
			}
			return
		}
		if err != nil || got.Table != review.Target.TableName || got.EngineVersion != 2 || got.Revision != review.Approval.Revision || got.DefinitionHash != review.Target.DefinitionHash {
			t.Fatalf("owner evidence %v, %v", got, err)
		}
	}
	ownerRead(true)
	if got, err := s.ReadApprovedCDCTarget(ctx, 8, task.ID); got != nil || err == nil {
		t.Fatalf("foreign tenant: %v %v", got, err)
	}
	if err := db.Model(&task).Update("name", "definition changed").Error; err != nil {
		t.Fatal(err)
	}
	ownerRead(false)
	if err := db.Model(&task).Update("name", "CDC").Error; err != nil {
		t.Fatal(err)
	}
	repo := repository.NewTaskRepository(db)
	if err := db.Model(&task).Update("desired_state", models.TaskDesiredStateRunning).Error; err != nil {
		t.Fatal(err)
	}
	calls := 0
	write := func(ctx context.Context, version int64) error {
		if _, ok := ctx.Deadline(); !ok || version != 2 {
			t.Fatalf("unbounded or unbound write: %v %d", ctx, version)
		}
		calls++
		return nil
	}
	if err := repo.WithCDCTargetWrite(ctx, &task, 20, write); !errors.Is(err, commonapi.ErrForbidden) {
		t.Fatalf("before first start: %v", err)
	}
	started := time.Now().UTC()
	if err := db.Model(review.Approval).Update("first_started_at", started).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.WithCDCTargetWrite(ctx, &task, 20, write); err != nil || calls != 1 {
		t.Fatalf("approved batch: %v calls=%d", err, calls)
	}
	t.Run("lost_platform_commit_does_not_replay_target", func(t *testing.T) {
		for _, durable := range []bool{false, true} {
			fault := repository.NewTaskRepository(databasetest.LoseCommitReply(t, db, 1, durable))
			attempts := 0
			err := fault.WithCDCTargetWrite(ctx, &task, 20, func(context.Context, int64) error {
				attempts++
				return nil
			})
			if !errors.Is(err, io.ErrUnexpectedEOF) || attempts != 1 {
				t.Fatalf("durable=%t err=%v target calls=%d", durable, err, attempts)
			}
		}
	})
	// Keep the worker snapshot running while a control request commits first.
	for _, desired := range []models.TaskDesiredState{models.TaskDesiredStatePaused, models.TaskDesiredStateStopped} {
		if err := repo.SetContinuousDesiredState(ctx, task.ID, task.TenantID, desired, string(desired)); err != nil {
			t.Fatal(err)
		}
		if err := repo.WithCDCTargetWrite(ctx, &task, 20, write); !errors.Is(err, repository.ErrRuntimeLeaseLost) || calls != 1 {
			t.Fatalf("after %s: %v writes=%d", desired, err, calls)
		}
	}
	if err := db.Model(&task).Update("desired_state", models.TaskDesiredStateRunning).Error; err != nil {
		t.Fatal(err)
	}
	claim := client.CDCApplyClaim{ExecutionID: uuid.NewString(), ClaimProof: uuid.NewString()}
	item := execution.TaskExecution{
		ExecutionID: claim.ExecutionID, TenantID: int(task.TenantID), Module: execution.ModuleTransfer,
		TaskType: execution.TaskTypeSync, SourceTaskID: execution.NewSourceTaskIDFromUint(task.ID),
		ExecutionBoundary: execution.ExecutionBoundaryContinuous, Status: execution.ExecutionStatusRunning,
		TriggerType: "manual", Source: execution.ModuleTransfer, Attempt: 1, StartedAt: &started,
	}
	if err := db.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	// Match StartContinuousExecution before exercising the live lease.
	if err := db.Model(&task).Update("last_execution_id", item.ExecutionID).Error; err != nil {
		t.Fatal(err)
	}
	hash := repository.RuntimeClaimProofHash(claim.ClaimProof)
	lease := models.RuntimeLease{TaskID: task.ID, ExecutionID: claim.ExecutionID, OwnerInstanceID: "worker",
		LeaseUntil: until, HeartbeatAt: started, ClaimedAt: started, FencingToken: 1, ClaimProofHash: &hash}
	if err := db.Create(&lease).Error; err != nil {
		t.Fatal(err)
	}
	leases := repository.NewRuntimeLeaseRepository(db, repository.ContinuousRecoveryPolicy{})
	if db.Dialector.Name() != "sqlite" {
		t.Run("renew_while_approved_target_write_is_in_flight", func(t *testing.T) {
			revoke := models.CDCTargetDecision{Decision: "revoke", Target: review.Target, ReviewedRevision: review.Approval.Revision}
			checkInFlightCDCWrite(t, ctx, db, task, lease, f, revoke)
		})
	}
	claimRead := func(input client.CDCApplyClaim, want bool) {
		t.Helper()
		got, err := s.ReadClaimedCDCTarget(ctx, task.TenantID, task.ID, input)
		if !want {
			if got != nil || !errors.Is(err, commonapi.ErrForbidden) {
				t.Fatalf("invalid claim returned %v, %v", got, err)
			}
			return
		}
		if err != nil || got == nil || got.Table != review.Target.TableName || got.Revision != review.Approval.Revision {
			t.Fatalf("claimed target %v, %v", got, err)
		}
	}
	claimRead(claim, true)
	claimRead(client.CDCApplyClaim{ExecutionID: claim.ExecutionID, ClaimProof: uuid.NewString()}, false)
	claimRead(client.CDCApplyClaim{ExecutionID: uuid.NewString(), ClaimProof: claim.ClaimProof}, false)
	if err := db.Model(&lease).Update("lease_until", started).Error; err != nil {
		t.Fatal(err)
	}
	claimRead(claim, false)
	if err := db.Model(&lease).Update("lease_until", until).Error; err != nil {
		t.Fatal(err)
	}
	newProof := uuid.NewString()
	if err := db.Model(&lease).Updates(map[string]any{
		"claim_proof_hash": repository.RuntimeClaimProofHash(newProof),
		"fencing_token":    2,
	}).Error; err != nil {
		t.Fatal(err)
	}
	claimRead(claim, false)
	claim.ClaimProof = newProof
	claimRead(claim, true)
	decision.Decision = "revoke"
	decision.ExpiresAt = nil
	decision.ReviewedRevision = review.Approval.Revision
	review, err = s.ReviewCDCTarget(ctx, task.ID, 7, &decision)
	if err != nil || review.Approval.RevokedAt == nil {
		t.Fatalf("revoke: %+v %v", review, err)
	}
	ownerRead(false)
	claimRead(claim, false)
	if err := repo.WithCDCTargetWrite(ctx, &task, 20, write); !errors.Is(err, commonapi.ErrForbidden) || calls != 1 {
		t.Fatalf("after revocation: %v writes=%d", err, calls)
	}
	if err := db.Model(review.Approval).Updates(map[string]any{"revoked_at": nil, "expires_at": started}).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.WithCDCTargetWrite(ctx, &task, 20, write); !errors.Is(err, commonapi.ErrForbidden) || calls != 1 {
		t.Fatalf("expired: %v writes=%d", err, calls)
	}
	ownerRead(false)
	claimRead(claim, false)
	// Stop is not evidence of worker exit. Even an expired lease cannot
	// authorize cleanup until the supervisor acknowledges this invocation.
	session := models.RuntimeSession{TaskID: task.ID, TenantID: task.TenantID, ExecutionID: item.ExecutionID,
		OwnerInstanceID: lease.OwnerInstanceID, FencingToken: lease.FencingToken, StartedAt: started}
	if err := db.Create(&session).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.SetContinuousDesiredState(ctx, task.ID, task.TenantID, models.TaskDesiredStateStopped, "stopped"); err != nil {
		t.Fatal(err)
	}
	if err := leases.Renew(ctx, task.ID, lease.OwnerInstanceID, lease.FencingToken, time.Minute); !errors.Is(err, repository.ErrRuntimeLeaseLost) {
		t.Fatalf("renew after stop: %v", err)
	}
	if err := db.Model(&lease).Update("lease_until", started).Error; err != nil {
		t.Fatal(err)
	}
	cleaned := 0
	cleanup := func() error {
		return repository.ExecuteCleanupOperation(ctx, db, task.TenantID, task.ID, "dead_letter_topic", nil, task.ApplyIdentity,
			func(context.Context) error { cleaned++; return nil })
	}
	if err := cleanup(); !errors.Is(err, repository.ErrTaskDeletionRuntimeActive) || cleaned != 0 {
		t.Fatalf("cleanup before exit: %v calls=%d", err, cleaned)
	}
	if err := leases.AcknowledgeStopped(ctx, repository.RuntimeLeaseClaim{Task: task, Execution: item, Lease: lease}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := cleanup(); err != nil || cleaned != 1 {
			t.Fatalf("cleanup after exit: %v calls=%d", err, cleaned)
		}
	}
}

// Restrict the timeout oracle to the competing task lock. An error on a
// preliminary read, the approval row or a pool wait is not evidence.
type cdcTaskLockTrace struct {
	logger.Interface
	waited bool
}

func (l *cdcTaskLockTrace) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	if databasetest.LockTimeout(err) {
		statement, _ := fc()
		l.waited = strings.Contains(statement, "transfer_tasks") && strings.Contains(statement, "FOR UPDATE")
		return
	}
	l.Interface.Trace(ctx, begin, fc, err)
}

func checkInFlightCDCWrite(t *testing.T, ctx context.Context, db *gorm.DB, task models.TransferTask, lease models.RuntimeLease, scope CDCTargetScopeReader, revoke models.CDCTargetDecision) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// Hold the same task and approval locks as the worker throughout the
	// independent control requests. Do not rely on a sleep to order them.
	err := repository.NewTaskRepository(db).WithCDCTargetWrite(ctx, &task, revoke.Target.EngineID, func(writeCtx context.Context, _ int64) error {
		return db.WithContext(writeCtx).Connection(func(conn *gorm.DB) error {
			// This session's test-only lock budget must not leak into the pool.
			defer conn.Statement.ConnPool.(*sql.Conn).Raw(func(any) error { return driver.ErrBadConn })
			if err := databasetest.SetLockWait(conn, false); err != nil {
				return err
			}
			trace := &cdcTaskLockTrace{Interface: conn.Logger}
			peer := conn.Session(&gorm.Session{NewDB: true, Logger: trace})
			service := NewTaskService(peer, nil, nil)
			service.SetCDCTargetApprovalScope(scope)
			tasks := repository.NewTaskRepository(peer)
			leases := repository.NewRuntimeLeaseRepository(peer, repository.ContinuousRecoveryPolicy{})
			heartbeat := lease.HeartbeatAt
			for _, action := range []string{"revoke", "pause", "stop", "cleanup"} {
				trace.waited = false
				var err error
				switch action {
				case "revoke":
					_, err = service.ReviewCDCTarget(writeCtx, task.ID, task.TenantID, &revoke)
				case "pause":
					err = tasks.SetContinuousDesiredState(writeCtx, task.ID, task.TenantID, models.TaskDesiredStatePaused, "paused")
				case "stop":
					err = tasks.SetContinuousDesiredState(writeCtx, task.ID, task.TenantID, models.TaskDesiredStateStopped, "stopped")
				case "cleanup":
					err = repository.ExecuteCleanupOperation(writeCtx, peer, task.TenantID, task.ID, "dead_letter_topic", nil, task.ApplyIdentity,
						func(context.Context) error { t.Fatal("cleanup entered during target write"); return nil })
				}
				if !databasetest.LockTimeout(err) || !trace.waited {
					t.Fatalf("%s did not wait on the task row: %v", action, err)
				}
				if err := leases.Renew(writeCtx, task.ID, lease.OwnerInstanceID, lease.FencingToken, 30*time.Second); err != nil {
					t.Fatalf("renew during target write after %s: %v", action, err)
				}
				var current models.RuntimeLease
				if err := peer.Where("task_id = ?", task.ID).First(&current).Error; err != nil {
					return err
				}
				if current.ExecutionID != lease.ExecutionID || current.OwnerInstanceID != lease.OwnerInstanceID ||
					current.FencingToken != lease.FencingToken || !current.HeartbeatAt.After(heartbeat) ||
					!current.LeaseUntil.After(current.HeartbeatAt) || current.LeaseUntil.After(current.HeartbeatAt.Add(30*time.Second)) {
					t.Fatalf("renew after %s failed to preserve ownership and advance the heartbeat", action)
				}
				heartbeat = current.HeartbeatAt
				t.Logf("%s waited for the task lock, independent renewal succeeded", action)
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRunningCDCSourceIsIndependentOfTargetApproval(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	task := models.TransferTask{TenantID: 7, Name: "CDC source", TaskType: execution.TaskTypeSync, Config: validPostgreSQLCDCTaskConfig()}
	if err := db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	digest, err := task.DefinitionAuthorizationHash()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE transfer.capture_resources AS SELECT 30 AS id,7 AS tenant_id,? AS task_id,2 AS generation,'running' AS status,
 'postgresql' AS source_type,12 AS source_engine_id,'db' AS source_database,'fingerprint' AS source_connection_fingerprint,
 'addp://engine/12/path/public/orders?type=table' AS source_identity,3 AS source_principal_id,4 AS source_membership_id,? AS source_definition_hash`, task.ID, digest).Error; err != nil {
		t.Fatal(err)
	}
	s := NewTaskService(db, nil, nil)
	got, err := s.ReadRunningCDCSource(context.Background(), 7, task.ID)
	if err != nil || got.Source.Subject.PrincipalID != 3 || got.Source.Subject.MembershipID != 4 || got.Source.Generation != 2 || got.ApplyIdentity != task.ApplyIdentity {
		t.Fatalf("source binding: %+v %v", got, err)
	}
	if err := db.Exec("UPDATE transfer.capture_resources SET status='stopped'").Error; err != nil {
		t.Fatal(err)
	}
	if got, err := s.ReadRunningCDCSource(context.Background(), 7, task.ID); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
		t.Fatalf("terminal capture: %+v %v", got, err)
	}
}
