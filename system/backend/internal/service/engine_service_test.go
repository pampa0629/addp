package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	engineplugin "github.com/addp/common/engine/plugin"
	mysqlengine "github.com/addp/common/engine/plugins/mysql"
	pgengine "github.com/addp/common/engine/plugins/postgresql"
	supermapworkflow "github.com/addp/common/engine/plugins/supermap_workflow"
	"github.com/addp/common/engine/selection"
	"github.com/addp/common/events"
	"github.com/addp/common/execution"
	secretcipher "github.com/addp/common/secretcipher"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDelegatedQueryDescriptorDoesNotProjectClusterAsHTTPEndpoint(t *testing.T) {
	caps := engineplugin.NewFederatedQueryCapabilities("cluster_test", "addp.query-runtime/v1", []string{"mysql"}, nil)
	caps.Compute.Query.Federation.RuntimeEngineType = "builtin_compute"
	encoded, err := json.Marshal(caps)
	if err != nil {
		t.Fatal(err)
	}
	capabilities := models.JSONString(encoded)
	engine := &models.Engine{ID: 41, EngineType: "cluster_test", Capabilities: &capabilities,
		ConnectionInfo: models.ConnectionInfo{"host": "cluster-master", "port": 7077, "password": "private"}}
	descriptor, err := NewEngineService(nil, nil, nil).buildRuntimeDescriptor(engine)
	if err != nil || descriptor.RuntimeEndpoint != nil {
		t.Fatalf("descriptor=%+v error=%v", descriptor, err)
	}
	value, err := json.Marshal(descriptor)
	if err != nil || strings.Contains(string(value), "cluster-master") || strings.Contains(string(value), "private") {
		t.Fatalf("cluster connection leaked into masked descriptor: error=%v", err)
	}
}

func TestListReturnsCompleteFilteredResult(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}

	engineRepo := repository.NewEngineRepository(db)
	tenantID := uint(1)

	storageCapabilities := toJSONStringPtr(`{
		"schema_version":"engine.capabilities/v1",
		"engine_type":"postgresql",
		"engine_family":"tabular",
		"storage":{}
	}`)
	computeCapabilities := toJSONStringPtr(`{
		"schema_version":"engine.capabilities/v1",
		"engine_type":"custom_workflow",
		"engine_family":"workflow",
		"compute":{"workflow":{"supported":true}}
	}`)
	for i := 0; i < 9; i++ {
		if err := engineRepo.Create(&models.Engine{
			Name:           fmt.Sprintf("Storage %d", i),
			EngineType:     "postgresql",
			EngineOrigin:   "general",
			ConnectionInfo: models.ConnectionInfo{},
			LifecycleState: models.EngineLifecycleActive,
			TenantID:       &tenantID,
			Capabilities:   storageCapabilities,
		}); err != nil {
			t.Fatalf("create storage engine %d: %v", i, err)
		}
	}
	for i := 0; i < 4; i++ {
		if err := engineRepo.Create(&models.Engine{
			Name:           fmt.Sprintf("Workflow %d", i),
			EngineType:     "custom_workflow",
			EngineOrigin:   "extension",
			ConnectionInfo: models.ConnectionInfo{},
			LifecycleState: models.EngineLifecycleActive,
			IsBuiltin:      i == 0,
			TenantID:       &tenantID,
			Capabilities:   computeCapabilities,
		}); err != nil {
			t.Fatalf("create workflow engine %d: %v", i, err)
		}
	}

	engineService := NewEngineService(engineRepo, nil, nil)
	engines, err := engineService.List(EngineListFilter{
		CapabilityGroups: []string{"compute"},
		EngineOrigins:    []string{"extension"},
		IncludeBuiltin:   true,
	}, tenantID)
	if err != nil {
		t.Fatalf("list filtered engines: %v", err)
	}
	if len(engines) != 4 {
		t.Fatalf("filtered list size = %d, want 4", len(engines))
	}

	engines, err = engineService.List(EngineListFilter{
		CapabilityGroups: []string{"compute"},
		EngineOrigins:    []string{"extension"},
		IncludeBuiltin:   false,
	}, tenantID)
	if err != nil {
		t.Fatalf("list filtered non-builtin engines: %v", err)
	}
	if len(engines) != 3 {
		t.Fatalf("non-builtin filtered list size = %d, want 3", len(engines))
	}
}

func TestGetForExecutionRejectsOfflineEngine(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}

	repo := repository.NewEngineRepository(db)
	tenantID := uint(7)
	engine := &models.Engine{
		Name:             "offline database",
		EngineType:       "postgresql",
		EngineOrigin:     "general",
		ConnectionInfo:   models.ConnectionInfo{"host": "database.internal", "port": 5432},
		LifecycleState:   models.EngineLifecycleActive,
		ConnectionStatus: models.EngineConnectionOffline,
		TenantID:         &tenantID,
	}
	if err := repo.Create(engine); err != nil {
		t.Fatalf("create engine: %v", err)
	}

	engineService := NewEngineService(repo, nil, nil)
	if _, err := engineService.GetForExecution(engine.ID, tenantID); !errors.Is(err, ErrResourceForbidden) {
		t.Fatalf("GetForExecution() error = %v, want ErrResourceForbidden", err)
	}

	engine.ConnectionStatus = models.EngineConnectionOnline
	if err := repo.Update(engine); err != nil {
		t.Fatalf("mark engine online: %v", err)
	}
	if _, err := engineService.GetForExecution(engine.ID, tenantID); err != nil {
		t.Fatalf("GetForExecution() with online engine error = %v", err)
	}
}

func TestConnectionObservationDoesNotAdvanceResourceVersion(t *testing.T) {
	repo := newEngineServiceTestRepository(t)
	tenantID := uint(7)
	engine := createDeletionTestEngine(t, repo, tenantID)
	originalVersion := engine.Version
	originalUpdatedAt := engine.UpdatedAt

	service := NewEngineService(repo, nil, nil)
	if err := service.RecordConnectionStatus(engine.ID, models.EngineConnectionOffline, "connection refused"); err != nil {
		t.Fatalf("RecordConnectionStatus() error = %v", err)
	}

	stored, err := repo.GetByID(engine.ID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if stored.Version != originalVersion {
		t.Fatalf("connection observation advanced version from %d to %d", originalVersion, stored.Version)
	}
	if !stored.UpdatedAt.Equal(originalUpdatedAt) {
		t.Fatalf("connection observation changed updated_at from %s to %s", originalUpdatedAt, stored.UpdatedAt)
	}
	if stored.ConnectionStatus != models.EngineConnectionOffline || stored.LastCheckAt == nil || stored.CheckMessage != "connection refused" {
		t.Fatalf("connection observation was not persisted: %#v", stored)
	}
}

func TestRuntimeDescriptorsExposeComputeRuntimeEndpointsAndNoDataConnection(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewEngineRepository(db)
	tenantID := uint(7)
	workflowCapabilities, err := engineplugin.MarshalEngineCapabilities(
		engineplugin.NewWorkflowCapabilities("acme_workflow", engineplugin.WorkflowRuntimeAPIAddpV1),
	)
	if err != nil {
		t.Fatal(err)
	}
	workflowCapabilitiesJSON := models.JSONString(workflowCapabilities)
	inferenceCapabilities, err := engineplugin.MarshalEngineCapabilities(
		engineplugin.NewInferenceCapabilities("inference_runtime", []string{"chat", "embedding", "rerank"}, []string{"text", "image"}, false),
	)
	if err != nil {
		t.Fatal(err)
	}
	inferenceCapabilitiesJSON := models.JSONString(inferenceCapabilities)
	workflow := &models.Engine{
		TenantID: &tenantID, Name: "workflow", EngineType: "acme_workflow",
		EngineOrigin: "extension", LifecycleState: models.EngineLifecycleActive,
		Capabilities: &workflowCapabilitiesJSON,
		ConnectionInfo: models.ConnectionInfo{
			"protocol": "http", "host": "workflow.internal", "port": 8099,
		},
	}
	inference := &models.Engine{
		Name: "inference", EngineType: "inference_runtime", EngineOrigin: "extension",
		LifecycleState: models.EngineLifecycleActive, IsBuiltin: true,
		Capabilities: &inferenceCapabilitiesJSON,
		ConnectionInfo: models.ConnectionInfo{
			"protocol": "http", "host": "inference.internal", "port": 8191,
		},
	}
	data := &models.Engine{
		TenantID: &tenantID, Name: "database", EngineType: "postgresql",
		EngineOrigin: "general", LifecycleState: models.EngineLifecycleActive,
		Capabilities: toJSONStringPtr(`{"schema_version":"engine.capabilities/v1","engine_type":"postgresql","engine_family":"tabular","storage":{}}`),
		ConnectionInfo: models.ConnectionInfo{
			"host": "database.internal", "port": 5432, "database": "business", "password": "must-not-be-read",
		},
	}
	if err := repo.Create(workflow); err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(inference); err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(data); err != nil {
		t.Fatal(err)
	}

	descriptors, total, err := NewEngineService(repo, nil, nil).ListRuntimeDescriptors(
		1, 10, EngineListFilter{IncludeBuiltin: true}, tenantID,
	)
	if err != nil {
		t.Fatalf("ListRuntimeDescriptors() error = %v", err)
	}
	if total != 3 || len(descriptors) != 3 {
		t.Fatalf("descriptors total/len = %d/%d", total, len(descriptors))
	}
	if descriptors[0].RuntimeEndpoint == nil || descriptors[0].RuntimeEndpoint.Host != "workflow.internal" {
		t.Fatalf("workflow descriptor = %#v", descriptors[0])
	}
	if descriptors[1].RuntimeEndpoint == nil || descriptors[1].RuntimeEndpoint.Host != "inference.internal" {
		t.Fatalf("inference descriptor = %#v", descriptors[1])
	}
	if descriptors[2].RuntimeEndpoint != nil {
		t.Fatalf("data descriptor exposed runtime endpoint: %#v", descriptors[2])
	}
	encoded, err := json.Marshal(descriptors)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"connection_info", "database.internal", "business", "must-not-be-read"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("descriptor serialization leaked %q: %s", forbidden, encoded)
		}
	}
}

func TestEnsureCapabilitiesForEngineUsesStructuredPluginSchema(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, nil, nil)

	capabilitiesJSON, err := service.ensureCapabilitiesForEngine("postgresql", nil)
	if err != nil {
		t.Fatalf("ensure capabilities: %v", err)
	}

	capabilities, err := engineplugin.ParseEngineCapabilities(capabilitiesJSON)
	if err != nil {
		t.Fatalf("parse capabilities: %v", err)
	}
	if capabilities.SchemaVersion != engineplugin.CapabilitiesSchemaVersion {
		t.Fatalf("schema version = %q, want %q", capabilities.SchemaVersion, engineplugin.CapabilitiesSchemaVersion)
	}
	if capabilities.EngineFamily != "tabular" || capabilities.Storage == nil {
		t.Fatalf("engine family/storage = %q/%#v, want tabular storage", capabilities.EngineFamily, capabilities.Storage)
	}
}

func TestEnsureCapabilitiesForPluginEngineIgnoresSubmittedCapabilities(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, nil, nil)
	submitted := toJSONStringPtr(`{
		"schema_version":"engine.capabilities/v1",
		"engine_type":"postgresql",
		"engine_family":"custom",
		"extensions":{"runtime":true}
	}`)

	capabilitiesJSON, err := service.ensureCapabilitiesForEngine("postgresql", submitted)
	if err != nil {
		t.Fatalf("ensure capabilities: %v", err)
	}
	capabilities, err := engineplugin.ParseEngineCapabilities(capabilitiesJSON)
	if err != nil {
		t.Fatalf("parse capabilities: %v", err)
	}
	if capabilities.EngineFamily != "tabular" {
		t.Fatalf("plugin capabilities should win, engine_family = %q", capabilities.EngineFamily)
	}
	if capabilities.Extensions != nil {
		t.Fatalf("plugin capabilities should ignore submitted extensions: %#v", capabilities.Extensions)
	}
}

func TestEnsureCapabilitiesForCustomEngineRequiresSubmittedCapabilities(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, nil, nil)

	if _, err := service.ensureCapabilitiesForEngine("custom_runtime", nil); !errors.Is(err, ErrUnsupportedEngineType) {
		t.Fatalf("ensure capabilities error = %v, want ErrUnsupportedEngineType", err)
	}
}

func TestValidateCapabilitiesRejectsLegacySchema(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, nil, nil)
	legacy := toJSONStringPtr(`{"storage":[{"type":"relational_db","engine":"postgresql"}]}`)

	if err := service.validateCapabilities(legacy); err == nil {
		t.Fatal("expected legacy capabilities without schema_version to be rejected")
	}
}

func TestValidateCapabilitiesRejectsUnsupportedSchemaVersion(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, nil, nil)
	unsupported := toJSONStringPtr(`{
		"schema_version":"engine.capabilities/v0",
		"engine_type":"postgresql",
		"engine_family":"tabular"
	}`)

	if err := service.validateCapabilities(unsupported); err == nil {
		t.Fatal("expected unsupported capabilities schema_version to be rejected")
	}
}

func TestShouldRefreshCapabilitiesKeepsValidStructuredSchema(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, nil, nil)
	valid := toJSONStringPtr(`{
		"schema_version":"engine.capabilities/v1",
		"engine_type":"postgresql",
		"engine_family":"tabular",
		"storage":{"catalog":{"supported":true,"real_time":true}},
		"extensions":{"vendor":{"distribution":"community"}}
	}`)

	if service.shouldRefreshCapabilities(valid) {
		t.Fatal("expected valid structured capabilities with extensions to be kept")
	}
}

func TestShouldRefreshCapabilitiesRefreshesEmptyOrLegacySchema(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, nil, nil)
	legacy := toJSONStringPtr(`{"compute":[{"dev_modes":["workflow"]}]}`)

	if !service.shouldRefreshCapabilities(nil) {
		t.Fatal("expected nil capabilities to be refreshed")
	}
	if !service.shouldRefreshCapabilities(legacy) {
		t.Fatal("expected legacy capabilities to be refreshed")
	}
}

func TestPrepareEngineCapabilitiesKeepsSubmittedSchemaForBuiltinExternalRuntime(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, nil, nil)
	submitted := toJSONStringPtr(`{
		"schema_version":"engine.capabilities/v1",
		"engine_type":"geopython_workflow",
		"engine_family":"workflow",
		"compute":{"workflow":{"supported":true,"runtime_api":"addp.workflow/v1","dynamic_operators":true}},
		"extensions":{"vendor":{"distribution":"runtime"}}
	}`)
	engine := &models.Engine{
		EngineType:   "geopython_workflow",
		IsBuiltin:    true,
		Capabilities: submitted,
	}

	if err := service.prepareEngineCapabilities(engine); err != nil {
		t.Fatalf("prepareEngineCapabilities: %v", err)
	}
	capabilities, err := engineplugin.ParseEngineCapabilities(string(*engine.Capabilities))
	if err != nil {
		t.Fatalf("parse capabilities: %v", err)
	}
	if capabilities.EngineType != "geopython_workflow" || capabilities.EngineFamily != "workflow" {
		t.Fatalf("unexpected capabilities identity: %#v", capabilities)
	}
	if capabilities.Extensions == nil || capabilities.Extensions["vendor"] == nil {
		t.Fatalf("builtin external runtime capabilities were not preserved: %#v", capabilities.Extensions)
	}
}

func TestPrepareEngineCapabilitiesKeepsStructuredCapabilitiesForNonBuiltinEngine(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, nil, nil)
	submitted := toJSONStringPtr(`{
		"schema_version":"engine.capabilities/v1",
		"engine_type":"custom_runtime",
		"engine_family":"custom",
		"extensions":{"vendor":{"distribution":"runtime"}}
	}`)
	engine := &models.Engine{
		EngineType:   "custom_runtime",
		IsBuiltin:    false,
		Capabilities: submitted,
	}

	if err := service.prepareEngineCapabilities(engine); err != nil {
		t.Fatalf("prepareEngineCapabilities: %v", err)
	}
	if string(*engine.Capabilities) != string(*submitted) {
		t.Fatalf("non-builtin capabilities changed: got %s want %s", *engine.Capabilities, *submitted)
	}
}

func TestEnrichInstanceCapabilitiesBindsRuntimeProvidingRequiredDirectOperator(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatalf("auto migrate engine: %v", err)
	}

	repo := repository.NewEngineRepository(db)
	service := NewEngineService(repo, nil, nil)
	tenantID := uint(1)
	firstServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"operators": []map[string]interface{}{
				systemTestWorkflowOperator("tenant_runtime_a", "unrelated.operator", []string{"direct"}),
			},
		})
	}))
	defer firstServer.Close()
	secondServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"operators": []map[string]interface{}{
				systemTestWorkflowOperator("tenant_runtime_b", "datasource.enable_postgresql", []string{"direct"}),
			},
		})
	}))
	defer secondServer.Close()
	firstRuntime := &models.Engine{
		Name:           "Tenant Runtime A",
		EngineType:     "tenant_runtime_a",
		TenantID:       &tenantID,
		LifecycleState: models.EngineLifecycleActive,
		ConnectionInfo: models.ConnectionInfo(systemTestWorkflowConnectionInfo(t, firstServer.URL)),
		Capabilities:   systemTestWorkflowCapabilities(t, "tenant_runtime_a"),
	}
	if err := repo.Create(firstRuntime); err != nil {
		t.Fatalf("create first runtime: %v", err)
	}
	secondRuntime := &models.Engine{
		Name:           "Tenant Runtime B",
		EngineType:     "tenant_runtime_b",
		TenantID:       &tenantID,
		LifecycleState: models.EngineLifecycleActive,
		ConnectionInfo: models.ConnectionInfo(systemTestWorkflowConnectionInfo(t, secondServer.URL)),
		Capabilities:   systemTestWorkflowCapabilities(t, "tenant_runtime_b"),
	}
	if err := repo.Create(secondRuntime); err != nil {
		t.Fatalf("create second runtime: %v", err)
	}

	caps := engineplugin.NewTabularCapabilities("postgresql", "schema", engineplugin.TabularCapabilityOptions{})
	caps.Extensions = map[string]interface{}{
		engineplugin.EngineExtensionSpatialWorkspaces: []engineplugin.SpatialWorkspaceFact{
			{
				Ecosystem:         "supermap",
				Kind:              engineplugin.SpatialWorkspaceSuperMapSDXPostgreSQL,
				State:             engineplugin.SpatialWorkspaceStateNotDetected,
				BackendEngineType: "postgresql",
				CanEnable:         true,
				RiskLevel:         engineplugin.SpatialWorkspaceRiskHigh,
			},
		},
	}
	payload, err := engineplugin.MarshalEngineCapabilities(caps)
	if err != nil {
		t.Fatalf("MarshalEngineCapabilities: %v", err)
	}

	enriched, err := service.enrichInstanceCapabilities(&models.Engine{TenantID: &tenantID, EngineType: "postgresql"}, payload)
	if err != nil {
		t.Fatalf("enrichInstanceCapabilities: %v", err)
	}
	parsed, err := engineplugin.ParseEngineCapabilities(enriched)
	if err != nil {
		t.Fatalf("parse enriched capabilities: %v", err)
	}
	workspaces, err := engineplugin.SpatialWorkspacesFromExtensions(parsed.Extensions)
	if err != nil {
		t.Fatalf("SpatialWorkspacesFromExtensions: %v", err)
	}
	if len(workspaces) != 1 {
		t.Fatalf("spatial workspaces = %#v, want 1", workspaces)
	}
	if workspaces[0].BoundRuntimeEngineID == nil || *workspaces[0].BoundRuntimeEngineID != secondRuntime.ID {
		t.Fatalf("bound runtime engine id = %#v, want capable runtime id %d", workspaces[0].BoundRuntimeEngineID, secondRuntime.ID)
	}
	if !workspaces[0].CanEnable {
		t.Fatalf("can_enable = false, want true when runtime exists and workspace is not detected")
	}
}

func TestWorkflowRuntimeOnlineReconcilesExistingSpatialWorkspaceBinding(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatalf("auto migrate engine: %v", err)
	}

	runtimeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/operators" {
			http.NotFound(w, r)
			return
		}
		operators := make([]map[string]interface{}, 0, len(supermapworkflow.RequiredTableOperators()))
		for _, operatorName := range supermapworkflow.RequiredTableOperators() {
			operators = append(operators, systemTestWorkflowOperator("supermap_workflow", operatorName, []string{"direct"}))
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"operators": operators})
	}))
	defer runtimeServer.Close()

	repo := repository.NewEngineRepository(db)
	service := NewEngineService(repo, nil, nil)
	tenantID := uint(1)
	runtimeEngine := &models.Engine{
		Name:             "SuperMap Workflow Runtime",
		EngineType:       "supermap_workflow",
		IsBuiltin:        true,
		LifecycleState:   models.EngineLifecycleActive,
		ConnectionStatus: "unknown",
		ConnectionInfo:   models.ConnectionInfo(systemTestWorkflowConnectionInfo(t, runtimeServer.URL)),
		Capabilities:     systemTestWorkflowCapabilities(t, "supermap_workflow"),
	}
	if err := repo.Create(runtimeEngine); err != nil {
		t.Fatalf("create runtime engine: %v", err)
	}

	spatialCapabilities := engineplugin.NewTabularCapabilities("postgresql", "schema", engineplugin.TabularCapabilityOptions{})
	spatialCapabilities.Extensions = map[string]interface{}{
		engineplugin.EngineExtensionSpatialWorkspaces: []engineplugin.SpatialWorkspaceFact{
			{
				Ecosystem:         "supermap",
				Kind:              engineplugin.SpatialWorkspaceSuperMapSDXPostgreSQL,
				State:             engineplugin.SpatialWorkspaceStateDetected,
				BackendEngineType: "postgresql",
				RiskLevel:         engineplugin.SpatialWorkspaceRiskHigh,
			},
		},
	}
	spatialPayload, err := engineplugin.MarshalEngineCapabilities(spatialCapabilities)
	if err != nil {
		t.Fatalf("marshal spatial capabilities: %v", err)
	}
	spatialEngine := &models.Engine{
		Name:             "SuperMap SDX+ for PostgreSQL",
		EngineType:       "postgresql",
		TenantID:         &tenantID,
		LifecycleState:   models.EngineLifecycleActive,
		ConnectionStatus: "online",
		Capabilities:     toJSONStringPtr(spatialPayload),
	}
	if err := repo.Create(spatialEngine); err != nil {
		t.Fatalf("create spatial engine: %v", err)
	}

	if err := service.RecordConnectionStatus(runtimeEngine.ID, "online", "连接正常"); err != nil {
		t.Fatalf("RecordConnectionStatus: %v", err)
	}

	updated, err := repo.GetByID(spatialEngine.ID)
	if err != nil {
		t.Fatalf("load spatial engine: %v", err)
	}
	parsed, err := engineplugin.ParseEngineCapabilities(string(*updated.Capabilities))
	if err != nil {
		t.Fatalf("parse spatial capabilities: %v", err)
	}
	workspaces, err := engineplugin.SpatialWorkspacesFromExtensions(parsed.Extensions)
	if err != nil {
		t.Fatalf("read spatial workspaces: %v", err)
	}
	if len(workspaces) != 1 || workspaces[0].BoundRuntimeEngineID == nil || *workspaces[0].BoundRuntimeEngineID != runtimeEngine.ID {
		t.Fatalf("bound runtime = %#v, want runtime engine %d", workspaces, runtimeEngine.ID)
	}
}

func TestPrepareEngineCapabilitiesRejectsMismatchedCustomCapabilities(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, nil, nil)
	submitted := toJSONStringPtr(`{
		"schema_version":"engine.capabilities/v1",
		"engine_type":"other_runtime",
		"engine_family":"custom"
	}`)
	engine := &models.Engine{
		EngineType:   "custom_runtime",
		IsBuiltin:    false,
		Capabilities: submitted,
	}

	if err := service.prepareEngineCapabilities(engine); err == nil || !strings.Contains(err.Error(), "engine_type 必须为 custom_runtime") {
		t.Fatalf("prepareEngineCapabilities error = %v, want engine_type mismatch", err)
	}
}

func TestEnableSpatialWorkspaceInvokesBoundSuperMapWorkflowRuntime(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatalf("auto migrate models: %v", err)
	}

	var listCalls int
	var invokeCalls int
	var invokePayload map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/operators":
			listCalls++
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"status": "success",
				"operators": []map[string]interface{}{
					systemTestWorkflowOperator("tenant_supermap_runtime", "datasource.enable_postgis", []string{"direct"}),
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/operators/datasource.enable_postgis/invoke":
			invokeCalls++
			if err := json.NewDecoder(r.Body).Decode(&invokePayload); err != nil {
				t.Fatalf("decode invoke payload: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"status":       "success",
				"execution_id": "invoke-1",
				"workspace": map[string]interface{}{
					"kind":    engineplugin.SpatialWorkspaceSuperMapSDXPostGIS,
					"enabled": true,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	engineRepo := repository.NewEngineRepository(db)
	service := NewEngineService(engineRepo, []byte("addp-dev-encryption-key-2025!!!!"), nil)

	tenantID := uint(1)
	runtimeURL := systemTestWorkflowConnectionInfo(t, server.URL)
	runtimeEngine := &models.Engine{
		Name:           "SuperMap Runtime",
		EngineType:     "tenant_supermap_runtime",
		TenantID:       &tenantID,
		LifecycleState: models.EngineLifecycleActive,
		ConnectionInfo: models.ConnectionInfo(runtimeURL),
		Capabilities:   systemTestWorkflowCapabilities(t, "tenant_supermap_runtime"),
	}
	if err := engineRepo.Create(runtimeEngine); err != nil {
		t.Fatalf("create runtime engine: %v", err)
	}
	loadedRuntime, err := engineRepo.GetByID(runtimeEngine.ID)
	if err != nil {
		t.Fatalf("load runtime engine: %v", err)
	}
	if loadedRuntime.ConnectionInfo["host"] != "127.0.0.1" {
		t.Fatalf("loaded runtime host = %#v, want 127.0.0.1", loadedRuntime.ConnectionInfo["host"])
	}
	if port, ok := loadedRuntime.ConnectionInfo["port"].(float64); !ok || port <= 0 {
		t.Fatalf("loaded runtime port = %#v, want a positive port", loadedRuntime.ConnectionInfo["port"])
	}

	targetCapabilities, err := engineplugin.MarshalEngineCapabilities(engineplugin.EngineCapabilities{
		SchemaVersion: engineplugin.CapabilitiesSchemaVersion,
		EngineType:    "custom_postgis",
		EngineFamily:  "tabular",
		Extensions: map[string]interface{}{
			engineplugin.EngineExtensionSpatialWorkspaces: []engineplugin.SpatialWorkspaceFact{
				{
					Ecosystem:            "supermap",
					Kind:                 engineplugin.SpatialWorkspaceSuperMapSDXPostGIS,
					State:                engineplugin.SpatialWorkspaceStateNotDetected,
					BackendEngineType:    "postgresql",
					BoundRuntimeEngineID: &runtimeEngine.ID,
					CanEnable:            true,
					RiskLevel:            engineplugin.SpatialWorkspaceRiskHigh,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal capabilities: %v", err)
	}

	targetEngine := &models.Engine{
		Name:           "PostGIS 数据库",
		EngineType:     "custom_postgis",
		TenantID:       &tenantID,
		LifecycleState: models.EngineLifecycleActive,
		ConnectionInfo: models.ConnectionInfo{"host": "127.0.0.1", "port": 5432, "database": "gisdb", "user": "supermap"},
		Capabilities:   toJSONStringPtr(targetCapabilities),
	}
	if err := engineRepo.Create(targetEngine); err != nil {
		t.Fatalf("create target engine: %v", err)
	}

	updated, err := service.EnableSpatialWorkspace(
		context.Background(),
		targetEngine.ID,
		"supermap",
		engineplugin.SpatialWorkspaceSuperMapSDXPostGIS,
		tenantID,
	)
	if err != nil {
		t.Fatalf("EnableSpatialWorkspace: %v", err)
	}
	if updated == nil || updated.ID != targetEngine.ID {
		t.Fatalf("updated engine = %#v, want target engine %d", updated, targetEngine.ID)
	}
	if listCalls != 1 || invokeCalls != 1 {
		t.Fatalf("runtime calls = list:%d invoke:%d, want 1/1", listCalls, invokeCalls)
	}
	if invokePayload == nil {
		t.Fatal("invoke payload not captured")
	}
	params, ok := invokePayload["params"].(map[string]interface{})
	if !ok {
		t.Fatalf("invoke params = %#v, want object", invokePayload["params"])
	}
	if params["alias"] != targetEngine.Name {
		t.Fatalf("alias = %#v, want %q", params["alias"], targetEngine.Name)
	}
	connInfo, ok := params["connection_info"].(map[string]interface{})
	if !ok {
		t.Fatalf("connection_info = %#v, want object", params["connection_info"])
	}
	if connInfo["database"] != "gisdb" || connInfo["user"] != "supermap" {
		t.Fatalf("connection_info = %#v, want target PostGIS credentials", connInfo)
	}
}

func systemTestWorkflowConnectionInfo(t *testing.T, rawURL string) map[string]interface{} {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	host, portText, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatalf("split test server host: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse test server port: %v", err)
	}
	return map[string]interface{}{
		"protocol": parsed.Scheme,
		"host":     host,
		"port":     port,
	}
}

func systemTestWorkflowCapabilities(t *testing.T, engineType string) *models.JSONString {
	t.Helper()
	payload, err := engineplugin.MarshalEngineCapabilities(engineplugin.NewWorkflowCapabilities(engineType, engineplugin.WorkflowRuntimeAPIAddpV1))
	if err != nil {
		t.Fatalf("marshal workflow capabilities: %v", err)
	}
	return toJSONStringPtr(payload)
}

func systemTestWorkflowOperator(engineType, name string, modes []string) map[string]interface{} {
	return map[string]interface{}{
		"id":              name,
		"name":            name,
		"display_name":    name,
		"engine_type":     engineType,
		"type":            "table",
		"category":        "SuperMap",
		"category_path":   []string{"SuperMap"},
		"description":     "SuperMap direct operator",
		"parameters":      []map[string]interface{}{},
		"output_ports":    []map[string]interface{}{},
		"execution_modes": modes,
		"effects":         []string{"ddl"},
	}
}

func TestValidateSystemEngineTypeRejectsSQLiteAndSpatiaLite(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, nil, nil)

	for _, engineType := range []string{"sqlite", "spatialite"} {
		if err := service.ValidateSystemEngineType(engineType); !errors.Is(err, ErrUnsupportedEngineType) {
			t.Fatalf("ValidateSystemEngineType(%q) error = %v, want ErrUnsupportedEngineType", engineType, err)
		}
	}
}

func TestValidateSystemEngineTypeAcceptsRegisteredPlugin(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, nil, nil)

	if err := service.ValidateSystemEngineType("postgresql"); err != nil {
		t.Fatalf("ValidateSystemEngineType(postgresql): %v", err)
	}
}

func TestDecryptStoredConnectionInfoRejectsPlainSensitiveValue(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, []byte("addp-dev-encryption-key-2025!!!!"), nil)

	_, err := service.decryptStoredConnectionInfo("postgresql", models.ConnectionInfo{
		"host":     "localhost",
		"password": "plain-password",
	})
	if err == nil {
		t.Fatal("decryptStoredConnectionInfo succeeded, want error for plaintext sensitive value")
	}
	if !strings.Contains(err.Error(), "解密字段 password 失败") {
		t.Fatalf("error = %q, want password decrypt failure", err.Error())
	}
}

func TestDecryptStoredConnectionInfoReturnsPlainConnectionInfo(t *testing.T) {
	key := []byte("addp-dev-encryption-key-2025!!!!")
	secret, err := secretcipher.Encrypt("plain-password", key)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	service := NewEngineService(&repository.EngineRepository{}, key, nil)

	connInfo, err := service.decryptStoredConnectionInfo("postgresql", models.ConnectionInfo{
		"host":     "localhost",
		"password": secret,
	})
	if err != nil {
		t.Fatalf("decryptStoredConnectionInfo: %v", err)
	}
	if connInfo["password"] != "plain-password" {
		t.Fatalf("password = %q, want plaintext", connInfo["password"])
	}
	if connInfo["host"] != "localhost" {
		t.Fatalf("host = %q, want localhost", connInfo["host"])
	}
}

func TestConnectionInfoStorageRoundTrip(t *testing.T) {
	key := []byte("addp-dev-encryption-key-2025!!!!")
	service := NewEngineService(&repository.EngineRepository{}, key, nil)
	original := models.ConnectionInfo{
		"bootstrap_servers": "broker.internal:9092",
		"password":          "business_password",
		"tls_client_key":    "private-key-pem",
		"tls_client_cert":   "client-cert-pem",
	}

	stored, err := service.encryptConnectionInfoForStorage("kafka", original)
	if err != nil {
		t.Fatalf("encryptConnectionInfoForStorage: %v", err)
	}
	if stored["password"] == original["password"] || stored["tls_client_key"] == original["tls_client_key"] {
		t.Fatal("stored sensitive fields must be encrypted")
	}
	if stored["tls_client_cert"] != original["tls_client_cert"] {
		t.Fatalf("stored tls_client_cert = %q, want unchanged certificate", stored["tls_client_cert"])
	}

	plain, err := service.decryptStoredConnectionInfo("kafka", stored)
	if err != nil {
		t.Fatalf("decryptStoredConnectionInfo: %v", err)
	}
	for key, value := range original {
		if plain[key] != value {
			t.Fatalf("round-trip %s = %q, want %q", key, plain[key], value)
		}
	}
}

func TestS3SessionClaimStaysPrivateOnEngineCreateAndRotation(t *testing.T) {
	const tenantID = 7
	repo := newEngineServiceTestRepository(t)
	service := NewEngineService(repo, []byte("addp-dev-encryption-key-2025!!!!"), nil)
	connection := models.ConnectionInfo{
		"endpoint": "s3.eu-west-1.amazonaws.com", "bucket": "warehouse", "region": "eu-west-1",
		"access_key": "fixture-access", "secret_key": "fixture-secret", "session_token": "fixture-session",
	}
	created, isNew, err := service.Create(&models.EngineCreateRequest{
		Name: "Scoped S3", EngineType: "s3", EngineOrigin: "general", ConnectionInfo: connection,
	}, 42, tenantID)
	if err != nil || !isNew {
		t.Fatalf("register S3 engine: %v", err)
	}
	if created.ConnectionInfo["session_token"] != "******" || created.ConnectionInfo["region"] != "eu-west-1" {
		t.Fatal("registration must mask the token and return the region")
	}
	stored, err := repo.GetByID(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ConnectionInfo["session_token"] == connection["session_token"] {
		t.Fatal("session token was stored in plaintext")
	}
	preserved := models.ConnectionInfo{"session_token": "******"}
	probe, err := service.BuildConnectionTestEngine(created.ID, tenantID, &preserved)
	if err != nil || probe.ConnectionInfo["session_token"] != connection["session_token"] {
		t.Fatalf("saved token unavailable to the connection probe: %v", err)
	}
	rotation := models.ConnectionInfo{
		"access_key": "rotated-access", "secret_key": "rotated-secret", "session_token": "rotated-session",
	}
	updated, err := service.Update(created.ID, tenantID, &models.EngineUpdateRequest{
		Version: stored.Version, ConnectionInfo: &rotation,
	})
	if err != nil || updated.ID != created.ID || updated.ConnectionInfo["session_token"] != "******" {
		t.Fatalf("rotate S3 session on the same engine: %v", err)
	}
	resolved, err := service.GetForConnection(created.ID, tenantID)
	if err != nil || resolved.ConnectionInfo["session_token"] != rotation["session_token"] {
		t.Fatalf("rotated token unavailable to the authorized connection: %v", err)
	}
	if _, err := service.GetForConnection(created.ID, tenantID+1); !errors.Is(err, ErrResourceForbidden) {
		t.Fatalf("cross-tenant connection must be denied, got %v", err)
	}
}

func TestKafkaSensitiveFieldsUsePluginDeclaration(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, nil, nil)
	masked := service.maskSensitiveFields("kafka", models.ConnectionInfo{
		"bootstrap_servers": "broker.internal:9092",
		"password":          "secret",
		"tls_client_cert":   "client-cert-pem",
		"tls_client_key":    "private-key-pem",
	})

	if masked["password"] != "******" || masked["tls_client_key"] != "******" {
		t.Fatalf("masked Kafka secrets = %#v", masked)
	}
	if masked["tls_client_cert"] != "client-cert-pem" {
		t.Fatalf("tls_client_cert = %q, want unchanged certificate", masked["tls_client_cert"])
	}
}

func TestMergePlainConnectionInfoPreservesKafkaTLSClientKeyPlaceholder(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, nil, nil)
	merged := service.mergePlainConnectionInfo(
		"kafka",
		models.ConnectionInfo{"tls_client_key": "private-key-pem"},
		models.ConnectionInfo{"tls_client_key": "********"},
	)

	if merged["tls_client_key"] != "private-key-pem" {
		t.Fatalf("tls_client_key = %q, want original private key", merged["tls_client_key"])
	}
}

func TestMergePlainConnectionInfoPreservesSensitiveValueForMaskedOverride(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, []byte("addp-dev-encryption-key-2025!!!!"), nil)

	merged := service.mergePlainConnectionInfo(
		"postgresql",
		models.ConnectionInfo{
			"host":     "localhost",
			"password": "business_password",
		},
		models.ConnectionInfo{
			"host":     "127.0.0.1",
			"password": "******",
		},
	)

	if merged["host"] != "127.0.0.1" {
		t.Fatalf("host = %q, want 127.0.0.1", merged["host"])
	}
	if merged["password"] != "business_password" {
		t.Fatalf("password = %q, want original plaintext", merged["password"])
	}
}

func TestMergePlainConnectionInfoReplacesSensitiveValue(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, []byte("addp-dev-encryption-key-2025!!!!"), nil)
	for _, tc := range []struct {
		name     string
		original string
		updated  string
	}{
		{name: "replace", original: "old-password", updated: "new-password"},
		{name: "clear", original: "old-password", updated: ""},
		{name: "set_from_empty", original: "", updated: "new-password"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			merged := service.mergePlainConnectionInfo(
				"postgresql",
				models.ConnectionInfo{"password": tc.original},
				models.ConnectionInfo{"password": tc.updated},
			)
			if merged["password"] != tc.updated {
				t.Fatal("explicit password update was not preserved")
			}
		})
	}
}

func TestMergePlainConnectionInfoPreservesEmptyStoredPassword(t *testing.T) {
	service := NewEngineService(&repository.EngineRepository{}, []byte("addp-dev-encryption-key-2025!!!!"), nil)
	for _, placeholder := range []string{"******", "********"} {
		t.Run(placeholder, func(t *testing.T) {
			original := models.ConnectionInfo{"host": "localhost", "password": ""}
			updated := service.maskSensitiveFields("doris", original)
			updated["password"] = placeholder
			updated["http_port"] = 8030
			updated["_has_password"] = true
			merged := service.mergePlainConnectionInfo("doris", original, updated)
			if merged["password"] != "" {
				t.Fatal("saving a non-secret field must preserve an empty stored password")
			}
			if merged["http_port"] != 8030 {
				t.Fatal("the non-secret connection update was lost")
			}
			if _, exists := merged["_has_password"]; exists {
				t.Fatal("presentation metadata must not become stored connection facts")
			}
			stored, err := service.encryptConnectionInfoForStorage("doris", merged)
			if err != nil {
				t.Fatal(err)
			}
			plain, err := service.decryptStoredConnectionInfo("doris", stored)
			if err != nil || plain["password"] != "" {
				t.Fatal("empty-password connection did not survive the storage round trip")
			}
		})
	}
}

func TestUpdateEngineAddressPreservesIDAndReferences(t *testing.T) {
	repo := newEngineServiceTestRepository(t)
	service := NewEngineService(repo, nil, nil)
	tenantID, actorID := uint(7), uint(42)
	original := models.ConnectionInfo{"protocol": "http", "host": "runtime.internal", "port": 8080}
	created, _, err := service.Create(&models.EngineCreateRequest{
		Name: "Runtime A", EngineType: "custom_runtime", EngineOrigin: "extension",
		ConnectionInfo: original, Capabilities: customRuntimeCapabilities(),
	}, actorID, tenantID)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := repo.GetByID(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored.ConnectionStatus = models.EngineConnectionOnline
	if err := repo.Update(stored); err != nil {
		t.Fatal(err)
	}
	moved := models.ConnectionInfo{"protocol": "http", "host": "runtime.internal", "port": 8081}
	request := &models.EngineUpdateRequest{Version: stored.Version, ConnectionInfo: &moved}
	if _, err := service.Update(created.ID, tenantID, request); !errors.Is(err, ErrEngineRelocationUnconfirmed) {
		t.Fatalf("unconfirmed move error = %v", err)
	}
	request.ConfirmSameEngine = true
	updated, err := service.Update(created.ID, tenantID, request)
	if err != nil {
		t.Fatal(err)
	}
	if updated.ID != created.ID || updated.Version <= stored.Version || updated.ConnectionStatus != models.EngineConnectionUnknown {
		t.Fatalf("moved engine = %#v", updated)
	}
	newKey, err := buildConnectionIdentityKey("custom_runtime", moved)
	if err != nil {
		t.Fatal(err)
	}
	if updated.IdentityKey != newKey {
		t.Fatalf("address key = %s, want %s", updated.IdentityKey, newKey)
	}
	if found, err := repo.FindByIdentityKey("custom_runtime", &tenantID, newKey); err != nil || found.ID != created.ID {
		t.Fatalf("new address did not resolve to original ID: engine=%#v err=%v", found, err)
	}
	if err := service.RecordConnectionStatusForAddress(created.ID, stored.IdentityKey, models.EngineConnectionOnline, "stale probe", "stale version"); err != nil {
		t.Fatal(err)
	}
	latest, err := repo.GetByID(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if latest.ConnectionStatus != models.EngineConnectionUnknown {
		t.Fatalf("old address probe changed new address status: %s", latest.ConnectionStatus)
	}
	if _, err := service.Update(created.ID, tenantID, request); !errors.Is(err, ErrEngineVersionConflict) {
		t.Fatalf("stale version error = %v", err)
	}
}

func TestUpdateEngineAddressRejectsOccupiedAddress(t *testing.T) {
	repo := newEngineServiceTestRepository(t)
	service := NewEngineService(repo, nil, nil)
	tenantID, actorID := uint(7), uint(42)
	makeEngine := func(name string, port int) *models.Engine {
		t.Helper()
		result, _, err := service.Create(&models.EngineCreateRequest{
			Name: name, EngineType: "custom_runtime", EngineOrigin: "extension",
			ConnectionInfo: models.ConnectionInfo{"protocol": "http", "host": "runtime.internal", "port": port},
			Capabilities:   customRuntimeCapabilities(),
		}, actorID, tenantID)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := makeEngine("Runtime A", 8080)
	second := makeEngine("Runtime B", 8081)
	moved := models.ConnectionInfo{"protocol": "http", "host": "runtime.internal", "port": 8081}
	_, err := service.Update(first.ID, tenantID, &models.EngineUpdateRequest{
		Version: first.Version, ConnectionInfo: &moved, ConfirmSameEngine: true,
	})
	if !errors.Is(err, ErrEngineAddressConflict) {
		t.Fatalf("occupied address error = %v", err)
	}
	stored, err := repo.GetByID(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ID != first.ID || stored.IdentityKey == second.IdentityKey {
		t.Fatalf("first engine changed on conflict: %#v", stored)
	}
}

func TestUpdateRejectsInvalidLifecycleAndDeletingEngine(t *testing.T) {
	repo := newEngineServiceTestRepository(t)
	tenantID := uint(7)
	engine := &models.Engine{
		Name:           "Runtime",
		EngineType:     "custom_runtime",
		EngineOrigin:   "extension",
		TenantID:       &tenantID,
		LifecycleState: models.EngineLifecycleActive,
		ConnectionInfo: models.ConnectionInfo{"protocol": "http", "host": "runtime.internal", "port": 8080},
		Capabilities:   customRuntimeCapabilities(),
	}
	if err := repo.Create(engine); err != nil {
		t.Fatalf("create engine: %v", err)
	}
	service := NewEngineService(repo, nil, nil)

	invalid := "deleting"
	if _, err := service.Update(engine.ID, tenantID, &models.EngineUpdateRequest{Version: engine.Version, LifecycleState: &invalid}); !errors.Is(err, ErrInvalidEngineLifecycle) {
		t.Fatalf("Update() error = %v, want ErrInvalidEngineLifecycle", err)
	}

	engine.LifecycleState = models.EngineLifecycleDeleting
	if err := repo.Update(engine); err != nil {
		t.Fatalf("mark deleting: %v", err)
	}
	description := "updated"
	if _, err := service.Update(engine.ID, tenantID, &models.EngineUpdateRequest{Version: engine.Version, Description: &description}); !errors.Is(err, ErrEngineDeleting) {
		t.Fatalf("Update() error = %v, want ErrEngineDeleting", err)
	}
}

func TestCreateIsIdempotentByPermanentIdentityAndPreservesDisabledState(t *testing.T) {
	repo := newEngineServiceTestRepository(t)
	service := NewEngineService(repo, nil, nil)
	tenantID := uint(7)
	actorID := uint(42)
	request := &models.EngineCreateRequest{
		Name:         "Runtime A",
		EngineType:   "custom_runtime",
		EngineOrigin: "extension",
		ConnectionInfo: models.ConnectionInfo{
			"protocol": "http", "host": "runtime.internal", "port": 8080,
		},
		Capabilities: customRuntimeCapabilities(),
	}
	createdEngine, created, err := service.Create(request, actorID, tenantID)
	if err != nil || !created {
		t.Fatalf("first Create() engine=%#v created=%v err=%v", createdEngine, created, err)
	}
	stored, err := repo.GetByID(createdEngine.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored.LifecycleState = models.EngineLifecycleDisabled
	if err := repo.Update(stored); err != nil {
		t.Fatal(err)
	}

	request.Name = "Ignored Rename"
	repeated, created, err := service.Create(request, actorID, tenantID)
	if err != nil || created {
		t.Fatalf("repeated Create() engine=%#v created=%v err=%v", repeated, created, err)
	}
	if repeated.ID != createdEngine.ID || repeated.Name != "Runtime A" || repeated.LifecycleState != models.EngineLifecycleDisabled {
		t.Fatalf("idempotent result = %#v", repeated)
	}
}

func TestCreatePersistsExactCreatorMembershipAndPreservesItOnIdempotentReuse(t *testing.T) {
	repo := newEngineServiceTestRepository(t)
	service := NewEngineService(repo, nil, nil)
	tenantID := uint(7)
	actorID := uint(42)
	creatorMembershipID := uint(84)
	request := &models.EngineCreateRequest{
		Name:                  "Membership-bound runtime",
		EngineType:            "custom_runtime",
		EngineOrigin:          "extension",
		CreatedByMembershipID: &creatorMembershipID,
		ConnectionInfo: models.ConnectionInfo{
			"protocol": "http", "host": "membership-runtime.internal", "port": 8080,
		},
		Capabilities: customRuntimeCapabilities(),
	}

	created, isNew, err := service.Create(request, actorID, tenantID)
	if err != nil || !isNew {
		t.Fatalf("first Create() engine=%#v created=%v err=%v", created, isNew, err)
	}
	stored, err := repo.GetByID(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.CreatedByMembershipID == nil || *stored.CreatedByMembershipID != creatorMembershipID {
		t.Fatalf("stored creator membership = %v, want %d", stored.CreatedByMembershipID, creatorMembershipID)
	}

	otherMembershipID := uint(99)
	request.CreatedByMembershipID = &otherMembershipID
	reused, isNew, err := service.Create(request, actorID, tenantID)
	if err != nil || isNew {
		t.Fatalf("idempotent Create() engine=%#v created=%v err=%v", reused, isNew, err)
	}
	if reused.CreatedByMembershipID == nil || *reused.CreatedByMembershipID != creatorMembershipID {
		t.Fatalf("idempotent reuse changed creator membership = %v, want %d", reused.CreatedByMembershipID, creatorMembershipID)
	}
}

func TestDeletedEngineCanRestoreItsIDAndDoesNotReserveAddress(t *testing.T) {
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(runtime.Close)
	db := newEngineServiceTestDB(t)
	repo := repository.NewEngineRepository(db)
	service := NewEngineService(repo, nil, nil)
	tenantID := uint(7)
	actorID := uint(42)
	creatorMembershipID := uint(84)
	request := &models.EngineCreateRequest{
		Name:                  "Runtime A",
		EngineType:            "custom_runtime",
		EngineOrigin:          "extension",
		CreatedByMembershipID: &creatorMembershipID,
		ConnectionInfo:        models.ConnectionInfo(systemTestWorkflowConnectionInfo(t, runtime.URL)),
		Capabilities:          customRuntimeCapabilities(),
	}
	createdEngine, _, err := service.Create(request, actorID, tenantID)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := repo.GetByID(createdEngine.ID)
	if err != nil {
		t.Fatal(err)
	}
	deletedAt := time.Now().UTC()
	stored.DeletedAt = &deletedAt
	stored.LifecycleState = models.EngineLifecycleDeleted
	if err := repo.Update(stored); err != nil {
		t.Fatal(err)
	}
	waitForObservation := observeBackgroundUpdate(t, db, "restore_observation", func(tx *gorm.DB) bool {
		values, ok := tx.Statement.Dest.(map[string]interface{})
		return tx.Statement.Table == "engines" && ok && values["last_check_at"] != nil
	})
	restored, err := service.Restore(stored.ID, tenantID, actorID, &models.EngineRestoreRequest{
		Version: stored.Version, Name: "Runtime Restored", ConnectionInfo: request.ConnectionInfo,
		Capabilities: customRuntimeCapabilities(),
	})
	if err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if restored.ID != createdEngine.ID || restored.LifecycleState != models.EngineLifecycleActive || restored.Version <= stored.Version {
		t.Fatalf("restored engine = %#v", restored)
	}
	if restored.CreatedByMembershipID == nil || *restored.CreatedByMembershipID != creatorMembershipID {
		t.Fatalf("restore changed creator membership = %v, want %d", restored.CreatedByMembershipID, creatorMembershipID)
	}
	waitForObservation()
	stored, err = repo.GetByID(restored.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ConnectionStatus != models.EngineConnectionOffline || stored.LastCheckAt == nil {
		t.Fatalf("restored engine observation was not persisted: %#v", stored)
	}
	descriptor, err := service.GetRuntimeDescriptor(restored.ID, tenantID)
	if err != nil || stored.DeletedAt == nil || stored.RestoredAt == nil ||
		descriptor.ID != restored.ID || descriptor.Version != stored.Version || descriptor.IsBuiltin ||
		descriptor.LifecycleState != models.EngineLifecycleActive || descriptor.ConnectionStatus != models.EngineConnectionOffline {
		t.Fatalf("restored engine descriptor=%+v error=%v", descriptor, err)
	}
	stored.LifecycleState = models.EngineLifecycleDeleted
	if err := repo.Update(stored); err != nil {
		t.Fatal(err)
	}
	request.Name = "New registration"
	newEngine, created, err := service.Create(request, actorID, tenantID)
	if err != nil || !created || newEngine.ID == restored.ID {
		t.Fatalf("Create() after tombstone engine=%#v created=%v err=%v", newEngine, created, err)
	}
}

func TestUpdateRejectsStaleEngineVersion(t *testing.T) {
	repo := newEngineServiceTestRepository(t)
	tenantID := uint(7)
	engine := createDeletionTestEngine(t, repo, tenantID)
	description := "changed"
	if _, err := NewEngineService(repo, nil, nil).Update(engine.ID, tenantID, &models.EngineUpdateRequest{
		Version: engine.Version + 1, Description: &description,
	}); !errors.Is(err, ErrEngineVersionConflict) {
		t.Fatalf("Update() error = %v, want ErrEngineVersionConflict", err)
	}
	stored, err := repo.GetByID(engine.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Description != "" || stored.Version != engine.Version {
		t.Fatalf("stale update changed engine: %#v", stored)
	}
}

// Keep each driver's contract while resolving fixture capabilities offline.
type offlinePoolSettingsPostgres struct{ pgengine.PostgreSQLPlugin }
type offlinePoolSettingsMySQL struct{ mysqlengine.MySQLPlugin }

func (*offlinePoolSettingsPostgres) ResolveCapabilities(_ context.Context, _ engineplugin.ConnectionInfo, caps engineplugin.EngineCapabilities) (engineplugin.EngineCapabilities, error) {
	return caps, nil
}

func (*offlinePoolSettingsMySQL) ResolveCapabilities(_ context.Context, _ engineplugin.ConnectionInfo, caps engineplugin.EngineCapabilities) (engineplugin.EngineCapabilities, error) {
	return caps, nil
}

func TestUpdateSharedSQLPoolSettingsPreservesEngineIdentity(t *testing.T) {
	for _, fixture := range []engineplugin.EnginePlugin{&offlinePoolSettingsPostgres{}, &offlinePoolSettingsMySQL{}} {
		engineType := fixture.Type()
		t.Run(engineType, func(t *testing.T) {
			driver, err := engineplugin.Get(engineType)
			if err != nil {
				t.Fatal(err)
			}
			engineplugin.Register(fixture)
			t.Cleanup(func() { engineplugin.Register(driver) })
			repo := newEngineServiceTestRepository(t)
			service := NewEngineService(repo, nil, nil)
			tenantID := uint(7)
			created, _, err := service.Create(&models.EngineCreateRequest{
				Name: "Shared pool", EngineType: engineType,
				ConnectionInfo: models.ConnectionInfo{"host": "pool.example.test", "database": "example", "user": "reader"},
			}, 42, tenantID)
			if err != nil {
				t.Fatal(err)
			}
			bad := models.ConnectionInfo{"pool_max_open_conns": 1, "pool_max_idle_conns": 2}
			if _, err := service.Update(created.ID, tenantID, &models.EngineUpdateRequest{
				Version: created.Version, ConnectionInfo: &bad,
			}); err == nil || !strings.Contains(err.Error(), "pool_max_idle_conns") {
				t.Fatalf("invalid pool limits accepted: %v", err)
			}
			good := models.ConnectionInfo{"pool_max_open_conns": 1, "pool_max_idle_conns": 0, "pool_max_lifetime_seconds": 0}
			updated, err := service.Update(created.ID, tenantID, &models.EngineUpdateRequest{
				Version: created.Version, ConnectionInfo: &good,
			})
			if err != nil {
				t.Fatal(err)
			}
			stored, err := repo.GetByID(created.ID)
			if err != nil {
				t.Fatal(err)
			}
			if updated.ID != created.ID || stored.IdentityKey != created.IdentityKey || stored.Version != created.Version+1 ||
				stored.ConnectionInfo["pool_max_open_conns"] != float64(1) ||
				stored.ConnectionInfo["pool_max_idle_conns"] != float64(0) ||
				stored.ConnectionInfo["pool_max_lifetime_seconds"] != float64(0) {
				t.Fatal("pool update changed the instance identity or lost the configured limits")
			}
			if created.ConnectionVersion != created.Version || stored.ConnectionVersion != created.Version {
				t.Fatal("pool-only edit changed the source approval")
			}
			if stored.PoolOnlySinceVersion == nil || *stored.PoolOnlySinceVersion != created.Version {
				t.Fatalf("first pool edit lost original revision: %+v", stored.PoolOnlySinceVersion)
			}
			for _, edit := range []struct {
				patch models.ConnectionInfo
				want  int64
			}{
				{models.ConnectionInfo{"pool_max_idle_conns": 1}, created.Version},
				{models.ConnectionInfo{"user": "replacement", "pool_max_idle_conns": 0}, 0},
				{models.ConnectionInfo{"user": "reader"}, 0},
				{models.ConnectionInfo{"pool_max_idle_conns": 1}, created.Version + 4},
			} {
				if _, err := service.Update(stored.ID, tenantID, &models.EngineUpdateRequest{Version: stored.Version, ConnectionInfo: &edit.patch}); err != nil {
					t.Fatal(err)
				}
				stored, err = repo.GetByID(stored.ID)
				if err != nil {
					t.Fatal(err)
				}
				var since int64
				if edit.want == 0 && stored.ConnectionVersion != stored.Version {
					t.Fatal("changing the account or changing it back must require approval")
				}
				if stored.PoolOnlySinceVersion != nil {
					since = *stored.PoolOnlySinceVersion
				}
				if since != edit.want {
					t.Fatalf("version %d, readable since %d, want %d", stored.Version, since, edit.want)
				}
			}
		})
	}
}

func TestScrubSensitiveConnectionInfoKeepsIdentityFields(t *testing.T) {
	service := NewEngineService(nil, nil, nil)
	result := service.scrubSensitiveConnectionInfo("postgresql", models.ConnectionInfo{
		"host": "db.internal", "port": 5432, "database": "business", "user": "reader", "password": "encrypted",
	})
	if _, ok := result["password"]; ok {
		t.Fatalf("password was not scrubbed: %#v", result)
	}
	if result["host"] != "db.internal" || result["database"] != "business" {
		t.Fatalf("identity fields were removed: %#v", result)
	}
}

func TestUpdateMetadataAndLifecycleDoesNotProbeOfflineEngine(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewEngineRepository(db)
	tenantID := uint(7)
	capabilities := toJSONStringPtr(`{"schema_version":"engine.capabilities/v1","engine_type":"postgresql","engine_family":"tabular","storage":{}}`)
	engine := &models.Engine{
		TenantID: &tenantID, Name: "offline", EngineType: "postgresql", EngineOrigin: "general",
		LifecycleState: models.EngineLifecycleActive, ConnectionStatus: "offline", Capabilities: capabilities,
		ConnectionInfo: models.ConnectionInfo{"host": "127.0.0.1", "port": 1, "database": "offline", "user": "offline"},
	}
	if err := repo.Create(engine); err != nil {
		t.Fatal(err)
	}

	description := "仍可维护的离线引擎"
	disabled := models.EngineLifecycleDisabled
	updated, err := NewEngineService(repo, nil, nil).Update(engine.ID, tenantID, &models.EngineUpdateRequest{
		Version: engine.Version, Description: &description, LifecycleState: &disabled,
	})
	if err != nil {
		t.Fatalf("Update() probed an offline engine: %v", err)
	}
	if updated.Description != description || updated.LifecycleState != disabled {
		t.Fatalf("updated engine = %#v", updated)
	}
	if updated.Capabilities == nil || string(*updated.Capabilities) != string(*capabilities) {
		t.Fatalf("capabilities changed: got %v want %v", updated.Capabilities, capabilities)
	}
}

func TestBeginDeletionWaitsForCleanupBeforeDeletingEngine(t *testing.T) {
	db := newEngineServiceTestDB(t)
	repo := repository.NewEngineRepository(db)
	tenantID := uint(7)
	actorID := uint(42)
	engine := createDeletionTestEngine(t, repo, tenantID)
	impact := deletionTestImpact(t, events.CleanupImpactRebindable, "dev_task:12")
	cleanup := &engineDeletionCleanupStub{
		assessmentTaskIDs:  []string{"assessment-1", "validation-1"},
		assessmentStatuses: []string{"success", "success"},
		assessmentImpacts:  []events.CleanupImpactData{impact, impact},
		executeTaskID:      "execute-1",
		executeStatus:      "success",
	}
	service := NewEngineService(repo, nil, nil)
	service.cleanup = cleanup
	cleanup.repo = repo
	assessmentID, err := service.CreateDeletionAssessment(context.Background(), uuid.NewString(), engine.ID, tenantID, actorID, models.ExternalArtifactPolicyAbandon)
	if err != nil {
		t.Fatalf("CreateDeletionAssessment() error = %v", err)
	}
	started, err := service.BeginDeletion(context.Background(), engine.ID, tenantID, actorID, &models.EngineDeleteRequest{
		Version:                engine.Version,
		AssessmentID:           assessmentID,
		ConfirmationToken:      engine.Name,
		ExternalArtifactPolicy: models.ExternalArtifactPolicyAbandon,
	})
	if err != nil {
		t.Fatalf("BeginDeletion() error = %v", err)
	}
	if started.LifecycleState != models.EngineLifecycleDeleting || started.DeletionScanTaskID == nil || *started.DeletionScanTaskID != "validation-1" {
		t.Fatalf("deletion start = %#v", started)
	}
	stored, err := repo.GetByID(engine.ID)
	if err != nil {
		t.Fatalf("engine was deleted before cleanup completed: %v", err)
	}
	if stored.LifecycleState != models.EngineLifecycleDeleting {
		t.Fatalf("stored lifecycle_state = %q, want deleting", stored.LifecycleState)
	}
	if len(cleanup.assessmentContexts) != 2 || cleanup.assessmentContexts[0]["assessment_phase"] != "preflight" || cleanup.assessmentContexts[1]["assessment_phase"] != "validation" {
		t.Fatalf("assessment contexts = %#v", cleanup.assessmentContexts)
	}

	pending, err := repo.ListDeleting(context.Background(), 0)
	if err != nil || len(pending) != 1 || pending[0].ID != engine.ID || pending[0].DeletionScanTaskID == nil || *pending[0].DeletionScanTaskID != "validation-1" {
		t.Fatalf("incorrect deletion scan projection: count=%d error=%v", len(pending), err)
	}
	service.continueDeletion(context.Background(), pending[0].ID, *pending[0].DeletionScanTaskID)
	stored, err = repo.GetByID(engine.ID)
	if err != nil || stored.LifecycleState != models.EngineLifecycleDeleted {
		t.Fatalf("deletion tombstone was not persisted: engine=%#v err=%v", stored, err)
	}
	if cleanup.executeMode != events.CleanupModePhysical || cleanup.executeActorID != actorID || !cleanup.confirmation.Confirmed || cleanup.confirmation.ConfirmationToken != "CONFIRM" || cleanup.confirmation.ExternalArtifactPolicy != models.ExternalArtifactPolicyAbandon {
		t.Fatalf("execute request mode=%q actor=%d confirmation=%#v", cleanup.executeMode, cleanup.executeActorID, cleanup.confirmation)
	}
}

func TestBeginDeletionKeepsEngineWhenCleanupFails(t *testing.T) {
	db := newEngineServiceTestDB(t)
	repo := repository.NewEngineRepository(db)
	tenantID := uint(7)
	engine := createDeletionTestEngine(t, repo, tenantID)
	impact := deletionTestImpact(t, events.CleanupImpactWillDisable, "transfer_task:9")
	cleanup := &engineDeletionCleanupStub{
		assessmentTaskIDs:  []string{"assessment-1", "validation-failed"},
		assessmentStatuses: []string{"success", "failed"},
		assessmentImpacts:  []events.CleanupImpactData{impact, impact},
	}
	service := NewEngineService(repo, nil, nil)
	service.cleanup = cleanup
	cleanup.repo = repo
	assessmentID, err := service.CreateDeletionAssessment(context.Background(), uuid.NewString(), engine.ID, tenantID, 42, models.ExternalArtifactPolicyDelete)
	if err != nil {
		t.Fatalf("CreateDeletionAssessment() error = %v", err)
	}
	if _, err := service.BeginDeletion(context.Background(), engine.ID, tenantID, 42, &models.EngineDeleteRequest{
		Version:                engine.Version,
		AssessmentID:           assessmentID,
		ConfirmationToken:      engine.Name,
		ExternalArtifactPolicy: models.ExternalArtifactPolicyDelete,
	}); err != nil {
		t.Fatalf("BeginDeletion() error = %v", err)
	}
	service.continueDeletion(context.Background(), engine.ID, "validation-failed")
	stored, err := repo.GetByID(engine.ID)
	if err != nil {
		t.Fatalf("engine deleted after failed cleanup: %v", err)
	}
	if stored.DeletionError != "cleanup_scan_incomplete_or_failed" || stored.LifecycleState != models.EngineLifecycleDeleting {
		t.Fatalf("cleanup failure was not persisted: %#v", stored)
	}
	if pending, err := repo.ListDeleting(context.Background(), 0); err != nil || len(pending) != 0 {
		t.Fatalf("failed cleanup should not be resumed: count=%d error=%v", len(pending), err)
	}
}

type engineDeletionCleanupStub struct {
	repo               *repository.EngineRepository
	assessmentTaskIDs  []string
	assessmentStatuses []string
	assessmentImpacts  []events.CleanupImpactData
	assessmentContexts []map[string]interface{}
	assessmentTasks    map[string]*engineCleanupState
	executeTaskID      string
	executeStatus      string
	executeMode        string
	executeActorID     uint
	confirmation       CleanupExecuteConfirmation
}

func (s *engineDeletionCleanupStub) CreateEngineDeletionAssessment(_ context.Context, _ string, tenant, actor, engine uint, policy string) (string, error) {
	return s.addAssessment(tenant, actor, engine, models.CleanupEngineConfirmation{Phase: "preflight", ExternalArtifactPolicy: policy})
}
func (s *engineDeletionCleanupStub) addAssessment(tenant, actor, engine uint, confirmation models.CleanupEngineConfirmation) (string, error) {
	index := len(s.assessmentContexts)
	if index >= len(s.assessmentTaskIDs) {
		return "", errors.New("unexpected assessment")
	}
	s.assessmentContexts = append(s.assessmentContexts, map[string]interface{}{"assessment_phase": confirmation.Phase})
	if s.assessmentTasks == nil {
		s.assessmentTasks = map[string]*engineCleanupState{}
	}
	id := s.assessmentTaskIDs[index]
	impact := s.assessmentImpacts[index]
	status := s.assessmentStatuses[index]
	s.assessmentTasks[id] = &engineCleanupState{Task: models.CleanupTask{TaskID: id, Action: events.CleanupActionScan, TenantID: tenant, RequestedBy: actor, CauseEvent: events.CleanupCauseEngineDeleting, Context: events.CleanupContext{EngineID: engine}, ExpectedModules: []string{"develop"}, CreatedAt: time.Now(), Status: status}, Confirmation: confirmation, Cutoff: &models.CleanupCutoff{Status: status, Receipts: []execution.CleanupReceipt{{Module: "develop", Status: events.CleanupResultSuccess, Impact: impact.Summary, ImpactDigest: impact.Digest, Summary: events.CleanupResultSummary{RiskLevel: "low"}}}}}
	return id, nil
}
func (s *engineDeletionCleanupStub) BeginEngineCleanup(_ context.Context, engine *models.Engine, assessment, digest string) error {
	id, err := s.addAssessment(*engine.TenantID, *engine.DeletionRequestedBy, engine.ID, models.CleanupEngineConfirmation{Phase: "validation", ExternalArtifactPolicy: engine.ExternalArtifactPolicy, AssessmentID: assessment, ImpactDigest: digest})
	if err != nil {
		return err
	}
	engine.DeletionScanTaskID = &id
	return s.repo.Update(engine)
}
func (s *engineDeletionCleanupStub) engineStatus(_ context.Context, id string, _, _, _ uint) (*engineCleanupState, error) {
	if status, ok := s.assessmentTasks[id]; ok {
		return status, nil
	}
	base := s.assessmentTasks[s.assessmentTaskIDs[1]]
	copy := *base
	copy.Task.Status = s.executeStatus
	copy.Cutoff = &models.CleanupCutoff{Status: s.executeStatus, Receipts: base.Cutoff.Receipts}
	return &copy, nil
}
func (s *engineDeletionCleanupStub) GetTaskStatus(context.Context, string, CleanupReader) (*models.TaskStatusResponse, error) {
	return nil, errors.New("public read is not an internal workflow read")
}
func (s *engineDeletionCleanupStub) createEngineExecute(_ context.Context, engineID uint, scan string) (string, error) {
	engine, err := s.repo.GetByID(engineID)
	if err != nil {
		return "", err
	}
	s.executeMode = events.CleanupModePhysical
	s.executeActorID = *engine.DeletionRequestedBy
	s.confirmation = CleanupExecuteConfirmation{Confirmed: true, ConfirmationToken: "CONFIRM", ExternalArtifactPolicy: engine.ExternalArtifactPolicy}
	engine.DeletionExecuteTaskID = &s.executeTaskID
	if err := s.repo.Update(engine); err != nil {
		return "", err
	}
	return s.executeTaskID, nil
}

func deletionTestImpact(t *testing.T, disposition, stableRef string) events.CleanupImpactData {
	t.Helper()
	impact, err := events.BuildCleanupImpactData([]events.CleanupImpactItem{{
		StableRef: stableRef, Disposition: disposition,
	}}, "/develop/workflow")
	if err != nil {
		t.Fatalf("BuildCleanupImpactData() error = %v", err)
	}
	return impact
}

func newEngineServiceTestRepository(t *testing.T) *repository.EngineRepository {
	t.Helper()
	return repository.NewEngineRepository(newEngineServiceTestDB(t))
}

func newEngineServiceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := newServiceTestDB(t)
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatalf("auto migrate engine: %v", err)
	}
	return db
}

func customRuntimeCapabilities() *models.JSONString {
	return toJSONStringPtr(`{"schema_version":"engine.capabilities/v1","engine_type":"custom_runtime","engine_family":"workflow","compute":{"workflow":{"supported":true,"runtime_api":"addp.workflow/v1","dynamic_operators":true}}}`)
}

func createDeletionTestEngine(t *testing.T, repo *repository.EngineRepository, tenantID uint) *models.Engine {
	t.Helper()
	engine := &models.Engine{
		Name:                   "Deletion Test Engine",
		EngineType:             "custom_runtime",
		EngineOrigin:           "extension",
		TenantID:               &tenantID,
		LifecycleState:         models.EngineLifecycleActive,
		ExternalArtifactPolicy: models.ExternalArtifactPolicyDelete,
		ConnectionInfo:         models.ConnectionInfo{"protocol": "http", "host": "runtime.internal", "port": 8080},
		Capabilities:           customRuntimeCapabilities(),
	}
	if err := repo.Create(engine); err != nil {
		t.Fatalf("create engine: %v", err)
	}
	return engine
}

func TestRuntimeReregistrationRefreshesCapabilitiesWithoutReplacingManagedFacts(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewEngineRepository(db)
	svc := NewEngineService(repo, nil, nil)
	makeRequest := func(writeTypes []string) *models.Engine {
		caps := engineplugin.NewWorkflowCapabilities("custom_runtime", "addp.workflow/v1")
		if writeTypes != nil {
			caps.Compute.Workflow.StorageAccess = &engineplugin.WorkflowStorageAccessCapability{ReadEngineTypes: []string{"minio"}, WriteEngineTypes: writeTypes}
		}
		raw, err := engineplugin.MarshalEngineCapabilities(caps)
		if err != nil {
			t.Fatal(err)
		}
		return &models.Engine{Name: "runtime", Description: "runtime description", EngineType: "custom_runtime", IsBuiltin: true, EngineOrigin: "extension", ConnectionInfo: models.ConnectionInfo{"protocol": "http", "host": "localhost", "port": 18098}, Capabilities: toJSONStringPtr(raw), LifecycleState: models.EngineLifecycleActive}
	}
	first, created, err := svc.CreateEngine(makeRequest(nil))
	if err != nil || !created {
		t.Fatalf("create: %v created=%v", err, created)
	}
	if err := db.Model(&models.Engine{}).Where("id = ?", first.ID).Updates(map[string]interface{}{"name": "managed name", "description": "managed description", "lifecycle_state": models.EngineLifecycleDisabled, "connection_status": models.EngineConnectionOffline}).Error; err != nil {
		t.Fatal(err)
	}
	second, created, err := svc.CreateEngine(makeRequest([]string{"postgresql", "minio"}))
	if err != nil || created || second.ID != first.ID {
		t.Fatalf("refresh: %v created=%v id=%d", err, created, second.ID)
	}
	stored, err := repo.GetByID(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Name != "managed name" || stored.Description != "managed description" || stored.LifecycleState != models.EngineLifecycleDisabled || stored.ConnectionStatus != models.EngineConnectionOffline {
		t.Fatalf("managed facts changed: %+v", stored)
	}
	parsed, err := engineplugin.ParseEngineCapabilities(string(*stored.Capabilities))
	if err != nil || !parsed.Compute.Workflow.StorageAccess.Supports("postgresql", "write") {
		t.Fatalf("new declaration missing: %v %v", err, stored.Capabilities)
	}
	version := stored.Version
	repeated, created, err := svc.CreateEngine(makeRequest([]string{"postgresql", "minio"}))
	if err != nil || created || repeated.Version != version {
		t.Fatalf("unchanged declaration changed version: %v", err)
	}
	removed, _, err := svc.CreateEngine(makeRequest([]string{}))
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ = engineplugin.ParseEngineCapabilities(string(*removed.Capabilities))
	if parsed.Compute.Workflow.StorageAccess.Supports("postgresql", "write") || removed.ID != first.ID {
		t.Fatal("removed connector survived refresh")
	}
	malformed := makeRequest([]string{"minio"})
	malformed.Capabilities = toJSONStringPtr(`{"schema_version":"engine.capabilities/v1","engine_type":"custom_runtime","engine_family":"workflow","compute":{"workflow":{"supported":true,"runtime_api":"addp.workflow/v1","storage_access":{"read_engine_types":[]}}}}`)
	if _, _, err := svc.CreateEngine(malformed); err == nil {
		t.Fatal("invalid declaration accepted during reregistration")
	}
	afterInvalid, _ := repo.GetByID(first.ID)
	if afterInvalid.Version != removed.Version {
		t.Fatal("rejected declaration changed instance")
	}
	// A stale capabilities writer cannot undo concurrent administrator changes.
	stale := *afterInvalid
	if err := repo.Update(afterInvalid); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateCapabilities(&stale); !errors.Is(err, repository.ErrEngineVersionConflict) {
		t.Fatalf("stale write accepted: %v", err)
	}
}

func TestSourceConnectionVersionTracksCredentialChanges(t *testing.T) {
	repo := newEngineServiceTestRepository(t)
	service := NewEngineService(repo, nil, nil)
	const tenant = 7
	created, _, err := service.Create(&models.EngineCreateRequest{
		Name: "Version test", EngineType: "custom_runtime", EngineOrigin: "extension", Capabilities: customRuntimeCapabilities(),
		ConnectionInfo: models.ConnectionInfo{"protocol": "http", "host": "runtime.internal", "port": 8080, "user": "reader", "password": "original"},
	}, 42, tenant)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := repo.GetByID(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateCapabilities(stored); err != nil {
		t.Fatal(err)
	}
	name := "Renamed"
	desc := "metadata"
	version := stored.Version
	for _, edit := range []struct {
		password string
		want     int64
	}{
		{"original", created.Version}, {"rotated", version + 2}, {"rotated", version + 2}, {"original", version + 4},
	} {
		patch := models.ConnectionInfo{"password": edit.password}
		current, err := service.Update(created.ID, tenant, &models.EngineUpdateRequest{Version: version, Name: &name, Description: &desc, ConnectionInfo: &patch})
		if err != nil {
			t.Fatal(err)
		}
		descriptor, err := service.GetRuntimeDescriptor(created.ID, tenant)
		if err != nil {
			t.Fatal(err)
		}
		if current.Version != version+1 || current.ConnectionVersion != edit.want || descriptor.ConnectionVersion != edit.want {
			t.Fatalf("registration %d connection %d descriptor %d want %d", current.Version, current.ConnectionVersion, descriptor.ConnectionVersion, edit.want)
		}
		version = current.Version
	}
}

func TestUpdateEngineCredentialsAfterJSONBAddressRoundTrip(t *testing.T) {
	repo := newEngineServiceTestRepository(t)
	service := NewEngineService(repo, nil, nil)
	tenantID, actorID := uint(7), uint(42)
	original := models.ConnectionInfo{"protocol": "http", "host": "runtime.internal", "port": 8080, "user": "sysdba"}
	created, _, err := service.Create(&models.EngineCreateRequest{
		Name: "Runtime JSONB", EngineType: "custom_runtime", EngineOrigin: "extension",
		ConnectionInfo: original, Capabilities: customRuntimeCapabilities(),
	}, actorID, tenantID)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := repo.GetByID(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	// PostgreSQL JSONB returns its own key order and whitespace, not json.Marshal's text.
	stored.IdentityKey = models.JSONString(`{"host": "runtime.internal", "port": "8080", "protocol": "http"}`)
	stored.ConnectionStatus = models.EngineConnectionOnline
	if err := repo.Update(stored); err != nil {
		t.Fatal(err)
	}
	rotated := models.ConnectionInfo{"protocol": "http", "host": "runtime.internal", "port": 8080, "user": "business"}
	updated, err := service.Update(created.ID, tenantID, &models.EngineUpdateRequest{Version: stored.Version, ConnectionInfo: &rotated})
	if err != nil {
		t.Fatalf("same JSONB address with different credentials must not require relocation confirmation: %v", err)
	}
	if updated.ID != created.ID || updated.ConnectionStatus != models.EngineConnectionOnline || updated.ConnectionInfo["user"] != "business" {
		t.Fatalf("credential update changed engine identity/observation or lost new user: %#v", updated)
	}
	moved := models.ConnectionInfo{"protocol": "http", "host": "runtime.internal", "port": 8081, "user": "business"}
	if _, err := service.Update(created.ID, tenantID, &models.EngineUpdateRequest{Version: updated.Version, ConnectionInfo: &moved}); !errors.Is(err, ErrEngineRelocationUnconfirmed) {
		t.Fatalf("real address move still requires confirmation: %v", err)
	}
}

func TestConnectionIdentityJSONBComparisonRejectsMalformedKeys(t *testing.T) {
	valid := models.JSONString(`{"host":"runtime.internal","port":"8080"}`)
	for _, invalid := range []models.JSONString{"", "null", "{}", "[]", `{"port":8080}`, "invalid"} {
		if same, err := sameConnectionIdentityKey(invalid, valid); err == nil || same {
			t.Fatalf("invalid stored address %q was accepted", invalid)
		}
		if same, err := sameConnectionIdentityKey(valid, invalid); err == nil || same {
			t.Fatalf("invalid proposed address %q was accepted", invalid)
		}
	}
}

func TestConnectionSpecRemovalDoesNotExposeOrReintroduceOldFields(t *testing.T) {
	svc := NewEngineService(&repository.EngineRepository{}, nil, nil)
	original := models.ConnectionInfo{"host": "localhost", "port": 11000, "database": "default", "username": "spark", "password": "historical-secret-ciphertext", "master_port": 7077}
	masked := svc.maskSensitiveFields("spark", original)
	if len(masked) != 2 || masked["host"] != "localhost" || masked["port"] != 11000 {
		t.Fatal("public connection must project only declared fields without changing the actual endpoint")
	}
	updated := models.ConnectionInfo{"port": 7077, "web_ui_url": "http://localhost:18088"}
	merged := svc.mergePlainConnectionInfo("spark", original, updated)
	if len(merged) != 3 || merged["port"] != 7077 || merged["host"] != "localhost" {
		t.Fatal("explicit update reintroduced removed fields")
	}
	registered, err := engineplugin.Get("spark")
	if err != nil {
		t.Fatal(err)
	}
	if err := registered.ValidateConnectionInfo(engineplugin.ConnectionInfo(merged)); err != nil {
		t.Fatal(err)
	}
	// Explicit invalid submissions must not be silently dropped.
	updated["password"] = "new-invalid-secret"
	rejected := svc.mergePlainConnectionInfo("spark", original, updated)
	if registered.ValidateConnectionInfo(engineplugin.ConnectionInfo(rejected)) == nil {
		t.Fatal("invalid submitted field was silently accepted")
	}
	if original["password"] != "historical-secret-ciphertext" || len(original) != 6 {
		t.Fatal("read or merge changed stored configuration")
	}
}

func TestNativeServingVisibleAcrossTenantsAndImmutableToTenants(t *testing.T) {
	repo := newEngineServiceTestRepository(t)
	s := NewEngineService(repo, nil, nil)
	engine := &models.Engine{
		Name: "ADDP Native Serving", EngineType: "native_serving", EngineOrigin: "extension",
		IsBuiltin: true, LifecycleState: models.EngineLifecycleActive, ConnectionStatus: "online",
	}
	if err := repo.Create(engine); err != nil {
		t.Fatal(err)
	}
	disabled := models.EngineLifecycleDisabled
	for _, tenant := range []uint{7, 8} {
		if _, err := s.GetRuntimeDescriptor(engine.ID, tenant); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Update(engine.ID, tenant, &models.EngineUpdateRequest{Version: 1, LifecycleState: &disabled}); !errors.Is(err, ErrResourceForbidden) {
			t.Fatalf("tenant %d update: %v", tenant, err)
		}
		if _, _, err := s.Create(&models.EngineCreateRequest{EngineType: "native_serving"}, 1, tenant); !errors.Is(err, ErrResourceForbidden) {
			t.Fatalf("tenant %d create: %v", tenant, err)
		}
	}
	stored, err := repo.GetByID(engine.ID)
	if err != nil || stored.LifecycleState != models.EngineLifecycleActive || stored.Version != engine.Version {
		t.Fatalf("shared state after tenant update: %#v, %v", stored, err)
	}
}

func TestProjectIServerRegistration(t *testing.T) {
	repo := newEngineServiceTestRepository(t)
	s := NewEngineService(repo, []byte("0123456789abcdef0123456789abcdef"), nil)
	req := &models.EngineCreateRequest{Name: "Project maps", EngineType: "supermap_iserver", EngineOrigin: "general",
		ConnectionInfo: models.ConnectionInfo{"base_url": "https://gis.example/Maps", "user": "publisher", "password": "test-secret"}}
	if _, _, err := s.Create(req, 1, 7); err == nil {
		t.Fatal("registration accepted a missing private publication role")
	}
	req.ConnectionInfo["publication_role"] = "addp_private"
	entry, created, err := s.Create(req, 1, 7)
	if err != nil || !created {
		t.Fatalf("register: %v", err)
	}
	stored, err := repo.GetByID(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if entry.ConnectionInfo["password"] == "test-secret" || stored.ConnectionInfo["password"] == "test-secret" || stored.TenantID == nil || *stored.TenantID != 7 || stored.IsBuiltin {
		t.Fatal("project registration exposed the credential or lost the tenant")
	}
	if !matchesCapabilityGroup(stored.Capabilities, map[string]struct{}{"serving": {}}) || matchesCapabilityGroup(stored.Capabilities, map[string]struct{}{"storage": {}, "compute": {}}) {
		t.Fatal("iServer was not classified as a serving engine")
	}
	for _, client := range []string{"addp-service", "addp-meta", "addp-develop", ""} {
		detail, err := s.GetForServiceDetail(t.Context(), entry.ID, 7, client)
		if err != nil || (detail.ConnectionInfo["password"] == "test-secret") != (client == "addp-service") {
			t.Fatalf("unexpected iServer credential visibility for %q: %v", client, err)
		}
	}
	for _, password := range []string{"", "******", "new-account-password"} {
		override := models.ConnectionInfo{"base_url": "https://replacement.example/iserver"}
		if password != "" {
			override["password"] = password
		}
		target, err := s.BuildConnectionTestEngine(entry.ID, 7, &override)
		if err != nil {
			t.Fatal(err)
		}
		got := target.ConnectionInfo["password"]
		if password == "new-account-password" && got != password || password != "new-account-password" && got != nil {
			t.Fatal("replacement endpoint did not require its own credential")
		}
	}
	req.ConnectionInfo["base_url"] = "https://GIS.example/Maps/"
	again, created, err := s.Create(req, 1, 7)
	if err != nil || created || again.ID != entry.ID {
		t.Fatal("same iServer registered twice", err)
	}
	if _, err := s.CreateInternal(req, 7, nil); !errors.Is(err, ErrResourceForbidden) {
		t.Fatal("internal registration accepted project iServer", err)
	}
}

func TestProjectPostGISServingEngineRegistration(t *testing.T) {
	for _, tc := range []struct {
		kind, credentialKey, credential string
		connection                      models.ConnectionInfo
	}{
		{"geoserver", "password", "geo-secret", models.ConnectionInfo{"base_url": "https://gis.example/geoserver",
			"user": "publisher", "password": "geo-secret", "workspace": "managed", "datastore": "postgis",
			"source_engine_id": "2", "datastore_host": "postgis.internal", "datastore_port": "5432"}},
		{"mapserver", "token", "mapserver-fixture-token-0123456789", models.ConnectionInfo{"base_url": "https://maps.example",
			"token": "mapserver-fixture-token-0123456789", "source_engine_id": "2", "reader": "map_reader"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			registry := NewEngineService(newEngineServiceTestRepository(t), []byte("0123456789abcdef0123456789abcdef"), nil)
			request := &models.EngineCreateRequest{Name: tc.kind, EngineType: tc.kind, EngineOrigin: "general", ConnectionInfo: tc.connection}
			engine, created, err := registry.Create(request, 1, 7)
			if err != nil || !created || engine.ConnectionInfo[tc.credentialKey] == tc.credential {
				t.Fatalf("registry did not create a masked tenant engine: %v", err)
			}
			for _, caller := range []string{"addp-service", "addp-meta", "addp-develop"} {
				detail, err := registry.GetForServiceDetail(t.Context(), engine.ID, 7, caller)
				if err != nil || (detail.ConnectionInfo[tc.credentialKey] == tc.credential) != (caller == "addp-service") {
					t.Fatalf("engine credential visibility for %q: %v", caller, err)
				}
			}
			if _, err := registry.GetForExecution(engine.ID, 7); !errors.Is(err, ErrResourceForbidden) {
				t.Fatalf("serving engine entered a source execution path: %v", err)
			}
		})
	}
}

func TestTrinoGeneralRegistrationProjectsOnlyComputeQuery(t *testing.T) {
	registry := NewEngineService(newEngineServiceTestRepository(t), nil, nil)
	req := &models.EngineCreateRequest{
		Name: "Business Trino", EngineType: "trino",
		ConnectionInfo: models.ConnectionInfo{"host": "trino.internal", "port": 8443, "protocol": "https"},
	}
	req.ConnectionInfo["certificate_sha256"] = "caller-supplied"
	if _, _, err := registry.Create(req, 9, 7); err == nil {
		t.Fatal("registration accepted caller-supplied trust material")
	}
	delete(req.ConnectionInfo, "certificate_sha256")
	engine, created, err := registry.Create(req, 9, 7)
	if err != nil || !created {
		t.Fatalf("register Trino: created=%t error=%v", created, err)
	}
	descriptor, err := registry.GetRuntimeDescriptor(engine.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	want := models.EngineRuntimeEndpoint{Protocol: "https", Host: "trino.internal", Port: 8443}
	if descriptor.RuntimeEndpoint == nil || *descriptor.RuntimeEndpoint != want || descriptor.Version != 1 {
		t.Fatalf("unexpected Trino descriptor: %+v", descriptor)
	}
	if !selection.SupportsComputeEntrypoint(descriptor.AsEngine(), "query") ||
		selection.HasStorageCapability(descriptor.AsEngine()) ||
		selection.SupportsComputeEntrypoint(descriptor.AsEngine(), "workflow") {
		t.Fatalf("unexpected capabilities: %s", *descriptor.Capabilities)
	}
}

func TestAIWorkflowRegistrationRequiresOnlyDynamicWorkflowCapabilities(t *testing.T) {
	service := &EngineService{}
	validate := func(caps engineplugin.EngineCapabilities) error {
		t.Helper()
		raw, err := json.Marshal(caps)
		if err != nil {
			t.Fatal(err)
		}
		return service.ValidateSystemEngineRegistration("ai_workflow", toJSONStringPtr(string(raw)))
	}
	caps := engineplugin.NewWorkflowCapabilities("ai_workflow", engineplugin.WorkflowRuntimeAPIAddpV1)
	if err := validate(caps); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*engineplugin.EngineCapabilities){
		"different type": func(c *engineplugin.EngineCapabilities) { c.EngineType = "spark_workflow" },
		"inference": func(c *engineplugin.EngineCapabilities) {
			c.Compute.Inference = &engineplugin.InferenceCapability{Supported: true}
		},
		"query": func(c *engineplugin.EngineCapabilities) {
			c.Compute.Query = &engineplugin.QueryCapability{Supported: true}
		},
		"missing":  func(c *engineplugin.EngineCapabilities) { c.Compute.Workflow = nil },
		"static":   func(c *engineplugin.EngineCapabilities) { c.Compute.Workflow.DynamicOperators = false },
		"protocol": func(c *engineplugin.EngineCapabilities) { c.Compute.Workflow.RuntimeAPI = "other/v1" },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := engineplugin.NewWorkflowCapabilities("ai_workflow", engineplugin.WorkflowRuntimeAPIAddpV1)
			change(&candidate)
			if validate(candidate) == nil {
				t.Fatal("unexpected AI Workflow capability accepted")
			}
		})
	}
}

func TestManagedModel3DDescriptorRequiresPlatformRegistration(t *testing.T) {
	svc := NewEngineService(nil, nil, nil)
	tenant := uint(7)
	caps := models.JSONString(`{"schema_version":"engine.capabilities/v1","engine_type":"model3d_workflow","engine_family":"workflow","compute":{"workflow":{"supported":true,"runtime_api":"addp.workflow/v1","dynamic_operators":true}}}`)
	engine := models.Engine{ID: 7, IsBuiltin: true, RuntimeRegistrar: "addp-model3d", EngineType: "model3d_workflow", Capabilities: &caps, ConnectionInfo: models.ConnectionInfo{"host": "model.internal", "port": 8100}}
	for _, tc := range []struct {
		name  string
		alter func(*models.Engine)
	}{
		{"platform", nil},
		{"foreign registrar", func(e *models.Engine) { e.RuntimeRegistrar = "addp-geopython" }},
		{"tenant", func(e *models.Engine) { e.TenantID = &tenant }},
		{"custom", func(e *models.Engine) { e.IsBuiltin = false }},
		{"unregistered", func(e *models.Engine) { e.RuntimeRegistrar = "" }},
	} {
		e := engine
		if tc.alter != nil {
			tc.alter(&e)
		}
		d, err := svc.buildRuntimeDescriptor(&e)
		if err != nil || d.ManagedModel3D != (tc.alter == nil) || d.RuntimeEndpoint == nil {
			t.Fatalf("%s: %+v %v", tc.name, d, err)
		}
		raw, err := json.Marshal(d)
		if err != nil || strings.Contains(string(raw), "addp-model3d") {
			t.Error("registrar leaked")
		}
	}
}
