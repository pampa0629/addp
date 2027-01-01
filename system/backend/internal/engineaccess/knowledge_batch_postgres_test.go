package engineaccess

import (
	"context"
	"strings"
	"testing"
	"time"

	shared "github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

func exerciseKnowledgeBatch(t *testing.T, db *gorm.DB, source *Service, ctx context.Context, actor Actor, reader userProvenance, credential string, path plugin.EngineCatalogPath, facts *authorizationfacts.AuthorizationFacts) {
	t.Run("Knowledge exact document execution authorization", func(t *testing.T) {
		decoder := source.executionEngineSnapshot
		source.WithExecutionEngineSnapshot(func(e *models.Engine) (*models.Engine, error) {
			copy := *e
			copy.ConnectionInfo = models.ConnectionInfo{"host": "exact-object.invalid"}
			return &copy, nil
		})
		defer source.WithExecutionEngineSnapshot(decoder)
		repo := iam.NewRepository(db)
		service := iam.NewKnowledgeAuthorizationService(repo, source.PrepareKnowledgeSourceRead)
		principal, err := repo.GetPrincipal(ctx, reader.PrincipalID)
		if err != nil {
			t.Fatal(err)
		}
		original := *facts
		defer func() { *facts = original }()
		facts.Document = &authorizationfacts.DocumentIdentity{ItemID: 501, Format: "text"}
		facts.NativeObjectFormat = "text"
		entry := execution.KnowledgeDocument{ItemID: 501, Format: "text", EngineID: path.EngineID, RelativePath: "docs/a.txt", ItemType: "object", StorageRef: path.StringPath(), Fingerprint: facts.ItemFingerprint, SourceDigest: strings.Repeat("a", 64)}
		batch := uuid.NewString()
		who := int(reader.PrincipalID)
		job := &execution.TaskExecution{ExecutionID: uuid.NewString(), TenantID: int(actor.TenantID), Module: "knowledge", Source: "knowledge", TaskType: execution.TaskTypeKnowledgeBatchIndex, SourceTaskID: &batch,
			Status: execution.ExecutionStatusPending, TriggerType: "manual", ExecutionBoundary: "bounded", MaxAttempts: 1, TriggeredBy: &who,
			ActorPrincipalID: &reader.PrincipalID, ActorTenantMembershipID: &reader.MembershipID, IssuedAuthorizationVersion: &principal.AuthorizationVersion,
			ExecutionConfig: commonModels.JSONMap{"version": 1, "library_id": 31, "batch_id": batch, "entries": []execution.KnowledgeDocument{entry}}}
		if err := execution.CreatePending(ctx, db, job); err != nil {
			t.Fatal(err)
		}
		issue := iam.IssueKnowledgeInput{SourceAccessToken: credential, ExecutionID: uuid.MustParse(job.ExecutionID)}
		denyIssue := func() {
			t.Helper()
			if got, err := service.Issue(ctx, issue); got != nil || err == nil {
				t.Fatal("issued without an exact read Grant", err)
			}
		}
		denyIssue()
		command := CreateIndependentGrantInput{Actor: actor, EngineID: int64(path.EngineID), RequestID: uuid.New(), CatalogPath: path, ItemFingerprint: facts.ItemFingerprint, ExpectedBoundaryHash: *facts.BoundaryHash,
			RecipientType: "user", RecipientID: reader.PrincipalID, Action: shared.SourceAccessMetadataRead, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Knowledge metadata-only counterexample"}
		metadata, err := source.CreateIndependentGrant(ctx, command)
		if err != nil {
			t.Fatal(err)
		}
		denyIssue()
		t.Cleanup(func() {
			if t.Failed() {
				_, _ = source.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(path.EngineID), RequestID: metadata.RequestID, Reason: "Failed Knowledge fixture cleanup"})
			}
		})
		command.Action = shared.SourceAccessRead
		command.RequestID = uuid.New()
		sourceExpiry := time.Now().UTC().Add(20 * time.Minute).Truncate(time.Microsecond)
		command.ExpiryMode, command.ExpiresAt = shared.SharingExpiryAtTime, &sourceExpiry
		grant, err := source.CreateIndependentGrant(ctx, command)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if t.Failed() {
				_, _ = source.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(path.EngineID), RequestID: grant.RequestID, Reason: "Failed Knowledge fixture cleanup"})
			}
		})
		issued, err := service.Issue(ctx, issue)
		if err != nil {
			t.Fatal("Knowledge issuance", err)
		}
		again, err := service.Issue(ctx, issue)
		if err != nil || again.ID != issued.ID || !again.ExpiresAt.Equal(issued.ExpiresAt) || len(issued.ConfigDigest) != 64 {
			t.Fatal("idempotent issue", err)
		}
		identity := execution.PendingIdentity{ExecutionID: job.ExecutionID, TenantID: job.TenantID, Module: "knowledge", TaskType: execution.TaskTypeKnowledgeBatchIndex, Source: "knowledge"}
		if err := execution.AttachPendingAuthorization(ctx, db, identity, execution.PendingAuthorization{ID: issued.ID, ExpiresAt: issued.ExpiresAt, ActorPrincipalID: reader.PrincipalID, ActorTenantMembershipID: reader.MembershipID, IssuedAuthorizationVersion: principal.AuthorizationVersion}); err != nil {
			t.Fatal(err)
		}
		_, lease, err := execution.ClaimPending(ctx, db, identity, execution.ClaimOptions{Module: "knowledge", TaskType: execution.TaskTypeKnowledgeBatchIndex, WorkerID: "knowledge-fixture", LeaseDuration: time.Minute, RequireAuthorization: true}, nil)
		if err != nil || lease == nil {
			t.Fatal("claim exact object", err)
		}
		var runtimeID int64
		if err := db.Raw("SELECT id FROM system.service_principals WHERE name='addp-knowledge'").Scan(&runtimeID).Error; err != nil || runtimeID == 0 {
			t.Fatal("runtime unavailable", err)
		}
		hash, hashErr := bcrypt.GenerateFromPassword([]byte("knowledge-disposable-runtime"), bcrypt.MinCost)
		if hashErr != nil {
			t.Fatal(hashErr)
		}
		if err := db.Exec("UPDATE system.oauth_clients SET client_secret_hash=?,status='active' WHERE client_id='addp-knowledge'", string(hash)).Error; err != nil {
			t.Fatal(err)
		}
		typ, contextType := iam.PrincipalTypeServicePrincipal, iam.ContextTypeTenant
		input := iam.KnowledgeAccess{Phase: "open", AuthorizationID: issued.ID, ExecutionID: issue.ExecutionID, Attempt: lease.Attempt, LeaseToken: uuid.MustParse(lease.Token), BatchID: batch, LibraryID: 31, ItemID: entry.ItemID, SourceDigest: entry.SourceDigest, ServicePrincipalID: runtimeID, ServiceClientID: "addp-knowledge", TenantID: actor.TenantID, Audit: iam.AuditMetadata{PrincipalID: &runtimeID, PrincipalType: &typ, ContextType: &contextType, TenantID: &actor.TenantID}}
		check := input
		check.Phase = "check"
		if got, err := service.Authorize(ctx, check); err != nil || got.Engine != nil || got.Document == nil || *got.Document != entry {
			t.Fatal("non-opening check", err)
		}
		if got, err := service.Authorize(ctx, input); err != nil || got.Engine == nil || got.Engine.ID != entry.EngineID || *got.Document != entry {
			t.Fatal("authorized open", err)
		}
		deny := func(wrong iam.KnowledgeAccess) {
			t.Helper()
			if got, err := service.Authorize(ctx, wrong); err == nil || got != nil {
				t.Fatal("accepted invalid Knowledge scope")
			}
		}
		for _, change := range []func(*iam.KnowledgeAccess){
			func(v *iam.KnowledgeAccess) { v.LeaseToken = uuid.New() },
			func(v *iam.KnowledgeAccess) { v.Attempt++ },
			func(v *iam.KnowledgeAccess) { v.ExecutionID = uuid.New() },
			func(v *iam.KnowledgeAccess) { v.BatchID = uuid.NewString() },
			func(v *iam.KnowledgeAccess) { v.TenantID++ },
			func(v *iam.KnowledgeAccess) { v.LibraryID++ },
			func(v *iam.KnowledgeAccess) { v.ItemID++ },
			func(v *iam.KnowledgeAccess) { v.SourceDigest = strings.Repeat("b", 64) },
			func(v *iam.KnowledgeAccess) { v.ServiceClientID = "addp-manager" },
			func(v *iam.KnowledgeAccess) { v.ServicePrincipalID++ },
		} {
			wrong := input
			change(&wrong)
			deny(wrong)
		}
		facts.Document.ItemID++
		deny(input)
		facts.Document.ItemID--
		facts.Document.Format = "pdf"
		deny(input)
		facts.Document.Format = "text"
		if err := db.Exec("UPDATE system.oauth_clients SET status='disabled' WHERE client_id='addp-knowledge'").Error; err != nil {
			t.Fatal(err)
		}
		deny(input)
		if err := db.Exec("UPDATE system.oauth_clients SET status='active' WHERE client_id='addp-knowledge'").Error; err != nil {
			t.Fatal(err)
		}
		if _, err := service.Authorize(ctx, input); err != nil {
			t.Fatal("valid lease before revoke", err)
		}
		// Keep each negative mutation local to its own rolled-back transaction.
		for _, tc := range []struct {
			name, query string
			key         any
		}{
			{"expired lease", "UPDATE common.task_executions SET lease_expires_at=clock_timestamp()-interval '1 second' WHERE execution_id=?", job.ExecutionID},
			{"authorization version", "UPDATE system.principals SET authorization_version=authorization_version+1 WHERE id=?", reader.PrincipalID},
			{"revoked authorization", "UPDATE system.execution_authorizations SET revoked_at=clock_timestamp(),revoked_reason='revoked' WHERE id=?", issued.ID},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tx := db.Begin()
				defer tx.Rollback()
				result := tx.Exec(tc.query, tc.key)
				if result.Error != nil || result.RowsAffected != 1 {
					t.Fatal(result.Error)
				}
				local := iam.NewKnowledgeAuthorizationService(iam.NewRepository(tx), source.PrepareKnowledgeSourceRead)
				if got, err := local.Authorize(ctx, input); err == nil || got != nil {
					t.Fatal("accepted stale authorization")
				}
			})
		}
		generic, _ := iam.NewExecutionAuthorizationService(repo)
		for _, effect := range []string{"read", "write"} {
			if got, err := generic.AuthorizeEngineAccess(ctx, iam.AuthorizeExecutionEngineAccessInput{AuthorizationID: issued.ID, ExecutionID: issue.ExecutionID, EngineID: int64(path.EngineID), RequiredEffects: []string{effect}, ServicePrincipalID: runtimeID, ServiceClientID: "addp-knowledge", TenantID: actor.TenantID, Audit: input.Audit}); got != nil || err == nil {
				t.Fatal("generic access downgraded Knowledge scope")
			}
		}
		if err := db.Exec("UPDATE system.execution_authorizations SET source_read_scope=jsonb_set(source_read_scope,'{config_digest}',to_jsonb(?::text)) WHERE id=?", strings.Repeat("a", 64), issued.ID).Error; err == nil {
			t.Fatal("database allowed immutable scope mutation")
		}
		if _, err := source.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(path.EngineID), RequestID: grant.RequestID, Reason: "Withdraw Knowledge source"}); err != nil {
			t.Fatal(err)
		}
		deny(input)
		if _, err := source.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(path.EngineID), RequestID: metadata.RequestID, Reason: "Finish metadata counterexample"}); err != nil {
			t.Fatal(err)
		}
		t.Log("Knowledge: exact document and lease accepted; no Grant, metadata only, changed document, disabled machine, generic access, scope mutation and revocation rejected")
	})
}
