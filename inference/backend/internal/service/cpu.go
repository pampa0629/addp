package service

import (
	"context"
	"errors"

	ci "github.com/addp/common/inference"
	"github.com/addp/inference/internal/modelpackage"
	"github.com/addp/inference/internal/models"
)

type SemanticProfileLabel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ListSemanticProfileLabels filters the catalog without loading weights or granting execution.
func (s *ControlPlane) ListSemanticProfileLabels(ctx context.Context, actor Actor) ([]SemanticProfileLabel, error) {
	if validateActor(actor) != nil || actor.ContextType != models.ScopeTenant {
		return nil, ErrForbidden
	}
	providers, err := s.store.ListProviders(ctx, models.ScopePlatform, 0)
	if err != nil {
		return nil, err
	}
	visible := make(map[string]*models.ProviderConnection)
	for i := range providers {
		p := &providers[i]
		if p.AdapterType != AdapterLocalCPU || p.Status != models.StatusActive {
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
	labels := []SemanticProfileLabel{}
	if len(visible) == 0 {
		return labels, nil
	}
	deployments, err := s.store.ListDeployments(ctx)
	if err != nil {
		return nil, err
	}
	eligible := make(map[string]bool)
	for _, d := range deployments {
		if provider := visible[d.ProviderConnectionID]; provider != nil && activeCPU(provider, &d) {
			eligible[d.ID] = true
		}
	}
	profiles, err := s.store.ListProfiles(ctx)
	if err != nil {
		return nil, err
	}
	for _, profile := range profiles {
		if profile.Status == models.StatusActive && profileInTenantScope(&profile, actor.TenantID) && eligible[profile.ModelDeploymentID] {
			labels = append(labels, SemanticProfileLabel{ID: profile.ID, Name: profile.Name})
		}
	}
	return labels, nil
}

type cpuRunner interface {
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
	switch {
	case errors.Is(err, modelpackage.ErrWindow):
		err = ErrInvalidRequest
	case errors.Is(err, context.DeadlineExceeded):
		err = ErrTimeout
	case errors.Is(err, modelpackage.ErrUnavailable):
		err = ErrUpstreamUnavailable
	}
	return info, scores, err
}

func (s *Runtime) probeCPU(ctx context.Context, actor Actor, p *models.ProviderConnection, d *models.ModelDeployment) (*ProbeResponse, error) {
	if !activeCPU(p, d) {
		return nil, ErrProfileUnavailable
	}
	check := func(ctx context.Context) error {
		current, err := s.store.GetDeployment(ctx, d.ID)
		if err != nil || current.UpstreamModel != d.UpstreamModel {
			return ErrProfileUnavailable
		}
		provider, err := s.store.GetProvider(ctx, p.ID, false)
		if err != nil || !canManageProvider(actor, provider) || !activeCPU(provider, current) {
			return ErrProfileUnavailable
		}
		return nil
	}
	info, _, err := s.runCPU(ctx, d.UpstreamModel, nil, check)
	if err != nil {
		return nil, err
	}
	return &ProbeResponse{Reachable: true, ProviderConnectionID: p.ID, ModelDeploymentID: d.ID, AdapterType: p.AdapterType, CPU: &info}, nil
}

type SemanticExecutionReader interface {
	ReadSemanticExecution(context.Context, uint, string) (ci.SemanticExecution, error)
}

func (s *Runtime) ConfigureSemanticExecutions(reader SemanticExecutionReader) {
	s.semanticExecutions = reader
}

// SemanticWindow uses nil for preflight. Recheck the owner and model at
// admission, after waiting for the CPU, after loading and before release.
func (s *Runtime) SemanticWindow(ctx context.Context, execution ci.SemanticExecution, window *modelpackage.Window) (modelpackage.ModelInfo, []float32, error) {
	if !execution.Valid() || window != nil && (window.Width < 1 || window.Width > 1024 || window.Height != window.Width || len(window.RGB) != 3*window.Width*window.Height) {
		return modelpackage.ModelInfo{}, nil, ErrInvalidRequest
	}
	if s.semanticExecutions == nil {
		return modelpackage.ModelInfo{}, nil, ErrForbidden
	}
	tenantID, binding := execution.TenantID, execution.Profile
	var digest string
	check := func(ctx context.Context) error {
		live, err := s.semanticExecutions.ReadSemanticExecution(ctx, tenantID, execution.ExecutionID)
		if err != nil || live != execution {
			return ErrForbidden
		}
		current, err := s.resolve(ctx, tenantID, binding.ModelProfileID, OperationSemanticSegment, ci.ModalityImage)
		if err != nil {
			return err
		}
		d := current.deployment
		if int64(current.profile.Version) != binding.ProfileVersion || d.ID != binding.DeploymentID ||
			!activeCPU(current.provider, d) || (digest != "" && digest != d.UpstreamModel) {
			return ErrProfileUnavailable
		}
		digest = d.UpstreamModel
		return nil
	}
	if err := check(ctx); err != nil {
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
