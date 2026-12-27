package service

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strings"

	selection "github.com/addp/common/engine/selection"
	common "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/common/taskprovider"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/repository"
	"gorm.io/gorm"
)

var ErrEnvironmentBinding = errors.New("invalid task environment binding")
var ErrEnvironmentContract = errors.New("task environment contract unavailable")

// TaskEnvironment reads the saved configuration, or validates a full replacement.
// All discovery calls finish before the conditional write. No production execution is created.
func (s *DevTaskService) TaskEnvironment(ctx context.Context, tenant, id, user uint, req *models.TaskEnvironmentRequest, save bool) (*models.TaskEnvironment, error) {
	if save && (req == nil || user == 0) || req != nil && (req.Version <= 0 || req.Bindings == nil) {
		return nil, ErrEnvironmentBinding
	}
	task, err := s.devTaskRepo.FindByID(id, tenant)
	if err != nil {
		return nil, err
	}
	if task.DevType != "query" && task.DevType != "workflow" {
		return nil, gorm.ErrRecordNotFound
	}
	if req != nil && req.Version != task.Version {
		return nil, repository.ErrDevTaskConcurrentUpdate
	}
	view, overrides, _, err := s.environmentForDefinition(ctx, task, req)
	if err != nil {
		return nil, err
	}
	if save {
		task.ProductionBindings = overrides
		task.UpdatedBy = &user
		if err := s.devTaskRepo.UpdateEnvironment(ctx, task); err != nil {
			return nil, err
		}
		view.Version = task.Version
	}
	return view, nil
}

func resolveTaskEnvironment(task *models.DevTask, contract *taskprovider.ExecutionContract, engines []common.EngineRuntimeDescriptor, req *models.TaskEnvironmentRequest) (*models.TaskEnvironment, []models.TaskBinding, error) {
	view := &models.TaskEnvironment{Version: task.Version, Slots: []models.EnvironmentSlot{}, Engines: []models.WorkflowStorageEngineCandidate{}}
	byID := make(map[uint]*common.EngineRuntimeDescriptor, len(engines))
	for i := range engines {
		byID[engines[i].ID] = &engines[i]
		view.Engines = append(view.Engines, workflowStorageEngineCandidate(engines[i]))
	}
	if task.DevType == "query" {
		queryEnvironmentSlots(view, task, contract, byID)
	} else {
		workflowEnvironmentSlots(view, task, contract)
	}
	bindings := task.ProductionBindings
	if req != nil {
		bindings = req.Bindings
	}
	// Identity includes the original development location. A changed node, operator
	// or source must never inherit an earlier mapping just because its name matches.
	pending := make(map[models.TaskBinding]models.EnvironmentResource, len(bindings))
	for _, binding := range bindings {
		value := binding.Production
		binding.Production = models.EnvironmentResource{}
		if _, ok := pending[binding]; ok || value == (models.EnvironmentResource{}) {
			return nil, nil, ErrEnvironmentBinding
		}
		pending[binding] = value
	}
	var overrides []models.TaskBinding
	var queryEngine uint
	for i := range view.Slots {
		slot := &view.Slots[i]
		value, changed := pending[slot.TaskBinding]
		delete(pending, slot.TaskBinding)
		slot.Production = slot.Development
		if changed {
			slot.Production = value
		}
		if slot.Role == "engine" {
			queryEngine = slot.Production.EngineID
		}
		if slot.Production == (models.EnvironmentResource{}) {
			view.Incomplete = true // e.g. an orchestration output with no saved default
			continue
		}
		if !validEnvironmentSlot(*slot, byID, view.QueryEngineIDs, queryEngine) {
			if req != nil {
				return nil, nil, ErrEnvironmentBinding
			}
			view.Incomplete = true
		}
		same := sameResource(slot.Development, slot.Production)
		slot.SharedWrite = same && slot.Role == "target"
		if same {
			slot.Production = slot.Development
		} else {
			// Relation inputs and result targets are supplied by the Orchestrator
			// parent at run time. They are deliberately excluded from a Develop
			// release plan, so accepting a saved production override here would
			// create a configuration that can never pass release-check.
			if req != nil && task.DevType == "query" && (slot.Role == "input" || slot.Role == "result") {
				return nil, nil, ErrEnvironmentBinding
			}
			overrides = append(overrides, slot.TaskBinding)
		}
	}
	if len(pending) > 0 {
		if req != nil {
			return nil, nil, ErrEnvironmentBinding
		}
		for _, binding := range bindings {
			key := binding
			key.Production = models.EnvironmentResource{}
			if _, ok := pending[key]; ok {
				view.Stale = append(view.Stale, binding)
			}
		}
		view.Incomplete = true
	}
	return view, overrides, nil
}

func queryEnvironmentSlots(view *models.TaskEnvironment, task *models.DevTask, contract *taskprovider.ExecutionContract, engines map[uint]*common.EngineRuntimeDescriptor) {
	engineID := task.GetEngineID()
	if engineID == nil || engines[*engineID] == nil {
		// Compute-only / federated query targets have no interchangeable local storage.
		if engineID != nil {
			view.RuntimeID = *engineID
		}
		view.Incomplete = true
		return
	}
	origin := engines[*engineID]
	language := strings.ToLower(strings.TrimSpace(stringParam(task.Content, "query_type")))
	for _, candidate := range engines {
		if candidate.EngineType != origin.EngineType || !selection.IsSelectionOptionForComputeEntrypoint(candidate.AsEngine(), "query") {
			continue
		}
		caps, err := selection.ParseCapabilities(candidate.Capabilities)
		if err == nil && slices.Contains(caps.Compute.Query.Languages, language) {
			view.QueryEngineIDs = append(view.QueryEngineIDs, candidate.ID)
		}
	}
	slices.Sort(view.QueryEngineIDs)
	view.Slots = append(view.Slots, models.EnvironmentSlot{TaskBinding: models.TaskBinding{Role: "engine", Field: "engine_id", Development: models.EnvironmentResource{EngineID: *engineID}}})
	if locator := stringParam(task.Content, "target_locator"); locator != "" {
		addResourceSlot(view, models.TaskBinding{Role: "context", Field: "target_locator", Development: models.EnvironmentResource{Locator: locator}})
	}
	for _, field := range slices.Sorted(maps.Keys(contract.InputUISchema)) {
		ui, _ := contract.InputUISchema[field].(map[string]any)
		if ui["control"] != "resource_tree_picker" {
			continue
		}
		role := "input"
		if ui["value_shape"] == "locator" {
			role = "result"
		}
		value, _ := contract.InputDefaults[field].(map[string]any)
		addResourceSlot(view, models.TaskBinding{Role: role, Field: field, Development: models.EnvironmentResource{Locator: stringParam(value, "locator")}})
	}
}

func workflowEnvironmentSlots(view *models.TaskEnvironment, task *models.DevTask, contract *taskprovider.ExecutionContract) {
	if id := task.GetEngineID(); id != nil {
		view.RuntimeID = *id
	}
	def, _ := task.Content["workflow_definition"].(map[string]any)
	tasks, _ := workflowTasksFromInterface(def["tasks"])
	for _, node := range tasks {
		id := stringParam(node, "id")
		group, _ := contract.InputUISchema[id].(map[string]any)
		ui, _ := group["fields"].(map[string]any)
		defaults, _ := contract.InputDefaults[id].(map[string]any)
		for _, field := range slices.Sorted(maps.Keys(ui)) {
			info, _ := ui[field].(map[string]any)
			if info["control"] != "resource_tree_picker" {
				continue
			}
			binding, _ := info["resource_binding"].(map[string]any)
			value, _ := defaults[field].(map[string]any)
			slot := models.TaskBinding{Node: id, Operator: stringParam(node, "operator"), Field: field}
			switch binding["mode"] {
			case "existing":
				slot.Role = "input"
				slot.Development.Locator = stringParam(value, "locator")
			case "target":
				slot.Role = "target"
				slot.Development = models.EnvironmentResource{Locator: stringParam(value, "parent_locator"), Name: stringParam(value, "name")}
			default:
				view.Incomplete = true
				continue
			}
			addResourceSlot(view, slot)
		}
	}
	// Opaque or collection references outside the execution contract cannot be remapped by guessing.
	count := 0
	walkWorkflowStorageLocators(task.Content, func(*resourcetree.ResourceLocator) { count++ })
	if count != len(view.Slots) {
		view.Incomplete = true
	}
}

func addResourceSlot(view *models.TaskEnvironment, binding models.TaskBinding) {
	kind := "table"
	if raw := binding.Development.Locator; raw != "" {
		loc, err := resourcetree.ParseURI(raw)
		if err != nil {
			view.Incomplete = true
			return
		}
		kind = string(loc.Type)
	}
	view.Slots = append(view.Slots, models.EnvironmentSlot{TaskBinding: binding, ResourceType: kind})
}

func sameResource(a, b models.EnvironmentResource) bool {
	if a == b {
		return true
	}
	if a.Name != b.Name || a.EngineID != b.EngineID {
		return false
	}
	left, err := resourcetree.ParseURI(a.Locator)
	if err != nil {
		return false
	}
	right, err := resourcetree.ParseURI(b.Locator)
	return err == nil && left.EngineID == right.EngineID && left.Type == right.Type && slices.Equal(left.Path, right.Path)
}

func validEnvironmentSlot(slot models.EnvironmentSlot, engines map[uint]*common.EngineRuntimeDescriptor, queryIDs []uint, queryEngine uint) bool {
	value := slot.Production
	if slot.Role == "engine" {
		return value.Locator == "" && value.Name == "" && slices.Contains(queryIDs, value.EngineID) && selection.IsAvailable(engines[value.EngineID].AsEngine())
	}
	if value.EngineID != 0 || (slot.Role == "target") != (value.Name != "") {
		return false
	}
	if value.Name != "" && !validEnvironmentSegment(value.Name) {
		return false
	}
	loc, err := resourcetree.ParseURI(value.Locator)
	if err != nil || string(loc.Type) != slot.ResourceType || queryEngine != 0 && loc.EngineID != queryEngine {
		return false
	}
	u, err := url.Parse(value.Locator)
	if err != nil || u.User != nil || u.Host != "engine" || u.Fragment != "" {
		return false
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	for k, v := range query {
		if len(v) != 1 || (k != "type" && k != "node_id" && k != "item_id") {
			return false
		}
	}
	for _, p := range loc.Path {
		if !validEnvironmentSegment(p) {
			return false
		}
	}
	engine := engines[loc.EngineID]
	if engine == nil || !selection.IsAvailableStorageEngine(engine.AsEngine()) {
		return false
	}
	caps, err := selection.ParseCapabilities(engine.Capabilities)
	if err != nil || caps.Storage.CatalogModel == nil {
		return false
	}
	_, err = resourcetree.EngineCatalogPathFromLocator(*caps.Storage.CatalogModel, loc)
	return err == nil
}

func validEnvironmentSegment(name string) bool {
	return name != "" && name != "." && name != ".." && name == strings.TrimSpace(name) && !strings.ContainsAny(name, "/\\\x00")
}

func (s *DevTaskService) environmentForDefinition(ctx context.Context, task *models.DevTask, req *models.TaskEnvironmentRequest) (*models.TaskEnvironment, []models.TaskBinding, *taskprovider.ExecutionContract, error) {
	tenant := task.TenantID
	engines, err := s.listStorageEngineDescriptors(ctx, tenant)
	if err != nil {
		return nil, nil, nil, err
	}
	var contract *taskprovider.ExecutionContract
	if task.DevType == "workflow" {
		workflow, _ := task.Content["workflow_definition"].(map[string]any)
		if s.operatorDiscovery == nil || task.GetEngineID() == nil || workflow == nil {
			return nil, nil, nil, ErrEnvironmentContract
		}
		contract, err = s.operatorDiscovery.WorkflowExecutionContractForTenant(ctx, *task.GetEngineID(), workflow, tenant, false)
	} else {
		contract, err = BuildQueryExecutionContract(task.Content)
	}
	if err != nil {
		return nil, nil, nil, ErrEnvironmentContract
	}
	view, overrides, err := resolveTaskEnvironment(task, contract, engines, req)
	if err != nil {
		return nil, nil, nil, err
	}
	return view, overrides, contract, nil
}
