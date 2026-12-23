package service

import (
	"context"
	"errors"

	ci "github.com/addp/common/inference"
	"github.com/addp/inference/internal/modelpackage"
	"github.com/addp/inference/internal/models"
	"github.com/addp/inference/internal/repository"
)

type SemanticProfileLabel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// 当前模型包已通过部署探测 | The current package has passed a deployment probe.
	Verified bool `json:"verified"`
	// 已核验实例标记通道 | Verified instance marker plane.
	InstanceMarkers bool `json:"instance_markers"`
	// 已核验建筑前景 | Verified building foreground.
	BuildingForeground bool `json:"building_foreground"`
}

// ListSemanticProfileLabels filters the catalog without loading weights or granting execution.
func (s *ControlPlane) ListSemanticProfileLabels(ctx context.Context, actor Actor) ([]SemanticProfileLabel, error) {
	return s.listImageProfiles(ctx, actor, OperationSemanticSegment)
}
func (s *ControlPlane) ListDetectionProfileLabels(ctx context.Context, actor Actor) ([]SemanticProfileLabel, error) {
	return s.listImageProfiles(ctx, actor, OperationOrientedDetection)
}

func singleOperation(d *models.ModelDeployment) string {
	ops, err := decodeStrings(d.Operations)
	if err != nil || len(ops) != 1 {
		return ""
	}
	return ops[0]
}

func (s *ControlPlane) visibleImageProviders(ctx context.Context, actor Actor, adapter string) (map[string]*models.ProviderConnection, error) {
	if validateActor(actor) != nil || actor.ContextType != models.ScopeTenant {
		return nil, ErrForbidden
	}
	scope := models.ScopePlatform
	if adapter == AdapterLocalSegment {
		scope = models.ScopeTenant
	}
	providers, err := s.store.ListProviders(ctx, scope, actor.TenantID)
	if err != nil {
		return nil, err
	}
	visible := make(map[string]*models.ProviderConnection)
	for i := range providers {
		p := &providers[i]
		if p.AdapterType != adapter || p.Status != models.StatusActive {
			continue
		}
		allowed, err := providerAllowedForTenant(ctx, s.store, p, actor.TenantID)
		if err != nil {
			return nil, err
		}
		if allowed {
			visible[p.ID] = p
		}
	}
	return visible, nil
}

func (s *ControlPlane) listImageProfiles(ctx context.Context, actor Actor, operation string) ([]SemanticProfileLabel, error) {
	visible, err := s.visibleImageProviders(ctx, actor, AdapterLocalCPU)
	if err != nil {
		return nil, err
	}
	labels := []SemanticProfileLabel{}
	if len(visible) == 0 {
		return labels, nil
	}
	deployments, err := s.store.ListDeployments(ctx)
	if err != nil {
		return nil, err
	}
	eligible := make(map[string]*models.CPUVerification)
	for _, d := range deployments {
		if provider := visible[d.ProviderConnectionID]; provider != nil && activeCPU(provider, &d) && singleOperation(&d) == operation {
			verified := d.VerifiedCPU
			if verified != nil && (verified.Digest != d.UpstreamModel || verified.OrientedDetection != (operation == OperationOrientedDetection)) {
				verified = nil
			}
			eligible[d.ID] = verified
		}
	}
	profiles, err := s.store.ListProfiles(ctx)
	if err != nil {
		return nil, err
	}
	for _, profile := range profiles {
		verified, ok := eligible[profile.ModelDeploymentID]
		if !ok || profile.Status != models.StatusActive || !profileInTenantScope(&profile, actor.TenantID) {
			continue
		}
		label := SemanticProfileLabel{ID: profile.ID, Name: profile.Name, Verified: verified != nil}
		if verified != nil {
			label.InstanceMarkers = verified.InstanceMarkers
			label.BuildingForeground = verified.BuildingForeground
		}
		labels = append(labels, label)
	}
	return labels, nil
}

type cpuRunner interface {
	Detect(context.Context, string, *modelpackage.Window, func(context.Context) error) (modelpackage.DetectionInfo, []modelpackage.Box, error)
	Run(context.Context, string, *modelpackage.Window, func(context.Context) error) (modelpackage.ModelInfo, []float32, error)
}

// ConfigureCPU is called once, before the runtime begins serving.
func (s *Runtime) ConfigureCPU(lifetime context.Context, python string) {
	s.cpu = modelpackage.NewCPU(lifetime, python)
}

func activeCPU(p *models.ProviderConnection, d *models.ModelDeployment) bool {
	ops, opErr := decodeStrings(d.Operations)
	modes, modeErr := decodeStrings(d.Modalities)
	return opErr == nil && modeErr == nil && p.ID == d.ProviderConnectionID &&
		p.Status == models.StatusActive && d.Status == models.StatusActive &&
		validCPUModel(p, d.UpstreamModel, ops, modes, d.Dimension)
}

func (s *Runtime) runCPU(ctx context.Context, digest string, window *modelpackage.Window, check func(context.Context) error) (modelpackage.ModelInfo, []float32, error) {
	if s.cpu == nil {
		return modelpackage.ModelInfo{}, nil, ErrUpstreamUnavailable
	}
	info, scores, err := s.cpu.Run(ctx, digest, window, check)
	return info, scores, cpuError(err)
}

func cpuError(err error) error {
	switch {
	case errors.Is(err, modelpackage.ErrWindow):
		err = ErrInvalidRequest
	case errors.Is(err, context.DeadlineExceeded):
		err = ErrTimeout
	case errors.Is(err, modelpackage.ErrUnavailable):
		err = ErrUpstreamUnavailable
	}
	return err
}

func (s *Runtime) probeCPU(ctx context.Context, actor Actor, p *models.ProviderConnection, d *models.ModelDeployment) (*ProbeResponse, error) {
	if !activeCPU(p, d) {
		return nil, ErrProfileUnavailable
	}
	check := func(ctx context.Context) error {
		current, err := s.store.GetDeployment(ctx, d.ID)
		if err != nil || current.UpstreamModel != d.UpstreamModel || singleOperation(current) != singleOperation(d) {
			return ErrProfileUnavailable
		}
		provider, err := s.store.GetProvider(ctx, p.ID, false)
		if err != nil || !canManageProvider(actor, provider) || !activeCPU(provider, current) {
			return ErrProfileUnavailable
		}
		return nil
	}
	if s.cpu == nil {
		return nil, ErrUpstreamUnavailable
	}
	result := &ProbeResponse{Reachable: true, ProviderConnectionID: p.ID, ModelDeploymentID: d.ID, AdapterType: p.AdapterType}
	verified := models.CPUVerification{Digest: d.UpstreamModel}
	if singleOperation(d) == OperationOrientedDetection {
		info, _, err := s.cpu.Detect(ctx, d.UpstreamModel, nil, check)
		if err != nil {
			return nil, cpuError(err)
		}
		if info.Digest != d.UpstreamModel || len(info.Targets) == 0 {
			return nil, ErrUpstreamUnavailable
		}
		result.Detection = &info
		verified.OrientedDetection = true
	} else {
		info, _, err := s.runCPU(ctx, d.UpstreamModel, nil, check)
		if err != nil {
			return nil, err
		}
		if info.Digest != d.UpstreamModel || info.Label == "" {
			return nil, ErrUpstreamUnavailable
		}
		result.CPU = &info
		verified.InstanceMarkers = info.Instance != nil
		verified.BuildingForeground = info.Label == "building"
	}
	if err := s.store.RecordCPUVerification(ctx, d.ID, verified); err != nil {
		if repository.IsNotFound(err) {
			return nil, ErrProfileUnavailable
		}
		return nil, err
	}
	return result, nil
}

type SemanticExecutionReader interface {
	ReadPromptExecution(context.Context, uint, string) (ci.SemanticExecution, error)
	ReadDetectionExecution(context.Context, uint, string) (ci.SemanticExecution, error)
	ReadSemanticExecution(context.Context, uint, string) (ci.SemanticExecution, error)
}

func (s *Runtime) ConfigureSemanticExecutions(reader SemanticExecutionReader) {
	s.semanticExecutions = reader
}

// SemanticWindow uses nil for preflight. Recheck the owner and model at
// admission, after waiting for the CPU, after loading and before release.
func (s *Runtime) SemanticWindow(ctx context.Context, execution ci.SemanticExecution, window *modelpackage.Window) (modelpackage.ModelInfo, []float32, error) {
	digest, check, err := s.windowCheck(ctx, execution, window, OperationSemanticSegment)
	if err != nil {
		return modelpackage.ModelInfo{}, nil, err
	}
	info, scores, err := s.runCPU(ctx, digest, window, check)
	if err != nil {
		return modelpackage.ModelInfo{}, nil, err
	}
	// Only an instance DAG frozen by Develop may receive the marker plane.
	if execution.Instance && info.Instance == nil {
		return modelpackage.ModelInfo{}, nil, ErrProfileUnavailable
	}
	if !execution.Instance && info.Instance != nil {
		info.Instance = nil
		if window != nil {
			n := window.Width * window.Height
			scores = scores[:n:n]
		}
	}
	return info, scores, nil
}

func (s *Runtime) DetectionWindow(ctx context.Context, execution ci.SemanticExecution, window *modelpackage.Window) (modelpackage.DetectionInfo, []modelpackage.Box, error) {
	digest, check, err := s.windowCheck(ctx, execution, window, OperationOrientedDetection)
	if err != nil {
		return modelpackage.DetectionInfo{}, nil, err
	}
	if s.cpu == nil {
		return modelpackage.DetectionInfo{}, nil, ErrUpstreamUnavailable
	}
	info, boxes, err := s.cpu.Detect(ctx, digest, window, check)
	if err != nil {
		return modelpackage.DetectionInfo{}, nil, cpuError(err)
	}
	if info.Digest != digest || len(info.Targets) == 0 || window != nil && boxes == nil {
		return modelpackage.DetectionInfo{}, nil, ErrUpstreamUnavailable
	}
	return info, boxes, nil
}

func (s *Runtime) windowCheck(ctx context.Context, execution ci.SemanticExecution, window *modelpackage.Window, operation string) (string, func(context.Context) error, error) {
	if execution.PromptTarget != "" || !execution.Valid() || execution.Detection != (operation == OperationOrientedDetection) || window != nil && (window.Width < 1 || window.Width > 1024 || window.Height != window.Width || len(window.RGB) != 3*window.Width*window.Height) {
		return "", nil, ErrInvalidRequest
	}
	if s.semanticExecutions == nil {
		return "", nil, ErrForbidden
	}
	tenantID, binding := execution.TenantID, execution.Profile
	var digest string
	check := func(ctx context.Context) error {
		read := s.semanticExecutions.ReadSemanticExecution
		if execution.Detection {
			read = s.semanticExecutions.ReadDetectionExecution
		}
		live, err := read(ctx, tenantID, execution.ExecutionID)
		if err != nil || live != execution {
			return ErrForbidden
		}
		current, err := s.resolve(ctx, tenantID, binding.ModelProfileID, operation, ci.ModalityImage)
		if err != nil {
			return err
		}
		d := current.deployment
		if int64(current.profile.Version) != binding.ProfileVersion || d.ID != binding.DeploymentID ||
			!activeCPU(current.provider, d) || (digest != "" && digest != d.UpstreamModel) {
			return ErrProfileUnavailable
		}
		if execution.Detection && (d.VerifiedCPU == nil || !d.VerifiedCPU.OrientedDetection || d.VerifiedCPU.Digest != d.UpstreamModel) {
			return ErrProfileUnavailable
		}
		digest = d.UpstreamModel
		return nil
	}
	if err := check(ctx); err != nil {
		return "", nil, err
	}
	return digest, check, nil
}
