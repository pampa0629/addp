package service

import (
	"slices"

	"github.com/addp/common/resourcetree"
	"github.com/addp/develop/backend/internal/models"
)

type workflowWriteStep struct{ node, runtime, operator string }

// Inspect only resolved slots. A preview must not look up an unapproved child
// under a directory or use the development target in place of a production one.
func reviewTableWrite(task *models.DevTask, view *models.TaskEnvironment, effects []string, writes []workflowWriteStep) *models.TableWriteReview {
	var targets []models.EnvironmentSlot
	var tableTarget bool
	for _, slot := range view.Slots {
		if slot.Role == "target" {
			targets = append(targets, slot)
			tableTarget = tableTarget || slot.ResourceType == "schema" || slot.ResourceType == "database"
		}
	}
	if !tableTarget {
		return nil
	}
	review := &models.TableWriteReview{Blocker: "multiple"}
	if len(targets) != 1 || len(writes) != 1 {
		return review
	}
	slot, step := targets[0], writes[0]
	parent, err := resourcetree.ParseURI(slot.Production.Locator)
	if err != nil || !validEnvironmentSegment(slot.Production.Name) {
		return &models.TableWriteReview{Blocker: "provider"}
	}
	dst := workflowProducedTarget(parent.EngineID, resourcetree.TypeTable, appendPath(parent.Path, slot.Production.Name))
	review.Node, review.Target = slot.Node, dst.Locator
	if !slices.Equal(effects, []string{"read", "write"}) {
		review.Blocker = "effects"
		return review
	}
	pg := func(id uint) bool {
		for _, engine := range view.Engines {
			if engine.ID == id {
				return engine.EngineType == "postgresql"
			}
		}
		return false
	}
	review.Blocker = "provider"
	if step.node != slot.Node || step.runtime != "geopython_workflow" || step.operator != "save" || parent.Type != resourcetree.TypeSchema || len(parent.Path) != 1 || !pg(parent.EngineID) {
		return review
	}
	definition, _ := mapValue(task.Content["workflow_definition"])
	nodes, ok := workflowTasksFromInterface(definition["tasks"])
	if !ok {
		return review
	}
	var params map[string]any
	for _, node := range nodes {
		if stringParam(node, "id") == step.node {
			params, _ = mapValue(node["params"])
			continue
		}
		deps, ok := stringSliceFromInterface(node["depends_on"])
		if !ok {
			review.Blocker = "terminal"
			return review
		}
		for _, dep := range deps {
			if dep == step.node {
				review.Blocker = "terminal"
				return review
			}
		}
	}
	if stringParam(params, "target_parent_locator") != slot.Production.Locator || stringParam(params, "target_name") != slot.Production.Name {
		return review
	}
	mode, _ := params["mode"].(string)
	switch mode {
	case "append", "overwrite", "replace", "fail":
		review.Mode = mode
	}
	if _, alias := params["write_mode"]; alias || (mode != "append" && mode != "overwrite") {
		review.Blocker = "mode"
		return review
	}
	review.Blocker = "source"
	sources := 0
	for _, source := range view.Slots {
		if source.Role == "target" {
			continue
		}
		loc, err := resourcetree.ParseURI(source.Production.Locator)
		if err != nil || source.Role != "input" || loc.Type != resourcetree.TypeTable || len(loc.Path) != 2 || !pg(loc.EngineID) {
			return review
		}
		if loc.EngineID == dst.EngineID && slices.Equal(loc.Path, dst.Path) {
			review.Blocker = "overlap"
			return review
		}
		sources++
	}
	if sources > 0 {
		review.Blocker = "authorization"
	}
	return review
}
