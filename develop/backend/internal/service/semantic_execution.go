package service

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/selection"
	"github.com/addp/common/execution"
	"github.com/addp/common/format"
	"github.com/addp/common/inference"
	"github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/develop/backend/internal/repository"
)

// GeoPython resolves TIFF components by catalog path. Submission of an async
// scan alone does not make that item available to the next orchestration step.
func (e *DevExecutor) waitSemanticScan(ctx context.Context, item *execution.TaskExecution, runs []map[string]any) error {
	unavailable := errors.New("semantic workflow output scan unavailable")
	if len(runs) != 1 || runs[0]["status"] != "submitted" {
		return unavailable
	}
	id, _ := runs[0]["execution_id"].(string)
	if id == "" {
		return unavailable
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		scan, err := e.taskExecutionRepo.GetByExecutionID(ctx, id, item.TenantID)
		if err != nil || scan.Module != execution.ModuleMeta || scan.TaskType != execution.TaskTypeScan ||
			scan.ParentExecutionID == nil || *scan.ParentExecutionID != item.ExecutionID {
			return unavailable
		}
		switch scan.Status {
		case execution.ExecutionStatusSuccess:
			return nil
		case execution.ExecutionStatusPending, execution.ExecutionStatusRunning:
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		default:
			return unavailable
		}
	}
}

var errSemanticBinding = errors.New("invalid semantic workflow execution")

type semanticProfileResolver interface {
	ResolveProfileAtRuntime(context.Context, inference.ResolveProfileRequest) (*inference.ResolveProfileResponse, string, error)
}

type semanticAttemptStore interface {
	FreezeSemantic(context.Context, execution.Lease, inference.SemanticExecution) error
	SemanticAttempt(context.Context, uint, string) (*execution.TaskExecution, inference.SemanticExecution, error)
}

type SemanticExecutions struct {
	queue  semanticAttemptStore
	system *client.SystemServiceClient
}

func NewSemanticExecutions(queue *repository.ExecutionRepository, system *client.SystemServiceClient) *SemanticExecutions {
	return &SemanticExecutions{queue: queue, system: system}
}

func (s *WorkflowEngineService) SetSemanticExecutions(queue *repository.ExecutionRepository, profiles semanticProfileResolver) {
	s.semantic = NewSemanticExecutions(queue, s.systemService)
	s.profiles = profiles
}

func trustedSemanticEngine(engine *models.Engine) bool {
	return selection.IsAvailable(engine) && engine.EngineType == "ai_workflow" && engine.IsBuiltin && engine.TenantID == nil && engine.RuntimeRegistrar == "addp-ai-workflow" && engine.ConnectionVersion > 0
}

type segmentationRequest struct {
	promptTarget string
	detection    bool
	profileID    string
	instance     bool
}

func segmentationFromDAG(def map[string]any) (segmentationRequest, error) {
	var empty segmentationRequest
	tasks, ok := workflowTasksFromInterface(def["tasks"])
	if !ok || (len(tasks) != 3 && len(tasks) != 4) {
		return empty, errSemanticBinding
	}
	byOp := map[string]map[string]any{}
	ids := map[string]bool{}
	for _, task := range tasks {
		op, id := stringParam(task, "operator"), stringParam(task, "id")
		if task["operator"] != op || byOp[op] != nil || id == "" || ids[id] || task["id"] != id {
			return empty, errSemanticBinding
		}
		byOp[op], ids[id] = task, true
	}
	detection := byOp["oriented_object_detect"] != nil
	review := byOp["building_review"] != nil
	prompt := byOp[inference.OperationPromptSegment] != nil
	if detection && review || prompt && (review || detection || byOp["instance_segment"] != nil) {
		return empty, errSemanticBinding
	}
	segmentOp, saveOp, saveInput := inference.OperationSemanticSegment, "raster_save", "input_raster"
	if prompt {
		segmentOp = inference.OperationPromptSegment
	} else if detection {
		segmentOp, saveOp, saveInput = "oriented_object_detect", "candidate_save", "reviewed"
	} else if review {
		segmentOp, saveOp, saveInput = "building_review", "candidate_save", "reviewed"
	} else if byOp["instance_segment"] != nil {
		segmentOp = "instance_segment"
	}
	fields := map[string][]string{
		"raster_load": {"locator"},
		segmentOp:     {"image", "model_profile_id", "scale", "threshold"},
		saveOp:        {saveInput, "target_parent_locator", "target_name", "write_mode"},
	}
	if prompt {
		fields[segmentOp] = []string{"image", "model_profile_id", "scale", "target"}
	}
	resume := false
	if detection {
		fields[segmentOp] = append(fields[segmentOp], "window_m")
	}
	if !review {
		fields[segmentOp] = append(fields[segmentOp], "partition_index", "partition_count")
		params, _ := mapValue(byOp[segmentOp]["params"])
		index, hasIndex := params["partition_index"]
		count, hasCount := params["partition_count"]
		if hasIndex || hasCount {
			i, validIndex := positiveInt(index)
			n, validCount := positiveInt(count)
			if !validIndex || !validCount || n < 2 || n > 64 || i > n {
				return empty, errSemanticBinding
			}
			resume = i > 1
		}
	}
	if detection || segmentOp == "instance_segment" {
		fields[segmentOp] = append(fields[segmentOp], "multi_view")
	}
	parents := map[string][]string{segmentOp: {"raster_load"}, saveOp: {segmentOp}}
	sources := map[string]format.FormatType{"raster_load": format.FormatTIFF}
	loader, port, sourceFormat := "candidate_load", "candidates", format.FormatGeoJSON
	if resume && !detection {
		loader, port, sourceFormat = "partition_load", "previous", format.FormatTIFF
	}
	if review || resume {
		fields[loader] = []string{"locator"}
		fields[segmentOp] = append(fields[segmentOp], port)
		parents[segmentOp] = append(parents[segmentOp], loader)
		sources[loader] = sourceFormat
	}
	if len(byOp) != len(fields) {
		return empty, errSemanticBinding
	}
	for op, allowed := range fields {
		task := byOp[op]
		params, ok := mapValue(task["params"])
		if !ok {
			return empty, errSemanticBinding
		}
		for field := range params {
			if !slices.Contains(allowed, field) {
				return empty, errSemanticBinding
			}
		}
		deps, ok := stringSliceFromInterface(task["depends_on"])
		if !ok || len(deps) != len(parents[op]) {
			return empty, errSemanticBinding
		}
		for _, parent := range parents[op] {
			if !slices.Contains(deps, stringParam(byOp[parent], "id")) {
				return empty, errSemanticBinding
			}
		}
		if expected, source := sources[op]; source {
			locator, err := resourcetree.ParseURI(stringParam(params, "locator"))
			if err != nil || (locator.Type != resourcetree.TypeFile && locator.Type != resourcetree.TypeObject) ||
				format.DetectFormat(lastPathSegment(locator.Path), nil) != expected {
				return empty, errSemanticBinding
			}
		}
	}
	segment, _ := mapValue(byOp[segmentOp]["params"])
	save, _ := mapValue(byOp[saveOp]["params"])
	ref := func(v any, parent string) bool {
		m, ok := mapValue(v)
		return ok && m["$ref"] == byOp[parent]["id"] && (len(m) == 1 || len(m) == 2 && m["port"] == "result")
	}
	id, _ := segment["model_profile_id"].(string)
	if id == "" || strings.TrimSpace(id) != id || !ref(segment["image"], "raster_load") || !ref(save[saveInput], segmentOp) ||
		stringParam(save, "target_parent_locator") == "" || stringParam(save, "target_name") == "" || save["write_mode"] != "create" {
		return empty, errSemanticBinding
	}
	if (review || resume) && !ref(segment[port], loader) || (review || detection) && !strings.HasSuffix(strings.ToLower(stringParam(save, "target_name")), ".geojson") {
		return empty, errSemanticBinding
	}
	if v, ok := segment["window_m"]; ok {
		metres, valid := v.(float64)
		if _, fixed := segment["scale"]; fixed || !valid || !(metres >= 1) || math.IsInf(metres, 0) {
			return empty, errSemanticBinding
		}
	}
	if v, ok := segment["scale"]; ok {
		n, valid := positiveInt(v)
		if !valid || (n != 1 && n != 2 && n != 4) {
			return empty, errSemanticBinding
		}
	}
	if v, ok := segment["multi_view"]; ok {
		if _, valid := v.(bool); !valid {
			return empty, errSemanticBinding
		}
	}
	if v, ok := segment["threshold"]; ok {
		n, valid := v.(float64)
		if !valid || !(n > 0 && n < 1) {
			return empty, errSemanticBinding
		}
	}
	target, _ := segment["target"].(string)
	if prompt && !inference.ValidPromptTarget(target) {
		return empty, errSemanticBinding
	}
	return segmentationRequest{promptTarget: target, detection: detection, profileID: id, instance: segmentOp == "instance_segment"}, nil
}

func (s *WorkflowEngineService) bindSemantic(ctx context.Context, resolver *workflowEngineAccessResolver, engine *models.Engine, request segmentationRequest, definition map[string]any) (*inference.SemanticExecution, error) {
	lease, ok := execution.LeaseFromContext(ctx)
	if !ok || lease.ExecutionID != resolver.executionID.String() || lease.TenantID != int(resolver.tenantID) || resolver.authorization == nil {
		return nil, errSemanticBinding
	}
	op := inference.OperationSemanticSegment
	if request.promptTarget != "" {
		op = inference.OperationPromptSegment
	} else if request.detection {
		op = inference.OperationOrientedDetection
	}
	id := request.profileID
	profile, origin, err := s.profiles.ResolveProfileAtRuntime(ctx, inference.ResolveProfileRequest{
		SchemaVersion: inference.SchemaVersion, TenantID: resolver.tenantID, ModelProfileID: id,
		Operation: op, Modality: inference.ModalityImage,
	})
	if err != nil || origin == "" || profile == nil || profile.ModelProfileID != id {
		return nil, errSemanticBinding
	}
	digest, err := inference.SemanticDispatchDigest(origin, definition)
	if err != nil {
		return nil, errSemanticBinding
	}
	bound := inference.SemanticExecution{
		PromptTarget: request.promptTarget, Detection: request.detection, Instance: request.instance, DispatchSHA256: digest,
		TenantID: resolver.tenantID, ExecutionID: lease.ExecutionID, AuthorizationID: resolver.authorization.AuthorizationID,
		Attempt: lease.Attempt, EngineID: engine.ID, ConnectionVersion: engine.ConnectionVersion, Profile: *profile,
	}
	if err := s.semantic.queue.FreezeSemantic(ctx, lease, bound); err != nil {
		return nil, err
	}
	current, err := s.semantic.Read(ctx, bound.TenantID, bound.ExecutionID)
	if err != nil || current != bound {
		return nil, errSemanticBinding
	}
	return &bound, nil
}

// Read returns no lease, credential, actor or resource location. System rechecks
// the running attempt and current user authorization on every observation.
func (s *SemanticExecutions) Read(ctx context.Context, tenant uint, id string) (inference.SemanticExecution, error) {
	var empty inference.SemanticExecution
	if s.system == nil || tenant == 0 {
		return empty, errSemanticBinding
	}
	item, b, err := s.queue.SemanticAttempt(ctx, tenant, id)
	now := time.Now()
	if err != nil || item == nil || !b.Valid() || b.TenantID != tenant || b.ExecutionID != id ||
		item.ExecutionID != id || item.TenantID != int(tenant) || item.Module != execution.ModuleDevelop || item.TaskType != execution.TaskTypeWorkflow ||
		!repository.ValidSemanticSource(item) ||
		item.Status != execution.ExecutionStatusRunning || item.ExecutionBoundary != execution.ExecutionBoundaryBounded || item.Attempt != b.Attempt ||
		item.ExecutionAuthorizationID == nil || *item.ExecutionAuthorizationID != b.AuthorizationID ||
		item.LeaseToken == nil || item.LeaseExpiresAt == nil || !item.LeaseExpiresAt.After(now) || item.AuthorizationExpiresAt == nil || !item.AuthorizationExpiresAt.After(now) ||
		item.ActorPrincipalID == nil || item.ActorTenantMembershipID == nil || item.IssuedAuthorizationVersion == nil {
		return empty, errSemanticBinding
	}
	content, _ := mapValue(item.ExecutionConfig["content"])
	def, _ := mapValue(content["workflow_definition"])
	request, err := segmentationFromDAG(def)
	if err != nil || request.profileID != b.Profile.ModelProfileID || request.promptTarget != b.PromptTarget || request.instance != b.Instance || request.detection != b.Detection || workflowEngineIDFromExecutionConfig(item.ExecutionConfig) != b.EngineID {
		return empty, errSemanticBinding
	}
	system := s.system.WithTenantID(tenant)
	auth := &client.IssuedExecutionAuthorization{
		ID: strconv.FormatInt(b.AuthorizationID, 10), TenantID: strconv.Itoa(item.TenantID), ExecutionID: id,
		SourceType: "user", Audience: "develop", ExpiresAt: *item.AuthorizationExpiresAt,
		ActorPrincipalID:           strconv.FormatInt(*item.ActorPrincipalID, 10),
		TenantMembershipID:         strconv.FormatInt(*item.ActorTenantMembershipID, 10),
		IssuedAuthorizationVersion: strconv.FormatInt(*item.IssuedAuthorizationVersion, 10),
	}
	access, err := system.GetExecutionEngineAccess(ctx, auth.ID, client.ExecutionEngineAccessRequest{
		ExecutionID: id, EngineID: strconv.FormatUint(uint64(b.EngineID), 10), RequiredEffects: []string{"read", "write"},
	})
	if err != nil || access.Audience != "develop" {
		return empty, errSemanticBinding
	}
	access.Engine.RuntimeRegistrar = access.RuntimeRegistrar
	if !trustedSemanticEngine(access.Engine) || access.Engine.ConnectionVersion != b.ConnectionVersion {
		return empty, errSemanticBinding
	}
	_, err = system.ResolveExecutionSubjectRoles(ctx, auth, "develop", client.ExecutionSubjectRolesRequest{
		ExecutionID: id, Attempt: b.Attempt, LeaseToken: *item.LeaseToken,
	})
	if err != nil {
		return empty, errSemanticBinding
	}
	return b, nil
}
