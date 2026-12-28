package service

import (
	"context"
	"encoding/json"
	"net/http"
	"path"
	"strings"

	"github.com/addp/common/client"
	"github.com/addp/common/dataitem"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/format"
	"github.com/addp/common/resourcetree"
	"github.com/addp/develop/backend/internal/models"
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
	if descriptor.Format != string(format.FormatTIFF) {
		if descriptor.Format == "" || descriptor.Format == string(format.FormatUnknown) ||
			format.DetectFormat(target.StringPath(), nil) == format.FormatTIFF {
			return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
		}
		return nil, nil
	}
	if descriptor.Layout != format.LayoutSingle || descriptor.DataType != datatype.Media {
		return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
	}
	return &execution.DevelopFileSourceIntent{NodeID: node, Target: target}, nil
}

// A native NFS GeoPackage or COG save with an external NFS TIFF is a
// private workflow. Classify TIFF through Meta before considering the
// ordinary route, even when the source name has an unexpected suffix.
func (e *DevExecutor) privateTIFFSaveSources(ctx context.Context, tenant uint, loads, saves []map[string]interface{}, resourceOperators int) ([]execution.DevelopFileSourceIntent, error) {
	isNFS := map[uint]bool{}
	checkNFS := func(engineID uint) (bool, error) {
		if nfs, known := isNFS[engineID]; known {
			return nfs, nil
		}
		descriptor, err := e.operatorDiscovery.getRuntimeDescriptor(ctx, tenant, engineID)
		if err != nil {
			return false, err
		}
		if descriptor == nil || descriptor.ID != engineID {
			return false, &ExecutionParametersError{Cause: errFileWorkflowInputs}
		}
		isNFS[engineID] = descriptor.EngineType == "nfs"
		return isNFS[engineID], nil
	}
	nfsSave := false
	for _, task := range saves {
		params, _ := task["params"].(map[string]interface{})
		operator := stringParam(task, "operator")
		if operator == "save" && !strings.EqualFold(path.Ext(stringParam(params, "target_name")), ".gpkg") ||
			operator == "raster_save" && stringParam(params, "profile") != "cog" {
			continue
		}
		parent, err := resourcetree.ParseURI(stringParam(params, "target_parent_locator"))
		if err != nil {
			return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
		}
		nfs, err := checkNFS(parent.EngineID)
		if err != nil {
			return nil, err
		}
		nfsSave = nfsSave || nfs
	}
	if !nfsSave {
		return nil, nil
	}
	var sources []execution.DevelopFileSourceIntent
	for _, task := range loads {
		params, _ := task["params"].(map[string]interface{})
		locator := stringParam(params, "locator")
		loc, err := resourcetree.ParseURI(locator)
		if err != nil {
			return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
		}
		nfs, err := checkNFS(loc.EngineID)
		if err != nil {
			return nil, err
		}
		if !nfs {
			continue
		}
		source, err := e.privateTIFFSource(ctx, tenant, stringParam(task, "id"), locator)
		if err != nil {
			return nil, err
		}
		if source != nil {
			sources = append(sources, *source)
		}
	}
	if len(sources) == 0 {
		return nil, nil
	}
	if len(sources) > 2 || len(sources) != len(loads) || resourceOperators != len(loads)+len(saves) {
		return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
	}
	for _, task := range saves {
		params, _ := task["params"].(map[string]interface{})
		operator := stringParam(task, "operator")
		target, err := fileWorkflowSaveTarget(operator, stringParam(task, "id"), params)
		if err != nil || (len(saves) > 1 && operator != "raster_save") {
			return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
		}
		nfs, err := checkNFS(target.Target.EngineID)
		if err != nil {
			return nil, err
		}
		if !nfs {
			return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
		}
	}
	return sources, nil
}

func (e *DevExecutor) submitPrivateFileWorkflow(ctx context.Context, item *execution.TaskExecution, sources []execution.DevelopFileSourceIntent, credential string, release *models.TaskRelease) error {
	if err := freezeWorkflowWriteContract(item); err != nil {
		return err
	}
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
	pending, err := e.fileExecutions.CreateBoundPending(ctx, item, sources, targets, release)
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
