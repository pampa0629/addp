package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	commonclient "github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/engine/plugin"
	ci "github.com/addp/common/inference"
	protection "github.com/addp/manager/internal/protection"
	"github.com/addp/manager/internal/segmentation"
)

const ImageSegmentationScenario = "image_segmentation"

var ErrSegmentBinding = errors.New("segmentation profile not configured")
var ErrSegmentBusy = segmentation.ErrBusy
var ErrSegmentUpstream = segmentation.ErrUpstream
var ErrSegmentImageUnsupported = segmentation.ErrSegmentImageUnsupported

type ImageWindow segmentation.ImageWindow

type ImageSegmentInput struct {
	Locator   string            `json:"locator" binding:"required"`
	Window    *ImageWindow      `json:"window"`
	Action    string            `json:"action" binding:"required"`
	SessionID string            `json:"session_id,omitempty"`
	Prompt    *ci.SegmentPrompt `json:"prompt,omitempty"`
}
type ImageSegmentResult struct {
	SessionID string            `json:"session_id"`
	Window    *ImageWindow      `json:"window,omitempty"`
	Image     string            `json:"image,omitempty"`
	Masks     []ci.InstanceMask `json:"masks,omitempty"`
}
type ImageSegmentationService struct {
	source     *commonclient.SystemServiceClient
	metadata   *MetadataService
	protection *projectionstore.Store
	binding    *InferenceScenarioBindingService
	operator   *segmentation.Operator
}

func NewImageSegmentationService(meta *MetadataService, store *projectionstore.Store, binding *InferenceScenarioBindingService, client segmentation.Client, source *commonclient.SystemServiceClient) *ImageSegmentationService {
	return &ImageSegmentationService{source, meta, store, binding, segmentation.New(client)}
}
func (s *ImageSegmentationService) Run(ctx context.Context, tenant uint, identity, credential string, in ImageSegmentInput) (*ImageSegmentResult, error) {
	if tenant == 0 || identity == "" || credential == "" {
		return nil, ErrEngineAccessDenied
	}
	if in.Action != "prepare" && in.Action != "prompt" && in.Action != "release" {
		return nil, ErrSegmentImageUnsupported
	}
	check := func() (*StorageDataItem, string, error) {
		target, item, err := s.metadata.resolveStorageDataItem(ctx, in.Locator, &tenant)
		if err != nil {
			return nil, "", err
		}
		if !isSingleSegmentImage(target) {
			return nil, "", ErrSegmentImageUnsupported
		}
		switch target.Descriptor.Format {
		case "jpeg", "tiff":
		default:
			return nil, "", ErrSegmentImageUnsupported
		}
		if err := protection.RequireUnmanagedDataItem(ctx, s.protection, tenant, target.ItemFingerprint, time.Now().UTC()); err != nil {
			return nil, "", ErrEngineAccessDenied
		}
		path, _, err := streamStorageRefPath(target.EngineType, target.EngineID, target.StorageRef)
		if err != nil || s.source == nil {
			return nil, "", ErrEngineAccessDenied
		}
		boundary, err := authorizationfacts.NewScannedFileCompositionBoundary(target.Descriptor.Format, string(target.Descriptor.Layout), []authorizationfacts.FileCompositionRef{{Target: path, Role: "image", Required: true, Primary: true}})
		if err != nil {
			return nil, "", ErrEngineAccessDenied
		}
		if err = s.source.CheckManagerFileRead(ctx, credential, commonclient.ManagerFileExpectedSource{EngineVersion: strconv.FormatInt(target.engine.Version, 10), FileComposition: *boundary}); err != nil {
			return nil, "", err
		}
		pl, pluginErr := plugin.Get(target.EngineType)
		if pluginErr != nil {
			return nil, "", ErrSegmentImageUnsupported
		}
		stat, ok := pl.(plugin.EngineCatalogFactsProvider)
		if !ok {
			return nil, "", ErrSegmentImageUnsupported
		}
		fact, err := streamEngineCatalogFacts(ctx, stat, plugin.ConnectionInfo(target.engine.ConnectionInfo), path, target.StorageRef)
		if err != nil || fact == nil || (fact.ETag == "" && fact.ModifiedAt.IsZero()) {
			return nil, "", ErrSegmentImageUnsupported
		}
		revision, err := json.Marshal([]any{tenant, identity, target.ItemFingerprint, item.ID, target.engine.Version, item.DataUpdatedAt, item.ScannedAt, item.ObjectSizeBytes, fact.ModifiedAt, fact.Size, fact.ETag, in.Window})
		if err != nil {
			return nil, "", err
		}
		return target, fmt.Sprintf("%x", sha256.Sum256(revision)), nil
	}
	target, scope, err := check()
	if err != nil {
		return nil, err
	}
	binding, err := s.binding.ResolveScenario(ctx, tenant, ImageSegmentationScenario)
	if err != nil {
		return nil, ErrSegmentBinding
	}
	req := ci.SegmentRequest{SchemaVersion: ci.SchemaVersion, TenantID: tenant, ModelProfileID: binding.ModelProfileID, Scope: scope, Action: in.Action, SessionID: in.SessionID, Prompt: in.Prompt}
	verify := func() error {
		if _, current, err := check(); err != nil || current != scope {
			return ErrEngineAccessDenied
		}
		return nil
	}
	reply, err := s.operator.Step(ctx, req, segmentation.Source{
		Format: target.Descriptor.Format, Window: (*segmentation.ImageWindow)(in.Window), Verify: verify,
		Open: func() (io.ReadCloser, error) {
			reader, _, _, _, err := s.metadata.streamStorageContent(ctx, target.engine, target.StorageRef, "", segmentation.MaxSourceBytes, verify)
			return reader, err
		},
	})
	if err != nil {
		if !errors.Is(err, ErrSegmentUpstream) {
			return nil, err
		}
		var remote *plugin.RuntimeHTTPError
		if errors.As(err, &remote) && remote.StatusCode == 400 {
			return nil, ErrSegmentImageUnsupported
		}
		return nil, ErrSegmentUpstream
	}
	if err := verify(); err != nil {
		return nil, err
	}
	return &ImageSegmentResult{Window: (*ImageWindow)(reply.Window), Image: reply.Image, SessionID: reply.SessionID, Masks: reply.Masks}, nil
}

func isSingleSegmentImage(target *StorageDataItem) bool {
	d := target.Descriptor
	return d.DataType == "media" && (d.Layout == "single" || (d.Format == "tiff" && d.Layout == "multi" && len(d.Refs) == 1 && d.Refs[0].Primary && d.Refs[0].Required && d.Refs[0].Path == target.StorageRef))
}
