package engineaccess

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	shared "github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/icebergrest"
	"github.com/addp/common/execution"
	"github.com/addp/system/internal/models"
	"github.com/google/uuid"
)

func exactNativeObjectFacts(t *testing.T, target plugin.EngineCatalogPath) authorizationfacts.AuthorizationFacts {
	t.Helper()
	binding, err := authorizationfacts.NativeCandidateBinding(target)
	if err != nil {
		t.Fatal(err)
	}
	return authorizationfacts.AuthorizationFacts{SchemaVersion: authorizationfacts.AuthorizationFactsSchemaV1, EngineID: target.EngineID, ItemFingerprint: binding.ItemFingerprint, ItemType: "object", FullName: target.StringPath(), BasisState: authorizationfacts.AuthorizationBasisComplete, ObservedAt: time.Now(), Boundary: &authorizationfacts.AuthorizationBoundary{Layout: "single", NativeTarget: target}, BoundaryHash: &binding.BoundaryHash}
}

func exerciseExactObjectSourceRead(t *testing.T, s *Service, ctx context.Context, actor Actor, reader userProvenance, credential string, target plugin.EngineCatalogPath, current *authorizationfacts.AuthorizationFacts) {
	t.Helper()
	read := func(p plugin.EngineCatalogPath, want bool) {
		t.Helper()
		r, err := s.ObserveCurrentSourceRead(authenticatedManagerReadRequest(ctx, s, credential), credential, SourceReadCheckRequest{Targets: []plugin.EngineCatalogPath{p}})
		if want != (err == nil && r != nil) {
			t.Fatalf("exact source read want=%v result=%+v error=%v", want, r, err)
		}
	}
	read(target, false)
	input := CreateIndependentGrantInput{Actor: actor, EngineID: int64(target.EngineID), RequestID: uuid.New(), CatalogPath: target, ItemFingerprint: current.ItemFingerprint, ExpectedBoundaryHash: *current.BoundaryHash, RecipientType: "user", RecipientID: reader.PrincipalID, Action: shared.SourceAccessRead, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Exact object preview"}
	grant, err := s.CreateIndependentGrant(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	bucket, _, _ := strings.Cut(target.StringPath(), "/")
	bound := plugin.WarehouseBinding{StorageEngineID: target.EngineID, Bucket: bucket}
	var conflict *WarehouseGrantConflict
	if err := s.repository.CheckWarehouseGrants(ctx, uint(actor.TenantID), bound); !errors.As(err, &conflict) || conflict.Path != target.StringPath() {
		t.Fatalf("active physical grant must identify its conflicting path: %v", err)
	}
	read(target, true)
	approved := *current
	if current.NativeObjectFormat == "parquet" {
		// The same identity and active Grant must stop covering a changed
		// observed format, even if the filename still ends in .parquet.
		current.NativeObjectFormat = "csv"
		read(target, false)
		current.NativeObjectFormat = ""
		read(target, false)
		*current = approved
	}
	for _, p := range []plugin.EngineCatalogPath{plugin.ObjectItemPath(target.EngineID, "models", "future.csv"), plugin.ObjectItemPath(target.EngineID, "other", "scene.csv")} {
		*current = exactNativeObjectFacts(t, p)
		read(p, false)
	}
	*current = approved
	read(target, true)
	if _, err := s.RevokeGrant(ctx, RevokeGrantInput{Actor: actor, EngineID: int64(target.EngineID), RequestID: grant.RequestID, Reason: "Withdraw exact object"}); err != nil {
		t.Fatal(err)
	}
	read(target, false)
	if err := s.repository.CheckWarehouseGrants(ctx, uint(actor.TenantID), bound); err != nil {
		t.Fatalf("revoked grant still blocks warehouse registration: %v", err)
	}
	if current.NativeObjectFormat == "parquet" {
		tenant := uint(actor.TenantID)
		catalog := models.Engine{TenantID: &tenant, Name: "Dedicated warehouse", EngineType: icebergrest.Type, LifecycleState: models.EngineLifecycleActive,
			ConnectionInfo: models.ConnectionInfo{"catalog_uri": "https://fixture.invalid", "warehouse": "iceberg-grant-fixture", "bucket": bucket, "storage_engine_id": target.EngineID}}
		if err := s.repository.db.WithContext(ctx).Table("system.engines").Create(&catalog).Error; err != nil {
			t.Fatal(err)
		}
		input.RequestID = uuid.New()
		if _, err := s.CreateIndependentGrant(ctx, input); !errors.As(err, &conflict) {
			t.Fatalf("reserved warehouse allowed a new raw grant: %v", err)
		}
		read(target, false)
	}
	if current.Boundary.FileComposition != nil && execution.ManagerFileSourceComposition("rustfs", current.Boundary.FileComposition) {
		t.Fatal("synchronous preview expanded background file task admission")
	}
	t.Log("Exact object read: metadata-only, explicit content, revoke, expire, sibling/bucket isolation; background file admission remains closed")
}
