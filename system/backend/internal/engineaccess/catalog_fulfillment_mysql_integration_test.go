package engineaccess

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
	"github.com/google/uuid"
)

func mysqlGrantActor(t *testing.T, repo *Repository, memberID int64) Actor {
	t.Helper()
	actor := Actor{TenantID: 7, MembershipID: memberID, TokenExpiresAt: time.Now().Add(time.Minute)}
	err := repo.db.Raw(`SELECT p.id,p.authorization_version FROM system.tenant_memberships m
            JOIN system.principals p ON p.id=m.principal_id WHERE m.tenant_id=? AND m.id=?`, actor.TenantID, memberID).
		Row().Scan(&actor.PrincipalID, &actor.AuthorizationVersion)
	if err != nil {
		t.Fatal(err)
	}
	return actor
}

func TestCatalogFulfillmentServiceAgainstMySQL(t *testing.T) {
	repo := mysqlSourceGrantRepository(t)
	ctx := t.Context()
	actorFor := func(memberID int64) Actor { return mysqlGrantActor(t, repo, memberID) }
	t.Run("DevelopFileSourceGrantRevocation", func(t *testing.T) {
		db := repo.db.Begin()
		if db.Error != nil {
			t.Fatal(db.Error)
		}
		t.Cleanup(func() {
			if err := db.Rollback().Error; err != nil {
				t.Error(err)
			}
		})
		files := NewRepository(db)
		target := engineplugin.FileItemPath(99, "develop/grant-check.gpkg")
		current := developGeoPackageFacts(t, target)
		service := NewService(files, func(e *models.Engine) bool { return e.EngineType == "nfs" }).
			WithAuthorizationFactsReader(bindingFactsReaderFunc(func(_ context.Context, tenant uint, fp string) (*authorizationfacts.AuthorizationFacts, error) {
				if tenant != 7 || fp != current.ItemFingerprint {
					t.Fatal("unexpected Meta lookup")
				}
				return current, nil
			})).
			WithIndependentTargetVerifier(independentVerifierFunc(func(ctx context.Context, tenant int64, path engineplugin.EngineCatalogPath) (int64, error) {
				if tenant != 7 || path.StringPath() != target.StringPath() {
					t.Fatal("unexpected provider target")
				}
				engine, err := files.engine(ctx, tenant, int64(path.EngineID), false)
				if err != nil {
					return 0, err
				}
				return engine.Version, nil
			}))
		if _, err := service.Create(ctx, CreateInput{Actor: mysqlGrantActor(t, files, 50001), EngineID: 99, TenantMembershipID: 50003,
			ExpiresAt: time.Now().Add(time.Hour), Reason: "Authorize test file grants"}); err != nil {
			t.Fatal(err)
		}
		reader := mysqlGrantActor(t, files, 50002)
		input := CreateIndependentGrantInput{Actor: mysqlGrantActor(t, files, 50003), EngineID: 99, RequestID: uuid.New(), CatalogPath: target,
			ItemFingerprint: current.ItemFingerprint, ExpectedBoundaryHash: *current.BoundaryHash,
			RecipientType: "user", RecipientID: reader.PrincipalID, Action: "read", ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Approve complete GeoPackage"}
		exerciseDevelopFileGrant(t, db, service, ctx, input, userProvenance{PrincipalID: reader.PrincipalID, MembershipID: reader.MembershipID, AuthorizationVersion: reader.AuthorizationVersion}, current)
	})
	base := testFulfillmentRequest()
	svc := NewService(repo, func(e *models.Engine) bool { return e.EngineType == "postgresql" }).
		WithAuthorizationFactsReader(testMetaFacts{paths: []engineplugin.EngineCatalogPath{base.Path}})
	manager := actorFor(50001)
	delegation, err := svc.Create(ctx, CreateInput{Actor: manager, EngineID: 12, TenantMembershipID: 50003,
		ExpiresAt: time.Now().Add(time.Hour), Reason: "Catalog fulfillment"})
	if err != nil {
		t.Fatal(err)
	}
	provenance := func(actor Actor) shared.SharingFulfillmentOperator {
		return shared.SharingFulfillmentOperator{PrincipalID: actor.PrincipalID, MembershipID: actor.MembershipID, AuthorizationVersion: actor.AuthorizationVersion}
	}
	caller := FulfillmentRuntimeActor{Actor: actorFor(50004), ClientID: "addp-catalog"}
	binding := shared.SharingFulfillmentBinding{ItemFingerprint: base.ItemFingerprint, BoundaryHash: base.BoundaryHash, CallerPrincipalID: caller.PrincipalID,
		Operator: provenance(actorFor(50003)), Path: base.Path, DecisionID: base.DecisionID, RecipientType: "user", RecipientID: 40002,
		Action: "read", ExpiryMode: shared.SharingExpiryUntilRevoked}
	confirmer := provenance(actorFor(50002))
	calls := 0
	svc.WithFulfillmentBasisReader(fulfillmentBasisFunc(func(_ context.Context, tenant uint, id uuid.UUID, actual shared.SharingFulfillmentBinding) (*shared.SharingFulfillmentBasis, error) {
		calls++
		return &shared.SharingFulfillmentBasis{RequestID: id, TenantID: int64(tenant), Binding: actual, Confirmation: confirmer}, nil
	}))
	id := uuid.New()
	accepted, err := svc.AcceptFulfillment(ctx, caller, id, binding)
	if err != nil || accepted == nil || accepted.Outcome != "accepted" || accepted.Deadline == nil || accepted.Deadline.Sub(accepted.RecordedAt) != 5*time.Minute {
		t.Fatalf("first acceptance: %+v, %v", accepted, err)
	}
	recovered, err := svc.ResolveFulfillment(ctx, caller, id, binding)
	if err != nil || !recovered.Found || recovered.Resolution.RequestID != id {
		t.Fatalf("receipt recovery: %+v, %v", recovered, err)
	}
	if _, err := svc.AcceptFulfillment(ctx, caller, id, binding); err != nil || calls != 1 {
		t.Fatalf("historical acceptance: basis calls=%d, %v", calls, err)
	}
	configureSearchObservationFixture(t, svc)
	searchToken := issueMySQLTenantSession(t, repo, confirmer.PrincipalID, confirmer.MembershipID)
	search := shared.SourceSearchCheckRequest{QueryNonce: strings.Repeat("1", 32), Targets: []engineplugin.EngineCatalogPath{}}
	observeSearch := func() string {
		t.Helper()
		result, err := svc.CheckManagerSearchRead(ctx, searchToken, search)
		if err != nil || !result.Matches(search) {
			t.Fatalf("observe Manager search: %+v, %v", result, err)
		}
		return result.ObservationTag
	}
	checkCursor := func(tag string, changed bool) {
		t.Helper()
		replay := search
		replay.ExpectedObservationTag = &tag
		result, err := svc.CheckManagerSearchRead(ctx, searchToken, replay)
		if changed {
			if result != nil || !errors.Is(err, ErrSearchContextChanged) {
				t.Fatalf("old search cursor not invalidated: %+v, %v", result, err)
			}
		} else if err != nil || !result.Matches(replay) {
			t.Fatalf("unchanged search cursor not reusable: %+v, %v", result, err)
		}
	}
	checkSearchTarget := func(tag string, visible bool) {
		t.Helper()
		request := search
		request.Targets = []engineplugin.EngineCatalogPath{base.Path}
		request.ExpectedObservationTag = &tag
		result, err := svc.CheckManagerSearchRead(ctx, searchToken, request)
		if err != nil || !result.Matches(request) || len(result.Targets) != 1 ||
			result.Targets[0].Visible != visible || result.Targets[0].ContentReadable != visible {
			t.Fatalf("search target visibility=%v: %+v, %v", visible, result, err)
		}
	}
	beforeIssue := observeSearch()
	checkCursor(beforeIssue, false)
	checkSearchTarget(beforeIssue, false)
	first, err := svc.IssueFulfillmentGrant(ctx, caller, id, binding)
	if err != nil || first.RequestID != id || first.GrantedAt.IsZero() {
		t.Fatalf("first issue: %+v, %v", first, err)
	}
	checkCursor(beforeIssue, true)
	beforeRevocation := observeSearch()
	checkSearchTarget(beforeRevocation, true)
	rollback := errors.New("rollback engine version change")
	if err := repo.transaction(ctx, func(tx *Repository) error {
		if err := tx.db.Exec("UPDATE system.engines SET version=version+1 WHERE tenant_id=7 AND id=12").Error; err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatalf("rolled back engine update: %v", err)
	}
	checkCursor(beforeRevocation, false)
	relation := sourceGrant{TenantID: 7, EngineID: int64(binding.Path.EngineID), ItemFingerprint: binding.ItemFingerprint, RecipientType: binding.RecipientType, RecipientID: binding.RecipientID, Action: binding.Action}
	relation.CatalogPath, err = encodeFulfillmentPath(binding.Path)
	if err != nil {
		t.Fatal(err)
	}
	checkActive := func(want uuid.UUID) {
		t.Helper()
		rows, err := repo.activeRelationGrants(ctx, relation)
		if err != nil {
			t.Fatal(err)
		}
		if want == uuid.Nil && len(rows) == 0 {
			return
		}
		if len(rows) != 1 || rows[0].RequestID != want {
			t.Fatalf("expected active request %s, got %+v", want, rows)
		}
	}
	checkVisibility := func(want string) {
		t.Helper()
		result, err := repo.readCurrentSourceRules(ctx, sourceReadRequest{
			Action: shared.SourceAccessMetadataRead, TenantID: 7,
			Source:  userProvenance{PrincipalID: confirmer.PrincipalID, MembershipID: confirmer.MembershipID, AuthorizationVersion: confirmer.AuthorizationVersion},
			Targets: []engineplugin.EngineCatalogPath{base.Path}, Bindings: testReadBindings(base.Path),
		})
		if err != nil || len(result.Targets) != 1 || result.Targets[0].Reason != want || result.Covered != (want == "grant") {
			t.Fatalf("metadata visibility: expected %s, got %+v, %v", want, result, err)
		}
		source := userProvenance{PrincipalID: confirmer.PrincipalID, MembershipID: confirmer.MembershipID, AuthorizationVersion: confirmer.AuthorizationVersion}
		ranges, err := repo.metadataRefreshRanges(ctx, 7, source, shared.MetadataRefreshQuery{Kind: "item", Target: base.Path})
		if err != nil || (len(ranges) == 1) != (want == "grant") || len(ranges) > 1 {
			t.Fatalf("item refresh expected %s, ranges=%+v error=%v", want, ranges, err)
		}
		if result.ExpiresAt != nil {
			t.Fatalf("unexpected deadline: %v", result.ExpiresAt)
		}
	}
	checkActive(id)
	checkVisibility("grant")
	secondID := uuid.New()
	secondBinding := binding
	secondBinding.DecisionID = uuid.New()
	if _, err := svc.AcceptFulfillment(ctx, caller, secondID, secondBinding); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.IssueFulfillmentGrant(ctx, caller, secondID, secondBinding); !errors.Is(err, ErrGrantRelationExists) {
		t.Fatalf("duplicate active relation: %v", err)
	}
	withdrawal := RevokeGrantInput{Actor: actorFor(50003), EngineID: 12, RequestID: id, Reason: "withdraw Catalog access"}
	denied := withdrawal
	denied.Actor = actorFor(50002)
	if _, err := svc.RevokeGrant(ctx, denied); !errors.Is(err, commonapi.ErrForbidden) {
		t.Fatalf("unauthorized revocation: %v", err)
	}
	checkActive(id)
	filter := SourceGrantFilter{CatalogPath: &binding.Path, RecipientType: binding.RecipientType, RecipientID: binding.RecipientID, State: "active"}
	var revoked *GrantRevocation
	var revokeErr error
	readContext, writerRan := afterFirstGrantHistoryQuery(t, repo.db, ctx, func(writeContext context.Context) {
		revoked, revokeErr = svc.RevokeGrant(writeContext, withdrawal)
	})
	var concurrent []SourceGrantView
	var concurrentTotal int64
	err = repo.transaction(readContext, func(tx *Repository) error {
		var queryErr error
		concurrent, concurrentTotal, queryErr = tx.listSourceGrants(readContext, 7, 12, 1, 100, filter)
		return queryErr
	})
	if !*writerRan || revokeErr != nil || revoked == nil || revoked.RevokedAt.Before(first.GrantedAt) ||
		len(revoked.RevokedRequestIDs) != 1 || revoked.RevokedRequestIDs[0] != id {
		t.Fatalf("withdraw did not commit during pagination: ran=%v receipt=%+v err=%v", *writerRan, revoked, revokeErr)
	}
	if err != nil || concurrentTotal != 1 || len(concurrent) != 1 || concurrent[0].RequestID != id || concurrent[0].Revocation != nil {
		t.Fatalf("MySQL active history during withdrawal: total=%d rows=%d err=%v", concurrentTotal, len(concurrent), err)
	}
	filter.State = "revoked"
	history, total, err := repo.listSourceGrants(ctx, 7, 12, 1, 100, filter)
	if err != nil || total != 1 || len(history) != 1 || history[0].RequestID != id || history[0].Revocation == nil {
		t.Fatalf("MySQL revoked history: total=%d rows=%d err=%v", total, len(history), err)
	}
	observation := history[0].Revocation
	if observation.RequestID != id || !observation.RevokedAt.Equal(revoked.RevokedAt) ||
		observation.RevokedByPrincipalID != withdrawal.Actor.PrincipalID || observation.Reason != revoked.Reason ||
		len(observation.RevokedRequestIDs) != 1 || observation.RevokedRequestIDs[0] != id {
		t.Fatalf("MySQL withdrawal evidence differs: %+v", observation)
	}
	t.Log("MySQL concurrent withdrawal: active page 1/1 without withdrawal, subsequent revoked page 1/1 with matching withdrawal")
	checkCursor(beforeRevocation, true)
	afterRevocation := observeSearch()
	again, err := svc.RevokeGrant(ctx, withdrawal)
	if err != nil || !again.RevokedAt.Equal(revoked.RevokedAt) {
		t.Fatalf("repeat withdrawal: %+v, %v", again, err)
	}
	checkCursor(afterRevocation, false)
	checkSearchTarget(afterRevocation, false)
	t.Log("Manager search: committed Grant and revocation each invalidate the prior cursor; rollback and replay retain it")
	checkActive(uuid.Nil)
	checkVisibility("no_grant")
	second, err := svc.IssueFulfillmentGrant(ctx, caller, secondID, secondBinding)
	if err != nil || second.RequestID != secondID {
		t.Fatalf("reissue: %+v, %v", second, err)
	}
	if _, err := svc.IssueFulfillmentGrant(ctx, caller, id, binding); err != nil {
		t.Fatalf("historical retry: %v", err)
	}
	checkActive(secondID)
	t.Run("current grant management list", func(t *testing.T) {
		path := base.Path
		filter := SourceGrantFilter{CatalogPath: &path, RecipientType: binding.RecipientType, RecipientID: binding.RecipientID}
		observed, count, err := repo.listAccountGrantRelations(ctx, 7, 12, binding.RecipientID, 1, 100, filter)
		if err != nil || count != 1 || len(observed) != 1 {
			t.Fatalf("account target count %d: %v", count, err)
		}
		item := observed[0]
		if item.RequestID != nil || item.GrantCount != 1 || item.Inspection == nil || item.Inspection.Reason != "grant" || !item.Inspection.RuleCovered ||
			len(item.Inspection.Sources) != 1 || item.Inspection.Sources[0].RequestID != secondID || item.Inspection.Sources[0].RecipientID != binding.RecipientID {
			t.Fatalf("account source/anchor mismatch: %+v", item.Inspection)
		}
		empty, count, err := repo.listAccountGrantRelations(ctx, 7, 12, binding.RecipientID, 2, 1, filter)
		if err != nil || count != 1 || len(empty) != 0 {
			t.Fatalf("empty account page: %d, %v", count, err)
		}
		if _, _, err := repo.listAccountGrantRelations(ctx, 7, 12, 999999, 1, 1, filter); !errors.Is(err, commonapi.ErrNotFound) {
			t.Fatalf("unknown account: %v", err)
		}
		for _, f := range []SourceGrantFilter{filter, {TableSearch: strings.TrimSpace(path.Segments[len(path.Segments)-1].Name), RecipientType: binding.RecipientType, RecipientID: binding.RecipientID}} {
			rows, total, err := repo.directGrantRelations(ctx, 7, 12, 1, 100, f)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, row := range rows {
				if row.RequestID != nil && *row.RequestID == secondID {
					found = row.GrantCount == 1 && row.GrantedAt != nil && row.Action == binding.Action
				}
				if row.RequestID != nil && *row.RequestID == id {
					t.Fatal("revoked anchor returned")
				}
			}
			if !found || total < int64(len(rows)) {
				t.Fatalf("current relation missing: count=%d rows=%d", total, len(rows))
			}
			empty, otherTotal, err := repo.directGrantRelations(ctx, 7, 12, int(total)+1, 1, f)
			if err != nil || len(empty) != 0 || otherTotal != total {
				t.Fatalf("empty page total %d, want %d: %v", otherTotal, total, err)
			}
		}
	})
	for _, fixture := range []struct {
		id   uint
		kind string
	}{{87, "hdfs"}, {82, "ftp"}} {
		id, kind := fixture.id, fixture.kind
		t.Run(kind+" file read and metadata visibility", func(t *testing.T) {
			path := engineplugin.FileItemPath(id, "table-files/orders.csv")
			sibling := engineplugin.FileItemPath(id, "sibling/orders.csv")
			facts := hdfsSingleFileFacts(t, path, "csv")
			other := hdfsSingleFileFacts(t, sibling, "csv")
			metadata, err := facts.MetadataBinding()
			if err != nil {
				t.Fatal(err)
			}
			current := facts.SingleFileRead
			source := userProvenance{PrincipalID: confirmer.PrincipalID, MembershipID: confirmer.MembershipID, AuthorizationVersion: confirmer.AuthorizationVersion}
			operator, reason := actorFor(50001), "read table files"
			navigation := NewService(repo, func(e *models.Engine) bool { return e.EngineType == kind }).
				WithAuthorizationFactsReader(bindingFactsReaderFunc(func(_ context.Context, tenant uint, fp string) (*authorizationfacts.AuthorizationFacts, error) {
					if tenant != 7 || fp != current.ItemFingerprint {
						t.Fatal("unexpected table file navigation target")
					}
					return facts, nil
				}))
			root := engineplugin.EngineCatalogRootPath(engineplugin.FileCatalogModel(), path.EngineID)
			q := shared.SourceNavigationCheckRequest{Targets: []engineplugin.EngineCatalogPath{root}}
			for _, directory := range []bool{false, true} {
				target := path
				grant := sourceGrant{RequestID: uuid.New(), ApprovalMode: approvalModeIndependent, TenantID: 7, EngineID: int64(path.EngineID),
					RecipientType: "user", RecipientID: confirmer.PrincipalID, Action: shared.SourceAccessRead, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: &reason,
					OperatorPrincipalID: operator.PrincipalID, OperatorMembershipID: operator.MembershipID, OperatorAuthorizationVersion: operator.AuthorizationVersion}
				if directory {
					target.Segments = target.Segments[:2]
					recursive := false
					grant.NodeRecursive = &recursive
				} else {
					grant.ItemFingerprint, grant.BoundaryHash = current.ItemFingerprint, current.BoundaryHash
					grant.FileComposition, err = json.Marshal(current.FileComposition)
					if err != nil {
						t.Fatal(err)
					}
				}
				grant.CatalogPath, err = json.Marshal(target)
				if err != nil {
					t.Fatal(err)
				}
				if err := repo.transaction(ctx, func(tx *Repository) error { return tx.insertSourceGrant(ctx, &grant) }); err != nil {
					t.Fatal(err)
				}
				check := func(active bool) {
					t.Helper()
					rules, err := repo.queryCurrentSourceRules(ctx, sourceReadRequest{TenantID: 7, Source: source, Action: shared.SourceAccessRead},
						[]engineplugin.EngineCatalogPath{path, path, sibling}, []sourceRuleTarget{{Binding: *current, Action: shared.SourceAccessRead}, {Binding: metadata, WholeReadHash: current.BoundaryHash, Action: shared.SourceAccessMetadataRead}, {Binding: *other.SingleFileRead, Action: shared.SourceAccessRead}})
					if err != nil || len(rules.Targets) != 3 || rules.Targets[0].Covered != active || rules.Targets[1].Covered != active || rules.Targets[2].Covered {
						t.Fatalf("directory=%v active=%v: %+v, %v", directory, active, rules, err)
					}
					if !directory {
						got, err := navigation.observeNavigation(ctx, q, false, func(*Repository) (navigationSubject, error) {
							return navigationSubject{tenant: 7, source: source, expiresAt: time.Now().Add(time.Minute)}, nil
						})
						if err != nil || !got.MatchesNavigation(q) || got.Targets[0].Visible != active {
							t.Fatalf("table file navigation active=%v: %+v, %v", active, got, err)
						}
					}
				}
				check(true)
				if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{Actor: operator, EngineID: grant.EngineID, RequestID: grant.RequestID, Reason: "withdraw table file read"}); err != nil {
					t.Fatal(err)
				}
				check(false)
			}
		})
	}
	t.Run("Redis keyspace read and metadata visibility", func(t *testing.T) {
		path := engineplugin.KeyspacePath(89)
		facts := directReadFacts(t, path)
		metadata, err := facts.MetadataBinding()
		if err != nil {
			t.Fatal(err)
		}
		current := facts.KeyspaceRead
		source := userProvenance{PrincipalID: confirmer.PrincipalID, MembershipID: confirmer.MembershipID, AuthorizationVersion: confirmer.AuthorizationVersion}
		operator, reason := actorFor(50001), "read Redis keyspace"
		for _, root := range []bool{false, true} {
			target := path
			grant := sourceGrant{RequestID: uuid.New(), ApprovalMode: approvalModeIndependent, TenantID: 7, EngineID: int64(path.EngineID),
				RecipientType: "user", RecipientID: confirmer.PrincipalID, Action: shared.SourceAccessRead, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: &reason,
				OperatorPrincipalID: operator.PrincipalID, OperatorMembershipID: operator.MembershipID, OperatorAuthorizationVersion: operator.AuthorizationVersion}
			if root {
				target.Segments = target.Segments[:1]
				recursive := true
				grant.NodeRecursive = &recursive
			} else {
				grant.ItemFingerprint, grant.BoundaryHash = current.ItemFingerprint, current.BoundaryHash
			}
			grant.CatalogPath, err = json.Marshal(target)
			if err != nil {
				t.Fatal(err)
			}
			if err := repo.transaction(ctx, func(tx *Repository) error { return tx.insertSourceGrant(ctx, &grant) }); err != nil {
				t.Fatal(err)
			}
			check := func(active bool) {
				t.Helper()
				rules, err := repo.queryCurrentSourceRules(ctx, sourceReadRequest{TenantID: 7, Source: source, Action: shared.SourceAccessRead},
					[]engineplugin.EngineCatalogPath{path, path}, []sourceRuleTarget{{Binding: *current, Action: shared.SourceAccessRead}, {Binding: metadata, WholeReadHash: current.BoundaryHash, Action: shared.SourceAccessMetadataRead}})
				if err != nil || len(rules.Targets) != 2 || rules.Targets[0].Covered != active || rules.Targets[1].Covered != active {
					t.Fatalf("root=%v active=%v: %+v, %v", root, active, rules, err)
				}
			}
			check(true)
			if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{Actor: operator, EngineID: grant.EngineID, RequestID: grant.RequestID, Reason: "withdraw Redis read"}); err != nil {
				t.Fatal(err)
			}
			check(false)
		}
	})
	for _, kind := range []string{"elasticsearch", "kafka"} {
		t.Run(kind+" leaf read and metadata visibility", func(t *testing.T) {
			path := engineplugin.IndexItemPath(88, "orders.v1")
			sibling := engineplugin.IndexItemPath(88, "orders.v2")
			makeFacts := indexReadFacts
			if kind == "kafka" {
				path = engineplugin.TopicItemPath(90, "orders.v1")
				sibling = engineplugin.TopicItemPath(90, "orders.v2")
				makeFacts = directReadFacts
			}
			facts := makeFacts(t, path)
			other := makeFacts(t, sibling)
			metadata, err := facts.MetadataBinding()
			if err != nil {
				t.Fatal(err)
			}
			current := facts.SingleRead()
			source := userProvenance{PrincipalID: confirmer.PrincipalID, MembershipID: confirmer.MembershipID, AuthorizationVersion: confirmer.AuthorizationVersion}
			operator, reason := actorFor(50001), "read "+kind
			for _, root := range []bool{false, true} {
				target := path
				grant := sourceGrant{RequestID: uuid.New(), ApprovalMode: approvalModeIndependent, TenantID: 7, EngineID: int64(path.EngineID),
					RecipientType: "user", RecipientID: confirmer.PrincipalID, Action: shared.SourceAccessRead, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: &reason,
					OperatorPrincipalID: operator.PrincipalID, OperatorMembershipID: operator.MembershipID, OperatorAuthorizationVersion: operator.AuthorizationVersion}
				if root {
					target.Segments = target.Segments[:1]
					recursive := true
					grant.NodeRecursive = &recursive
				} else {
					grant.ItemFingerprint, grant.BoundaryHash = current.ItemFingerprint, current.BoundaryHash

				}
				grant.CatalogPath, err = json.Marshal(target)
				if err != nil {
					t.Fatal(err)
				}
				if err := repo.transaction(ctx, func(tx *Repository) error { return tx.insertSourceGrant(ctx, &grant) }); err != nil {
					t.Fatal(err)
				}
				check := func(active bool) {
					t.Helper()
					rules, err := repo.queryCurrentSourceRules(ctx, sourceReadRequest{TenantID: 7, Source: source, Action: shared.SourceAccessRead},
						[]engineplugin.EngineCatalogPath{path, path, sibling}, []sourceRuleTarget{{Binding: *current, Action: shared.SourceAccessRead}, {Binding: metadata, WholeReadHash: current.BoundaryHash, Action: shared.SourceAccessMetadataRead}, {Binding: *other.SingleRead(), Action: shared.SourceAccessRead}})
					if err != nil || len(rules.Targets) != 3 || rules.Targets[0].Covered != active || rules.Targets[1].Covered != active || rules.Targets[2].Covered != (root && active) {
						t.Fatalf("root=%v active=%v: %+v, %v", root, active, rules, err)
					}
				}
				check(true)
				if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{Actor: operator, EngineID: grant.EngineID, RequestID: grant.RequestID, Reason: "withdraw " + kind + " read"}); err != nil {
					t.Fatal(err)
				}
				check(false)
			}
		})
	}
	t.Run("exact Iceberg UUID grant", func(t *testing.T) {
		path := engineplugin.EngineCatalogRootPath(engineplugin.IcebergCatalogModel(), 86)
		path.Segments = append(path.Segments, engineplugin.EngineCatalogSegment{Term: "namespace", Kind: "namespace", Name: "team/data"}, engineplugin.EngineCatalogSegment{Term: "table", Kind: "table", Name: "表"})
		facts, replacement := icebergGrantFacts(t, path), icebergGrantFacts(t, path)
		current, err := facts.ApprovedBinding()
		if err != nil {
			t.Fatal(err)
		}
		recreated, err := replacement.ApprovedBinding()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(path)
		if err != nil {
			t.Fatal(err)
		}
		operator, reason := actorFor(50001), "read one Iceberg table"
		grant := sourceGrant{RequestID: uuid.New(), ApprovalMode: approvalModeIndependent, TenantID: 7, EngineID: int64(path.EngineID), CatalogPath: raw, ItemFingerprint: current.ItemFingerprint, BoundaryHash: current.BoundaryHash, RecipientType: "user", RecipientID: confirmer.PrincipalID, Action: shared.SourceAccessRead, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: &reason, OperatorPrincipalID: operator.PrincipalID, OperatorMembershipID: operator.MembershipID, OperatorAuthorizationVersion: operator.AuthorizationVersion}
		db := repo.db.Begin()
		if db.Error != nil {
			t.Fatal(db.Error)
		}
		defer db.Rollback()
		tx := NewRepository(db)
		if err := tx.insertSourceGrant(ctx, &grant); err != nil {
			t.Fatal(err)
		}
		source := userProvenance{PrincipalID: confirmer.PrincipalID, MembershipID: confirmer.MembershipID, AuthorizationVersion: confirmer.AuthorizationVersion}
		rules, err := tx.queryCurrentSourceRules(ctx, sourceReadRequest{TenantID: 7, Source: source, Action: shared.SourceAccessRead}, []engineplugin.EngineCatalogPath{path, path}, []sourceRuleTarget{{Binding: current, Action: shared.SourceAccessRead}, {Binding: recreated, Action: shared.SourceAccessRead}})
		if err != nil || len(rules.Targets) != 2 || !rules.Targets[0].Covered || rules.Targets[1].Covered {
			t.Fatalf("original and recreated table: %+v, %v", rules, err)
		}
		// The new node grant independently covers the replacement, but only
		// reaches child namespaces when recursive.
		node := path
		node.Segments = path.Segments[:2]
		deeper := path
		deeper.Segments = append(append([]engineplugin.EngineCatalogSegment{}, node.Segments...), engineplugin.EngineCatalogSegment{Term: "namespace", Kind: "namespace", Name: "nested"}, path.Segments[2])
		nested, err := icebergGrantFacts(t, deeper).ApprovedBinding()
		if err != nil {
			t.Fatal(err)
		}
		for _, recursive := range []bool{false, true} {
			grant.RequestID, grant.NodeRecursive = uuid.New(), &recursive
			grant.ItemFingerprint, grant.BoundaryHash = "", ""
			grant.CatalogPath, err = json.Marshal(node)
			if err != nil {
				t.Fatal(err)
			}
			if err := tx.insertSourceGrant(ctx, &grant); err != nil {
				t.Fatal(err)
			}
			result, err := tx.queryCurrentSourceRules(ctx, sourceReadRequest{TenantID: 7, Source: source, Action: shared.SourceAccessRead}, []engineplugin.EngineCatalogPath{path, deeper}, []sourceRuleTarget{{Binding: recreated, Action: shared.SourceAccessRead}, {Binding: nested, Action: shared.SourceAccessRead}})
			if err != nil || !result.Targets[0].Covered || result.Targets[1].Covered != recursive {
				t.Fatalf("Iceberg recursive=%v: %+v, %v", recursive, result, err)
			}
		}
	})
	checkVisibility("grant")
	for _, sample := range []struct {
		name           string
		child, sibling engineplugin.EngineCatalogPath
	}{
		{"metadata-only schema grant and natural expiry", engineplugin.TabularItemPath(base.Path.EngineID, "schema", "visibility", "orders"), engineplugin.TabularItemPath(base.Path.EngineID, "schema", "sibling", "orders")},
		{"MongoDB collection", engineplugin.EngineCatalogBranchLeafPath(engineplugin.DynamicSchemaCatalogModel(), 85, "database", "visibility", "collection", "collection", "orders"), engineplugin.EngineCatalogBranchLeafPath(engineplugin.DynamicSchemaCatalogModel(), 85, "database", "sibling", "collection", "collection", "orders")},
		{"MySQL database", engineplugin.TabularItemPath(84, "database", "visibility", "orders"), engineplugin.TabularItemPath(84, "database", "sibling", "orders")},
		{"GaussDB schema", engineplugin.TabularItemPath(81, "schema", "visibility", "orders"), engineplugin.TabularItemPath(81, "schema", "sibling", "orders")},
		{"FTP directory", engineplugin.FileItemPath(82, "visibility/orders.gpkg"), engineplugin.FileItemPath(82, "sibling/orders.gpkg")},
		{"RustFS prefix", engineplugin.ObjectItemPath(83, "reports", "visibility/orders.csv"), engineplugin.ObjectItemPath(83, "reports", "sibling/orders.csv")},
	} {
		t.Run(sample.name, func(t *testing.T) {
			child, sibling := sample.child, sample.sibling
			node := child
			node.Segments = child.Segments[:len(child.Segments)-1]
			raw, err := json.Marshal(node)
			if err != nil {
				t.Fatal(err)
			}
			operator := actorFor(50001)
			now, err := repo.wallClock(ctx)
			if err != nil {
				t.Fatal(err)
			}
			expiry := now.Add(8 * time.Second)
			recursive, reason := false, "metadata-only schema"
			grant := sourceGrant{RequestID: uuid.New(), ApprovalMode: approvalModeIndependent, TenantID: 7, EngineID: int64(node.EngineID),
				CatalogPath: raw, NodeRecursive: &recursive, RecipientType: "user", RecipientID: confirmer.PrincipalID,
				Action: shared.SourceAccessMetadataRead, ExpiryMode: shared.SharingExpiryAtTime, ExpiresAt: &expiry, Reason: &reason,
				OperatorPrincipalID: operator.PrincipalID, OperatorMembershipID: operator.MembershipID, OperatorAuthorizationVersion: operator.AuthorizationVersion}
			if err := repo.transaction(ctx, func(tx *Repository) error { return tx.insertSourceGrant(ctx, &grant) }); err != nil {
				t.Fatal(err)
			}
			paths := []engineplugin.EngineCatalogPath{child, child, sibling}
			bindings := make([]authorizationfacts.Binding, 0, 2)
			for _, path := range []engineplugin.EngineCatalogPath{child, sibling} {
				var facts authorizationfacts.AuthorizationFacts
				switch path.Segments[len(path.Segments)-1].Term {
				case "file":
					facts = *developGeoPackageFacts(t, path)
				case "object":
					facts = exactNativeObjectFacts(t, path)
				default:
					facts = testBindingFacts(path)
				}
				binding, err := facts.MetadataBinding()
				if err != nil {
					t.Fatal(err)
				}
				bindings = append(bindings, binding)
			}
			targets := []sourceRuleTarget{{Binding: bindings[0], Action: shared.SourceAccessMetadataRead}, {Binding: bindings[0], Action: shared.SourceAccessRead}, {Binding: bindings[1], Action: shared.SourceAccessMetadataRead}}
			read := func(want bool) {
				t.Helper()
				result, err := repo.queryCurrentSourceRules(ctx, sourceReadRequest{Action: shared.SourceAccessMetadataRead, TenantID: 7, Source: userProvenance{PrincipalID: confirmer.PrincipalID, MembershipID: confirmer.MembershipID, AuthorizationVersion: confirmer.AuthorizationVersion}}, paths, targets)
				if err != nil || len(result.Targets) != 3 || result.Targets[0].Covered != want || result.Targets[1].Covered || result.Targets[2].Covered || result.Covered {
					t.Fatalf("metadata/content/sibling visibility: %+v, %v", result, err)
				}
				deadline := result.Targets[0].ExpiresAt
				if (want && (deadline == nil || !deadline.Equal(expiry))) || (!want && deadline != nil) {
					t.Fatalf("unexpected deadline: %v", deadline)
				}
			}
			checkListed := func(active bool) {
				t.Helper()
				filter := SourceGrantFilter{CatalogPath: &child, RecipientType: "user", RecipientID: confirmer.PrincipalID}
				observed, total, err := repo.listAccountGrantRelations(ctx, 7, int64(node.EngineID), confirmer.PrincipalID, 1, 10, filter)
				if err != nil {
					t.Fatal(err)
				}
				if active {
					if total != 1 || len(observed) != 1 || observed[0].Inspection == nil || !observed[0].Inspection.RuleCovered ||
						len(observed[0].Inspection.Sources) != 1 || observed[0].Inspection.Sources[0].RequestID != grant.RequestID ||
						observed[0].ExpiresAt == nil || !observed[0].ExpiresAt.Equal(expiry) || observed[0].NodeRecursive == nil || *observed[0].NodeRecursive {
						t.Fatalf("active node grant missing or scope changed: %+v", observed)
					}
				} else if total != 0 || len(observed) != 0 {
					t.Fatal("expired account relation still listed")
				}
				history, n, err := repo.listSourceGrants(ctx, 7, int64(node.EngineID), 1, 10, filter)
				if err != nil || n != 1 || len(history) != 1 || history[0].RequestID != grant.RequestID {
					t.Fatalf("node grant history lost: %d, %v", n, err)
				}
			}
			read(true)
			checkListed(true)
			if err := repo.db.Exec("SELECT SLEEP(GREATEST(0,TIMESTAMPDIFF(MICROSECOND,CURRENT_TIMESTAMP(6),?))/1000000+0.02)", expiry).Error; err != nil {
				t.Fatal(err)
			}
			read(false)
			checkListed(false)
			t.Log("metadata visible under active grant; content and sibling denied; no visibility after natural expiry")
		})
	}
	if _, err := svc.Revoke(ctx, RevokeInput{Actor: manager, EngineID: 12, ID: delegation.ID, Version: 1, Reason: "Catalog handling complete"}); err != nil {
		t.Fatal(err)
	}
	binding.Operator = provenance(actorFor(50003))
	next := uuid.New()
	if _, err := svc.AcceptFulfillment(ctx, caller, next, binding); !errors.Is(err, commonapi.ErrForbidden) {
		t.Fatalf("revoked delegated operator: %v", err)
	}
	missing, err := svc.ResolveFulfillment(ctx, caller, next, binding)
	if err != nil || missing.Found {
		t.Fatalf("refused acceptance left receipt: %+v, %v", missing, err)
	}
}

func issueMySQLTenantSession(t *testing.T, repo *Repository, principalID, membershipID int64) string {
	t.Helper()
	identity := repo.identity()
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
	return session.AccessToken
}
