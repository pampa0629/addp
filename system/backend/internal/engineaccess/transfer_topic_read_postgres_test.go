package engineaccess

import (
	"errors"
	"fmt"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/models"
	"github.com/addp/system/internal/iam"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func kafkaWorkerChecks(t *testing.T, db *gorm.DB, svc *Service, user userProvenance, target plugin.EngineCatalogPath, tenant, version int64) func(bool) {
	t.Helper()
	// The standard IAM migrations install service clients disabled. Activate
	// only the isolated fixture for this subtest and restore its original state.
	var original struct {
		Status           string
		ClientSecretHash *string
	}
	clientRow := func() *gorm.DB { return db.Table("system.oauth_clients").Where("client_id='addp-transfer'") }
	if err := clientRow().Select("status,client_secret_hash").Take(&original).Error; err != nil {
		t.Fatal(err)
	}
	if original.Status == "disabled" {
		if err := clientRow().Updates(map[string]any{"status": "active", "client_secret_hash": "disposable_fixture_only"}).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := clientRow().Updates(map[string]any{"status": original.Status, "client_secret_hash": original.ClientSecretHash}).Error; err != nil {
				t.Error(err)
			}
		})
	}
	var principal iam.Principal
	var member iam.TenantMembership
	if err := db.Where("id=(SELECT id FROM system.service_principals WHERE name='addp-transfer')").Take(&principal).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("tenant_id=? AND principal_id=?", tenant, principal.ID).Take(&member).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	until := now.Add(5 * time.Minute)
	actor := Actor{TenantID: tenant, PrincipalID: principal.ID, MembershipID: member.ID, AuthorizationVersion: principal.AuthorizationVersion, TokenExpiresAt: until}
	cfg := models.JSONMap{
		"source": map[string]any{"locator": fmt.Sprintf("addp://engine/%d/path/%s?type=topic", target.EngineID, target.Segments[1].Name)},
		"load":   map[string]any{"change_detection": map[string]any{"type": "kafka"}},
	}
	if err := svc.withSourceRuntime(t.Context(), actor, "addp-transfer", "system.execution_authorization.execute", func(tx *Repository, check func() error) error { return check() }, user.PrincipalID); err != nil {
		t.Fatalf("Transfer service not qualified: %v", err)
	}
	var requests []client.TransferTopicReadRequest
	for _, boundary := range []string{"continuous", "bounded"} {
		row := execution.TaskExecution{
			TenantID: int(tenant), ExecutionID: uuid.NewString(), Module: execution.ModuleTransfer,
			TaskType: execution.TaskTypeSync, Source: execution.ModuleTransfer, SourceTaskID: execution.NewSourceTaskIDFromUint(1),
			Status: "running", TriggerType: "manual", ExecutionBoundary: boundary, ExecutionConfig: cfg,
			ActorPrincipalID: &user.PrincipalID, ActorTenantMembershipID: &user.MembershipID,
			IssuedAuthorizationVersion: &user.AuthorizationVersion,
		}
		req := client.TransferTopicReadRequest{Target: target, EngineVersion: version, ExecutionID: row.ExecutionID}
		if boundary == "continuous" {
			req.OwnerInstanceID, req.FencingToken = "worker", 2
			row.Metadata = models.JSONMap{"continuous": map[string]any{"owner_instance_id": "worker", "fencing_token": 2, "lease_until": until}}
		} else {
			req.Attempt, req.LeaseToken = 1, uuid.NewString()
			row.Attempt, row.LeaseToken, row.LeaseExpiresAt = 1, &req.LeaseToken, &until
			row.ExecutionConfig = models.JSONMap{"task_config": cfg, "replay": map[string]any{"version": "transfer.bounded_replay/v1"}}
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Where("tenant_id=? AND execution_id=?", tenant, row.ExecutionID).Delete(&execution.TaskExecution{}).Error; err != nil {
				t.Error(err)
			}
		})
		var saved transferExecution
		if err := db.Table(row.TableName()).Select("execution_boundary,execution_config,metadata,attempt,lease_token,lease_expires_at,actor_principal_id,actor_tenant_membership_id,issued_authorization_version").Where("execution_id=?", row.ExecutionID).Take(&saved).Error; err != nil {
			t.Fatal(err)
		}
		if deadline, err := saved.deadline(req); err != nil || !deadline.After(time.Now()) || saved.ActorPrincipalID != user.PrincipalID || saved.ActorTenantMembershipID != user.MembershipID || saved.IssuedAuthorizationVersion != user.AuthorizationVersion {
			t.Fatalf("%s execution binding not matched: %v", boundary, err)
		}
		requests = append(requests, req)
	}
	return func(allow bool) {
		t.Helper()
		for _, req := range requests {
			obs, err := svc.CheckTransferTopicExecution(t.Context(), actor, req)
			if allow && (err != nil || obs == nil || obs.ObservedAt.IsZero()) || !allow && (obs != nil || !errors.Is(err, commonapi.ErrForbidden)) {
				t.Fatalf("worker attempt %d, allowed %v: %+v %v", req.Attempt, allow, obs, err)
			}
			if allow {
				stale := req
				if stale.Attempt != 0 {
					stale.LeaseToken = uuid.NewString()
				} else {
					stale.FencingToken++
				}
				if obs, err := svc.CheckTransferTopicExecution(t.Context(), actor, stale); obs != nil || !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatalf("stale worker accepted: %v", err)
				}
				req.Target = plugin.TopicItemPath(target.EngineID, "other")
				if obs, err := svc.CheckTransferTopicExecution(t.Context(), actor, req); obs != nil || !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatalf("other topic accepted: %v", err)
				}
			}
		}
	}
}
