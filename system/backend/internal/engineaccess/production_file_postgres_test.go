package engineaccess

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	shared "github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/production"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Run a real writer on another connection after the first history query
// returns, while the repository is still assembling the response.
func afterFirstGrantHistoryQuery(t *testing.T, db *gorm.DB, ctx context.Context, write func(context.Context)) (context.Context, *bool) {
	t.Helper()
	type historyQueryKey struct{}
	readContext := context.WithValue(ctx, historyQueryKey{}, true)
	const callback = "test:after-first-grant-history-query"
	fired := false
	if err := db.Callback().Query().After("gorm:query").Register(callback, func(query *gorm.DB) {
		if fired || query.DryRun || query.Error != nil || query.Statement.Context.Value(historyQueryKey{}) != true ||
			!strings.Contains(query.Statement.SQL.String(), "engine_access_grants") {
			return
		}
		fired = true
		writeContext, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		write(writeContext)
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Callback().Query().Remove(callback); err != nil {
			t.Error(err)
		}
	})
	return readContext, &fired
}

// Real IAM, Grant and migration stores with explicit producer/Meta doubles.
// No real file publication, NFS scan or cross-module T4 is executed here.
func exerciseFileProductionGrants(t *testing.T, db *gorm.DB, tenantID, adminID int64, roles *iam.TenantRoleService, newUser func(*testing.T, time.Duration) (userProvenance, time.Time)) {
	t.Run("file production grant lifecycle", func(t *testing.T) {
		ctx := t.Context()
		tenant := uint(tenantID)
		makeEngine := func(name string) models.Engine {
			e := models.Engine{Name: name, EngineType: "nfs", TenantID: &tenant, Version: 1, LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{"host": name + ".invalid"}, IdentityKey: models.JSONString(`{"host":"` + name + `.invalid"}`)}
			if err := db.Table("system.engines").Create(&e).Error; err != nil {
				t.Fatal(err)
			}
			return e
		}
		sourceEngine, targetEngine := makeEngine("production-source"), makeEngine("production-target")
		var machine iam.Principal
		var membership iam.TenantMembership
		if err := db.Raw("SELECT p.* FROM system.principals p JOIN system.service_principals s ON s.id=p.id WHERE s.name='addp-develop'").Scan(&machine).Error; err != nil || machine.ID == 0 {
			t.Fatal(err)
		}
		if err := db.Where("tenant_id=? AND principal_id=?", tenantID, machine.ID).Take(&membership).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Table("system.oauth_clients").Where("client_id='addp-develop'").Updates(map[string]any{"status": "active", "client_secret_hash": "disposable_fixture_only"}).Error; err != nil {
			t.Fatal(err)
		}
		defer db.Table("system.oauth_clients").Where("client_id='addp-develop'").Update("status", "disabled")
		if err := db.First(&machine, machine.ID).Error; err != nil {
			t.Fatal(err)
		}
		actor := ProductionRuntimeActor{Actor: Actor{TenantID: tenantID, PrincipalID: machine.ID, MembershipID: membership.ID, AuthorizationVersion: machine.AuthorizationVersion, TokenExpiresAt: time.Now().Add(time.Minute)}, ClientID: "addp-develop"}
		user, _ := newUser(t, time.Hour)
		role, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{TenantID: tenantID, RoleKey: "custom.file_production_execute", Name: "File producer", PermissionKeys: []string{"develop.task.execute", "system.execution_authorization.create"}, ActorPrincipalID: adminID})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{TenantID: tenantID, MembershipID: user.MembershipID, RoleIDs: []int64{role.ID}, ActorPrincipalID: adminID, Reason: "Execution without Grant administration"}); err != nil {
			t.Fatal(err)
		}
		p, err := iam.NewRepository(db).GetPrincipal(ctx, user.PrincipalID)
		if err != nil {
			t.Fatal(err)
		}
		user.AuthorizationVersion = p.AuthorizationVersion
		var receipt production.Receipt
		var remoteErr error
		bindings := map[string]authorizationfacts.Binding{}
		facts := map[string]authorizationfacts.AuthorizationFacts{}
		fresh := func(engine uint, sources production.SourceEvidence) {
			id, operation := uuid.NewString(), uuid.NewString()
			path := plugin.FileItemPath(engine, "outputs/"+operation+".gpkg")
			f := developGeoPackageFacts(t, path)
			b, e := f.ApprovedBinding()
			if e != nil {
				t.Fatal(e)
			}
			facts[b.ItemFingerprint], bindings[b.ItemFingerprint] = *f, b
			receipt = production.Receipt{Reference: production.Reference{Owner: "develop", ExecutionID: id, ResultID: operation}, TenantID: tenantID, TargetEngineVersion: 1, Attempt: 1, OperationID: operation, CommittedAt: time.Now().UTC(), Origin: &production.UserOrigin{PrincipalID: user.PrincipalID, MembershipID: user.MembershipID, AuthorizationVersion: user.AuthorizationVersion}, Primary: path, Objects: []production.CommittedObject{{Target: path, Created: true}}, Sources: sources}
		}
		registry, err := production.NewRegistry(production.Owner{Module: "develop", ClientID: "addp-develop", ReceiptPermission: "develop.production_receipt.read", ExecutionPermission: "develop.task.execute", ReadReceipt: func(_ context.Context, tenant uint, ref production.Reference) (*production.Receipt, error) {
			if remoteErr != nil {
				return nil, remoteErr
			}
			if int64(tenant) != tenantID || ref != receipt.Reference {
				return nil, production.ErrEvidence
			}
			copy := receipt
			return &copy, nil
		}})
		if err != nil {
			t.Fatal(err)
		}
		svc := NewService(NewRepository(db), nil).WithProductionRegistry(registry).
			WithAuthorizationFactsReader(bindingFactsReaderFunc(func(_ context.Context, _ uint, fp string) (*authorizationfacts.AuthorizationFacts, error) {
				f, ok := facts[fp]
				if !ok {
					return nil, errors.New("unknown fixture target")
				}
				return &f, remoteErr
			})).
			WithProductionIdentificationReader(productionIdentificationFunc(func(_ context.Context, _ uint, ref production.Reference) (*client.MetaProductionIdentification, error) {
				fp, _ := authorizationfacts.PrimaryCandidateFingerprint(receipt.Primary)
				b := bindings[fp]
				return &client.MetaProductionIdentification{Reference: ref, TenantID: tenantID, ScanExecutionID: uuid.NewString(), Status: "success", EngineVersion: 1, LogicalItemState: "new", Binding: &b}, remoteErr
			}))
		fresh(sourceEngine.ID, production.SourceEvidence{Kind: production.SourcesNone})
		first, err := svc.IssueInitialProductionGrant(ctx, actor, receipt.Reference)
		if err != nil || first.Outcome != "issued" || first.Grant.ExpiryMode != shared.SharingExpiryUntilRevoked {
			t.Fatal(first, err)
		}
		source := receipt.Primary
		fp, _ := authorizationfacts.PrimaryCandidateFingerprint(source)
		sourceBinding := bindings[fp]
		var stored sourceGrant
		if err := db.Where("request_id=?", first.Grant.RequestID).Take(&stored).Error; err != nil || len(stored.FileComposition) == 0 {
			t.Fatal("file composition missing from canonical Grant", err)
		}
		readSet, _ := plugin.NewQueryReadSet(source)
		sources := production.SourceEvidence{Kind: production.SourcesDataItems, ReadSet: readSet, EngineVersions: []production.EngineVersion{{EngineID: int64(sourceEngine.ID), Version: 1}}}
		fresh(targetEngine.ID, sources)
		secondRef, target := receipt.Reference, receipt.Primary
		second, err := svc.IssueInitialProductionGrant(ctx, actor, secondRef)
		if err != nil || second.Outcome != "issued" || second.Grant.ExpiresAt == nil {
			t.Fatal("file source did not constrain derived expiry", second, err)
		}
		targetFP, _ := authorizationfacts.PrimaryCandidateFingerprint(target)
		coverage := func(path plugin.EngineCatalogPath, binding authorizationfacts.Binding) bool {
			rules, e := NewRepository(db).readCurrentSourceRules(ctx, sourceReadRequest{TenantID: tenantID, Source: user, Action: "read", Targets: []plugin.EngineCatalogPath{path}, Bindings: []authorizationfacts.Binding{binding}})
			if e != nil {
				t.Fatal(e)
			}
			return rules.Covered
		}
		if !coverage(source, sourceBinding) || !coverage(target, bindings[targetFP]) {
			t.Fatal("canonical file Grant unreadable")
		}
		t.Run("independent file grants within one execution", func(t *testing.T) {
			fresh(targetEngine.ID, sources)
			receipt.Reference.ExecutionID = secondRef.ExecutionID
			sibling, err := svc.IssueInitialProductionGrant(ctx, actor, receipt.Reference)
			if err != nil || sibling.Outcome != "issued" || sibling.Grant == nil || sibling.Grant.RequestID == second.Grant.RequestID {
				t.Fatal("sibling reused the first initial grant", sibling, err)
			}
			var persisted sourceGrant
			if err := db.Where("request_id=?", sibling.Grant.RequestID).Take(&persisted).Error; err != nil || persisted.Action != "read" {
				t.Fatal("sibling did not receive a read grant", err)
			}
			siblingFP, _ := authorizationfacts.PrimaryCandidateFingerprint(receipt.Primary)
			if !coverage(receipt.Primary, bindings[siblingFP]) || !coverage(target, bindings[targetFP]) {
				t.Fatal("independent DataItem coverage missing")
			}
		})

		t.Run("initial production grant commits between history queries", func(t *testing.T) {
			fresh(targetEngine.ID, sources)
			ref, target := receipt.Reference, receipt.Primary
			observer, expires := newUser(t, time.Hour)
			role, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{
				TenantID: tenantID, RoleKey: "custom.production_history_probe",
				Name: "Production history observer", ActorPrincipalID: adminID,
				PermissionKeys: []string{"system.engine_access_grant.read", "system.engine_access_grant.revoke"},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{
				TenantID: tenantID, MembershipID: observer.MembershipID, RoleIDs: []int64{role.ID},
				ActorPrincipalID: adminID, Reason: "Disposable T2 history observer",
			}); err != nil {
				t.Fatal(err)
			}
			observerPrincipal, err := iam.NewRepository(db).GetPrincipal(ctx, observer.PrincipalID)
			if err != nil {
				t.Fatal(err)
			}
			var now time.Time
			if err := db.Raw("SELECT clock_timestamp()").Scan(&now).Error; err != nil {
				t.Fatal(err)
			}
			delegation := Delegation{
				TenantID: tenantID, EngineID: int64(targetEngine.ID), TenantMembershipID: observer.MembershipID,
				Status: "active", Version: 1, GrantedByPrincipalID: adminID, GrantedAt: now, ExpiresAt: expires,
				GrantReason: "Disposable T2 history observer",
			}
			if err := db.Create(&delegation).Error; err != nil {
				t.Fatal(err)
			}
			historyActor := Actor{
				TenantID: tenantID, PrincipalID: observer.PrincipalID, MembershipID: observer.MembershipID,
				AuthorizationVersion: observerPrincipal.AuthorizationVersion, TokenExpiresAt: now.Add(time.Minute),
			}
			engine := int64(targetEngine.ID)
			filter := SourceGrantFilter{CatalogPath: &target, RecipientType: "user", RecipientID: user.PrincipalID}
			before, beforeTotal, err := svc.ListSourceGrants(ctx, historyActor, engine, 1, 100, filter)
			if err != nil || beforeTotal != 0 || len(before) != 0 {
				t.Fatalf("history before issuance: total=%d rows=%d err=%v", beforeTotal, len(before), err)
			}

			var issued *shared.InitialProductionResult
			var issuedErr error
			readContext, writerRan := afterFirstGrantHistoryQuery(t, db, ctx, func(writeContext context.Context) {
				issued, issuedErr = svc.IssueInitialProductionGrant(writeContext, actor, ref)
			})
			observed, observedTotal, err := svc.ListSourceGrants(readContext, historyActor, engine, 1, 100, filter)
			if err != nil || !*writerRan || issuedErr != nil || issued == nil || issued.Outcome != "issued" || issued.Grant == nil {
				t.Fatalf("issuance did not commit during pagination: history=%v ran=%v issuer=%v result=%v", err, *writerRan, issuedErr, issued)
			}
			if observedTotal != 0 || len(observed) != 0 {
				t.Errorf("before commit snapshot: total=%d rows=%d, want 0/0", observedTotal, len(observed))
			}
			grantID := issued.Grant.RequestID
			verified, verifiedTotal, err := svc.ListSourceGrants(ctx, historyActor, engine, 1, 100, filter)
			if err != nil || verifiedTotal != 1 || len(verified) != 1 || verified[0].RequestID != grantID ||
				verified[0].RecipientID != user.PrincipalID || verified[0].Action != "read" ||
				verified[0].ProductionExecutionID == nil || verified[0].ProductionExecutionID.String() != ref.ExecutionID ||
				verified[0].ExpiryMode != "at_time" || verified[0].ExpiresAt == nil {
				t.Fatalf("the committed grant was not recovered exactly: total=%d rows=%d err=%v", verifiedTotal, len(verified), err)
			}
			if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{
				Actor: historyActor, EngineID: engine, RequestID: grantID, Reason: "Verify revoked Grant history",
			}); err != nil {
				t.Fatal(err)
			}
			filter.State = "revoked"
			after, afterTotal, err := svc.ListSourceGrants(ctx, historyActor, engine, 1, 1, filter)
			if err != nil || afterTotal != 1 || len(after) != 1 || after[0].RequestID != grantID || after[0].Revocation == nil {
				t.Fatalf("revoked history: total=%d rows=%d err=%v", afterTotal, len(after), err)
			}
			empty, emptyTotal, err := svc.ListSourceGrants(ctx, historyActor, engine, 2, 1, filter)
			if err != nil || emptyTotal != 1 || empty == nil || len(empty) != 0 {
				t.Fatalf("out-of-range page: total=%d rows=%v err=%v", emptyTotal, empty, err)
			}
			filter.State = "active"
			active, activeTotal, err := svc.ListSourceGrants(ctx, historyActor, engine, 1, 1, filter)
			if err != nil || activeTotal != 0 || len(active) != 0 {
				t.Fatalf("revoked Grant appears active: total=%d rows=%d err=%v", activeTotal, len(active), err)
			}
			t.Logf("concurrent issuance total=%d rows=%d, subsequent total=%d rows=%d, revoked total=%d rows=%d, empty page total=%d",
				observedTotal, len(observed), verifiedTotal, len(verified), afterTotal, len(after), emptyTotal)
		})
		// A separately qualified administrator withdraws the source permission.
		op, _ := newUser(t, time.Hour)
		opRole, e := roles.CreateRole(ctx, iam.CreateTenantRoleInput{TenantID: tenantID, RoleKey: "custom.file_production_revoke", Name: "File revoke", PermissionKeys: []string{"system.engine_access_delegation.create", "system.engine_access_grant.revoke"}, ActorPrincipalID: adminID})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{TenantID: tenantID, MembershipID: op.MembershipID, RoleIDs: []int64{opRole.ID}, ActorPrincipalID: adminID, Reason: "Explicit source withdrawal"}); e != nil {
			t.Fatal(e)
		}
		opPrincipal, e := iam.NewRepository(db).GetPrincipal(ctx, op.PrincipalID)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = svc.RevokeGrant(ctx, RevokeGrantInput{Actor: Actor{TenantID: tenantID, PrincipalID: op.PrincipalID, MembershipID: op.MembershipID, AuthorizationVersion: opPrincipal.AuthorizationVersion, TokenExpiresAt: time.Now().Add(time.Minute)}, EngineID: int64(sourceEngine.ID), RequestID: first.Grant.RequestID, Reason: "Withdraw source"}); e != nil {
			t.Fatal(e)
		}
		if coverage(source, sourceBinding) || !coverage(target, bindings[targetFP]) {
			t.Fatal("source withdrawal cascaded to materialized output")
		}
		remoteErr = errors.New("owner unavailable after issuance")
		replayed, e := svc.IssueInitialProductionGrant(ctx, actor, secondRef)
		if e != nil || !reflect.DeepEqual(replayed.Grant, second.Grant) {
			t.Fatal("replay changed original Grant/expiry", replayed, e)
		}
		remoteErr = nil
		fresh(targetEngine.ID, sources)
		denied, e := svc.IssueInitialProductionGrant(ctx, actor, receipt.Reference)
		if e != nil || denied.Outcome != "denied" || denied.DenialCode != "source_access_denied" {
			t.Fatal("revoked source permitted new output Grant", denied, e)
		}
		fresh(targetEngine.ID, sources)
		if e := db.Table("system.engines").Where("id=?", sourceEngine.ID).Update("version", 2).Error; e != nil {
			t.Fatal(e)
		}
		changed, e := svc.IssueInitialProductionGrant(ctx, actor, receipt.Reference)
		if e != nil || changed.Outcome != "denied" || changed.DenialCode != "engine_changed" {
			t.Fatal("current source version replaced frozen version", changed, e)
		}
	})
}
