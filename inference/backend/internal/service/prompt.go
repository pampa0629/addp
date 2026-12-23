package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"math"
	"sort"
	"time"

	ci "github.com/addp/common/inference"
	"github.com/addp/inference/internal/modelpackage"
	"github.com/addp/inference/internal/models"
)

type PromptProfileLabel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func promptProvider(p *models.ProviderConnection, d *models.ModelDeployment) bool {
	modalities, err := decodeStrings(d.Modalities)
	return err == nil && len(modalities) == 1 && modalities[0] == ci.ModalityImage &&
		p.Status == models.StatusActive && p.AdapterType == AdapterLocalSegment && localSegmentEndpoint(p.Endpoint) &&
		p.CredentialCiphertext != "" && d.Status == models.StatusActive &&
		singleOperation(d) == ci.OperationSegmentation && d.UpstreamModel == "sam3"
}

// ListPromptProfileLabels never creates an interactive session or returns credentials.
func (s *ControlPlane) ListPromptProfileLabels(ctx context.Context, actor Actor) ([]PromptProfileLabel, error) {
	providers, err := s.visibleImageProviders(ctx, actor, AdapterLocalSegment)
	if err != nil {
		return nil, err
	}
	labels := []PromptProfileLabel{}
	if len(providers) == 0 {
		return labels, nil
	}
	deployments, err := s.store.ListDeployments(ctx)
	if err != nil {
		return nil, err
	}
	eligible := make(map[string]bool)
	for i := range deployments {
		d := &deployments[i]
		if p := providers[d.ProviderConnectionID]; p != nil && promptProvider(p, d) {
			eligible[d.ID] = true
		}
	}
	profiles, err := s.store.ListProfiles(ctx)
	if err != nil {
		return nil, err
	}
	for i := range profiles {
		p := &profiles[i]
		if eligible[p.ModelDeploymentID] && p.Status == models.StatusActive && profileInTenantScope(p, actor.TenantID) {
			labels = append(labels, PromptProfileLabel{ID: p.ID, Name: p.Name})
		}
	}
	return labels, nil
}

func (s *Runtime) promptBinding(ctx context.Context, e ci.SemanticExecution) (*resolvedModel, error) {
	if s.semanticExecutions == nil {
		return nil, ErrForbidden
	}
	live, err := s.semanticExecutions.ReadPromptExecution(ctx, e.TenantID, e.ExecutionID)
	if err != nil || live != e {
		return nil, ErrForbidden
	}
	r, err := s.resolve(ctx, e.TenantID, e.Profile.ModelProfileID, ci.OperationSegmentation, ci.ModalityImage)
	if err != nil {
		return nil, err
	}
	if !promptProvider(r.provider, r.deployment) || r.deployment.ID != e.Profile.DeploymentID || int64(r.profile.Version) != e.Profile.ProfileVersion {
		return nil, ErrProfileUnavailable
	}
	return r, nil
}

type PromptRaster struct {
	Mask []byte
	// Entry i is the original confidence of local instance i+1, never a global ID.
	Scores []float64
}

// PromptWindow owns the entire short-lived provider session. Callers can
// supply pixels only. The target is taken from Develop's frozen attempt.
func (s *Runtime) PromptWindow(ctx context.Context, e ci.SemanticExecution, w *modelpackage.Window) (raster *PromptRaster, err error) {
	const n = 1024
	if !e.Valid() || e.PromptTarget == "" || w != nil && (w.Width != n || w.Height != n || len(w.RGB) != 3*n*n) {
		return nil, ErrInvalidRequest
	}
	r, err := s.promptBinding(ctx, e)
	if err != nil || w == nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for i := 0; i < n*n; i++ {
		copy(img.Pix[i*4:i*4+3], w.RGB[i*3:i*3+3])
		img.Pix[i*4+3] = 255
	}
	var buf bytes.Buffer
	if err = png.Encode(&buf, img); err != nil {
		return nil, ErrInvalidRequest
	}
	scope := sha256.Sum256([]byte(fmt.Sprintf("workflow/%s/%d/%s", e.ExecutionID, e.Attempt, e.DispatchSHA256)))
	req := ci.SegmentRequest{TenantID: e.TenantID, Scope: fmt.Sprintf("%x", scope), Action: "prepare", Image: base64.StdEncoding.EncodeToString(buf.Bytes())}
	prepared, err := s.invokeSegment(ctx, r, req)
	if err != nil {
		return nil, err
	}
	req.Image = ""
	req.SessionID = prepared.SessionID
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		req.Action = "release"
		req.Prompt = nil
		if _, releaseErr := s.invokeSegment(cleanup, r, req); releaseErr != nil && err == nil {
			raster = nil
			err = releaseErr
		}
	}()
	if prepared.Width != n || prepared.Height != n || len(prepared.Masks) > 0 {
		return nil, ErrUpstreamFailed
	}
	check := func() error {
		current, err := s.promptBinding(ctx, e)
		if err != nil {
			return err
		}
		if current.provider.ID != r.provider.ID || current.provider.Endpoint != r.provider.Endpoint || current.credential != r.credential {
			return ErrProfileUnavailable
		}
		return nil
	}
	if err = check(); err != nil {
		return nil, err
	}
	req.Action = "prompt"
	target := e.PromptTarget
	instances := target == ci.PromptBuildingInstances
	if instances {
		target = "building"
	}
	req.Prompt = &ci.SegmentPrompt{Text: target}
	reply, err := s.invokeSegment(ctx, r, req)
	if err != nil {
		return nil, err
	}
	if reply.Width != n || reply.Height != n {
		return nil, ErrUpstreamFailed
	}

	for _, m := range reply.Masks {
		if m.Score < 0 || m.Score > 1 || math.IsNaN(m.Score) {
			return nil, ErrUpstreamFailed
		}
	}
	raster = &PromptRaster{Mask: make([]byte, n*n)}
	if instances {
		// Paint high confidence last. Equal scores retain the provider's order.
		sort.SliceStable(reply.Masks, func(i, j int) bool { return reply.Masks[i].Score < reply.Masks[j].Score })
	}
	for i, m := range reply.Masks {
		value := byte(1)
		if instances {
			value = byte(i + 1)
			raster.Scores = append(raster.Scores, m.Score)
		}
		data, err := base64.StdEncoding.DecodeString(m.PNG)
		if err != nil {
			return nil, ErrUpstreamFailed
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != m.Width || cfg.Height != m.Height {
			return nil, ErrUpstreamFailed
		}
		decoded, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, ErrUpstreamFailed
		}
		gray, ok := decoded.(*image.Gray)
		if !ok {
			return nil, ErrUpstreamFailed
		}
		for y := 0; y < m.Height; y++ {
			for x, v := range gray.Pix[y*gray.Stride : y*gray.Stride+m.Width] {
				if v != 0 && v != 1 && v != 255 {
					return nil, ErrUpstreamFailed
				}
				if v != 0 {
					raster.Mask[(y+m.Y)*n+x+m.X] = value
				}
			}
		}
	}
	if err = check(); err != nil {
		return nil, err
	}
	return raster, nil
}
