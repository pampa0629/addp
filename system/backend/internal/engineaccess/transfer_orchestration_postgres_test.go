package engineaccess

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/dataitem/authorizationfacts/factstest"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/common/models"
	"github.com/addp/system/internal/iam"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"gorm.io/gorm"
)

// The existing disposable production fixture has a source read grant and a
// creator insert grant, but neither Develop effect permission.
func exerciseTransferDestinations(t *testing.T, db *gorm.DB, s *Service, actor Actor, receipt client.TransferProductionReceipt, insert sourceGrant, revoke func(uuid.UUID)) {
	t.Helper()
	ctx := t.Context()
	src := receipt.SourceReadSet.Paths[0]
	dst := receipt.Target
	other := plugin.TabularItemPath(dst.EngineID, "schema", "production", "other_"+uuid.NewString())
	denied := plugin.TabularItemPath(dst.EngineID, "schema", "production", "denied_"+uuid.NewString())
	b, err := authorizationfacts.NativeCandidateBinding(other)
	if err != nil {
		t.Fatal(err)
	}
	insert.CatalogPath, err = json.Marshal(other)
	if err != nil {
		t.Fatal(err)
	}
	reason := "independent append"
	insert.RequestID, insert.CreatorOriginID, insert.ApprovalMode, insert.ItemFingerprint, insert.Reason = uuid.New(), nil, approvalModeIndependent, b.ItemFingerprint, &reason
	if err := s.repository.transaction(ctx, func(tx *Repository) error { return tx.insertSourceGrant(ctx, &insert) }); err != nil {
		t.Fatal(err)
	}
	// Add an independently revocable second query input. The main source
	// remains readable, so loss of this one Grant alone must stop the run.
	second := plugin.TabularItemPath(src.EngineID, "schema", "public", "second_"+uuid.NewString())
	previous := s.authorizationFacts
	s.WithAuthorizationFactsReader(testMetaFacts{paths: []plugin.EngineCatalogPath{src, dst, second}})
	defer s.WithAuthorizationFactsReader(previous)
	read := insert
	binding := factstest.Binding(second)
	read.RequestID, read.Action, read.ItemFingerprint, read.BoundaryHash = uuid.New(), "read", binding.ItemFingerprint, binding.BoundaryHash
	read.ExpiryMode, read.ExpiresAt = authorization.SharingExpiryAtTime, testFulfillmentExpiry(time.Now().Add(20*time.Second))
	read.CatalogPath, err = json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.repository.transaction(ctx, func(tx *Repository) error { return tx.insertSourceGrant(ctx, &read) }); err != nil {
		t.Fatal(err)
	}
	var status string
	engine := func() *gorm.DB { return db.Table("system.engines").Where("id=?", dst.EngineID) }
	if err := engine().Select("connection_status").Row().Scan(&status); err != nil {
		t.Fatal(err)
	}
	if err := engine().Update("connection_status", "online").Error; err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := engine().Update("connection_status", status).Error; err != nil {
			t.Error(err)
		}
	}()
	u := receipt.UserOrigin
	by := int(u.PrincipalID)
	parentOwner, parentToken, parentUntil := "orch-worker", uuid.NewString(), time.Now().UTC().Add(2*time.Minute)
	parent := execution.TaskExecution{
		Attempt: 1, LeaseOwner: &parentOwner, LeaseToken: &parentToken, LeaseExpiresAt: &parentUntil,
		ExecutionID: uuid.NewString(), TenantID: int(actor.TenantID), Module: "orchestrator", TaskType: "orchestration", Status: "running", TriggerType: "manual", TriggeredBy: &by,
		ActorPrincipalID: &u.PrincipalID, ActorTenantMembershipID: &u.TenantMembershipID, IssuedAuthorizationVersion: &u.AuthorizationVersion,
	}
	save := func(row *execution.TaskExecution) {
		t.Helper()
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Where("execution_id=?", row.ExecutionID).Delete(&execution.TaskExecution{}).Error; err != nil {
				t.Error(err)
			}
		})
	}
	save(&parent)
	ea, err := iam.NewExecutionAuthorizationService(iam.NewRepository(db))
	if err != nil {
		t.Fatal(err)
	}
	kind, scope := iam.PrincipalTypeServicePrincipal, iam.ContextTypeTenant
	audit := iam.AuditMetadata{PrincipalID: &actor.PrincipalID, PrincipalType: &kind, ContextType: &scope, TenantID: &actor.TenantID}
	locator := func(path plugin.EngineCatalogPath) string {
		return fmt.Sprintf("addp://engine/%d/path/%s/%s?type=table", path.EngineID, path.Segments[1].Name, path.Segments[2].Name)
	}
	for _, tc := range []struct {
		name            string
		path            plugin.EngineCatalogPath
		explicit, allow bool
	}{
		{"default", dst, false, true},
		{"mismatch_before_issue", dst, true, false},
		{"mismatch_after_issue", dst, true, true},
		{"explicit_default", dst, true, true},
		{"granted_alternate", other, true, true},
		{"ungranted_alternate", denied, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, token := uuid.New(), uuid.New()
			until := time.Now().Add(time.Minute)
			owner := "isolated"
			lease := execution.Lease{ExecutionID: id.String(), TenantID: parent.TenantID, Owner: owner, Token: token.String(), Attempt: 1}
			source := map[string]any{"locator": locator(src), "data_type": "table", "representation": "native"}
			if tc.name == "default" {
				source["query"] = map[string]any{"language": "sql", "statement": "SELECT * FROM a UNION ALL SELECT * FROM b", "inputs": []map[string]string{
					{"name": "a", "locator": locator(src)}, {"name": "b", "locator": locator(second)},
				}}
			}
			target := map[string]any{
				"data_type": "table", "representation": "native", "override_policy": "existing_table_append",
				"parent_locator": fmt.Sprintf("addp://engine/%d/path/production?type=schema", tc.path.EngineID),
				"name":           tc.path.Segments[2].Name, "policy": map[string]any{"apply_mode": "append"},
			}
			run := execution.TaskExecution{
				ExecutionID: lease.ExecutionID, TenantID: lease.TenantID, Module: "transfer", TaskType: "sync",
				Source: "orchestrator", SourceTaskID: execution.NewSourceTaskIDFromUint(1), ParentExecutionID: &parent.ExecutionID,
				Status: "running", TriggerType: "manual", ExecutionBoundary: "bounded", Attempt: 1,
				LeaseToken: &lease.Token, LeaseOwner: &owner, LeaseExpiresAt: &until,
				ExecutionConfig: models.JSONMap{"runtime": map[string]any{"boundary": "bounded"}, "load": map[string]any{"mode": "snapshot"}, "source": source, "target": target},
			}
			var params map[string]any
			run.Metadata = models.JSONMap{}
			if tc.explicit {
				params = map[string]any{"target_locator": locator(tc.path)}
				run.Metadata["execution_inputs"] = params
			}
			dispatch, err := execution.NewTransferDispatch(execution.Lease{TenantID: parent.TenantID, ExecutionID: parent.ExecutionID, Attempt: 1}, "manual", tc.name, 1, params)
			if err != nil {
				t.Fatal(err)
			}
			dispatch.ChildID = lease.ExecutionID
			run.Metadata["dispatch_id"] = dispatch.ID
			step := func(current, phase, receipt string) {
				t.Helper()
				if err := db.Model(&execution.TaskExecution{}).Where("execution_id=?", parent.ExecutionID).Updates(map[string]any{"current_step": current, "metadata": executiontest.TransferStep(dispatch, phase, receipt)}).Error; err != nil {
					t.Fatal(err)
				}
			}
			step(tc.name, "dispatching", "")
			if err := db.Transaction(func(tx *gorm.DB) error { return execution.InheritOrchestratorActor(tx, &run) }); err != nil {
				t.Fatal(err)
			}
			// Both tables have insert grants. Keep the explicit dispatch unchanged
			// and make the effective configuration and its own digest agree on B.
			changeTarget := func() {
				t.Helper()
				target["name"] = other.Segments[2].Name
				raw, err := json.Marshal(run.ExecutionConfig)
				if err != nil {
					t.Fatal(err)
				}
				sum := sha256.Sum256(raw)
				run.Metadata["dispatch_config_digest"] = hex.EncodeToString(sum[:])
			}
			if tc.name == "mismatch_before_issue" {
				changeTarget()
				tc.path = other
			}
			save(&run)
			req := client.TransferTableWriteRequest{Target: tc.path, EngineVersion: receipt.TargetEngineVersion, ExecutionID: lease.ExecutionID, Attempt: 1, LeaseToken: lease.Token}
			effects := []string{"read", "write"}
			issue := iam.IssueExecutionAuthorizationFromExecutionInput{
				TransferCheck: s.TransferTableCheck(actor), ParentExecutionID: uuid.MustParse(parent.ExecutionID), ExecutionID: id, Attempt: 1, LeaseToken: token, Audience: "transfer",
				Accesses: []iam.ExecutionEngineAccessScope{{EngineID: int64(dst.EngineID), Effects: effects}}, ExpiresIn: time.Hour,
				ServicePrincipalID: actor.PrincipalID, ServiceClientID: "addp-transfer", TenantID: actor.TenantID, Audit: audit,
			}
			decision, err := s.CheckTransferTableWrite(ctx, actor, req)
			if !tc.allow {
				if decision != nil || !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatalf("expected write refusal, got %v", err)
				}
				if got, err := ea.IssueFromExecution(ctx, issue); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatal("unexpected table authorization", err)
				}
				return
			}
			if err != nil || decision.Plan.Grants["insert"] == "" {
				t.Fatal("table decision", err)
			}
			t.Log("insert grant verified")

			expanded := issue
			expanded.Accesses = []iam.ExecutionEngineAccessScope{{EngineID: int64(dst.EngineID), Effects: []string{"read", "write", "ddl"}}}
			if got, err := ea.IssueFromExecution(ctx, expanded); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
				t.Fatal("expanded effects issued", err)
			}
			wrongParent := issue
			wrongParent.ParentExecutionID = uuid.New()
			if got, err := ea.IssueFromExecution(ctx, wrongParent); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
				t.Fatal("unrelated parent issued", err)
			}
			issued, err := ea.IssueFromExecution(ctx, issue)
			if err != nil {
				t.Fatal("issue from execution", err)
			}
			if err := execution.AttachAuthorizationWithLease(ctx, db, lease, issued.ID, issued.ExpiresAt); err != nil {
				t.Fatal(err)
			}
			access := iam.AuthorizeExecutionEngineAccessInput{
				TransferCheck: s.TransferTableCheck(actor), AuthorizationID: issued.ID, ExecutionID: id, EngineID: int64(dst.EngineID), RequiredEffects: effects,
				ServicePrincipalID: actor.PrincipalID, ServiceClientID: "addp-transfer", TenantID: actor.TenantID, Audit: audit,
			}
			if _, err := ea.AuthorizeEngineAccess(ctx, access); err != nil {
				t.Fatal("consume", err)
			}
			rejectRenewal := func() {
				t.Helper()
				if err := execution.RenewLeaseBefore(ctx, db, lease, 2*time.Minute, &decision.ExpiresAt); !errors.Is(err, commonapi.ErrConflict) {
					t.Fatal("obsolete child renewed", err)
				}
			}
			if tc.name == "explicit_default" {
				t.Run("parent lookup failure is not a grant denial", func(t *testing.T) {
					blocker := db.Begin()
					defer blocker.Rollback()
					if err := blocker.Exec("SELECT execution_id FROM common.task_executions WHERE execution_id=? FOR UPDATE", parent.ExecutionID).Error; err != nil {
						t.Fatal(err)
					}
					tx := s.repository.db.Begin()
					defer tx.Rollback()
					if err := tx.Exec("SET LOCAL lock_timeout='150ms'").Error; err != nil {
						t.Fatal(err)
					}
					scoped := *s
					scoped.repository = NewRepository(tx)
					got, err := scoped.CheckTransferTableWrite(ctx, actor, req)
					var state interface{ SQLState() string }
					if got != nil || errors.Is(err, commonapi.ErrForbidden) || !errors.As(err, &state) || state.SQLState() != "55P03" {
						t.Fatal("lost parent query error", err)
					}
				})
				t.Run("renewal locks the current parent until commit", func(t *testing.T) {
					tx := db.Begin()
					defer tx.Rollback()
					if err := execution.RenewLeaseBefore(ctx, tx, lease, 2*time.Minute, &decision.ExpiresAt); err != nil {
						t.Fatal(err)
					}
					var state interface{ SQLState() string }
					err := db.Exec("SELECT execution_id FROM common.task_executions WHERE execution_id=? FOR UPDATE NOWAIT", parent.ExecutionID).Error
					if !errors.As(err, &state) || state.SQLState() != "55P03" {
						t.Fatal("parent lock not held", err)
					}
					if err := tx.Commit().Error; err != nil {
						t.Fatal(err)
					}
				})
			}
			step(tc.name, "waiting", lease.ExecutionID)
			if err := execution.RenewLeaseBefore(ctx, db, lease, 2*time.Minute, &decision.ExpiresAt); err != nil {
				t.Fatal("waiting child failed to renew", err)
			}
			if _, err := ea.AuthorizeEngineAccess(ctx, access); err != nil {
				t.Fatal("waiting for this child", err)
			}
			if tc.name == "mismatch_after_issue" {
				changeTarget()
				result := db.Model(&execution.TaskExecution{}).Where("tenant_id=? AND execution_id=?", lease.TenantID, lease.ExecutionID).
					Updates(map[string]any{"execution_config": run.ExecutionConfig, "metadata": run.Metadata})
				if result.Error != nil || result.RowsAffected != 1 {
					t.Fatal("change effective target", result.Error)
				}
				if got, err := ea.AuthorizeEngineAccess(ctx, access); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatal("changed target allowed engine access", err)
				}
				rejectRenewal()
				req.Target = other
				if got, err := s.CheckTransferTableWrite(ctx, actor, req); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatal("changed target allowed a new write plan", err)
				}
				req.Original, req.ObservationTag = &decision.Plan, decision.ObservationTag
				if got, err := s.CheckTransferTableWrite(ctx, actor, req); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatal("changed target allowed renewal of the old plan", err)
				}
				return
			}
			for _, bad := range []struct{ current, phase, child string }{{tc.name, "waiting", uuid.NewString()}, {"next", "dispatching", ""}, {tc.name, "terminal", lease.ExecutionID}} {
				step(bad.current, bad.phase, bad.child)
				rejectRenewal()
				if got, err := ea.AuthorizeEngineAccess(ctx, access); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatal("obsolete step allowed credentials", err)
				}
				if got, err := s.CheckTransferTableWrite(ctx, actor, req); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatal("obsolete step allowed write", err)
				}
			}
			step(tc.name, "waiting", lease.ExecutionID)
			narrowed := access
			narrowed.RequiredEffects = []string{"read"}
			if got, err := ea.AuthorizeEngineAccess(ctx, narrowed); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
				t.Fatal("partial engine access", err)
			}
			req.Original = &decision.Plan
			req.ObservationTag = decision.ObservationTag
			if _, err := s.CheckTransferTableWrite(ctx, actor, req); err != nil {
				t.Fatal("renew", err)
			}
			if tc.name == "explicit_default" {
				t.Run("expired parent lease rolls back insert", func(t *testing.T) {
					setUntil := func(at time.Time) {
						if err := db.Model(&execution.TaskExecution{}).Where("execution_id=?", parent.ExecutionID).Update("lease_expires_at", at).Error; err != nil {
							t.Fatal(err)
						}
					}
					defer setUntil(parentUntil)
					deadline := time.Now().UTC().Add(10 * time.Second).Truncate(time.Microsecond)
					setUntil(deadline)
					renewed, err := s.CheckTransferTableWrite(ctx, actor, req)
					if err != nil || renewed == nil || !renewed.ExpiresAt.Equal(deadline) {
						t.Fatal("renewal exceeds parent deadline", err)
					}
					name := pgx.Identifier{dst.Segments[1].Name, dst.Segments[2].Name}.Sanitize()
					rollback := openRevocableInsert(t, db, s, actor, req, renewed, name, 4)
					setUntil(time.Now().UTC().Add(-time.Second))
					rejectRenewal()
					if got, err := ea.AuthorizeEngineAccess(ctx, access); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
						t.Fatal("connection after parent expiry", err)
					}
					rollback()
				})

				// The real PostgreSQL target is empty. A stopped parent must
				// reject further credentials and abort the in-flight insert.
				name := pgx.Identifier{dst.Segments[1].Name, dst.Segments[2].Name}.Sanitize()
				checkRollback := openRevocableInsert(t, db, s, actor, req, decision, name, 2)
				setStatus := func(status string) {
					if err := db.Model(&execution.TaskExecution{}).Where("execution_id=?", parent.ExecutionID).Update("status", status).Error; err != nil {
						t.Fatal(err)
					}
				}
				setStatus("failed")
				rejectRenewal()
				defer setStatus("running")
				if got, err := ea.AuthorizeEngineAccess(ctx, access); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatal("connection after parent stop", err)
				}
				checkRollback()
			}
			if tc.name == "default" || tc.name == "granted_alternate" {
				if tc.name == "default" {
					name := pgx.Identifier{dst.Segments[1].Name, dst.Segments[2].Name}.Sanitize()
					checkRollback := openRevocableInsert(t, db, s, actor, req, decision, name, 3)
					// The same two-input query also runs independently. Its
					// persisted version predates a principal-wide change.
					frozen := u.AuthorizationVersion - 1
					standalone := execution.TaskExecution{
						ExecutionID: uuid.NewString(), TenantID: lease.TenantID, Module: execution.ModuleTransfer, TaskType: execution.TaskTypeSync,
						Source: execution.ModuleTransfer, SourceTaskID: run.SourceTaskID, TriggerType: execution.TriggerTypeScheduled,
						TriggeredBy: &by, ActorPrincipalID: &u.PrincipalID, ActorTenantMembershipID: &u.TenantMembershipID, IssuedAuthorizationVersion: &frozen,
						Status: "running", ExecutionBoundary: "bounded", Attempt: 1, LeaseToken: &lease.Token, LeaseOwner: &owner, LeaseExpiresAt: &until,
						ExecutionConfig: run.ExecutionConfig,
					}
					save(&standalone)
					direct := req
					direct.ExecutionID, direct.Original, direct.ObservationTag = standalone.ExecutionID, nil, ""
					allowed, err := s.CheckTransferTableWrite(ctx, actor, direct)
					if err != nil {
						t.Fatal("scheduled after unrelated version change", err)
					}
					if !allowed.ExpiresAt.Equal(*read.ExpiresAt) {
						t.Fatalf("decision deadline %v must follow second input expiry %v", allowed.ExpiresAt, read.ExpiresAt)
					}
					renewal := direct
					renewal.Original, renewal.ObservationTag = &allowed.Plan, allowed.ObservationTag
					if _, err := s.CheckTransferTableWrite(ctx, actor, renewal); err != nil {
						t.Fatal("scheduled renewal", err)
					}
					revoke(read.RequestID)
					checkRollback()
					for _, check := range []client.TransferTableWriteRequest{direct, renewal} {
						if got, err := s.CheckTransferTableWrite(ctx, actor, check); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
							t.Fatal("scheduled after second input withdrawn", err)
						}
					}
				} else {
					revoke(insert.RequestID)
				}
				if got, err := ea.AuthorizeEngineAccess(ctx, access); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatal("connection after withdrawal", err)
				}
				if got, err := s.CheckTransferTableWrite(ctx, actor, req); got != nil || !errors.Is(err, commonapi.ErrForbidden) {
					t.Fatal("renewal after withdrawal", err)
				}
			}
		})
	}
}

func TestTransferEngineScopePairing(t *testing.T) {
	read := iam.ExecutionEngineAccessScope{EngineID: 1, Effects: []string{"read"}}
	write := iam.ExecutionEngineAccessScope{EngineID: 2, Effects: []string{"write"}}
	if !exactTransferEffects(1, 2, []iam.ExecutionEngineAccessScope{write, read}, false) {
		t.Fatal("complete pair refused")
	}
	for _, scope := range []iam.ExecutionEngineAccessScope{read, write} {
		one := []iam.ExecutionEngineAccessScope{scope}
		if !exactTransferEffects(1, 2, one, true) || exactTransferEffects(1, 2, one, false) || exactTransferEffects(2, 1, one, true) || exactTransferEffects(1, 2, []iam.ExecutionEngineAccessScope{scope, scope}, false) {
			t.Fatal("scope mismatch", scope)
		}
	}
}
