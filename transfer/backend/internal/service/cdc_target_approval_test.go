package service

import (
	"context"
	"errors"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/client"
	"github.com/addp/common/execution"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/repository"
	"github.com/google/uuid"
	"gorm.io/gorm"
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
		for _, object := range []any{&models.RuntimeLease{}, &models.CDCTargetApproval{}} {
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
	hash := repository.RuntimeClaimProofHash(claim.ClaimProof)
	lease := models.RuntimeLease{TaskID: task.ID, ExecutionID: claim.ExecutionID, OwnerInstanceID: "worker",
		LeaseUntil: until, HeartbeatAt: started, ClaimedAt: started, FencingToken: 1, ClaimProofHash: &hash}
	if err := db.Create(&lease).Error; err != nil {
		t.Fatal(err)
	}
	if db.Dialector.Name() == "postgres" {
		t.Run("renew_while_approved_target_write_is_in_flight", func(t *testing.T) {
			leases := repository.NewRuntimeLeaseRepository(db, repository.ContinuousRecoveryPolicy{})
			// The write callback holds the real task and approval locks. Renew must
			// finish on another connection before this callback returns.
			err := repo.WithCDCTargetWrite(t.Context(), &task, 20, func(ctx context.Context, _ int64) error {
				renewCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
				defer cancel()
				return leases.Renew(renewCtx, task.ID, lease.OwnerInstanceID, lease.FencingToken, 30*time.Second)
			})
			if err != nil {
				t.Fatalf("renew during target write: %v", err)
			}
			var current models.RuntimeLease
			if err := db.Where("task_id = ?", task.ID).First(&current).Error; err != nil {
				t.Fatal(err)
			}
			if current.ExecutionID != lease.ExecutionID || current.OwnerInstanceID != lease.OwnerInstanceID ||
				current.FencingToken != lease.FencingToken || !current.HeartbeatAt.After(lease.HeartbeatAt) ||
				!current.LeaseUntil.After(current.HeartbeatAt) || current.LeaseUntil.After(current.HeartbeatAt.Add(30*time.Second)) {
				t.Fatal("renewal did not advance the current claim heartbeat within its authorization deadline")
			}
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
