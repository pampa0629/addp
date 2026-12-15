package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	ci "github.com/addp/common/inference"
	"github.com/addp/inference/internal/modelpackage"
)

type testCPU struct {
	calls        int
	afterWait    func()
	beforeResult func()
}

func (c *testCPU) Run(ctx context.Context, digest string, window *modelpackage.Window, check func(context.Context) error) (modelpackage.ModelInfo, []float32, error) {
	if c.afterWait != nil {
		c.afterWait()
	}
	if err := check(ctx); err != nil {
		return modelpackage.ModelInfo{}, nil, err
	}
	c.calls++
	if c.beforeResult != nil {
		c.beforeResult()
	}
	if err := check(ctx); err != nil {
		return modelpackage.ModelInfo{}, nil, err
	}
	var scores []float32
	if window != nil {
		scores = []float32{0.8}
	}
	return modelpackage.ModelInfo{Digest: digest, Reused: c.calls > 1}, scores, nil
}

func TestCPUDeploymentAndBinding(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	cp := NewControlPlane(store, testEncryptionKey)
	rt := NewRuntime(store, testEncryptionKey)
	admin := Actor{ContextType: "platform", PrincipalID: 1}
	tenant := Actor{ContextType: "tenant", PrincipalID: 2, TenantID: 8}
	input := ProviderInput{Name: "CPU", ScopeType: "platform", AdapterType: AdapterLocalCPU, Endpoint: localCPUEndpoint, AllowedTenantIDs: []uint{8}}
	invalid := input
	invalid.ScopeType = "tenant"
	if _, err := cp.CreateProvider(ctx, tenant, invalid); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	invalid = input
	invalid.Endpoint = "https://other.example"
	if _, err := cp.CreateProvider(ctx, admin, invalid); !errors.Is(err, ErrInvalidRequest) {
		t.Fatal(err)
	}
	p, err := cp.CreateProvider(ctx, admin, input)
	if err != nil {
		t.Fatal(err)
	}
	invalid.AdapterType = AdapterOpenAICompatible
	if _, err := cp.UpdateProvider(ctx, admin, p.ID, invalid); !errors.Is(err, ErrInvalidRequest) {
		t.Fatal(err)
	}
	if _, err := cp.SetCredential(ctx, admin, p.ID, "fixture"); err != ErrInvalidRequest {
		t.Fatal(err)
	}
	if _, err := cp.DeleteCredential(ctx, admin, p.ID); err != ErrInvalidRequest {
		t.Fatal(err)
	}
	d := DeploymentInput{Name: "roofs", ProviderConnectionID: p.ID, UpstreamModel: strings.Repeat("a", 64), Operations: []string{OperationSemanticSegment}, Modalities: []string{"image"}}
	for _, change := range []func(*DeploymentInput){
		func(i *DeploymentInput) { i.UpstreamModel = "../foo" },
		func(i *DeploymentInput) { i.Modalities = []string{"text"} },
		func(i *DeploymentInput) { i.Operations = []string{"segmentation"} },
		func(i *DeploymentInput) { i.Operations = []string{"chat", OperationSemanticSegment} },
		func(i *DeploymentInput) { i.Dimension = 128 },
	} {
		bad := d
		change(&bad)
		if _, err := cp.CreateDeployment(ctx, admin, bad); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("accepted %+v: %v", bad, err)
		}
	}
	v1, err := cp.CreateDeployment(ctx, admin, d)
	if err != nil {
		t.Fatal(err)
	}
	next := d
	next.UpstreamModel = strings.Repeat("b", 64)
	if _, err := cp.UpdateDeployment(ctx, admin, v1.ID, next); !errors.Is(err, ErrInvalidRequest) {
		t.Fatal(err)
	}
	if _, err := rt.Probe(ctx, admin, v1.ID); err != ErrUpstreamUnavailable {
		t.Fatal(err)
	}
	runner := &testCPU{}
	rt.cpu = runner
	if _, err := rt.Probe(ctx, tenant, v1.ID); err != ErrNotFound || runner.calls != 0 {
		t.Fatal("tenant probe", err)
	}
	probe, err := rt.Probe(ctx, admin, v1.ID)
	if err != nil || !probe.Reachable || probe.CPU == nil || probe.CPU.Digest != d.UpstreamModel {
		t.Fatal(probe, err)
	}
	pi := ProfileInput{Name: "roof", Code: "roof", ScopeType: "platform", ModelDeploymentID: v1.ID}
	profile, err := cp.CreateProfile(ctx, admin, pi)
	if err != nil {
		t.Fatal(err)
	}
	req := ci.ResolveProfileRequest{SchemaVersion: ci.SchemaVersion, TenantID: 8, ModelProfileID: profile.ID, Operation: OperationSemanticSegment, Modality: "image"}
	binding, err := rt.ResolveProfile(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	window := modelpackage.Window{Width: 1, Height: 1, RGB: []byte{0, 0, 0}}
	infer := func(tenant uint, want error) {
		t.Helper()
		info, scores, err := rt.SemanticWindow(ctx, tenant, *binding, window)
		if !errors.Is(err, want) || want != nil && scores != nil || want == nil && (!info.Reused || len(scores) != 1 || scores[0] != 0.8) {
			t.Fatalf("got %+v %v %v want %v", info, scores, err, want)
		}
	}
	infer(0, ErrInvalidRequest)
	infer(9, ErrForbidden)
	infer(8, nil)
	if runner.calls != 2 {
		t.Fatal("forbidden request reached worker")
	}
	revoke := func() {
		input.AllowedTenantIDs = nil
		if _, err := cp.UpdateProvider(ctx, admin, p.ID, input); err != nil {
			t.Fatal(err)
		}
	}
	restore := func() {
		input.AllowedTenantIDs = []uint{8}
		if _, err := cp.UpdateProvider(ctx, admin, p.ID, input); err != nil {
			t.Fatal(err)
		}
	}
	runner.afterWait = revoke
	infer(8, ErrForbidden)
	if runner.calls != 2 {
		t.Fatal("queued request used revoked model")
	}
	runner.afterWait = nil
	restore()
	runner.beforeResult = revoke
	infer(8, ErrForbidden)
	runner.beforeResult = nil
	infer(8, ErrForbidden)
	restore()
	v2, err := cp.CreateDeployment(ctx, admin, next)
	if err != nil {
		t.Fatal(err)
	}
	runner.beforeResult = func() {
		pi.ModelDeploymentID = v2.ID
		if _, err := cp.UpdateProfile(ctx, admin, profile.ID, pi); err != nil {
			t.Fatal(err)
		}
	}
	infer(8, ErrProfileUnavailable)
	runner.beforeResult = nil
	infer(8, ErrProfileUnavailable)
	binding, err = rt.ResolveProfile(ctx, req)
	if err != nil || binding.ProfileVersion != 2 || binding.DeploymentID != v2.ID {
		t.Fatal(binding, err)
	}
	infer(8, nil)
	next.Status = "disabled"
	if _, err := cp.UpdateDeployment(ctx, admin, v2.ID, next); err != nil {
		t.Fatal(err)
	}
	infer(8, ErrProfileUnavailable)
	if _, err := rt.Probe(ctx, admin, v2.ID); err != ErrProfileUnavailable {
		t.Fatal(err)
	}
}
