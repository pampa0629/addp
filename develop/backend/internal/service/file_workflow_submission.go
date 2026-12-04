package service

import (
	"context"
	"encoding/json"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/addp/common/client"
	"github.com/addp/common/dataitem"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/format"
	"github.com/addp/common/resourcetree"
)

func (e *DevExecutor) privateFileSource(ctx context.Context, tenant uint, node, locator string) (*execution.DevelopFileSourceIntent, error) {
	if locator == "" {
		return nil, nil
	}
	loc, err := resourcetree.ParseURI(locator)
	if err != nil {
		return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
	}
	if loc.Type != resourcetree.TypeFile && loc.Type != resourcetree.TypeObject {
		return nil, nil
	}
	model := plugin.FileCatalogModel()
	if loc.Type == resourcetree.TypeObject {
		model = plugin.ObjectCatalogModel()
	}
	target, err := resourcetree.EngineCatalogPathFromLocator(model, loc)
	if err != nil || e.metaClient == nil {
		return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
	}
	// The locator item ID is display data. Meta must answer for the exact leaf.
	item, err := e.metaClient.GetItemSnapshot(ctx, tenant, target.EngineID, 0, target.StringPath())
	if err != nil || item.ItemType != string(loc.Type) {
		return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
	}
	descriptor := dataitem.DescriptorFromAttributes(item.Attributes)
	switch descriptor.Format {
	case "", string(format.FormatUnknown):
		return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
	case string(format.FormatGeoJSON):
		if loc.Type != resourcetree.TypeObject {
			if strings.EqualFold(path.Ext(target.StringPath()), ".gpkg") {
				return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
			}
			return nil, nil
		}
		if descriptor.Layout != format.LayoutSingle || descriptor.DataType != datatype.Table {
			return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
		}
		return &execution.DevelopFileSourceIntent{NodeID: node, Target: target}, nil
	case string(format.FormatGeoPackage):
		if loc.Type != resourcetree.TypeFile || descriptor.Layout != format.LayoutSingle || descriptor.DataType != datatype.Container {
			return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
		}
		return &execution.DevelopFileSourceIntent{NodeID: node, Target: target}, nil
	default:
		// A generic Runtime request must not select the GeoPackage driver on
		// a pathname whose trusted classification says otherwise.
		if strings.EqualFold(path.Ext(target.StringPath()), ".gpkg") {
			return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
		}
		return nil, nil
	}
}

func (e *DevExecutor) privateTIFFSource(ctx context.Context, tenant uint, node, locator string) (*execution.DevelopFileSourceIntent, error) {
	target, err := fileWorkflowLocatorPath(locator)
	if err != nil || e.metaClient == nil {
		return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
	}
	if _, err = plugin.RequireFileLeafPath(target); err != nil {
		return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
	}
	item, err := e.metaClient.GetItemSnapshot(ctx, tenant, target.EngineID, 0, target.StringPath())
	if err != nil || item.ItemType != "file" {
		return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
	}
	descriptor := dataitem.DescriptorFromAttributes(item.Attributes)
	if descriptor.Layout != format.LayoutSingle || descriptor.DataType != datatype.Media || descriptor.Format != string(format.FormatTIFF) {
		return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
	}
	return &execution.DevelopFileSourceIntent{NodeID: node, Target: target}, nil
}

// Select the private route for TIFF files and one GeoPackage save on NFS.
// The filenames select the route; Meta and System still establish the actual
// TIFF identity, composition and authorization before any input is read.
func (e *DevExecutor) isPrivateTIFFSave(ctx context.Context, tenant uint, loads []map[string]interface{}, save map[string]interface{}) (bool, error) {
	saveParams, _ := save["params"].(map[string]interface{})
	parent, err := resourcetree.ParseURI(stringParam(saveParams, "target_parent_locator"))
	if err != nil || (parent.Type != resourcetree.TypeRoot && parent.Type != resourcetree.TypeDirectory && parent.Type != resourcetree.TypeDir) {
		return false, nil
	}
	ids := []uint{parent.EngineID}
	for _, load := range loads {
		params, _ := load["params"].(map[string]interface{})
		source, err := resourcetree.ParseURI(stringParam(params, "locator"))
		if err != nil || source.Type != resourcetree.TypeFile || len(source.Path) == 0 ||
			format.DetectFormat(source.Path[len(source.Path)-1], nil) != format.FormatTIFF {
			return false, nil
		}
		if !slices.Contains(ids, source.EngineID) {
			ids = append(ids, source.EngineID)
		}
	}
	for _, engineID := range ids {
		descriptor, err := e.operatorDiscovery.getRuntimeDescriptor(ctx, tenant, engineID)
		if err != nil {
			return false, err
		}
		if descriptor == nil || descriptor.ID != engineID {
			return false, &ExecutionParametersError{Cause: errFileWorkflowInputs}
		}
		if descriptor.EngineType != "nfs" {
			return false, nil
		}
	}
	return true, nil
}

func (e *DevExecutor) submitPrivateFileWorkflow(ctx context.Context, item *execution.TaskExecution, sources []execution.DevelopFileSourceIntent, credential string) error {
	tenant := item.TenantID
	if item.ParentExecutionID == nil {
		facts, ok := executionUserFacts(ctx)
		userTenant, principal, membership, version := executionActorIDs(facts)
		if !ok || (facts.Token.Type != "first_party_access_token" && facts.Token.Type != "oauth_access_token") || userTenant != tenant || principal <= 0 || membership <= 0 || version <= 0 || item.TriggeredBy == nil || int64(*item.TriggeredBy) != principal || item.Source != execution.ModuleDevelop || item.TriggerType != execution.TriggerTypeManual || e.fileExecutions == nil {
			return &ExecutionParametersError{Cause: errFileWorkflowInputs}
		}
		item.ActorPrincipalID, item.ActorTenantMembershipID, item.IssuedAuthorizationVersion = &principal, &membership, &version
	} else {
		if item.Source != execution.ModuleOrchestrator || (item.TriggerType != execution.TriggerTypeManual && item.TriggerType != execution.TriggerTypeScheduled) || e.fileExecutions == nil || e.sqlEngine == nil || e.sqlEngine.systemService == nil {
			return &ExecutionParametersError{Cause: errFileWorkflowInputs}
		}
		var err error
		credential, err = e.sqlEngine.systemService.TenantServiceAccessToken(ctx, uint(tenant))
		if err != nil {
			return err
		}
	}
	delete(item.ExecutionConfig, execution.ObservabilityKey)

	content, _ := mapValue(item.ExecutionConfig["content"])
	definition, _ := mapValue(content["workflow_definition"])
	tasks, _ := workflowTasksFromInterface(definition["tasks"])
	var targets []execution.DevelopFileTargetIntent
	for _, task := range tasks {
		operator := stringParam(task, "operator")
		if operator != "save" && operator != "raster_save" {
			continue
		}
		params, _ := task["params"].(map[string]interface{})
		target, err := fileWorkflowSaveTarget(operator, stringParam(task, "id"), params)
		if err != nil {
			return &ExecutionParametersError{Cause: err}
		}
		targets = append(targets, *target)
	}
	if len(targets) != 0 {
		for _, source := range sources {
			if _, err := plugin.RequireObjectLeafPath(source.Target); err == nil {
				return &ExecutionParametersError{Cause: errFileWorkflowInputs}
			}
		}
	}
	if item.ParentExecutionID != nil && len(targets) != 0 {
		return &ExecutionParametersError{Cause: errFileWorkflowInputs}
	}
	// The same projection proves full source/target coverage before persistence;
	// unbound I/O and caller-supplied connections never enter a pending row.
	raw, err := json.Marshal(item.ExecutionConfig)
	if err != nil {
		return &ExecutionParametersError{Cause: errFileWorkflowInputs}
	}
	if _, err := fileWorkflowRuntimeDefinition(&client.DevelopFileExecutionFacts{
		ConfigJSON: raw, Intent: execution.DevelopFileIntent{Sources: sources, Targets: targets},
	}); err != nil {
		return &ExecutionParametersError{Cause: errFileWorkflowInputs}
	}
	pending, err := e.fileExecutions.CreatePending(ctx, item, sources, targets)
	if err != nil {
		return err
	}
	issued, err := e.sqlEngine.executionAuthorizations.IssueDevelopFile(ctx, credential, item.ExecutionID, pending.Intent)
	if err != nil {
		status, _ := client.SystemAPIStatusCode(err)
		switch status {
		case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
			if rejectErr := e.fileExecutions.RejectUnissued(ctx, uint(tenant), item.ExecutionID); rejectErr != nil {
				return rejectErr
			}
		}
		return err
	}
	return e.fileExecutions.BindAuthorization(ctx, uint(tenant), item.ExecutionID, *issued)
}
