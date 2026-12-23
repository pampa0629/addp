package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	ci "github.com/addp/common/inference"
	"github.com/addp/inference/internal/modelpackage"
)

type testSemanticOwner struct{ binding ci.SemanticExecution }

func (o *testSemanticOwner) ReadSemanticExecution(context.Context, uint, string) (ci.SemanticExecution, error) {
	return o.binding, nil
}

type testCPU struct {
	instance     *modelpackage.InstanceSpec
	label        string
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
		if c.instance != nil {
			scores = append(scores, 0.2)
		}
	}
	return modelpackage.ModelInfo{Instance: c.instance, Label: c.label, Digest: digest, Reused: c.calls > 1}, scores, nil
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
	runner := &testCPU{label: "building"}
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
	checkLabels := func(want int) {
		t.Helper()
		labels, err := cp.ListSemanticProfileLabels(ctx, tenant)
		if err != nil || len(labels) != want || (want == 1 && labels[0] != (SemanticProfileLabel{ID: profile.ID, Name: "roof", Verified: true, BuildingForeground: true})) {
			t.Fatalf("semantic labels %v err=%v", labels, err)
		}
	}
	checkLabels(1)
	if _, err := cp.ListSemanticProfileLabels(ctx, admin); err != ErrForbidden {
		t.Fatal(err)
	}
	other := tenant
	other.TenantID = 9
	if labels, err := cp.ListSemanticProfileLabels(ctx, other); err != nil || len(labels) != 0 {
		t.Fatal(labels, err)
	}
	local := ProfileInput{Name: "tenant roof", Code: "tenant-roof", ScopeType: "tenant", ModelDeploymentID: v1.ID}
	private, err := cp.CreateProfile(ctx, tenant, local)
	if err != nil {
		t.Fatal(err)
	}
	input.AllowedTenantIDs = []uint{8, 9}
	if _, err := cp.UpdateProvider(ctx, admin, p.ID, input); err != nil {
		t.Fatal(err)
	}
	if labels, err := cp.ListSemanticProfileLabels(ctx, other); err != nil || len(labels) != 1 || labels[0].ID != profile.ID {
		t.Fatal(labels, err)
	}
	checkLabels(2)
	local.Status = "disabled"
	if _, err := cp.UpdateProfile(ctx, tenant, private.ID, local); err != nil {
		t.Fatal(err)
	}
	checkLabels(1)
	req := ci.ResolveProfileRequest{SchemaVersion: ci.SchemaVersion, TenantID: 8, ModelProfileID: profile.ID, Operation: OperationSemanticSegment, Modality: "image"}
	binding, err := rt.ResolveProfile(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	window := modelpackage.Window{Width: 1, Height: 1, RGB: []byte{0, 0, 0}}
	owner := &testSemanticOwner{binding: ci.SemanticExecution{DispatchSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", TenantID: 8, ExecutionID: "142bb54f-cb44-4614-b57a-ea2a114b3037", Attempt: 1, AuthorizationID: 10, EngineID: 5, ConnectionVersion: 2, Profile: *binding}}
	rt.ConfigureSemanticExecutions(owner)
	infer := func(tenant uint, want error) {
		t.Helper()
		req := owner.binding
		req.TenantID = tenant
		req.Profile = *binding
		info, scores, err := rt.SemanticWindow(ctx, req, &window)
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
	initial := owner.binding
	for _, change := range []func(*ci.SemanticExecution){
		func(e *ci.SemanticExecution) { e.DispatchSHA256 = strings.Repeat("b", 64) },
		func(e *ci.SemanticExecution) { e.Attempt++ },
		func(e *ci.SemanticExecution) { e.Instance = true },
		func(e *ci.SemanticExecution) { e.AuthorizationID++ },
		func(e *ci.SemanticExecution) { e.ConnectionVersion++ },
		func(e *ci.SemanticExecution) { e.Profile.ProfileVersion++ },
	} {
		other := initial
		change(&other)
		if _, scores, err := rt.SemanticWindow(ctx, other, nil); err != ErrForbidden || scores != nil {
			t.Fatal("accepted changed binding", err)
		}
	}
	runner.afterWait = func() { owner.binding.Attempt++ }
	infer(8, ErrForbidden)
	if runner.calls != 2 {
		t.Fatal("stale attempt reached CPU")
	}
	runner.afterWait = nil
	owner.binding = initial
	runner.beforeResult = func() { owner.binding = ci.SemanticExecution{} }
	infer(8, ErrForbidden)
	runner.beforeResult = nil
	owner.binding = initial
	calls := runner.calls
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
	if runner.calls != calls {
		t.Fatal("queued request used revoked model")
	}
	runner.afterWait = nil
	checkLabels(0)
	restore()
	checkLabels(1)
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
	// Rebinding an existing profile must not carry over its old deployment's capabilities.
	checkBinding := func(verified, markers, building bool) {
		t.Helper()
		labels, err := cp.ListSemanticProfileLabels(ctx, tenant)
		want := SemanticProfileLabel{ID: profile.ID, Name: "roof", Verified: verified, InstanceMarkers: markers, BuildingForeground: building}
		if err != nil || len(labels) != 1 || labels[0] != want {
			t.Fatalf("got labels %+v, want %+v, err %v", labels, want, err)
		}
	}
	runner.label = ""
	if _, err := rt.Probe(ctx, admin, v2.ID); err != ErrUpstreamUnavailable {
		t.Fatalf("incomplete probe: %v", err)
	}
	checkBinding(false, false, false)
	runner.label = "building"
	owner.binding.Profile = *binding
	infer(8, nil)
	owner.binding.Instance = true
	for _, w := range []*modelpackage.Window{nil, &window} {
		if _, scores, err := rt.SemanticWindow(ctx, owner.binding, w); err != ErrProfileUnavailable || scores != nil {
			t.Fatal("accepted undeclared instance channel", err)
		}
	}
	runner.instance = &modelpackage.InstanceSpec{Marker: "center", Threshold: 0.4, MinPixels: 30}
	runner.label = "vehicle"
	for i := 0; i < 2; i++ {
		if _, err := rt.Probe(ctx, admin, v2.ID); err != nil {
			t.Fatal(err)
		}
		checkBinding(true, true, false)
	}
	// An unavailable worker cannot revoke or manufacture pinned package facts.
	rt.cpu = nil
	if _, err := rt.Probe(ctx, admin, v2.ID); err != ErrUpstreamUnavailable {
		t.Fatal(err)
	}
	checkBinding(true, true, false)
	rt.cpu = runner
	if err := store.SaveDeployment(ctx, v2); err != nil {
		t.Fatal(err)
	}
	checkBinding(true, true, false)
	if info, scores, err := rt.SemanticWindow(ctx, owner.binding, &window); err != nil || info.Instance == nil || len(scores) != 2 || scores[0] != 0.8 || scores[1] != 0.2 {
		t.Fatal(info, scores, err)
	}
	runner.beforeResult = revoke
	if _, scores, err := rt.SemanticWindow(ctx, owner.binding, &window); err != ErrForbidden || scores != nil {
		t.Fatal("returned instance after revocation", err)
	}
	runner.beforeResult = nil
	restore()
	owner.binding.Instance = false
	if info, scores, err := rt.SemanticWindow(ctx, owner.binding, &window); err != nil || info.Instance != nil || len(scores) != 1 || cap(scores) != 1 || scores[0] != 0.8 {
		t.Fatal("semantic channel isolation", info, scores, err)
	}
	next.Status = "disabled"
	if _, err := cp.UpdateDeployment(ctx, admin, v2.ID, next); err != nil {
		t.Fatal(err)
	}
	infer(8, ErrProfileUnavailable)
	checkLabels(0)
	if _, err := rt.Probe(ctx, admin, v2.ID); err != ErrProfileUnavailable {
		t.Fatal(err)
	}
}

func (o *testSemanticOwner) ReadDetectionExecution(context.Context, uint, string) (ci.SemanticExecution, error) {
	if !o.binding.Detection {
		return ci.SemanticExecution{}, ErrForbidden
	}
	return o.binding, nil
}
func (c *testCPU) Detect(ctx context.Context, digest string, window *modelpackage.Window, check func(context.Context) error) (modelpackage.DetectionInfo, []modelpackage.Box, error) {
	info, _, err := c.Run(ctx, digest, window, check)
	if err != nil {
		return modelpackage.DetectionInfo{}, nil, err
	}
	return modelpackage.DetectionInfo{ModelInfo: info, Targets: []string{"car"}}, []modelpackage.Box{{Width: 2, Height: 1, Label: "car", Score: .9}}, nil
}

func TestDetectionProfileAndRevocation(t *testing.T) {
	ctx := t.Context()
	store := newTestStore(t)
	cp := NewControlPlane(store, testEncryptionKey)
	rt := NewRuntime(store, testEncryptionKey)
	admin := Actor{ContextType: "platform", PrincipalID: 1}
	tenant := Actor{ContextType: "tenant", PrincipalID: 2, TenantID: 8}
	provider := ProviderInput{Name: "CPU", ScopeType: "platform", AdapterType: AdapterLocalCPU, Endpoint: localCPUEndpoint, AllowedTenantIDs: []uint{8}}
	p, err := cp.CreateProvider(ctx, admin, provider)
	if err != nil {
		t.Fatal(err)
	}
	input := DeploymentInput{Name: "objects", ProviderConnectionID: p.ID, UpstreamModel: strings.Repeat("a", 64), Operations: []string{OperationOrientedDetection}, Modalities: []string{"image"}}
	d, err := cp.CreateDeployment(ctx, admin, input)
	if err != nil {
		t.Fatal(err)
	}
	input.Operations = []string{OperationSemanticSegment}
	if _, err := cp.UpdateDeployment(ctx, admin, d.ID, input); !errors.Is(err, ErrInvalidRequest) {
		t.Fatal("changed operation", err)
	}
	profile, err := cp.CreateProfile(ctx, admin, ProfileInput{Name: "objects", Code: "objects", ScopeType: "platform", ModelDeploymentID: d.ID})
	if err != nil {
		t.Fatal(err)
	}
	request := ci.ResolveProfileRequest{SchemaVersion: ci.SchemaVersion, TenantID: 8, ModelProfileID: profile.ID, Operation: OperationOrientedDetection, Modality: "image"}
	binding, err := rt.ResolveProfile(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	owner := &testSemanticOwner{binding: ci.SemanticExecution{Detection: true, DispatchSHA256: strings.Repeat("a", 64), TenantID: 8, ExecutionID: "142bb54f-cb44-4614-b57a-ea2a114b3037", Attempt: 1, AuthorizationID: 10, EngineID: 5, ConnectionVersion: 2, Profile: *binding}}
	runner := &testCPU{}
	rt.cpu = runner
	rt.ConfigureSemanticExecutions(owner)
	if _, _, err := rt.DetectionWindow(ctx, owner.binding, nil); err != ErrProfileUnavailable || runner.calls != 0 {
		t.Fatal("used unverified detector", err)
	}
	if probe, err := rt.Probe(ctx, admin, d.ID); err != nil || probe.Detection == nil || probe.CPU != nil {
		t.Fatal(probe, err)
	}
	if labels, err := cp.ListDetectionProfileLabels(ctx, tenant); err != nil || len(labels) != 1 || !labels[0].Verified {
		t.Fatal(labels, err)
	}
	if labels, err := cp.ListSemanticProfileLabels(ctx, tenant); err != nil || len(labels) != 0 {
		t.Fatal(labels, err)
	}
	tenant.TenantID = 9
	if labels, err := cp.ListDetectionProfileLabels(ctx, tenant); err != nil || len(labels) != 0 {
		t.Fatal(labels, err)
	}
	if _, _, err := rt.SemanticWindow(ctx, owner.binding, nil); err != ErrInvalidRequest {
		t.Fatal("cross-operation request", err)
	}
	for _, field := range []string{"tenant", "operation", "instance", "digest"} {
		bad := owner.binding
		switch field {
		case "tenant":
			bad.TenantID++
		case "operation":
			bad.Detection = false
		case "instance":
			bad.Instance = true
		case "digest":
			bad.DispatchSHA256 = strings.Repeat("b", 64)
		}
		if _, _, err := rt.DetectionWindow(ctx, bad, nil); err == nil {
			t.Fatal(field)
		}
	}
	window := &modelpackage.Window{Width: 1, Height: 1, RGB: make([]byte, 3)}
	if _, boxes, err := rt.DetectionWindow(ctx, owner.binding, window); err != nil || len(boxes) != 1 || boxes[0].Label != "car" {
		t.Fatal(boxes, err)
	}
	runner.beforeResult = func() { owner.binding.Attempt++ }
	if _, boxes, err := rt.DetectionWindow(ctx, owner.binding, window); err != ErrForbidden || boxes != nil {
		t.Fatal("stale execution returned boxes", boxes, err)
	}
}

func (o *testSemanticOwner) ReadPromptExecution(context.Context, uint, string) (ci.SemanticExecution, error) {
	if o.binding.PromptTarget == "" {
		return ci.SemanticExecution{}, ErrForbidden
	}
	return o.binding, nil
}
