package engineaccess

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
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

func exerciseKnowledgeBatch(t *testing.T, db *gorm.DB, source *Service, ctx context.Context, actor Actor, reader userProvenance, path plugin.EngineCatalogPath, facts *authorizationfacts.AuthorizationFacts) {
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
		// Use a dedicated session so logout cannot affect the other source-read cases.
		session, tokens := issueGrantTenantSession(t, repo, reader.PrincipalID, reader.MembershipID)
		issue := iam.IssueKnowledgeInput{SourceAccessToken: session.AccessToken, ExecutionID: uuid.MustParse(job.ExecutionID)}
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
		if db.Dialector.Name() == "postgres" {
			// The application accepted this pending actor. The insert guard must
			// still reject substitution inside the frozen JSON before uniqueness.
			err := db.Exec(`INSERT INTO system.execution_authorizations
                (execution_id,audience,expires_at,created_at,actor_principal_id,tenant_id,
                 tenant_membership_id,issued_authorization_version,source_type,source_read_scope)
                SELECT execution_id,audience,expires_at,created_at,actor_principal_id,tenant_id,
                  tenant_membership_id,issued_authorization_version,source_type,
                  jsonb_set(source_read_scope,'{knowledge_batch,library_id}','9999'::jsonb)
                FROM system.execution_authorizations WHERE id=?`, issued.ID).Error
			var pgErr interface{ SQLState() string }
			if !errors.As(err, &pgErr) || pgErr.SQLState() != "23514" || !strings.Contains(err.Error(), "Knowledge scope requires the exact pending execution") {
				t.Fatal("expected scope rejection before unique constraint", err)
			}
		}
		again, err := service.Issue(ctx, issue)
		if err != nil || again.ID != issued.ID || !again.ExpiresAt.Equal(issued.ExpiresAt) || len(issued.ConfigDigest) != 64 {
			t.Fatal("idempotent issue", err)
		}
		identity := execution.PendingIdentity{ExecutionID: job.ExecutionID, TenantID: job.TenantID, Module: "knowledge", TaskType: execution.TaskTypeKnowledgeBatchIndex, Source: "knowledge"}
		if err := execution.AttachPendingAuthorization(ctx, db, identity, execution.PendingAuthorization{ID: issued.ID, ExpiresAt: issued.ExpiresAt, ActorPrincipalID: reader.PrincipalID, ActorTenantMembershipID: reader.MembershipID, IssuedAuthorizationVersion: principal.AuthorizationVersion}); err != nil {
			t.Fatal(err)
		}
		logout, err := iam.NewLogoutService(repo, tokens)
		if err != nil {
			t.Fatal(err)
		}
		if err := logout.LogoutBrowserSession(ctx, iam.LogoutBrowserSessionInput{AccessToken: session.AccessToken, RefreshToken: session.RefreshToken}); err != nil {
			t.Fatal(err)
		}
		auth, err := iam.NewAuthContextService(repo)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := auth.ResolveUserAccessToken(ctx, session.AccessToken); got != nil || !errors.Is(err, commonapi.ErrUnauthorized) {
			t.Fatal("logged-out browser must lose access", err)
		}
		// A sealed offline grant has its own lifetime, but still requires current rights.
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
		if err := execution.RenewLeaseBefore(ctx, db, *lease, time.Minute, &issued.ExpiresAt); err != nil {
			t.Fatal("renew authorized attempt", err)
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
		immutable := "execution source read scope is immutable"
		expireLease := "UPDATE common.task_executions SET lease_expires_at=clock_timestamp()-interval '1 second' WHERE execution_id=?"
		revoke := "UPDATE system.execution_authorizations SET revoked_at=clock_timestamp(),revoked_reason='revoked' WHERE id=?"
		mutate := "UPDATE system.execution_authorizations SET source_read_scope=jsonb_set(source_read_scope,'{config_digest}',to_jsonb(?::text)) WHERE id=?"
		if db.Dialector.Name() == "mysql" {
			immutable = "execution source boundary is immutable"
			expireLease = "UPDATE common.task_executions SET lease_expires_at=NOW(6)-INTERVAL 1 SECOND WHERE execution_id=?"
			revoke = "UPDATE system.execution_authorizations SET revoked_at=NOW(6),revoked_reason='revoked' WHERE id=?"
			mutate = "UPDATE system.execution_authorizations SET source_read_scope=JSON_SET(source_read_scope,'$.config_digest',?) WHERE id=?"
		}
		// Keep each negative mutation local to its own rolled-back transaction.
		for _, tc := range []struct {
			name, query string
			key         any
		}{
			{"expired lease", expireLease, job.ExecutionID},
			{"engine version", "UPDATE system.engines SET version=version+1 WHERE id=?", entry.EngineID},
			{"authorization version", "UPDATE system.principals SET authorization_version=authorization_version+1 WHERE id=?", reader.PrincipalID},
			{"revoked authorization", revoke, issued.ID},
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
		if err := db.Exec(mutate, strings.Repeat("a", 64), issued.ID).Error; err == nil || !strings.Contains(err.Error(), immutable) {
			t.Fatal("expected immutable source guard", err)
		}
		verify, deliver := input, input
		verify.Phase, deliver.Phase = "verify", "deliver"
		t.Run("cancel between open and delivery", func(t *testing.T) {
			// Roll back this branch so Grant withdrawal below is tested with a live lease.
			tx := db.Begin()
			defer tx.Rollback()
			local := iam.NewKnowledgeAuthorizationService(iam.NewRepository(tx), source.PrepareKnowledgeSourceRead)
			if got, err := local.Authorize(ctx, input); err != nil || got == nil || got.Engine == nil {
				t.Fatal("open before cancellation", err)
			}
			if err := execution.CompleteWithLease(ctx, tx, *lease, execution.ExecutionStatusCancelled, nil); err != nil {
				t.Fatal(err)
			}
			for _, phase := range []iam.KnowledgeAccess{check, input, verify, deliver} {
				if got, err := local.Authorize(ctx, phase); got != nil || !errors.Is(err, iam.ErrExecutionAuthorizationUnavailable) {
					t.Fatal("cancelled execution", phase.Phase, err)
				}
			}
			if err := execution.RenewLeaseBefore(ctx, tx, *lease, time.Minute, &issued.ExpiresAt); !errors.Is(err, commonapi.ErrConflict) {
				t.Fatal("renew cancelled lease", err)
			}
			if err := execution.CompleteWithLease(ctx, tx, *lease, execution.ExecutionStatusSuccess, nil); !errors.Is(err, commonapi.ErrConflict) {
				t.Fatal("complete cancelled lease", err)
			}
		})
		for _, phase := range []iam.KnowledgeAccess{verify, deliver} {
			if got, err := service.Authorize(ctx, phase); err != nil || got.Engine != nil || got.Document == nil || *got.Document != entry {
				t.Fatal("final document check", phase.Phase, err)
			}
		}
		if _, err := source.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(path.EngineID), RequestID: grant.RequestID, Reason: "Withdraw Knowledge source"}); err != nil {
			t.Fatal(err)
		}
		for _, phase := range []iam.KnowledgeAccess{check, input, verify, deliver} {
			deny(phase)
		}
		var events []iam.AuditLog
		if err := db.Where("entity_type=? AND entity_id=? AND tenant_id=? AND result=? AND event_name IN ?", "execution_authorization", strconv.FormatInt(issued.ID, 10), actor.TenantID, iam.AuditResultSucceeded, []string{"iam.execution_authorization.issued", "iam.execution_authorization.consumed"}).Order("id").Find(&events).Error; err != nil {
			t.Fatal(err)
		}
		// Duplicate issue and rejected operations must leave no success receipts.
		want := []string{"issue", "check", "open", "open", "verify", "deliver"}
		if len(events) != len(want) {
			t.Fatalf("got %d successful audit events, want %d", len(events), len(want))
		}
		for i, event := range events {
			var detail struct {
				ExecutionID string `json:"execution_id"`
				Scope       struct {
					Phase  string `json:"phase"`
					Digest string `json:"config_digest"`
					ItemID int64  `json:"item_id"`
				} `json:"source_read_scope"`
			}
			principalID, itemID := runtimeID, entry.ItemID
			if i == 0 {
				principalID, itemID = reader.PrincipalID, 0
			}
			if err := json.Unmarshal(event.Details, &detail); err != nil || detail.ExecutionID != job.ExecutionID ||
				detail.Scope.Phase != want[i] || detail.Scope.Digest != issued.ConfigDigest || detail.Scope.ItemID != itemID ||
				event.PrincipalID == nil || *event.PrincipalID != principalID {
				t.Fatal("unexpected Knowledge audit scope or actor", want[i], err)
			}
		}
		if _, err := source.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(path.EngineID), RequestID: metadata.RequestID, Reason: "Finish metadata counterexample"}); err != nil {
			t.Fatal(err)
		}
		if db.Dialector.Name() == "postgres" {
			t.Run("facts expire during lock wait", func(t *testing.T) {
				// Exercise the execution predicate alone, independent of source Grant state.
				ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
				defer cancel()
				db := db.WithContext(ctx)
				if err := db.Exec("UPDATE common.task_executions SET lease_expires_at=clock_timestamp()+interval '3 seconds' WHERE execution_id=?", job.ExecutionID).Error; err != nil {
					t.Fatal(err)
				}
				hold := db.Begin()
				defer hold.Rollback()
				var holder int
				if err := hold.Raw("SELECT pg_backend_pid() FROM common.task_executions WHERE execution_id=? FOR UPDATE", job.ExecutionID).Row().Scan(&holder); err != nil {
					t.Fatal(err)
				}
				done := make(chan error, 1)
				var n int
				go func() {
					done <- db.Raw("SELECT count(*) FROM system.knowledge_execution_facts(?,?,?,?,?,false,1,?,?,?)", job.ExecutionID, job.TenantID, reader.PrincipalID, reader.MembershipID, principal.AuthorizationVersion, lease.Token, issued.ID, issued.ExpiresAt).Row().Scan(&n)
				}()
				// Require an actual waiter while the lease is still valid.
				for {
					var blocked, live bool
					if err := hold.Raw("SELECT EXISTS (SELECT FROM pg_locks WHERE NOT granted AND ?=ANY(pg_blocking_pids(pid))),lease_expires_at>clock_timestamp() FROM common.task_executions WHERE execution_id=?", holder, job.ExecutionID).Row().Scan(&blocked, &live); err != nil {
						t.Fatal(err)
					}
					if !live {
						t.Fatal("did not observe live lease blocked by the row lock")
					}
					if blocked {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				if err := hold.Exec("SELECT pg_sleep(greatest(0,extract(epoch FROM lease_expires_at-clock_timestamp()))) FROM common.task_executions WHERE execution_id=?", job.ExecutionID).Error; err != nil {
					t.Fatal(err)
				}
				if err := hold.Rollback().Error; err != nil {
					t.Fatal(err)
				}
				if err := <-done; err != nil || n != 0 {
					t.Fatal("returned expired facts after lock wait", n, err)
				}
			})
		}
		t.Log("Knowledge: browser logout invalidated the session but not the sealed execution; no Grant, metadata only, changed document, disabled machine, generic access, scope mutation and revocation rejected")
	})
}

func TestKnowledgeBatchAgainstMySQL(t *testing.T) {
	repo := mysqlSourceGrantRepository(t)
	ctx := t.Context()
	target := plugin.ObjectItemPath(83, "models", "scene.text")
	current := exactNativeObjectFacts(t, target)
	source := NewService(repo, func(e *models.Engine) bool { return e.EngineType == "rustfs" }).
		WithAuthorizationFactsReader(bindingFactsReaderFunc(func(_ context.Context, tenant uint, fp string) (*authorizationfacts.AuthorizationFacts, error) {
			if tenant != 7 || fp != current.ItemFingerprint {
				t.Fatal("unexpected Meta lookup")
			}
			copy := current
			return &copy, nil
		})).
		WithIndependentTargetVerifier(independentVerifierFunc(func(ctx context.Context, tenant int64, path plugin.EngineCatalogPath) (int64, error) {
			if tenant != 7 || path.EngineID != target.EngineID || path.StringPath() != target.StringPath() {
				t.Fatal("unexpected provider target")
			}
			engine, err := repo.engine(ctx, tenant, int64(path.EngineID), false)
			if err != nil {
				return 0, err
			}
			return engine.Version, nil
		}))
	if _, err := source.Create(ctx, CreateInput{Actor: mysqlGrantActor(t, repo, 50001), EngineID: 83, TenantMembershipID: 50003, ExpiresAt: time.Now().Add(time.Hour), Reason: "Authorize exact document grant"}); err != nil {
		t.Fatal(err)
	}
	reader := mysqlGrantActor(t, repo, 50002)
	exerciseKnowledgeBatch(t, repo.db, source, ctx, mysqlGrantActor(t, repo, 50003), userProvenance{PrincipalID: reader.PrincipalID, MembershipID: reader.MembershipID}, target, &current)
}

func issueGrantTenantSession(t *testing.T, identity *iam.Repository, principalID, membershipID int64) (*iam.IssuedBrowserSession, *iam.TokenFamilyService) {
	t.Helper()
	tokens, err := iam.NewTokenFamilyService(identity, iam.BrowserSessionConfig{ResourceTicketOwners: []string{"manager"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := iam.NewContextSelectionService(identity, tokens)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	result, err := selection.BeginContextSelection(ctx, iam.BeginContextSelectionInput{
		PrincipalID: principalID,
		Authentication: iam.SessionAuthentication{
			Methods: []string{"password"}, AssuranceLevel: iam.AssuranceLevelAAL1, AuthenticatedAt: time.Now().UTC().Add(-time.Second),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	session := result.Session
	if result.Challenge != nil {
		session, err = selection.ConsumeContextSelection(ctx, iam.ConsumeContextSelectionInput{
			SelectionTicket: result.Challenge.SelectionTicket,
			Choice:          iam.ContextSelectionChoice{Type: iam.ContextTypeTenant, TenantMembershipID: &membershipID},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if session == nil {
		t.Fatal("required a tenant session")
	}
	return session, tokens
}
