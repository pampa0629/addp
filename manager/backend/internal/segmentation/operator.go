// Package segmentation performs image window inference and georeferenced
// vectorization. Callers own authorization, resource identity and publication.
package segmentation

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"time"

	"github.com/addp/common/inference"
)

var ErrBusy = errors.New("segmentation window preparation busy")
var ErrUpstream = errors.New("image segmentation inference failed")

type Client interface {
	Segment(context.Context, inference.SegmentRequest) (*inference.SegmentResponse, error)
}

type Operator struct {
	client       Client
	prepareSlots chan struct{}
}

func New(client Client) *Operator {
	return &Operator{client: client, prepareSlots: make(chan struct{}, 1)}
}

type Source struct {
	Format string
	Window *ImageWindow
	Open   func() (io.ReadCloser, error)
	Verify func() error
}

type StepResult struct {
	*inference.SegmentResponse
	Image  string
	Window *ImageWindow
}

// Step shares the same preparation limit and inference path between
// interactive sessions and complete runs. Only prepare opens the source.
func (o *Operator) Step(ctx context.Context, req inference.SegmentRequest, src Source) (*StepResult, error) {
	result := &StepResult{}
	if req.Action == "prepare" {
		select {
		case o.prepareSlots <- struct{}{}:
			defer func() { <-o.prepareSlots }()
		default:
			return nil, ErrBusy
		}
		reader, err := src.Open()
		if err != nil {
			return nil, err
		}
		encoded, w, err := renderSegmentWindow(reader, src.Format, src.Window)
		_ = reader.Close()
		if err != nil {
			return nil, err
		}
		if err = src.Verify(); err != nil {
			return nil, err
		}
		req.Image = base64.StdEncoding.EncodeToString(encoded)
		result.Image, result.Window = req.Image, &w
	}
	reply, err := o.client.Segment(ctx, req)
	if err != nil {
		return nil, errors.Join(ErrUpstream, err)
	}
	if reply == nil {
		return nil, ErrUpstream
	}
	result.SegmentResponse = reply
	return result, nil
}

type Result struct {
	GeoJSON        []byte
	Count          int
	Affine         [6]float64
	EPSG           uint16
	Window         ImageWindow
	Width, Height  int
	ProfileVersion int64
	DeploymentID   string
}

// Run converts one authorized GeoTIFF and text prompt to WGS84 instance polygons.
func (o *Operator) Run(ctx context.Context, tenant uint, profile, scope, text string, data []byte, verify func() error) (*Result, error) {
	ref, err := readSegmentGeoReference(data)
	if err != nil {
		return nil, err
	}
	req := inference.SegmentRequest{SchemaVersion: inference.SchemaVersion, TenantID: tenant, ModelProfileID: profile, Scope: scope, Action: "prepare"}
	prepared, err := o.Step(ctx, req, Source{Format: "tiff", Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }, Verify: verify})
	if err != nil {
		if errors.Is(err, ErrUpstream) {
			return nil, ErrUpstream
		}
		return nil, err
	}
	req.SessionID = prepared.SessionID
	defer func() {
		releaseCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer stop()
		req.Action, req.Prompt = "release", nil
		_, _ = o.Step(releaseCtx, req, Source{})
	}()
	req.Action, req.Prompt = "prompt", &inference.SegmentPrompt{Text: text}
	result, err := o.Step(ctx, req, Source{})
	if err != nil || prepared.ProfileVersion != result.ProfileVersion || prepared.DeploymentID != result.DeploymentID ||
		prepared.Width != result.Width || prepared.Height != result.Height || prepared.SessionID != result.SessionID {
		return nil, ErrUpstream
	}
	vectors, count, err := segmentVectors(result.Masks, ref, *prepared.Window, result.Width, result.Height)
	if err != nil {
		return nil, err
	}
	return &Result{GeoJSON: vectors, Count: count, Affine: ref.affine, EPSG: ref.epsg, Window: *prepared.Window,
		Width: result.Width, Height: result.Height, ProfileVersion: result.ProfileVersion, DeploymentID: result.DeploymentID}, nil
}
