package service

import (
	"context"
	"testing"
	"time"

	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/production"
	"github.com/google/uuid"
)

type fileProductionRuntime struct {
	t     *testing.T
	calls int
}

func (f *fileProductionRuntime) ResolveInitialProductionGrant(_ context.Context, ref production.Reference) (*authorization.InitialProductionLookup, error) {
	f.calls++
	return &authorization.InitialProductionLookup{Found: true, Result: fileProductionGrant(ref)}, nil
}

func fileProductionGrant(ref production.Reference) *authorization.InitialProductionResult {
	now := time.Now().UTC()
	return &authorization.InitialProductionResult{
		SchemaVersion: authorization.InitialProductionResultSchema, TenantID: 3, ProducerOwner: ref.Owner,
		ExecutionID: uuid.MustParse(ref.ExecutionID), ResultID: uuid.MustParse(ref.ResultID), Outcome: "issued", RecordedAt: now,
		Grant: &authorization.InitialProductionGrant{RequestID: uuid.New(), GrantedAt: now, ExpiryMode: authorization.SharingExpiryUntilRevoked},
	}
}
func (f *fileProductionRuntime) IssueInitialProductionGrant(context.Context, production.Reference) (*authorization.InitialProductionResult, error) {
	f.t.Fatal("resolved history was issued again")
	return nil, nil
}
func (f *fileProductionRuntime) EnsureProductionBasicScan(context.Context, uint, production.Reference) (*client.MetaProductionIdentification, error) {
	f.t.Fatal("resolved history was scanned again")
	return nil, nil
}

// System first reports pending, then issues once for the same operation after
// Meta has registered Basic. Terminal history must never re-enter this fixture.
type fastBasicDelivery struct {
	t             *testing.T
	ref           production.Reference
	scans, issues int
}

func (f *fastBasicDelivery) ResolveInitialProductionGrant(_ context.Context, ref production.Reference) (*authorization.InitialProductionLookup, error) {
	if ref != f.ref || f.issues != 0 {
		f.t.Fatal("unexpected lookup", ref, f.issues)
	}
	return &authorization.InitialProductionLookup{}, nil
}
func (f *fastBasicDelivery) IssueInitialProductionGrant(_ context.Context, ref production.Reference) (*authorization.InitialProductionResult, error) {
	if ref != f.ref {
		f.t.Fatal("issue changed result", ref)
	}
	if f.scans == 0 {
		return nil, &client.TenantAPIError{StatusCode: 503, ErrorCode: "initial_production_pending"}
	}
	f.issues++
	return fileProductionGrant(ref), nil
}
func (f *fastBasicDelivery) EnsureProductionBasicScan(_ context.Context, tenant uint, ref production.Reference) (*client.MetaProductionIdentification, error) {
	if tenant != 3 || ref != f.ref || f.scans != 0 {
		f.t.Fatal("unexpected Basic registration", tenant, ref, f.scans)
	}
	f.scans++
	return &client.MetaProductionIdentification{Reference: ref, TenantID: 3, ScanExecutionID: uuid.NewString(), Status: "pending", EngineVersion: 1}, nil
}
