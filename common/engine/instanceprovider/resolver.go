package instanceprovider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	supermapworkflow "github.com/addp/common/engine/plugins/supermap_workflow"
	engineselection "github.com/addp/common/engine/selection"
	"github.com/addp/common/models"
)

// RuntimeDescriptorClient is the tenant-scoped System runtime descriptor API
// needed to resolve an extension provider bound to an engine instance.
type RuntimeDescriptorClient interface {
	GetEngineRuntimeDescriptor(context.Context, uint) (*models.EngineRuntimeDescriptor, error)
}

// Resolve returns the composite provider for one concrete Engine Instance. A
// PostgreSQL instance with SuperMap SDX+ for PostgreSQL keeps PostgreSQL as its
// catalog owner and routes only sdx business tables through the bound runtime.
// All other table paths continue to use the registered PostgreSQL provider.
func Resolve(ctx context.Context, runtimeClient RuntimeDescriptorClient, engine *models.Engine, requiredOperators ...string) (plugin.EnginePlugin, error) {
	if engine == nil {
		return nil, errors.New("engine resource is required")
	}
	registered, err := plugin.Get(engine.EngineType)
	if err != nil {
		return nil, fmt.Errorf("unsupported engine type: %s", engine.EngineType)
	}
	workspace, ok, err := superMapSDXPostgreSQLWorkspace(engine)
	if err != nil {
		return nil, fmt.Errorf("parse engine %d SuperMap workspace: %w", engine.ID, err)
	}
	if !ok {
		return registered, nil
	}
	if workspace.BoundRuntimeEngineID == nil || *workspace.BoundRuntimeEngineID == 0 {
		return nil, fmt.Errorf("SuperMap SDX+ for PostgreSQL workspace on engine %d has no bound workflow runtime", engine.ID)
	}
	if runtimeClient == nil {
		return nil, errors.New("System service client is required to resolve the bound SuperMap workflow runtime")
	}
	boundID := *workspace.BoundRuntimeEngineID
	descriptor, err := runtimeClient.GetEngineRuntimeDescriptor(ctx, boundID)
	if err != nil {
		return nil, fmt.Errorf("get bound SuperMap workflow runtime %d: %w", boundID, err)
	}
	if descriptor == nil || descriptor.ID != boundID || !engineselection.IsAvailableForComputeEntrypoint(descriptor.AsEngine(), "workflow") {
		return nil, fmt.Errorf("bound SuperMap workflow runtime %d is not currently available", boundID)
	}
	runtimeEngine := descriptor.AsEngine()
	workflowRuntime, err := dbbridge.WorkflowRuntimeProviderForEngine(runtimeEngine)
	if err != nil {
		return nil, err
	}
	if len(requiredOperators) > 0 {
		if err := dbbridge.RequireDirectWorkflowOperators(ctx, runtimeEngine, requiredOperators...); err != nil {
			return nil, fmt.Errorf("bound runtime %d does not provide SuperMap table operators: %w", boundID, err)
		}
	}
	return supermapworkflow.NewSDXPostgreSQLTableProvider(workflowRuntime, plugin.ConnectionInfo(runtimeEngine.ConnectionInfo))
}

// ResolveCatalogPath keeps a live authorization lookup on the same instance
// provider as discovery, without requiring a workspace runtime for other paths.
func ResolveCatalogPath(ctx context.Context, runtimeClient RuntimeDescriptorClient, engine *models.Engine, path plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
	if len(path.Segments) != 3 || path.Segments[1].Term != plugin.EngineCatalogTermSchema || path.Segments[2].Term != plugin.EngineCatalogTermTable ||
		!IsSuperMapSDXPostgreSQLTable(engine, path.Segments[1].Name, path.Segments[2].Name) {
		return dbbridge.ResolveEngineCatalogPath(ctx, engine, path)
	}
	provider, err := Resolve(ctx, runtimeClient, engine)
	if err != nil {
		return nil, err
	}
	catalog, ok := provider.(plugin.EngineCatalogProvider)
	if !ok {
		return nil, fmt.Errorf("engine %d has no instance catalog provider", engine.ID)
	}
	return catalog.ResolvePath(plugin.WithPoolEngineVersion(ctx, engine.ID, engine.Version), plugin.ConnectionInfo(engine.ConnectionInfo), path)
}

// IsSuperMapSDXPostgreSQL reports whether an Engine Instance declares the
// SuperMap SDX+ for PostgreSQL workspace. It is used to keep PostgreSQL/PostGIS
// SQL paths from accidentally opening SuperMap private geometry blobs.
func IsSuperMapSDXPostgreSQL(engine *models.Engine) bool {
	_, ok, err := superMapSDXPostgreSQLWorkspace(engine)
	return err == nil && ok
}

// IsSuperMapSDXPostgreSQLTable reports whether one concrete table belongs to
// the SDX+ for PostgreSQL workspace. Engine capability alone is insufficient
// because the same PostgreSQL instance may also contain ordinary and PostGIS
// tables.
func IsSuperMapSDXPostgreSQLTable(engine *models.Engine, schema, table string) bool {
	if strings.TrimSpace(table) == "" {
		return false
	}
	if !IsSuperMapSDXPostgreSQL(engine) {
		return false
	}
	path := plugin.TabularItemPath(engine.ID, plugin.EngineCatalogTermSchema, schema, table)
	return supermapworkflow.IsSDXPostgreSQLTablePath(path)
}

// SpatialWorkspace resolves one workspace fact from a concrete Engine
// Instance. Only detected/enabled facts are selectable for a domain provider.
func SpatialWorkspace(engine *models.Engine, ecosystem, kind string) (plugin.SpatialWorkspaceFact, bool, error) {
	if engine == nil || engine.Capabilities == nil || *engine.Capabilities == "" {
		return plugin.SpatialWorkspaceFact{}, false, nil
	}
	capabilities, err := plugin.ParseEngineCapabilities(string(*engine.Capabilities))
	if err != nil {
		return plugin.SpatialWorkspaceFact{}, false, err
	}
	workspaces, err := plugin.SpatialWorkspacesFromExtensions(capabilities.Extensions)
	if err != nil {
		return plugin.SpatialWorkspaceFact{}, false, err
	}
	for _, workspace := range workspaces {
		if !strings.EqualFold(strings.TrimSpace(workspace.Ecosystem), strings.TrimSpace(ecosystem)) ||
			!strings.EqualFold(strings.TrimSpace(workspace.Kind), strings.TrimSpace(kind)) {
			continue
		}
		state := strings.ToLower(strings.TrimSpace(workspace.State))
		return workspace, state == plugin.SpatialWorkspaceStateDetected || state == plugin.SpatialWorkspaceStateEnabled, nil
	}
	return plugin.SpatialWorkspaceFact{}, false, nil
}

// ArcGISSDEWorkspace returns the detected ArcGIS SDE fact. It does not resolve
// the Oracle plugin as an SDE provider; a workspace-scoped adapter must be
// registered before a data-plane caller can proceed.
func ArcGISSDEWorkspace(engine *models.Engine) (plugin.SpatialWorkspaceFact, bool, error) {
	return SpatialWorkspace(engine, "arcgis", plugin.SpatialWorkspaceArcGISSDE)
}

func superMapSDXPostgreSQLWorkspace(engine *models.Engine) (plugin.SpatialWorkspaceFact, bool, error) {
	if engine == nil || !strings.EqualFold(strings.TrimSpace(engine.EngineType), "postgresql") {
		return plugin.SpatialWorkspaceFact{}, false, nil
	}
	return SpatialWorkspace(engine, "supermap", plugin.SpatialWorkspaceSuperMapSDXPostgreSQL)
}
