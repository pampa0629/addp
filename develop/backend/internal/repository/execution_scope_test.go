package repository

import (
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/inference"
	commonModels "github.com/addp/common/models"
	"github.com/google/uuid"
	"strings"
	"testing"
	"time"
)

func TestExecutionRepositoryRejectsForeignLeasesAndReceipts(t *testing.T) {
	for _, kind := range []string{"foreign_module", "foreign_type", "query_receipt", "expired_receipt", "workflow_receipt"} {
		t.Run(kind, func(t *testing.T) {
			db := newQueryExecutionTestDB(t)
			item := &commonExecution.TaskExecution{TenantID: 7, ExecutionID: uuid.NewString(), Module: "develop", TaskType: "workflow", Status: "pending", ExecutionBoundary: "bounded", TriggerType: "manual", CreatedAt: time.Now(), UpdatedAt: time.Now(), ExecutionConfig: commonModels.JSONMap{}}
			if kind == "query_receipt" {
				item.TaskType = "query"
				item.Source = commonExecution.ModuleDevelop
			}
			if err := db.Create(item).Error; err != nil {
				t.Fatal(err)
			}
			repo := NewExecutionRepository(db)
			claimed, lease, err := repo.ClaimNext(item.TaskType, t.Context(), "owner", time.Now(), time.Minute, nil)
			if err != nil || lease == nil {
				t.Fatalf("claim: %v", err)
			}
			switch kind {
			case "foreign_module":
				db.Model(item).Update("module", "meta")
			case "foreign_type":
				db.Model(item).Update("task_type", "scan")
			case "expired_receipt":
				db.Model(item).Update("lease_expires_at", time.Now().UTC().Add(-time.Minute))
			}
			err = repo.RecordWorkflowReceipt(t.Context(), *lease, "remote-private-sentinel")
			if kind == "workflow_receipt" {
				if err != nil {
					t.Fatal(err)
				}
				var stored commonExecution.TaskExecution
				if err := db.First(&stored, item.ID).Error; err != nil || stored.Metadata["runtime_execution_id"] != "remote-private-sentinel" {
					t.Fatalf("receipt missing: %v", err)
				}
				var count int64
				db.Model(&commonExecution.Event{}).Where("execution_id = ?", item.ExecutionID).Count(&count)
				if count != 1 {
					t.Fatal("receipt created a public event")
				}
			} else if err == nil {
				t.Fatal("foreign/expired/non-workflow receipt accepted")
			}
			if kind == "foreign_module" || kind == "foreign_type" {
				if err := repo.UpdateProgressWithLease(t.Context(), *lease, 30, "private"); err == nil {
					t.Fatal("foreign lease updated progress")
				}
				if err := repo.Renew(t.Context(), *lease, time.Minute); err == nil {
					t.Fatal("foreign lease renewed")
				}
				if err := repo.AttachAuthorizationWithLease(t.Context(), *lease, 9, time.Now().Add(time.Minute)); err == nil {
					t.Fatal("foreign lease attached authorization")
				}
				if err := repo.CompleteWithLease(t.Context(), claimed, *lease, "success", time.Now(), nil); err == nil {
					t.Fatal("foreign lease completed")
				}
			}
		})
	}
}

func TestSemanticAttemptFrozenAcrossRuntimeReceipt(t *testing.T) {
	for _, target := range []string{"", "road"} {
		t.Run("target="+target, func(t *testing.T) { checkFrozenAttempt(t, target) })
	}
}

func checkFrozenAttempt(t *testing.T, target string) {
	db := newQueryExecutionTestDB(t)
	auth := int64(17)
	item := &commonExecution.TaskExecution{TenantID: 7, ExecutionID: uuid.NewString(), ExecutionAuthorizationID: &auth, Source: "develop", Module: "develop", TaskType: "workflow", Status: "pending", ExecutionBoundary: "bounded", TriggerType: "manual", CreatedAt: time.Now(), UpdatedAt: time.Now(), ExecutionConfig: commonModels.JSONMap{}}
	if err := db.Create(item).Error; err != nil {
		t.Fatal(err)
	}
	repo := NewExecutionRepository(db)
	_, lease, err := repo.ClaimNext(item.TaskType, t.Context(), "owner", time.Now(), time.Minute, nil)
	if err != nil || lease == nil {
		t.Fatal(err)
	}
	b := inference.SemanticExecution{PromptTarget: target, DispatchSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", TenantID: 7, ExecutionID: item.ExecutionID, AuthorizationID: auth, Attempt: lease.Attempt, EngineID: 3, ConnectionVersion: 7, Profile: inference.ResolveProfileResponse{SchemaVersion: inference.SchemaVersion, ModelProfileID: "building", ProfileVersion: 1, DeploymentID: "cpu"}}
	wrong := b
	wrong.TenantID++
	if repo.FreezeSemantic(t.Context(), *lease, wrong) == nil {
		t.Fatal("cross-tenant binding")
	}
	if err := repo.FreezeSemantic(t.Context(), *lease, b); err != nil {
		t.Fatal(err)
	}
	wrong = b
	wrong.Profile.ProfileVersion++
	if repo.FreezeSemantic(t.Context(), *lease, wrong) == nil {
		t.Fatal("rebound same attempt")
	}
	if err := repo.RecordWorkflowReceipt(t.Context(), *lease, "remote"); err != nil {
		t.Fatal(err)
	}
	row, bound, err := repo.SemanticAttempt(t.Context(), 7, b.ExecutionID)
	if err != nil || bound != b || row.Metadata["runtime_execution_id"] != "remote" {
		t.Fatal(bound, err)
	}
	if _, _, err := repo.SemanticAttempt(t.Context(), 8, b.ExecutionID); err == nil {
		t.Fatal("cross-tenant read")
	}
}

func TestSemanticChildRequiresOriginalParentClaim(t *testing.T) {
	db := newQueryExecutionTestDB(t)
	ctx := t.Context()
	repo := NewExecutionRepository(db)
	token, owner := uuid.NewString(), "orchestrator-worker"
	until := time.Now().Add(time.Minute)
	actor, membership, version, auth := int64(5), int64(31), int64(8), int64(17)
	parent := &commonExecution.TaskExecution{TenantID: 7, ExecutionID: uuid.NewString(), Module: "orchestrator", TaskType: "orchestration", Source: "orchestrator",
		Status: "running", TriggerType: "manual", ExecutionBoundary: "bounded", Attempt: 1, LeaseOwner: &owner, LeaseToken: &token, LeaseExpiresAt: &until,
		ActorPrincipalID: &actor, ActorTenantMembershipID: &membership, IssuedAuthorizationVersion: &version, ExecutionConfig: commonModels.JSONMap{}}
	item := &commonExecution.TaskExecution{TenantID: 7, ExecutionID: uuid.NewString(), Module: "develop", TaskType: "workflow", Source: "orchestrator",
		Status: "pending", TriggerType: "manual", ExecutionBoundary: "bounded", ExecutionAuthorizationID: &auth, ParentExecutionID: &parent.ExecutionID,
		ActorPrincipalID: &actor, ActorTenantMembershipID: &membership, IssuedAuthorizationVersion: &version, ExecutionConfig: commonModels.JSONMap{}}
	if ValidSemanticSource(item) {
		t.Fatal("unbound parent")
	}
	item.TriggerType = "scheduled"
	if BindSemanticParent(item, parent) == nil {
		t.Fatal("scheduled child")
	}
	item.TriggerType = "manual"
	if err := BindSemanticParent(item, parent); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(item.Metadata[semanticParentKey].(string), token) {
		t.Fatal("raw lease stored")
	}
	if err := db.Create(parent).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(item).Error; err != nil {
		t.Fatal(err)
	}
	_, lease, err := repo.ClaimNext(item.TaskType, ctx, "worker", time.Now(), time.Minute, nil)
	if err != nil || lease == nil {
		t.Fatal(err)
	}
	b := inference.SemanticExecution{DispatchSHA256: strings.Repeat("a", 64), TenantID: 7, ExecutionID: item.ExecutionID, AuthorizationID: auth, Attempt: lease.Attempt, EngineID: 3, ConnectionVersion: 7, Profile: inference.ResolveProfileResponse{SchemaVersion: inference.SchemaVersion, ModelProfileID: "building", ProfileVersion: 1, DeploymentID: "cpu"}}
	update := func(field string, value any) {
		t.Helper()
		if err := db.Model(parent).UpdateColumn(field, value).Error; err != nil {
			t.Fatal(err)
		}
	}
	update("attempt", 2)
	if repo.FreezeSemantic(ctx, *lease, b) == nil {
		t.Fatal("parent changed while queued")
	}
	update("attempt", 1)
	if err := repo.FreezeSemantic(ctx, *lease, b); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordWorkflowReceipt(ctx, *lease, "runtime"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		field        string
		bad, restore any
	}{
		{"lease_token", uuid.NewString(), token}, {"lease_expires_at", time.Now().Add(-time.Minute), until},
		{"attempt", 2, 1}, {"trigger_type", "scheduled", "manual"}, {"status", "cancelled", "running"},
		{"actor_principal_id", 6, actor}, {"actor_tenant_membership_id", 32, membership}, {"issued_authorization_version", 9, version},
		{"module", "develop", "orchestrator"}, {"task_type", "workflow", "orchestration"}, {"tenant_id", 8, 7},
	} {
		if _, got, err := repo.SemanticAttempt(ctx, 7, item.ExecutionID); err != nil || got != b {
			t.Fatal(tc.field, err)
		}
		update(tc.field, tc.bad)
		if _, _, err := repo.SemanticAttempt(ctx, 7, item.ExecutionID); err == nil {
			t.Fatal("accepted changed parent", tc.field)
		}
		update(tc.field, tc.restore)
	}
}
