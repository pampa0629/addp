package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/objectstore"
	"github.com/addp/common/execution"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/manager/internal/engineaccess"
	"github.com/addp/manager/internal/models"
	protection "github.com/addp/manager/internal/protection"
	"github.com/addp/manager/internal/repository"
	"github.com/addp/manager/internal/segmentation"
	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"
)

type ImageSegmentationTaskService struct {
	repo  *repository.ImageSegmentationTaskRepository
	runs  *execution.TaskExecutionRepository
	image *ImageSegmentationService
	meta  *client.MetaClient
}

func NewImageSegmentationTaskService(repo *repository.ImageSegmentationTaskRepository, runs *execution.TaskExecutionRepository, image *ImageSegmentationService, meta *client.MetaClient) *ImageSegmentationTaskService {
	return &ImageSegmentationTaskService{repo, runs, image, meta}
}

func (s *ImageSegmentationTaskService) GetByID(ctx context.Context, id, tenant uint) (*models.TaskDefinition, error) {
	return s.repo.Get(ctx, tenant, execution.TaskTypeImageSegmentation, id)
}

func (s *ImageSegmentationTaskService) List(ctx context.Context, tenant uint, page, size int) ([]*models.TaskDefinition, int64, error) {
	return s.repo.List(ctx, repository.TaskDefinitionFilter{TenantID: tenant, TaskType: execution.TaskTypeImageSegmentation, Page: page, PageSize: size})
}

func (s *ImageSegmentationTaskService) Delete(ctx context.Context, id, tenant uint) error {
	return s.repo.Delete(ctx, tenant, execution.TaskTypeImageSegmentation, id)
}

func (s *ImageSegmentationTaskService) Create(ctx context.Context, task *models.TaskDefinition) error {
	if err := s.normalize(ctx, task); err != nil {
		return err
	}
	return s.repo.Create(ctx, task)
}

func (s *ImageSegmentationTaskService) Update(ctx context.Context, task *models.TaskDefinition) error {
	if err := s.normalize(ctx, task); err != nil {
		return err
	}
	return s.repo.Update(ctx, task)
}

func (s *ImageSegmentationTaskService) normalize(ctx context.Context, task *models.TaskDefinition) error {
	sourceURI, _ := task.Config["source_locator"].(string)
	parentURI, _ := task.Config["target_parent_locator"].(string)
	name, _ := task.Config["target_name"].(string)
	prompt, _ := task.Config["text"].(string)
	name, prompt = strings.TrimSpace(name), strings.TrimSpace(prompt)
	if len(task.Config) != 4 || task.Name == "" || prompt == "" || len(prompt) > 256 || path.Base(name) != name ||
		strings.Contains(name, "\\") || strings.ToLower(path.Ext(name)) != ".geojson" || name == ".geojson" {
		return fmt.Errorf("%w: source_locator, target_parent_locator, target_name and text are required", commonapi.ErrBadRequest)
	}
	source, err := s.resolveSource(ctx, task.TenantID, sourceURI, false)
	if errors.Is(err, ErrSegmentImageUnsupported) {
		return fmt.Errorf("%w: expected a scanned single MinIO GeoTIFF", commonapi.ErrBadRequest)
	}
	if err != nil {
		return err
	}
	parent, err := resourcetree.ParseURI(parentURI)
	if err != nil || (parent.Type != resourcetree.TypeBucket && parent.Type != resourcetree.TypePrefix) || parent.ItemID != nil || len(parent.Path) == 0 {
		return fmt.Errorf("%w: target must select a MinIO bucket or prefix", commonapi.ErrBadRequest)
	}
	for _, part := range parent.Path {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "/\\") {
			return fmt.Errorf("%w: invalid MinIO target path", commonapi.ErrBadRequest)
		}
	}
	target, err := s.image.metadata.getResourceForTenant(ctx, parent.EngineID, &task.TenantID)
	if err != nil {
		return err
	}
	if target.EngineType != "minio" || target.IsBuiltin || target.TenantID == nil || *target.TenantID != task.TenantID || !storageCanWrite(target) {
		return commonapi.ErrForbidden
	}
	loc := resourcetree.ResourceLocator{EngineID: parent.EngineID, Path: append(append([]string{}, parent.Path...), name), Type: resourcetree.TypeObject}
	targetPath := plugin.ObjectItemPath(loc.EngineID, loc.Path[0], strings.Join(loc.Path[1:], "/"))
	binding, err := s.image.binding.ResolveScenario(ctx, task.TenantID, ImageSegmentationScenario)
	if err != nil {
		return ErrSegmentBinding
	}
	cfg := execution.ImageSegmentationConfig{
		Source: *source,
		Target: execution.ImageSegmentationTarget{
			Locator: loc.ToURI(), EngineID: target.ID, EngineVersion: target.Version, Path: targetPath,
		},
		Text: prompt, ModelProfileID: binding.ModelProfileID,
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("%w: %v", commonapi.ErrBadRequest, err)
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	task.Config = nil
	return json.Unmarshal(raw, &task.Config)
}

func parseSegmentSource(raw string) (*resourcetree.ResourceLocator, error) {
	loc, err := resourcetree.ParseURI(raw)
	if err != nil || loc.Type != resourcetree.TypeObject || loc.EngineID == 0 || loc.NodeID != nil || len(loc.Path) < 2 {
		return nil, ErrSegmentImageUnsupported
	}
	u, _ := url.Parse(raw)
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || u.Host != "engine" || u.User != nil || strings.Contains(raw, "#") || strings.Contains(u.EscapedPath(), "//") || strings.HasSuffix(u.Path, "/") ||
		len(query["type"]) != 1 || len(query["item_id"]) > 1 || (query.Has("item_id") && loc.ItemID == nil) {
		return nil, ErrSegmentImageUnsupported
	}
	for key := range query {
		if key != "type" && key != "item_id" {
			return nil, ErrSegmentImageUnsupported
		}
	}
	for _, part := range loc.Path {
		if part == "." || part == ".." || strings.ContainsAny(part, "/\\\x00") {
			return nil, ErrSegmentImageUnsupported
		}
	}
	return loc, nil
}

// resolveSource binds a locator to the current tenant's scanned object.
// An explicit item ID must match the path and never falls back to path lookup.
func (s *ImageSegmentationTaskService) resolveSource(ctx context.Context, tenant uint, raw string, allowPath bool) (*execution.ImageSegmentationSource, error) {
	loc, err := parseSegmentSource(raw)
	if err != nil || (!allowPath && loc.ItemID == nil) {
		return nil, ErrSegmentImageUnsupported
	}
	meta := s.image.metadata
	resource, err := meta.getResourceForTenant(ctx, loc.EngineID, &tenant)
	if err != nil {
		if errors.Is(err, ErrEngineAccessDenied) {
			return nil, commonapi.ErrForbidden
		}
		return nil, engineaccess.ErrUnavailable
	}
	if resource.ID != loc.EngineID || resource.EngineType != "minio" || resource.IsBuiltin || !storageCanRead(resource) || resource.Version <= 0 {
		return nil, ErrSegmentImageUnsupported
	}
	if meta.metaClient == nil {
		return nil, engineaccess.ErrUnavailable
	}
	var item *commonmodels.MetaItem
	if loc.ItemID == nil {
		item, err = meta.metaClient.GetItemSnapshot(ctx, tenant, loc.EngineID, 0, loc.FullName())
		if err == nil {
			loc.ItemID = &item.ID
		}
	} else {
		item, err = meta.metaClient.GetItemByIDForTenant(ctx, tenant, *loc.ItemID)
	}
	if err != nil {
		code, _ := client.TenantAPIStatusCode(err)
		if errors.Is(err, commonapi.ErrNotFound) || code == http.StatusNotFound {
			return nil, ErrSegmentImageUnsupported
		}
		return nil, engineaccess.ErrUnavailable
	}
	source, _, err := storageDataItemFromMeta(loc, resource, item, tenant)
	if err != nil || source.Descriptor.Format != "tiff" || !isSingleSegmentImage(source) {
		return nil, ErrSegmentImageUnsupported
	}
	sourcePath, _, err := streamStorageRefPath(source.EngineType, source.EngineID, source.StorageRef)
	if err != nil {
		return nil, ErrSegmentImageUnsupported
	}
	composition, err := authorizationfacts.NewScannedFileCompositionBoundary("tiff", string(source.Descriptor.Layout),
		[]authorizationfacts.FileCompositionRef{{Target: sourcePath, Role: "image", Primary: true, Required: true}})
	if err != nil {
		return nil, ErrSegmentImageUnsupported
	}
	return &execution.ImageSegmentationSource{Locator: source.locator, EngineID: source.EngineID, EngineVersion: resource.Version, ItemID: item.ID, ItemFingerprint: source.ItemFingerprint, Composition: *composition}, nil
}

func (s *ImageSegmentationTaskService) Execute(ctx context.Context, taskID, tenant uint, trigger, source string, parent *string, sourceLocator string) (string, error) {
	if trigger != execution.TriggerTypeManual {
		return "", fmt.Errorf("%w: image segmentation only supports manual execution", commonapi.ErrBadRequest)
	}
	var override *execution.ImageSegmentationSource
	if sourceLocator != "" {
		if source != execution.ModuleOrchestrator || parent == nil {
			return "", commonapi.ErrForbidden
		}
		var err error
		override, err = s.resolveSource(ctx, tenant, sourceLocator, true)
		if err != nil {
			return "", err
		}
	}
	now := time.Now().UTC()
	run := &execution.TaskExecution{ExecutionID: uuid.NewString(), TenantID: int(tenant), Module: execution.ModuleManager,
		TaskType: execution.TaskTypeImageSegmentation, TriggerType: trigger, Source: source, ParentExecutionID: parent,
		Status: execution.ExecutionStatusPending, CreatedAt: now, UpdatedAt: now}
	if parent == nil {
		if err := execution.ApplyUserOrigin(ctx, run); err != nil {
			return "", err
		}
	}
	if err := s.repo.Enqueue(ctx, taskID, tenant, run, override); err != nil {
		switch {
		case errors.Is(err, commonapi.ErrNotFound):
			return "", ErrTaskNotFound
		case errors.Is(err, commonapi.ErrConflict):
			return "", ErrTaskExecutionBusy
		}
		return "", err
	}
	return run.ExecutionID, nil
}

func (s *ImageSegmentationTaskService) Run(ctx context.Context, taskID uint, run *execution.TaskExecution, lease execution.Lease) error {
	metadata, err := s.generate(ctx, run, lease)
	fields := map[string]any{"status": execution.ExecutionStatusSuccess, "progress": 100, "metadata": metadata}
	if err != nil {
		fields["status"], fields["progress"] = execution.ExecutionStatusFailed, 0
		fields["error_details"] = commonmodels.JSONMap{"message": err.Error()}
	}
	return s.repo.Complete(ctx, taskID, uint(run.TenantID), run.ExecutionID, fields)
}

func (s *ImageSegmentationTaskService) generate(ctx context.Context, run *execution.TaskExecution, lease execution.Lease) (commonmodels.JSONMap, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var cfg execution.ImageSegmentationConfig
	raw, err := json.Marshal(run.ExecutionConfig)
	if err != nil || json.Unmarshal(raw, &cfg) != nil || cfg.Validate() != nil {
		return nil, errors.New("invalid frozen image segmentation inputs")
	}
	tenant := uint(run.TenantID)
	access := func() (*client.ImageSegmentationAccessObservation, error) {
		reply, err := s.image.source.WithTenantID(tenant).CheckImageSegmentationAccess(ctx, client.ImageSegmentationAccessRequest{
			ExecutionID: run.ExecutionID, Attempt: lease.Attempt, LeaseToken: lease.Token,
		})
		if err != nil {
			return nil, errors.New("System rejected image segmentation resource access")
		}
		source, err := s.resolveSource(ctx, tenant, cfg.Source.Locator, false)
		if err != nil || !reflect.DeepEqual(*source, cfg.Source) ||
			protection.RequireUnmanagedDataItem(ctx, s.image.protection, tenant, cfg.Source.ItemFingerprint, time.Now().UTC()) != nil {
			return nil, errors.New("image segmentation source identity or protection changed")
		}
		return reply, nil
	}
	observed, err := access()
	if err != nil {
		return nil, err
	}
	primary, _ := cfg.Source.Composition.PrimaryTarget()
	storageRef, err := plugin.RequireObjectLeafPath(primary)
	if err != nil {
		return nil, err
	}
	minioPlugin, err := plugin.Get("minio")
	if err != nil {
		return nil, err
	}
	factsProvider := minioPlugin.(plugin.EngineCatalogFactsProvider)
	facts := func(engine *commonmodels.Engine) (*plugin.StorageObjectFacts, error) {
		return streamEngineCatalogFacts(ctx, factsProvider, plugin.ConnectionInfo(engine.ConnectionInfo), primary, storageRef)
	}
	version, err := facts(observed.SourceEngine)
	if err != nil || version == nil || (version.ETag == "" && version.ModifiedAt.IsZero()) || version.Size <= 0 || version.Size > segmentation.MaxSourceBytes {
		return nil, errors.New("image segmentation source is missing or exceeds its size limit")
	}
	reader, _, _, _, err := s.image.metadata.streamStorageContent(ctx, observed.SourceEngine, storageRef, "", segmentation.MaxSourceBytes, func() error {
		_, err := access()
		return err
	})
	if err != nil {
		return nil, errors.New("could not open image segmentation source")
	}
	sourceBytes, readErr := io.ReadAll(io.LimitReader(reader, segmentation.MaxSourceBytes+1))
	_ = reader.Close()
	if readErr != nil || int64(len(sourceBytes)) != version.Size {
		return nil, errors.New("could not read a complete image segmentation source")
	}
	checkRevision := func() (*client.ImageSegmentationAccessObservation, error) {
		current, err := access()
		if err != nil {
			return nil, err
		}
		got, err := facts(current.SourceEngine)
		if err != nil || !reflect.DeepEqual(got, version) {
			return nil, errors.New("image segmentation source changed during execution")
		}
		return current, nil
	}
	scope := fmt.Sprintf("%x", sha256.Sum256([]byte(run.ExecutionID)))
	result, err := s.image.operator.Run(ctx, tenant, cfg.ModelProfileID, scope, cfg.Text, sourceBytes, func() error {
		_, err := checkRevision()
		return err
	})
	if err != nil {
		return nil, err
	}
	vectors := result.GeoJSON
	current, err := checkRevision()
	if err != nil {
		return nil, err
	}
	catalogPath, err := plugin.RequireObjectLeafPath(cfg.Target.Path)
	if err != nil {
		return nil, err
	}
	bucket, key := objectstore.SplitBucketPrefix(catalogPath)
	dst, err := objectstore.NewClient(plugin.ConnectionInfo(current.TargetEngine.ConnectionInfo), false, true)
	if err != nil {
		return nil, errors.New("could not connect to image segmentation target")
	}
	opts := minio.PutObjectOptions{ContentType: "application/geo+json", DisableMultipart: true}
	opts.SetMatchETagExcept("*")
	if _, err := dst.PutObject(ctx, bucket, key, bytes.NewReader(vectors), int64(len(vectors)), opts); err != nil {
		if minio.ToErrorResponse(err).StatusCode == 412 {
			return nil, errors.New("image segmentation target already exists")
		}
		return nil, errors.New("could not confirm image segmentation target creation")
	}
	metadata := commonmodels.JSONMap{"catalog_path": catalogPath, "produced_target": client.MetaScanProducedTarget{
		EngineID: cfg.Target.EngineID, CatalogPath: catalogPath, Attempt: lease.Attempt,
	}, "instance_count": result.Count, "model_profile_id": cfg.ModelProfileID, "model_profile_version": result.ProfileVersion,
		"model_deployment_id": result.DeploymentID, "source_sha256": fmt.Sprintf("%x", sha256.Sum256(sourceBytes)),
		"source_affine": result.Affine, "source_epsg": result.EPSG, "source_window": result.Window,
		"model_image_width": result.Width, "model_image_height": result.Height}
	if err := s.runs.UpdateWithLease(ctx, lease, map[string]any{"metadata": metadata}); err != nil {
		return metadata, err
	}
	scan, err := s.meta.CreateManualScanRunForTenant(ctx, tenant, client.MetaScanOptions{
		EngineID: cfg.Target.EngineID, RefGroups: []client.MetaScanRefGroup{{Primary: catalogPath}},
		ParentExecutionID: run.ExecutionID, Source: execution.ModuleManager, Force: true, ScanDepth: client.MetaScanDepthDeep,
	})
	if err != nil || scan == nil || scan.ExecutionID == "" {
		return metadata, errors.New("image segmentation result created but Meta scan was not accepted")
	}
	metadata = managerExecutionLineage(metadata, execution.TaskTypeImageSegmentation,
		[]execution.LineageResourceRef{managerItemLineageRef(cfg.Source.Locator, cfg.Source.ItemFingerprint, cfg.Source.ItemID)},
		[]execution.LineageResourceRef{managerResourceLineageRef("resource", cfg.Target.Locator)}, scan.ExecutionID)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		status, err := s.runs.GetByExecutionID(ctx, scan.ExecutionID, run.TenantID)
		if err != nil || status == nil || status.Module != execution.ModuleMeta {
			return metadata, errors.New("could not observe image segmentation result scan")
		}
		switch status.Status {
		case execution.ExecutionStatusSuccess:
			metadata["outputs"] = commonmodels.JSONMap{"resource": commonmodels.JSONMap{"locator": cfg.Target.Locator, "type": "object", "write_mode": "create"}}
			return metadata, nil
		case execution.ExecutionStatusPending, execution.ExecutionStatusRunning:
		default:
			return metadata, errors.New("image segmentation result scan failed")
		}
		select {
		case <-ctx.Done():
			return metadata, ctx.Err()
		case <-ticker.C:
		}
	}
}
