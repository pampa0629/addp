package engineaccess

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Runs inside the registered file-composition gate, with real User credentials,
// commands and PostgreSQL expiry; Meta owns the fixture's formal TIFF boundary.
func exerciseObjectPreviewVisibility(t *testing.T, db *gorm.DB, service *Service, ctx context.Context, actor Actor, reader userProvenance, credential string, target plugin.EngineCatalogPath, facts authorizationfacts.AuthorizationFacts) {
	t.Helper()
	checkTarget := func(t *testing.T, target plugin.EngineCatalogPath, facts authorizationfacts.AuthorizationFacts, visible, readable bool) {
		t.Helper()
		request := shared.SourceMetadataCheckRequest{Targets: []plugin.EngineCatalogPath{target}}
		result, err := service.CheckManagerObjectPreview(ctx, credential, request)
		if err != nil || !result.Matches(request) || result.Targets[0].Visible != visible || result.Targets[0].ContentReadable != readable {
			t.Fatalf("object visibility want=%v/%v result=%+v err=%v", visible, readable, result, err)
		}
		gim := facts.Boundary.FileComposition != nil && facts.Boundary.FileComposition.Format == "gim"
		if target.Segments[len(target.Segments)-1].Term == "file" || gim {
			req := SourceReadCheckRequest{Targets: request.Targets}
			if gim || (facts.Boundary.FileComposition.ImageFormat() && facts.Boundary.FileComposition.Format == "tiff") {
				engine, err := service.repository.engine(ctx, actor.TenantID, int64(target.EngineID), false)
				if err != nil {
					t.Fatal(err)
				}
				req.ExpectedSource = &client.ManagerFileExpectedSource{EngineVersion: strconv.FormatInt(engine.Version, 10), FileComposition: *facts.Boundary.FileComposition}
			}
			got, err := service.ObserveCurrentSourceRead(authenticatedManagerReadRequest(ctx, service, credential), credential, req)
			denial := commonapi.ErrForbidden
			if facts.Boundary.MetadataTarget != nil && facts.SingleFileRead == nil {
				// A metadata-only boundary cannot prove the current file, even with a root Grant.
				denial = ErrAuthorizationBoundaryChanged
			}
			if readable && (got == nil || err != nil) || !readable && (got != nil || !errors.Is(err, denial)) {
				t.Fatalf("file read want=%v, got=%+v err=%v", readable, got, err)
			}
		}
	}
	check := func(visible, readable bool) {
		t.Helper()
		checkTarget(t, target, facts, visible, readable)
	}
	check(false, false)
	command := CreateIndependentGrantInput{Actor: actor, EngineID: int64(target.EngineID), RequestID: uuid.New(), CatalogPath: target, ItemFingerprint: facts.ItemFingerprint, ExpectedBoundaryHash: *facts.BoundaryHash, RecipientType: "user", RecipientID: reader.PrincipalID, Action: shared.SourceAccessMetadataRead, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Object metadata visibility fixture"}
	grant, err := service.CreateIndependentGrant(ctx, command)
	if err != nil {
		t.Fatalf("issue metadata Grant: %v", err)
	}
	check(true, false)
	read := command
	read.RequestID = uuid.New()
	read.Action = shared.SourceAccessRead
	if facts.SingleFileRead != nil {
		read.ExpectedBoundaryHash = facts.SingleFileRead.BoundaryHash
	}
	content, err := service.CreateIndependentGrant(ctx, read)
	if err != nil {
		t.Fatalf("issue read Grant: %v", err)
	}
	check(true, true)
	if _, err := service.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(target.EngineID), RequestID: content.RequestID, Reason: "Withdraw object content"}); err != nil {
		t.Fatal(err)
	}
	check(true, false)
	if _, err := service.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(target.EngineID), RequestID: grant.RequestID, Reason: "Withdraw object metadata"}); err != nil {
		t.Fatal(err)
	}
	check(false, false)
	// Revoke after Meta facts were obtained but before the final rule snapshot.
	// The same original credential must observe the revocation in this call.
	command.RequestID = uuid.New()
	inflight, err := service.CreateIndependentGrant(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	original := service.authorizationFacts
	service.WithAuthorizationFactsReader(objectPreviewFactsObserver{source: original, after: func() {
		if _, err := service.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(target.EngineID), RequestID: inflight.RequestID, Reason: "Withdraw while Meta returns"}); err != nil {
			t.Fatal(err)
		}
	}})
	check(false, false)
	service.WithAuthorizationFactsReader(original)
	for _, action := range []string{shared.SourceAccessMetadataRead, shared.SourceAccessRead} {
		if action == shared.SourceAccessRead {
			command = read
		}
		// Issuance and the first authenticated read must both fit before
		// expiry. Identity resolution alone can take more than two seconds.
		var expiry time.Time
		if err := db.Raw("SELECT clock_timestamp()+interval '4 seconds'").Scan(&expiry).Error; err != nil {
			t.Fatal(err)
		}
		command.RequestID = uuid.New()
		command.ExpiryMode = shared.SharingExpiryAtTime
		command.ExpiresAt = &expiry
		issued, err := service.CreateIndependentGrant(ctx, command)
		if err != nil {
			t.Fatalf("issue timed %s Grant expiring at %s: %v", action, expiry, err)
		}
		if issued == nil || issued.ExpiresAt == nil || !issued.ExpiresAt.Equal(expiry) || !issued.GrantedAt.Before(expiry) {
			t.Fatalf("%s Grant did not preserve the requested future expiry %s", action, expiry)
		}
		check(true, action == shared.SourceAccessRead)
		if err := db.Exec("SELECT pg_sleep(GREATEST(0,EXTRACT(EPOCH FROM (?::timestamptz-clock_timestamp())))+0.03)", expiry).Error; err != nil {
			t.Fatal(err)
		}
		check(false, false)
	}
	if facts.SingleFileRead != nil && facts.SingleFileRead.FileComposition.Format == "csv" {
		t.Run("FTP engine root", func(t *testing.T) {
			exerciseFTPReadRoot(t, db, service, ctx, read, credential, facts, checkTarget)
		})
	}
	t.Log("object preview: no Grant, metadata/read, independent revocation, post-Meta withdrawal and both natural expiries passed with unchanged User credential")
}

// Use the same User credential and source checks as the exact-file lifecycle.
// Only the Meta fixture gains an item after the recursive Grant was issued.
func exerciseFTPReadRoot(t *testing.T, db *gorm.DB, service *Service, ctx context.Context, exact CreateIndependentGrantInput, credential string, first authorizationfacts.AuthorizationFacts, check func(*testing.T, plugin.EngineCatalogPath, authorizationfacts.AuthorizationFacts, bool, bool)) {
	t.Helper()
	originalFacts, originalNodes := service.authorizationFacts, service.nodeIdentities
	t.Cleanup(func() { service.WithAuthorizationFactsReader(originalFacts).WithNodeIdentityReader(originalNodes) })
	root := plugin.FileRootPath(exact.CatalogPath.EngineID)
	service.WithNodeIdentityReader(nodeIdentityReaderFunc(func(_ context.Context, tenant uint, q authorizationfacts.NodeIdentityQuery) (*authorizationfacts.NodeIdentity, error) {
		if int64(tenant) != exact.Actor.TenantID || q.Target.EngineID != root.EngineID || !plugin.IsEngineCatalogRootPath(q.Target) {
			t.Fatal("unexpected FTP root identity query")
		}
		return &authorizationfacts.NodeIdentity{TenantID: tenant, Target: q.Target, Exists: true}, nil
	}))
	navigate := func(visible bool) {
		t.Helper()
		q := shared.SourceNavigationCheckRequest{Targets: []plugin.EngineCatalogPath{root}}
		got, err := service.CheckManagerNavigation(ctx, credential, q)
		if err != nil || !got.MatchesNavigation(q) || got.Targets[0].Visible != visible {
			t.Fatalf("FTP root navigation want %t: %+v %v", visible, got, err)
		}
	}
	issue := func(action string, recursive bool, expires *time.Time) uuid.UUID {
		t.Helper()
		cmd := CreateIndependentGrantInput{Actor: exact.Actor, EngineID: exact.EngineID, RequestID: uuid.New(), CatalogPath: root, NodeRecursive: &recursive, RecipientType: exact.RecipientType, RecipientID: exact.RecipientID, Action: action, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "FTP root coverage"}
		if expires != nil {
			cmd.ExpiryMode, cmd.ExpiresAt = shared.SharingExpiryAtTime, expires
		}
		g, err := service.CreateIndependentGrant(ctx, cmd)
		if err != nil || g == nil || g.NodeRecursive == nil || *g.NodeRecursive != recursive || g.ItemFingerprint != "" || expires != nil && (g.ExpiresAt == nil || !g.ExpiresAt.Equal(*expires)) {
			t.Fatalf("FTP root Grant: %+v %v", g, err)
		}
		return g.RequestID
	}
	revoke := func(id uuid.UUID) {
		t.Helper()
		if _, err := service.RevokeGrant(ctx, RevokeGrantInput{Actor: exact.Actor, EngineID: exact.EngineID, RequestID: id, Reason: "Withdraw FTP fixture"}); err != nil {
			t.Fatal(err)
		}
	}
	navigate(false)
	direct := issue("read", false, nil)
	check(t, exact.CatalogPath, first, false, false)
	revoke(direct)
	meta := issue("metadata_read", true, nil)
	navigate(true)
	check(t, exact.CatalogPath, first, true, false)
	revoke(meta)
	read := issue("read", true, nil)
	check(t, exact.CatalogPath, first, true, true)
	later := plugin.FileItemPath(root.EngineID, "other/nested/新增 %.json")
	future := hdfsSingleFileFacts(t, later, "json")
	service.WithAuthorizationFactsReader(bindingFactsReaderFunc(func(_ context.Context, tenant uint, fp string) (*authorizationfacts.AuthorizationFacts, error) {
		if int64(tenant) != exact.Actor.TenantID || fp != first.ItemFingerprint && fp != future.ItemFingerprint {
			t.Fatal("unexpected FTP facts query")
		}
		if fp == future.ItemFingerprint {
			return future, nil
		}
		return &first, nil
	}))
	check(t, later, *future, true, true)
	proof := future.SingleFileRead
	future.SingleFileRead = nil
	check(t, later, *future, true, false)
	future.SingleFileRead = proof
	exact.RequestID = uuid.New()
	independent, err := service.CreateIndependentGrant(ctx, exact)
	if err != nil {
		t.Fatal(err)
	}
	revoke(read)
	navigate(true)
	check(t, exact.CatalogPath, first, true, true)
	check(t, later, *future, false, false)
	revoke(independent.RequestID)
	navigate(false)
	now, err := service.repository.wallClock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	expiry := now.Add(4 * time.Second)
	timed := issue("read", true, &expiry)
	check(t, later, *future, true, true)
	waitForSourceGrantExpiry(t, ctx, db, expiry)
	check(t, later, *future, false, false)
	navigate(false)
	if _, err := service.RevokeGrant(ctx, RevokeGrantInput{Actor: exact.Actor, EngineID: exact.EngineID, RequestID: timed, Reason: "Verify FTP expiry"}); !errors.Is(err, ErrGrantRevocationExpired) {
		t.Fatalf("FTP root did not expire naturally: %v", err)
	}
}

type objectPreviewFactsObserver struct {
	source AuthorizationFactsReader
	after  func()
}

func (f objectPreviewFactsObserver) ReadAuthorizationFacts(ctx context.Context, tenant uint, fingerprints []string) (*authorizationfacts.AuthorizationFactsBatch, error) {
	result, err := f.source.ReadAuthorizationFacts(ctx, tenant, fingerprints)
	if err == nil {
		f.after()
	}
	return result, err
}

// Distinguish three resolutions of the same credential. No extra permission
// or Grant is needed to observe that this file is still hidden.
func exercisePreviewDiagnostics(t *testing.T, ctx context.Context, service *Service, token string, file plugin.EngineCatalogPath) {
	original := service.authorizationFacts
	defer service.WithAuthorizationFactsReader(original)
	request := shared.SourceMetadataCheckRequest{Targets: []plugin.EngineCatalogPath{file}}
	for _, mode := range []string{"present", "absent", "offline", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			service.WithAuthorizationFactsReader(original)
			if mode == "absent" || mode == "offline" {
				service.WithAuthorizationFactsReader(bindingFactsReaderFunc(func(context.Context, uint, string) (*authorizationfacts.AuthorizationFacts, error) {
					if mode == "absent" {
						return nil, &client.TenantAPIError{StatusCode: http.StatusNotFound}
					}
					return nil, errors.New("private Meta failure")
				}))
			}
			observed, finish := ObserveManagerObjectPreviewTiming(ctx)
			observed = authenticatedManagerReadRequest(observed, service, token)
			credential := token
			if mode == "invalid" {
				credential = "addp_at_invalid"
			}
			result, err := service.CheckManagerObjectPreview(observed, credential, request)
			diag := finish()
			fields := metadataTimingFields(diag.Value)
			if diag.Key != "manager_object_preview" || len(metadataTimingFields(fields["route_auth"])["iam_ns"].Group()) != 6 {
				t.Fatalf("missing entry timing: %v", diag)
			}
			pre := metadataTimingFields(fields["pre_meta_auth"])
			if pre["wall_ns"].Int64() <= 0 {
				t.Fatal("missing pre-Meta timing")
			}
			if mode == "invalid" {
				if !errors.Is(err, commonapi.ErrUnauthorized) || result != nil || fields["meta_facts_ns"].Int64() != 0 || pre["iam_ns"].Kind() == slog.KindGroup || fields["final_auth"].Kind() == slog.KindGroup {
					t.Fatalf("early denial: %v %v", err, diag)
				}
				return
			}
			if fields["engine_action_ns"].Int64() <= 0 || fields["metadata_binding_ns"].Int64() < fields["meta_facts_ns"].Int64() || fields["meta_facts_ns"].Int64() <= 0 || len(pre["iam_ns"].Group()) != 6 {
				t.Fatalf("missing preview phases: %v", diag)
			}
			if mode == "offline" {
				if !errors.Is(err, ErrAuthorizationFactsUnavailable) || result != nil || fields["final_auth"].Kind() == slog.KindGroup || fields["rule_query_count"].Int64() != 0 {
					t.Fatalf("offline: %v %v", err, diag)
				}
				return
			}
			if err != nil || !result.Matches(request) || result.Targets[0].Visible || result.Targets[0].ContentReadable {
				t.Fatalf("unexpected visibility: %v %v", result, err)
			}
			want := int64(1)
			if mode == "absent" {
				want = 0
			}
			assertMetadataTiming(t, diag, "manager_object_preview", want)
			final := metadataTimingFields(fields["final_auth"])
			if fields["rule_observation_ns"].Int64() < final["wall_ns"].Int64()+fields["rule_sql_ns"].Int64() {
				t.Fatalf("invalid nested timing: %v", diag)
			}
		})
	}
}
