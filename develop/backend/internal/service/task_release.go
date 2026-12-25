package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/addp/common/authorization"
	"github.com/addp/common/execution"
	"github.com/addp/common/resourcetree"
	"github.com/addp/common/taskprovider"
	auth "github.com/addp/develop/backend/internal/authorization"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/repository"
	"github.com/google/uuid"
)

var (
	ErrReleaseInvalid    = errors.New("invalid release request")
	ErrReleaseEvidence   = errors.New("matching successful development run required")
	ErrReleasePlan       = errors.New("unresolved production plan")
	ErrReleasePermission = errors.New("missing production effect permission")
)

func releaseDigest(v any) (string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

// A resource mapping, layout or title edit does not change what development tested.
func developmentDigest(t *models.DevTask) (string, error) {
	return releaseDigest(models.TaskDraft{DevType: t.DevType, Content: t.Content, ExecutionConfig: t.ExecutionConfig, Timeout: t.Timeout})
}

func taskOrigin(run *execution.TaskExecution) map[string]any {
	inputs, _ := mapValue(run.ExecutionConfig["inputs"])
	origin, _ := mapValue(inputs["task_origin"])
	return origin
}

func (e *DevExecutor) verifyDevelopmentRun(ctx context.Context, task *models.DevTask, id string) error {
	if _, err := uuid.Parse(id); err != nil {
		return ErrReleaseEvidence
	}
	repo, readCtx := e.professionalExecutionRepository(ctx, task.TenantID)
	run, err := repo.GetByExecutionID(readCtx, id, int(task.TenantID))
	if err != nil || run.Module != execution.ModuleDevelop || run.Source != execution.ModuleDevelop || run.TaskType != task.DevType || run.TriggerType != execution.TriggerTypeManual || run.ParentExecutionID != nil || run.Status != execution.ExecutionStatusSuccess {
		return ErrReleaseEvidence
	}
	source, err := execution.ParseSourceTaskIDUint(run.SourceTaskID)
	if err != nil || source != task.ID {
		return ErrReleaseEvidence
	}
	inputs, _ := mapValue(run.ExecutionConfig["inputs"])
	submitted, ok := mapValue(inputs["submitted_parameters"])
	if !ok || len(submitted) != 0 {
		return ErrReleaseEvidence
	}
	digest, err := developmentDigest(task)
	origin := taskOrigin(run)
	if err != nil || origin["environment"] != "development" || origin["draft_hash"] != digest {
		return ErrReleaseEvidence
	}
	return nil
}

func (s *DevTaskService) Releases(ctx context.Context, tenant, id uint, before int64) (*models.TaskReleaseList, error) {
	return s.devTaskRepo.Releases(ctx, tenant, id, before)
}

func (s *DevTaskService) ChangeRelease(ctx context.Context, e *DevExecutor, tenant, id, user uint, bearer string, req models.TaskReleaseRequest, commit bool) (*models.TaskReleasePreview, error) {
	req.Message = strings.TrimSpace(req.Message)
	if req.ExpectedHead == nil || *req.ExpectedHead < 0 || req.Message == "" || utf8.RuneCountInString(req.Message) > 500 || user == 0 {
		return nil, ErrReleaseInvalid
	}
	row := models.TaskRelease{TenantID: tenant, TaskID: id, ActorID: user, Action: req.Action, Message: req.Message, RevisionNumber: req.RevisionNumber, RollbackFrom: req.RollbackFrom, TestExecutionID: req.TestExecutionID}
	current, err := s.devTaskRepo.CurrentRelease(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	if current.Number != *req.ExpectedHead {
		return nil, repository.ErrReleaseConflict
	}
	switch req.Action {
	case "offline":
		if !commit || req.RevisionNumber != 0 || req.RollbackFrom != 0 || req.TestExecutionID != "" || req.PlanHash != "" {
			return nil, ErrReleaseInvalid
		}
		if err := s.devTaskRepo.AppendRelease(ctx, &row, current.Number); err != nil {
			return nil, err
		}
		return &models.TaskReleasePreview{Release: row}, nil
	case "rollback":
		if req.RollbackFrom <= 0 || req.RevisionNumber != 0 || req.TestExecutionID != "" {
			return nil, ErrReleaseInvalid
		}
		previous, err := s.devTaskRepo.Release(ctx, tenant, id, req.RollbackFrom)
		if err != nil {
			return nil, err
		}
		if previous.Action == "offline" || previous.Number == current.Number {
			return nil, ErrReleaseInvalid
		}
		row.RevisionNumber, row.ContentHash, row.TestExecutionID = previous.RevisionNumber, previous.ContentHash, previous.TestExecutionID
	case "publish":
		if req.RevisionNumber <= 0 || req.RollbackFrom != 0 {
			return nil, ErrReleaseInvalid
		}
	default:
		return nil, ErrReleaseInvalid
	}
	preview, _, err := s.prepareRelease(ctx, e, row, user, bearer, true)
	if err != nil {
		return nil, err
	}
	if commit {
		if req.PlanHash != preview.Release.PlanHash {
			return nil, repository.ErrReleaseConflict
		}
		if err := s.devTaskRepo.AppendRelease(ctx, &preview.Release, current.Number); err != nil {
			return nil, err
		}
	}
	return preview, nil
}

func (s *DevTaskService) RunRelease(ctx context.Context, e *DevExecutor, tenant, id, user uint, bearer string, number int64) (string, error) {
	current, err := s.devTaskRepo.CurrentRelease(ctx, tenant, id)
	if err != nil {
		return "", err
	}
	if number <= 0 || current.Number != number || current.Action == "offline" {
		return "", repository.ErrReleaseConflict
	}
	row := current
	preview, prepared, err := s.prepareRelease(ctx, e, row, user, bearer, false)
	if err != nil {
		return "", err
	}
	if config, err := parseBusinessWindowConfig(prepared.task.Content); err != nil {
		return "", err
	} else if config != nil {
		return "", fmt.Errorf("带 business_window 的生产任务必须由带业务批次的定时编排执行")
	}
	if row.PlanHash != preview.Release.PlanHash {
		return "", repository.ErrReleaseConflict
	}
	return e.enqueuePreparedTask(ctx, prepared, tenant, user, bearer, execution.TriggerTypeManual, execution.ModuleDevelop, nil, &row)
}

func (s *DevTaskService) prepareRelease(ctx context.Context, e *DevExecutor, row models.TaskRelease, user uint, bearer string, checkEvidence bool) (*models.TaskReleasePreview, *preparedParameterizedDevTask, error) {
	return s.buildRelease(ctx, e, row, user, bearer, checkEvidence, nil, nil)
}
func (s *DevTaskService) buildRelease(ctx context.Context, e *DevExecutor, row models.TaskRelease, user uint, bearer string, checkEvidence bool, pin *execution.ReleaseRef, batch *execution.BusinessBatch) (*models.TaskReleasePreview, *preparedParameterizedDevTask, error) {
	task, err := s.devTaskRepo.ReleaseIdentity(ctx, row.TenantID, row.TaskID)
	if err != nil {
		return nil, nil, err
	}
	rev, err := s.Revision(ctx, row.TenantID, row.TaskID, row.RevisionNumber)
	if err != nil {
		return nil, nil, err
	}
	if rev.Draft.DevType != task.DevType || row.ContentHash != "" && rev.ContentHash != row.ContentHash {
		return nil, nil, ErrReleasePlan
	}
	row.ContentHash = rev.ContentHash
	// Keep only identity and administrative status from the mutable task.
	draft := rev.Draft
	task = &models.DevTask{ID: task.ID, TenantID: task.TenantID, Name: task.Name, Status: task.Status, DevType: draft.DevType, Content: draft.Content, ExecutionConfig: draft.ExecutionConfig, Timeout: draft.Timeout, ProductionBindings: draft.ProductionBindings}
	if checkEvidence {
		if err := e.verifyDevelopmentRun(ctx, task, row.TestExecutionID); err != nil {
			return nil, nil, err
		}
	}
	view, bindings, contract, err := s.environmentForDefinition(ctx, task, nil)
	if err != nil {
		return nil, nil, err
	}
	if view.Incomplete || task.Status != "active" || validateDevTaskContent(task.DevType, task.Content) != nil || validateDevTaskExecutionConfig(task.DevType, task.Content, task.ExecutionConfig) != nil {
		return nil, nil, ErrReleasePlan
	}
	params, err := productionParameters(task, view, bindings, contract)
	if err != nil {
		return nil, nil, err
	}
	windowParams, err := releaseBusinessWindowParameters(task.Content, batch, pin != nil)
	if err != nil {
		return nil, nil, err
	}
	for key, value := range windowParams {
		params[key] = value
	}
	if err := s.validateSavedQueryChoices(ctx, bearer, row.TenantID, user, task); err != nil {
		return nil, nil, err
	}
	prepared, err := e.prepareDefinition(ctx, task, params, row.TenantID, task.DevType, false)
	if err != nil || prepared.task.FederatedBinding != nil {
		return nil, nil, ErrReleasePlan
	}
	stripBusinessWindowParameters(task.Content, prepared.inputs)
	effects, write, err := e.productionEffects(ctx, prepared.task, view)
	if err != nil {
		return nil, nil, err
	}
	facts, ok := executionUserFacts(ctx)
	if pin == nil && (!ok || !releasePermissions(facts, effects)) {
		return nil, nil, ErrReleasePermission
	}
	identities, err := e.releaseResourceIdentities(ctx, row.TenantID, view.Slots)
	if err != nil {
		return nil, nil, err
	}
	choices, _ := models.QueryProtectionChoices(task.Content)
	exportChoices, _ := models.QueryExportProtectionChoices(task.Content)
	row.ManualOnly = len(effects) != 1 || effects[0] != "read" || len(choices)+len(exportChoices) > 0
	row.PlanHash, err = releaseDigest([]any{row.ContentHash, row.RevisionNumber, row.TestExecutionID, prepared.task.Content, prepared.task.ExecutionConfig, prepared.inputs, effects, view.Slots, identities})
	if err != nil {
		return nil, nil, err
	}
	if pin != nil && (row.ManualOnly || row.PlanHash != pin.Digest || task.DevType != pin.TaskType) {
		return nil, nil, ErrReleasePlan
	}
	// Add provenance only after computing the release digest. Freeze production
	// resources without the development mappings or current credentials.
	resources := make([]models.EnvironmentResource, 0, len(view.Slots))
	for _, slot := range view.Slots {
		resources = append(resources, slot.Production)
	}
	prepared.inputs["production_resources"] = resources
	return &models.TaskReleasePreview{Release: row, Slots: view.Slots, Effects: effects, TableWrite: write}, prepared, nil
}

// Reuse the normal workflow override compiler, retaining format, geometry and
// write policy. Only explicitly mapped locations differ from revision defaults.
func productionParameters(task *models.DevTask, view *models.TaskEnvironment, bindings []models.TaskBinding, contract *taskprovider.ExecutionContract) (map[string]any, error) {
	params := map[string]any{}
	for _, slot := range view.Slots {
		// A relation result needs the orchestration writer and a write_mode.
		if slot.Role == "result" {
			return nil, ErrReleasePlan
		}
	}
	for _, b := range bindings {
		switch b.Role {
		case "engine":
			task.ExecutionConfig["engine_id"] = b.Production.EngineID
		case "context":
			task.Content["target_locator"] = b.Production.Locator
		case "input", "target":
			if task.DevType == "query" {
				return nil, ErrReleasePlan
			}
			defaults, _ := mapValue(contract.InputDefaults[b.Node])
			value, ok := mapValue(defaults[b.Field])
			if !ok {
				return nil, ErrReleasePlan
			}
			value = maps.Clone(value)
			if b.Role == "input" {
				value["locator"] = b.Production.Locator
			} else {
				value["parent_locator"] = b.Production.Locator
				value["name"] = b.Production.Name
			}
			node, _ := mapValue(params[b.Node])
			if node == nil {
				node = map[string]any{}
				params[b.Node] = node
			}
			node[b.Field] = value
		default:
			return nil, ErrReleasePlan
		}
	}
	return params, nil
}

func (e *DevExecutor) productionEffects(ctx context.Context, task *models.DevTask, view *models.TaskEnvironment) ([]string, *models.TableWriteReview, error) {
	if task.DevType == "query" {
		query, _ := task.Content["query"].(string)
		analysis, err := AnalyzeQuery(task.GetQueryType(), query)
		if err != nil || analysis.RequiresConfirmation || analysis.Effect != string(SQLExecutionEffectRead) {
			return nil, nil, ErrReleasePlan
		}
		return []string{"read"}, nil, nil
	}
	plan, err := e.buildWorkflowExecutionAuthorizationPlan(ctx, task, task.TenantID)
	if err != nil || plan == nil {
		return nil, nil, ErrReleasePlan
	}
	effects := workflowEffectUnion(plan.engineEffects)
	if len(plan.fileSources) > 0 {
		effects = []string{"read"}
		for _, slot := range view.Slots {
			if slot.Role == "target" {
				effects = append(effects, "write")
				break
			}
		}
	}
	if len(effects) == 0 || !slices.Contains(effects, "read") {
		return nil, nil, ErrReleasePlan
	}
	return effects, reviewTableWrite(task, view, effects, plan.writes), nil
}

func releasePermissions(facts authorization.AuthContext, effects []string) bool {
	permissions := map[string]string{"read": auth.PermissionDevelopDataReadExecute, "write": auth.PermissionDevelopDataWriteExecute, "ddl": auth.PermissionDevelopDataDdlExecute, "external_effect": auth.PermissionDevelopDataExternalEffectExecute}
	for _, effect := range effects {
		if permissions[effect] == "" || !authorization.HasContextPermissions(facts, permissions[effect]) {
			return false
		}
	}
	return true
}

// Resolve only the registered item or parent. Do not enumerate a create-only
// directory, probe a proposed file, return metadata or infer a content grant.
func (e *DevExecutor) releaseResourceIdentities(ctx context.Context, tenant uint, slots []models.EnvironmentSlot) ([]uint, error) {
	ids := make([]uint, 0, len(slots))
	for _, slot := range slots {
		if slot.Role == "engine" {
			continue
		}
		loc, err := resourcetree.ParseURI(slot.Production.Locator)
		if err != nil || e.metaClient == nil {
			return nil, ErrReleasePlan
		}
		path := loc.FullName()
		switch loc.Type {
		case resourcetree.TypeTable, resourcetree.TypeCollection, resourcetree.TypeFile, resourcetree.TypeObject, resourcetree.TypeIndex, resourcetree.TypeTopic:
			item, err := e.metaClient.GetItemSnapshot(ctx, tenant, loc.EngineID, 0, path)
			if err != nil || item.ItemType != string(loc.Type) {
				return nil, ErrReleasePlan
			}
			ids = append(ids, item.ID)
		default:
			node, err := e.metaClient.WithTenantID(tenant).GetNodeByCatalogPath(ctx, loc.EngineID, path)
			if err != nil || node.ID == 0 || node.TenantID != tenant || node.EngineID != loc.EngineID || node.FullName != path {
				return nil, ErrReleasePlan
			}
			ids = append(ids, node.ID)
		}
	}
	return ids, nil
}

func (e *DevExecutor) ReleaseHealth(ctx context.Context, tenant, id uint, number int64) (*execution.ReleaseHealth, error) {
	task, err := e.devTaskRepo.ReleaseIdentity(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	repo, readCtx := e.professionalExecutionRepository(ctx, tenant)
	return repo.ReleaseHistoryHealth(readCtx, tenant, number, func(n int64) (*execution.ReleaseRef, error) {
		row, err := e.devTaskRepo.Release(ctx, tenant, id, n)
		if err != nil {
			return nil, err
		}
		if row.Action == "offline" {
			return nil, nil
		}
		return &execution.ReleaseRef{TaskID: id, Module: execution.ModuleDevelop, TaskType: task.DevType, Number: n, Revision: row.RevisionNumber, Digest: row.PlanHash}, nil
	})
}
