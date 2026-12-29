package preview

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/workflowaccess"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/manager/internal/engineaccess"
	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/objectcontent"
	"github.com/addp/manager/internal/repository"
	"github.com/addp/manager/internal/resourceutil"
)

type namedPreviewProvider struct {
	name string
}

type previewRuntimeTokenSource struct{}

type previewWorkflowRuntimePlugin struct {
	engineType string
	operators  []plugin.OperatorDescriptor
}

func (p *previewWorkflowRuntimePlugin) Type() string         { return p.engineType }
func (p *previewWorkflowRuntimePlugin) DisplayName() string  { return p.engineType }
func (p *previewWorkflowRuntimePlugin) EngineOrigin() string { return "extension" }
func (p *previewWorkflowRuntimePlugin) TestConnection(context.Context, plugin.ConnectionInfo) error {
	return nil
}
func (p *previewWorkflowRuntimePlugin) ValidateConnectionInfo(plugin.ConnectionInfo) error {
	return nil
}
func (p *previewWorkflowRuntimePlugin) DefaultPort() int          { return 0 }
func (p *previewWorkflowRuntimePlugin) RequiredFields() []string  { return nil }
func (p *previewWorkflowRuntimePlugin) SensitiveFields() []string { return nil }
func (p *previewWorkflowRuntimePlugin) Capabilities() plugin.EngineCapabilities {
	return plugin.NewWorkflowCapabilities(p.engineType, plugin.WorkflowRuntimeAPIAddpV1)
}
func (p *previewWorkflowRuntimePlugin) RuntimeEndpoint(context.Context, plugin.ConnectionInfo) (string, error) {
	return "http://preview-runtime", nil
}
func (p *previewWorkflowRuntimePlugin) ListOperators(context.Context, plugin.ConnectionInfo) ([]plugin.OperatorDescriptor, error) {
	return append([]plugin.OperatorDescriptor(nil), p.operators...), nil
}
func (p *previewWorkflowRuntimePlugin) ExecuteWorkflow(context.Context, plugin.ConnectionInfo, plugin.WorkflowExecuteRequest) (*plugin.WorkflowExecuteResult, error) {
	return nil, fmt.Errorf("unexpected workflow execution")
}
func (p *previewWorkflowRuntimePlugin) InvokeOperator(context.Context, plugin.ConnectionInfo, string, plugin.OperatorInvokeRequest) (*plugin.OperatorInvokeResult, error) {
	return nil, fmt.Errorf("unexpected operator invocation")
}
func (p *previewWorkflowRuntimePlugin) GetExecutionStatus(context.Context, plugin.ConnectionInfo, string) (*plugin.WorkflowExecutionStatus, error) {
	return nil, fmt.Errorf("unexpected execution status request")
}

type previewRuntimeDescriptorClient struct {
	descriptors []commonModels.EngineRuntimeDescriptor
}

func (c previewRuntimeDescriptorClient) ListEngineRuntimeDescriptors(context.Context) ([]commonModels.EngineRuntimeDescriptor, error) {
	return append([]commonModels.EngineRuntimeDescriptor(nil), c.descriptors...), nil
}

func (previewRuntimeTokenSource) Token(_ context.Context, tenantID uint) (string, error) {
	if tenantID != 7 {
		return "", fmt.Errorf("unexpected tenant id %d", tenantID)
	}
	return "tenant-runtime-token", nil
}

func (previewRuntimeTokenSource) PlatformToken(context.Context) (string, error) {
	return "platform-runtime-token", nil
}

func (p namedPreviewProvider) Name() string { return p.name }
func (p namedPreviewProvider) Preview(context.Context, *PreviewRequest) (*models.TablePreview, error) {
	return &models.TablePreview{
		Mode:     PreviewModeTable,
		Columns:  []string{"id"},
		Rows:     []map[string]interface{}{{"id": 1}},
		Total:    models.ExactPreviewTotal(1),
		Page:     1,
		PageSize: 20,
	}, nil
}

type previewRoutingModelPlugin struct {
	model plugin.EngineCatalogModelSpec
}

func (p *previewRoutingModelPlugin) Type() string         { return "preview-routing-model" }
func (p *previewRoutingModelPlugin) DisplayName() string  { return "preview-routing-model" }
func (p *previewRoutingModelPlugin) EngineOrigin() string { return "general" }
func (p *previewRoutingModelPlugin) TestConnection(context.Context, plugin.ConnectionInfo) error {
	return nil
}
func (p *previewRoutingModelPlugin) ValidateConnectionInfo(plugin.ConnectionInfo) error {
	return nil
}
func (p *previewRoutingModelPlugin) DefaultPort() int          { return 0 }
func (p *previewRoutingModelPlugin) RequiredFields() []string  { return nil }
func (p *previewRoutingModelPlugin) SensitiveFields() []string { return nil }
func (p *previewRoutingModelPlugin) Capabilities() plugin.EngineCapabilities {
	return plugin.EngineCapabilities{SchemaVersion: plugin.CapabilitiesSchemaVersion, EngineType: p.Type()}
}
func (p *previewRoutingModelPlugin) EngineCatalogModel() plugin.EngineCatalogModelSpec {
	return p.model
}

func registerPreviewRoutingModelPlugin(t *testing.T, model plugin.EngineCatalogModelSpec) {
	t.Helper()
	const engineType = "preview-routing-model"
	previous, err := plugin.Get(engineType)
	plugin.Register(&previewRoutingModelPlugin{model: model})
	t.Cleanup(func() {
		if err == nil {
			plugin.Register(previous)
			return
		}
		plugin.Unregister(engineType)
	})
}

func TestLoadPreviewPluginsRegistersBuiltinDefaultsWithoutFiles(t *testing.T) {
	registry := NewPreviewRegistry()
	repo := &repository.MetadataRepository{}
	LoadPreviewPlugins(registry, repo, nil, objectcontent.NewObjectContentRegistry(), "")

	for _, name := range []string{
		"builtin:database-table",
		"builtin:document-record-set",
		"builtin:graph",
		"builtin:event-stream-topic",
		"builtin:key-value",
		"builtin:scope-table",
		"builtin:container-child",
		"builtin:ref-file",
		"builtin:file-table",
		"builtin:object-catalog",
		"builtin:file-catalog",
		"builtin:schema-node",
	} {
		if _, err := registry.GetByName(name); err != nil {
			t.Fatalf("expected default provider %s: %v", name, err)
		}
	}
}

func TestProviderNamesForMetaRoutesTopicToEventStreamProvider(t *testing.T) {
	req := &PreviewResolverRequest{
		Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{
			"item": map[string]interface{}{"layout": "single", "data_type": "unknown"},
		}},
		ItemType: "topic",
	}
	names := providerNamesForMeta(req, &PreviewRequest{ItemType: "topic"})
	if len(names) != 1 || names[0] != "builtin:event-stream-topic" {
		t.Fatalf("provider names = %#v, want event stream topic provider", names)
	}
	if !isPreviewItemType("topic") {
		t.Fatal("topic must be recognized as preview item type")
	}
}

func TestExternalRuntimeFormatRoutesFileToRuntimeTableProvider(t *testing.T) {
	attrs := map[string]interface{}{
		"item": map[string]interface{}{
			"data_type": "table",
			"format":    "well_log_las",
			"layout":    "single",
			"format_plugin": map[string]interface{}{
				"id":      "geology.well-log-las",
				"version": "1.0.0",
			},
		},
	}
	req := &PreviewResolverRequest{ItemType: "file", Metadata: &commonModels.MetaNode{Attributes: attrs}}
	providerReq := &PreviewRequest{ItemType: "file", Table: "well-log-las-validation.las", Engine: &models.Engine{EngineType: "nfs"}, Attributes: attrs}
	if got := formatTypeFromMetaAttributes(attrs); got != "well_log_las" {
		t.Fatalf("format = %q, want external format identity", got)
	}
	if got := providerNamesForMeta(req, providerReq); !reflect.DeepEqual(got, []string{"builtin:file-table"}) {
		t.Fatalf("provider names = %v, want runtime file table", got)
	}
}

func TestPreviewFromURIWithBasicItemDoesNotSubmitDeepScanRun(t *testing.T) {
	registerPreviewRoutingModelPlugin(t, plugin.TabularCatalogModel(plugin.EngineCatalogTermSchema))
	scanRunCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/system/engines/26":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":26,"tenant_id":1,"name":"preview","engine_type":"preview-routing-model","connection_info":{},"lifecycle_state":"active","connection_status":"online"}`))
		case "/api/v1/meta/items/1831":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":1831,"tenant_id":1,"engine_id":26,"node_id":7,"item_type":"table","name":"users","full_name":"public.users","scanned_depth":"basic","attributes":{"item":{"data_type":"table","layout":"single"}}}`))
		case "/api/v1/meta/scan/run/manual":
			scanRunCalled = true
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	registry := NewPreviewRegistry()
	registry.Register(namedPreviewProvider{name: "builtin:database-table"})
	resolver := NewPreviewResolver(
		registry,
		client.NewSystemClient(server.URL, client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) {
			return "addp_at_test_service_token", nil
		})),
		client.NewMetaClient(server.URL, client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) {
			return "test-token", nil
		})),
	)
	tenantID := uint(1)
	result, err := resolver.PreviewFromURI(
		context.Background(),
		"addp://engine/26/path/public/users?type=table&item_id=1831",
		1,
		20,
		"",
		&tenantID,
	)
	if err != nil {
		t.Fatalf("PreviewFromURI() error = %v", err)
	}
	if scanRunCalled {
		t.Fatal("preview should not submit Meta deep scan run")
	}
	preview, ok := result.Data.(*models.TablePreview)
	if !ok {
		t.Fatalf("result.Data = %T, want *models.TablePreview", result.Data)
	}
	if len(preview.Advisories) != 1 || preview.Advisories[0].Code != "item_refresh_recommended" {
		t.Fatalf("Advisories = %#v, want item refresh recommendation", preview.Advisories)
	}
	if result.Metadata == nil || result.Metadata.ScannedDepth != "basic" {
		t.Fatalf("metadata scanned depth = %#v, want basic", result.Metadata)
	}
}

func TestResolvePreviewRequestRejectsOfflineEngineBeforeMetaLookup(t *testing.T) {
	metaCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/system/engines/26":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":26,"tenant_id":1,"name":"offline","engine_type":"postgresql","connection_info":{},"lifecycle_state":"active","connection_status":"offline"}`))
		default:
			metaCalled = true
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	resolver := NewPreviewResolver(
		NewPreviewRegistry(),
		client.NewSystemClient(server.URL, client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) {
			return "system-token", nil
		})),
		client.NewMetaClient(server.URL, client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) {
			return "meta-token", nil
		})),
	)
	tenantID := uint(1)
	_, err := resolver.ResolveRequestFromURIWithSelection(
		t.Context(),
		"addp://engine/26/path/public/users?type=table&item_id=1831",
		1, 20, "", "", "", plugin.GraphSampleFilter{}, &tenantID,
	)
	if !errors.Is(err, engineaccess.ErrUnavailable) {
		t.Fatalf("ResolveRequestFromURIWithSelection() error = %v, want ErrUnavailable", err)
	}
	if metaCalled {
		t.Fatal("offline engine must be rejected before looking up Meta")
	}
}

func TestPGPreviewDoesNotTreatMetaOutageAsMissingScan(t *testing.T) {
	for _, status := range []int{404, 403, 503} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/api/v1/system/engines/26" {
				_, _ = w.Write([]byte(`{"id":26,"tenant_id":1,"engine_type":"postgresql","connection_info":{},"lifecycle_state":"active","connection_status":"online"}`))
				return
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"private-dependency-body"}`))
		}))
		resolver := NewPreviewResolver(NewPreviewRegistry(),
			client.NewSystemClient(server.URL, client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) { return "system-token", nil })),
			client.NewMetaClient(server.URL, client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) { return "meta-token", nil })))
		tenant := uint(1)
		for _, locator := range []string{
			"addp://engine/26/path/public/users?type=table", "addp://engine/26/path/public/users?type=table&item_id=1831",
			"addp://engine/26/path/public?type=schema", "addp://engine/26/path/public?type=schema&node_id=1830",
		} {
			_, err := resolver.ResolveRequestFromURIWithSelection(t.Context(), locator,
				1, 20, "", "", "", plugin.GraphSampleFilter{}, &tenant)
			if err == nil || errors.Is(err, ErrPreviewRequiresScannedMeta) != (status == 404) ||
				errors.Is(err, ErrPreviewMetadataUnavailable) != (status != 404) {
				t.Fatalf("Meta HTTP %d incorrectly classified as missing scan: %v", status, err)
			}
		}
		server.Close()
	}
}

func TestPreviewResolverScopesRuntimeDescriptorListClientByTenant(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tenant-runtime-token" {
			t.Fatalf("runtime descriptor authorization = %q, want tenant token", got)
		}
		if r.URL.Path != "/api/v1/system/runtime/engine-descriptors" {
			t.Fatalf("runtime descriptor path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":9,"lifecycle_state":"active"}],"total":1,"page":1,"page_size":100}`))
	}))
	defer server.Close()

	runtime := client.NewSystemServiceClient(server.URL, previewRuntimeTokenSource{}, server.Client())
	resolver := NewPreviewResolver(NewPreviewRegistry(), nil, nil, runtime)
	tenantID := uint(7)
	scoped := resolver.runtimeDescriptorListClientForTenant(&tenantID)
	if scoped == nil {
		t.Fatal("scoped runtime descriptor client is nil")
	}
	if descriptors, err := scoped.ListEngineRuntimeDescriptors(t.Context()); err != nil || len(descriptors) != 1 || descriptors[0].ID != 9 {
		t.Fatalf("scoped runtime descriptor list = %v, %v", descriptors, err)
	}
}

func TestLoadPreviewPluginsCanDisableDefaultProvider(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "preview.json")
	config := []byte(`{"providers":[{"name":"builtin:file-catalog","type":"builtin","builtin":"file-catalog","enabled":false}]}`)
	if err := os.WriteFile(configPath, config, 0o600); err != nil {
		t.Fatalf("write provider config: %v", err)
	}

	registry := NewPreviewRegistry()
	repo := &repository.MetadataRepository{}
	LoadPreviewPlugins(registry, repo, nil, objectcontent.NewObjectContentRegistry(), dir)

	if _, err := registry.GetByName("builtin:file-catalog"); err == nil {
		t.Fatal("expected builtin:file-catalog to be disabled")
	}
	if _, err := registry.GetByName("builtin:file-table"); err != nil {
		t.Fatalf("expected other default providers to remain registered: %v", err)
	}
}

func TestLoadPreviewPluginsUsesFallbackDefaultsWithPreviewConfig(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "preview.json")
	config := []byte(`{"providers":[]}`)
	if err := os.WriteFile(configPath, config, 0o600); err != nil {
		t.Fatalf("write provider config: %v", err)
	}

	registry := NewPreviewRegistry()
	repo := &repository.MetadataRepository{}
	LoadPreviewPlugins(registry, repo, nil, objectcontent.NewObjectContentRegistry(), dir)

	if _, err := registry.GetByName("builtin:file-table"); err != nil {
		t.Fatalf("expected fallback builtin:file-table: %v", err)
	}
	if _, err := registry.GetByName("builtin:object-catalog"); err != nil {
		t.Fatalf("expected fallback builtin:object-catalog: %v", err)
	}
}

func TestLoadPreviewPluginsRejectsLegacyDefaultProvidersField(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "preview.json")
	config := []byte(`{"default_providers":[{"name":"builtin:file-table","type":"builtin","builtin":"file-table"}]}`)
	if err := os.WriteFile(configPath, config, 0o600); err != nil {
		t.Fatalf("write provider config: %v", err)
	}

	registry := NewPreviewRegistry()
	repo := &repository.MetadataRepository{}
	LoadPreviewPlugins(registry, repo, nil, objectcontent.NewObjectContentRegistry(), dir)

	if _, err := registry.GetByName("builtin:file-table"); err == nil {
		t.Fatal("legacy default_providers config should not load fallback or requested provider")
	}
}

func TestLoadPreviewPluginsRejectsContentPluginField(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "preview.json")
	config := []byte(`{"content_plugins":[]}`)
	if err := os.WriteFile(configPath, config, 0o600); err != nil {
		t.Fatalf("write provider config: %v", err)
	}

	registry := NewPreviewRegistry()
	repo := &repository.MetadataRepository{}
	LoadPreviewPlugins(registry, repo, nil, objectcontent.NewObjectContentRegistry(), dir)

	if _, err := registry.GetByName("builtin:file-table"); err == nil {
		t.Fatal("preview config with content_plugins should not load fallback providers")
	}
}

func TestResolveProviderByMetaUsesWholeTableLayout(t *testing.T) {
	registry := NewPreviewRegistry()
	registry.Register(namedPreviewProvider{name: "builtin:scope-table"})
	resolver := NewPreviewResolver(registry, nil, nil)

	req := &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{},
		Engine:  &commonModels.Engine{EngineType: "minio"},
		Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{
			"item": map[string]interface{}{
				"data_type": "table",
				"format":    "parquet",
				"layout":    "whole",
			},
		}},
		ItemType: "table",
	}
	provider, err := resolver.resolveProviderByMeta(req, &PreviewRequest{Engine: &models.Engine{EngineType: "minio"}, Table: "dataset"})
	if err != nil {
		t.Fatalf("resolveProviderByMeta() error = %v", err)
	}
	if provider.Name() != "builtin:scope-table" {
		t.Fatalf("provider = %q, want builtin:scope-table", provider.Name())
	}
}

func TestResolveProviderByMetaDoesNotRouteWholeTableWithoutScopeProvider(t *testing.T) {
	registry := NewPreviewRegistry()
	registry.Register(namedPreviewProvider{name: "builtin:scope-table"})
	resolver := NewPreviewResolver(registry, nil, nil)

	req := &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{},
		Engine:  &commonModels.Engine{EngineType: "minio"},
		Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{
			"item": map[string]interface{}{
				"data_type": "table",
				"format":    "orc",
				"layout":    "whole",
			},
		}},
		ItemType: "table",
	}
	if _, err := resolver.resolveProviderByMeta(req, &PreviewRequest{Engine: &models.Engine{EngineType: "minio"}, Table: "dataset"}); err == nil {
		t.Fatal("expected no provider when format has no scope table implementation")
	}
}

func TestResolveProviderByMetaUsesItemDataTypeAndFormat(t *testing.T) {
	registry := NewPreviewRegistry()
	registry.Register(namedPreviewProvider{name: "builtin:file-table"})
	resolver := NewPreviewResolver(registry, nil, nil)

	req := &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{},
		Engine:  &commonModels.Engine{EngineType: "minio"},
		Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{
			"item": map[string]interface{}{
				"data_type": "table",
				"format":    "json",
			},
		}},
		ItemType: "object",
	}
	provider, err := resolver.resolveProviderByMeta(req, &PreviewRequest{Engine: &models.Engine{EngineType: "minio"}, Table: "roads.geojson"})
	if err != nil {
		t.Fatalf("resolveProviderByMeta() error = %v", err)
	}
	if provider.Name() != "builtin:file-table" {
		t.Fatalf("provider = %q, want builtin:file-table", provider.Name())
	}
}

func TestResolveProviderByMetaUsesFileTableForFileCatalogTableFormat(t *testing.T) {
	registry := NewPreviewRegistry()
	registry.Register(namedPreviewProvider{name: "builtin:file-table"})
	registry.Register(namedPreviewProvider{name: "builtin:file-catalog"})
	resolver := NewPreviewResolver(registry, nil, nil)

	req := &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{},
		Engine:  &commonModels.Engine{EngineType: "nfs"},
		Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{
			"item": map[string]interface{}{
				"data_type": "table",
				"format":    "csv",
				"layout":    "single",
			},
		}},
		ItemType: "file",
	}
	provider, err := resolver.resolveProviderByMeta(req, &PreviewRequest{Engine: &models.Engine{EngineType: "nfs"}, Table: "gis-data/sample.csv"})
	if err != nil {
		t.Fatalf("resolveProviderByMeta() error = %v", err)
	}
	if provider.Name() != "builtin:file-table" {
		t.Fatalf("provider = %q, want builtin:file-table", provider.Name())
	}
}

func TestResolveProviderByMetaUsesDynamicSchemaCollectionForCollectionItem(t *testing.T) {
	registry := NewPreviewRegistry()
	registry.Register(namedPreviewProvider{name: "builtin:document-record-set"})
	resolver := NewPreviewResolver(registry, nil, nil)

	req := &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{},
		Engine:  &commonModels.Engine{EngineType: "mongodb"},
		Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{
			"item": map[string]interface{}{
				"data_type": "table",
				"layout":    "single",
			},
		}},
		ItemType: "collection",
	}
	provider, err := resolver.resolveProviderByMeta(req, &PreviewRequest{Engine: &models.Engine{EngineType: "mongodb"}, Schema: "business", Table: "orders"})
	if err != nil {
		t.Fatalf("resolveProviderByMeta() error = %v", err)
	}
	if provider.Name() != "builtin:document-record-set" {
		t.Fatalf("provider = %q, want builtin:document-record-set", provider.Name())
	}
}

func TestResolveProviderByMetaUsesContainerChildForExcelChild(t *testing.T) {
	registry := NewPreviewRegistry()
	registry.Register(namedPreviewProvider{name: "builtin:container-child"})
	registry.Register(namedPreviewProvider{name: "builtin:object-catalog"})
	resolver := NewPreviewResolver(registry, nil, nil)

	req := &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{},
		Engine:  &commonModels.Engine{EngineType: "minio"},
		Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{
			"item": map[string]interface{}{
				"data_type": "container",
				"format":    "excel",
				"layout":    "single",
			},
		}},
		ItemType:  "object",
		ChildName: "Cities",
	}
	provider, err := resolver.resolveProviderByMeta(req, &PreviewRequest{Engine: &models.Engine{EngineType: "minio"}, Table: "test.xlsx", ChildName: "Cities"})
	if err != nil {
		t.Fatalf("resolveProviderByMeta() error = %v", err)
	}
	if provider.Name() != "builtin:container-child" {
		t.Fatalf("provider = %q, want builtin:container-child", provider.Name())
	}
}

func TestResolveProviderByMetaUsesContainerChildForSQLiteChild(t *testing.T) {
	registry := NewPreviewRegistry()
	registry.Register(namedPreviewProvider{name: "builtin:container-child"})
	registry.Register(namedPreviewProvider{name: "builtin:object-catalog"})
	resolver := NewPreviewResolver(registry, nil, nil)

	req := &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{},
		Engine:  &commonModels.Engine{EngineType: "minio"},
		Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{
			"item": map[string]interface{}{
				"data_type": "container",
				"format":    "sqlite",
				"layout":    "single",
			},
		}},
		ItemType:  "object",
		ChildName: "cities",
	}
	provider, err := resolver.resolveProviderByMeta(req, &PreviewRequest{Engine: &models.Engine{EngineType: "minio"}, Table: "sample.db", ChildName: "cities"})
	if err != nil {
		t.Fatalf("resolveProviderByMeta() error = %v", err)
	}
	if provider.Name() != "builtin:container-child" {
		t.Fatalf("provider = %q, want builtin:container-child", provider.Name())
	}
}

func TestResolveProviderByMetaUsesScopeTableForWholeRuntimeContainerChild(t *testing.T) {
	registry := NewPreviewRegistry()
	registry.Register(namedPreviewProvider{name: "builtin:scope-table"})
	registry.Register(namedPreviewProvider{name: "builtin:container-child"})
	resolver := NewPreviewResolver(registry, nil, nil)

	req := &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{},
		Engine:  &commonModels.Engine{EngineType: "nfs"},
		Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{
			"item": map[string]interface{}{
				"data_type": "container",
				"format":    "filegdb",
				"layout":    "whole",
			},
		}},
		ItemType:  "file",
		ChildName: "PGEO_WGS84_POINTS",
	}
	provider, err := resolver.resolveProviderByMeta(req, &PreviewRequest{
		Engine:    &models.Engine{EngineType: "nfs"},
		Table:     "pgeo_roundtrip.gdb",
		ChildName: "PGEO_WGS84_POINTS",
	})
	if err != nil {
		t.Fatalf("resolveProviderByMeta() error = %v", err)
	}
	if provider.Name() != "builtin:scope-table" {
		t.Fatalf("provider = %q, want builtin:scope-table", provider.Name())
	}
}

func TestResolveProviderByMetaUsesScopeTableForSingleRuntimeContainerChild(t *testing.T) {
	for _, sourceFormat := range []string{"pgeo", "kml", "gml", "topojson"} {
		for _, engineType := range []string{"nfs", "minio"} {
			t.Run(sourceFormat+"/"+engineType, func(t *testing.T) {
				registry := NewPreviewRegistry()
				registry.Register(namedPreviewProvider{name: "builtin:scope-table"})
				registry.Register(namedPreviewProvider{name: "builtin:container-child"})
				resolver := NewPreviewResolver(registry, nil, nil)

				req := &PreviewResolverRequest{
					Locator: &resourcetree.ResourceLocator{},
					Engine:  &commonModels.Engine{EngineType: engineType},
					Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{
						"item": map[string]interface{}{
							"data_type": "container",
							"format":    sourceFormat,
							"layout":    "single",
						},
					}},
					ItemType:  map[string]string{"nfs": "file", "minio": "object"}[engineType],
					ChildName: "WGS84_Points",
				}
				provider, err := resolver.resolveProviderByMeta(req, &PreviewRequest{
					Engine:    &models.Engine{EngineType: engineType},
					Table:     "AggDB_v1.2015.1.mdb",
					ChildName: "WGS84_Points",
				})
				if err != nil {
					t.Fatalf("resolveProviderByMeta() error = %v", err)
				}
				if provider.Name() != "builtin:scope-table" {
					t.Fatalf("provider = %q, want builtin:scope-table", provider.Name())
				}
			})
		}
	}
}

func TestRuntimeScopeTableSourceKindUsesResolvedItemLayout(t *testing.T) {
	tests := []struct {
		name   string
		attrs  map[string]interface{}
		wanted string
	}{
		{
			name: "PGeo single file",
			attrs: map[string]interface{}{
				"item": map[string]interface{}{"format": "pgeo", "layout": "single"},
			},
			wanted: workflowaccess.KindFile,
		},
		{
			name: "FileGDB whole directory",
			attrs: map[string]interface{}{
				"item": map[string]interface{}{"format": "filegdb", "layout": "whole"},
			},
			wanted: workflowaccess.KindDirectory,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := runtimeScopeTableSourceKind(test.attrs); got != test.wanted {
				t.Fatalf("runtimeScopeTableSourceKind() = %q, want %q", got, test.wanted)
			}
		})
	}
}

func TestBindRuntimeScopeTableReaderUsesWorkflowRuntimeFactory(t *testing.T) {
	const runtimeType = "preview-filegdb-runtime"
	previous, previousErr := plugin.Get(runtimeType)
	requiredOperators := []string{"vector_dataset.read_open", "vector_dataset.read_batch", "vector_dataset.read_close"}
	operators := make([]plugin.OperatorDescriptor, 0, len(requiredOperators))
	for _, name := range requiredOperators {
		operators = append(operators, plugin.OperatorDescriptor{
			ID: name, Name: name, DisplayName: name, EngineType: runtimeType,
			Category: "io", CategoryPath: []string{"io"}, Description: name,
			Parameters: []plugin.ParameterDescriptor{}, OutputPorts: []plugin.OutputPortDescriptor{},
			ExecutionModes: []string{"direct"}, Effects: []string{"read"},
		})
	}
	runtimePlugin := &previewWorkflowRuntimePlugin{engineType: runtimeType, operators: operators}
	plugin.Register(runtimePlugin)
	defer func() {
		if previousErr == nil {
			plugin.Register(previous)
			return
		}
		plugin.Unregister(runtimeType)
	}()

	resolver := NewPreviewResolver(NewPreviewRegistry(), nil, nil, previewRuntimeDescriptorClient{
		descriptors: []commonModels.EngineRuntimeDescriptor{{
			ID: 31, Name: "GeoPython", EngineType: runtimeType, LifecycleState: commonModels.EngineLifecycleActive,
		}},
	})
	tenantID := uint(1)
	req := &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{EngineID: 14, Type: resourcetree.TypeFile, Path: []string{"arcgis", "pgeo_roundtrip.gdb"}},
		Engine: &commonModels.Engine{
			ID: 14, EngineType: "nfs", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/mnt/nfs"},
		},
		TenantID: &tenantID,
	}
	providerReq := &PreviewRequest{
		Engine:    &models.Engine{ID: 14, EngineType: "nfs"},
		ChildName: "PGEO_WGS84_POINTS",
		Attributes: map[string]interface{}{
			"item": map[string]interface{}{"data_type": "container", "format": "filegdb", "layout": "whole"},
		},
	}
	if err := resolver.bindRuntimeScopeTableReader(context.Background(), req, providerReq); err != nil {
		t.Fatalf("bindRuntimeScopeTableReader() error = %v", err)
	}
	if providerReq.ScopeTableReaderProvider == nil || providerReq.ScopeTableReaderProvider.Format() != "filegdb" {
		t.Fatalf("scope table reader provider = %#v, want bound FileGDB runtime provider", providerReq.ScopeTableReaderProvider)
	}
}

func TestResolveProviderByMetaUsesContainerChildForNestedContainerChild(t *testing.T) {
	registry := NewPreviewRegistry()
	registry.Register(namedPreviewProvider{name: "builtin:container-child"})
	registry.Register(namedPreviewProvider{name: "builtin:file-table"})
	registry.Register(namedPreviewProvider{name: "builtin:file-catalog"})
	resolver := NewPreviewResolver(registry, nil, nil)

	req := &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{},
		Engine:  &commonModels.Engine{EngineType: "nfs"},
		Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{
			"item": map[string]interface{}{
				"data_type": "container",
				"format":    "zip",
				"layout":    "single",
			},
		}},
		ItemType:        "file",
		ChildName:       "inner.zip",
		NestedChildPath: "roads.shp",
	}
	provider, err := resolver.resolveProviderByMeta(req, &PreviewRequest{
		Engine:          &models.Engine{EngineType: "nfs"},
		Table:           "outer.zip",
		ChildName:       "inner.zip",
		NestedChildPath: "roads.shp",
	})
	if err != nil {
		t.Fatalf("resolveProviderByMeta() error = %v", err)
	}
	if provider.Name() != "builtin:container-child" {
		t.Fatalf("provider = %q, want builtin:container-child", provider.Name())
	}
}

func TestResolveProviderByMetaPrefersPartitionedItemAttributes(t *testing.T) {
	registry := NewPreviewRegistry()
	registry.Register(namedPreviewProvider{name: "builtin:file-table"})
	resolver := NewPreviewResolver(registry, nil, nil)

	req := &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{},
		Engine:  &commonModels.Engine{EngineType: "minio"},
		Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{
			"item": map[string]interface{}{
				"data_type": "table",
				"format":    "json",
			},
		}},
		ItemType: "object",
	}
	provider, err := resolver.resolveProviderByMeta(req, &PreviewRequest{Engine: &models.Engine{EngineType: "minio"}, Table: "roads.geojson"})
	if err != nil {
		t.Fatalf("resolveProviderByMeta() error = %v", err)
	}
	if provider.Name() != "builtin:file-table" {
		t.Fatalf("provider = %q, want builtin:file-table", provider.Name())
	}
}

func TestStringAttributeReadsPartitionedStorageOnly(t *testing.T) {
	attrs := map[string]interface{}{
		"physical_path": "legacy/path.geojson",
		"storage": map[string]interface{}{
			"physical_path": "bucket/path.geojson",
		},
	}

	if got := resourceutil.StringAttribute(attrs, "physical_path"); got != "bucket/path.geojson" {
		t.Fatalf("stringAttribute() = %q, want bucket/path.geojson", got)
	}

	if got := resourceutil.StringAttribute(map[string]interface{}{"physical_path": "legacy/path.geojson"}, "physical_path"); got != "" {
		t.Fatalf("stringAttribute() legacy flat = %q, want empty", got)
	}
}

func TestAttributeHelpersReadPartitionedSlicesAndNumbers(t *testing.T) {
	attrs := map[string]interface{}{
		"refs": []interface{}{
			map[string]interface{}{"path": "legacy/a.shp"},
		},
		"item": map[string]interface{}{
			"refs": []interface{}{
				map[string]interface{}{"path": "bucket/roads/roads.shp"},
				map[string]interface{}{"path": "bucket/roads/roads.dbf"},
			},
		},
		"storage": map[string]interface{}{
			"total_size": float64(42),
		},
	}

	refs := refRefsFromMetaAttributes(attrs)
	if len(refs) != 2 || refs[0].Ref.Path != "bucket/roads/roads.shp" {
		t.Fatalf("refs = %#v, want partitioned refs", refs)
	}
	if got := resourceutil.Int64Attribute(attrs, "total_size"); got != 42 {
		t.Fatalf("total_size = %d, want 42", got)
	}
	if got := refRefsFromMetaAttributes(map[string]interface{}{"refs": []interface{}{map[string]interface{}{"path": "legacy/a.shp"}}}); len(got) != 0 {
		t.Fatalf("legacy flat refs = %#v, want empty", got)
	}
}

func TestBuildProviderRequestBlocksSDXDatasetWithoutBlockingOrdinaryTables(t *testing.T) {
	caps := plugin.EngineCapabilities{SchemaVersion: plugin.CapabilitiesSchemaVersion, EngineType: "postgresql"}
	runtimeID := uint(21)
	plugin.SetSpatialWorkspacesExtension(&caps, []plugin.SpatialWorkspaceFact{{
		Ecosystem: "supermap", Kind: plugin.SpatialWorkspaceSuperMapSDXPostgreSQL,
		State: plugin.SpatialWorkspaceStateEnabled, BackendEngineType: "postgresql", BoundRuntimeEngineID: &runtimeID,
	}})
	raw, err := plugin.MarshalEngineCapabilities(caps)
	if err != nil {
		t.Fatal(err)
	}
	capabilities := commonModels.JSONString(raw)
	engine := &commonModels.Engine{ID: 11, EngineType: "postgresql", Capabilities: &capabilities}
	resolver := NewPreviewResolver(NewPreviewRegistry(), nil, nil)
	locator := &resourcetree.ResourceLocator{EngineID: engine.ID, Path: []string{"public", "roads"}, Type: resourcetree.TypeTable}
	req := &PreviewResolverRequest{Engine: engine, Locator: locator}
	ordinary, err := resolver.buildProviderRequest(req)
	if err != nil || ordinary.EnginePlugin.Type() != "postgresql" || !reflect.DeepEqual(ordinary.ProviderPath, plugin.TabularItemPath(engine.ID, "schema", "public", "roads")) {
		t.Fatalf("ordinary table did not keep its native Provider: %v, %v", ordinary, err)
	}
	locator.Path[0] = "sdx"
	if dataset, err := resolver.buildProviderRequest(req); !errors.Is(err, ErrPreviewSDXDatasetUnsupported) || dataset != nil {
		t.Fatalf("SDK dataset must be blocked before resolving a source reader: %v, %v", dataset, err)
	}
}

func TestBuildProviderRequestUsesPartitionedPhysicalPath(t *testing.T) {
	registerPreviewRoutingModelPlugin(t, plugin.ObjectCatalogModel())
	resolver := NewPreviewResolver(NewPreviewRegistry(), nil, nil)
	req := &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{
			EngineID: 1,
			Path:     []string{"bucket", "table.parquet"},
			Type:     resourcetree.TypeObject,
		},
		Engine:       &commonModels.Engine{ID: 1, EngineType: "preview-routing-model"},
		Metadata:     &commonModels.MetaNode{Attributes: map[string]interface{}{}},
		ItemType:     "table",
		PhysicalPath: "bucket/table.parquet",
	}

	providerReq, err := resolver.buildProviderRequest(req)
	if err != nil {
		t.Fatalf("buildProviderRequest() error = %v", err)
	}
	if providerReq.PhysicalPath != "bucket/table.parquet" {
		t.Fatalf("PhysicalPath = %q, want bucket/table.parquet", providerReq.PhysicalPath)
	}
	if !plugin.IsEngineCatalogRootSegment(providerReq.ProviderPath.Segments[0]) {
		t.Fatalf("ProviderPath = %#v, want explicit root", providerReq.ProviderPath)
	}
}

func TestBuildProviderRequestKeepsChildName(t *testing.T) {
	registerPreviewRoutingModelPlugin(t, plugin.ObjectCatalogModel())
	resolver := NewPreviewResolver(NewPreviewRegistry(), nil, nil)
	req := &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{EngineID: 1, Path: []string{"bucket", "test.xlsx"}, Type: resourcetree.TypeObject},
		Engine:  &commonModels.Engine{ID: 1, EngineType: "preview-routing-model"},
		Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{
			"item": map[string]interface{}{"data_type": "container", "format": "excel"},
		}},
		ItemType:  "object",
		ChildName: "Cities",
	}

	providerReq, err := resolver.buildProviderRequest(req)
	if err != nil {
		t.Fatalf("buildProviderRequest() error = %v", err)
	}
	if providerReq.ChildName != "Cities" {
		t.Fatalf("ChildName = %q, want Cities", providerReq.ChildName)
	}
}

func TestBuildProviderRequestUsesScopePathForWholeScopeTable(t *testing.T) {
	req := &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{
			Path: []string{"bucket", "dataset"},
		},
		Engine: &commonModels.Engine{EngineType: "minio"},
		Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{
			"storage": map[string]interface{}{
				"physical_path": "bucket/dataset",
			},
			"item": map[string]interface{}{
				"layout": "whole",
			},
		}},
		ItemType: "table",
	}

	physicalPath, scopePath := previewResourcePaths(req.Metadata.Attributes)
	if physicalPath != "" {
		t.Fatalf("physicalPath = %q, want empty for whole scope table", physicalPath)
	}
	if scopePath != "bucket/dataset" {
		t.Fatalf("scopePath = %q, want bucket/dataset", scopePath)
	}
}

func TestResolveProviderByMetaRejectsUnmappedMeta(t *testing.T) {
	resolver := NewPreviewResolver(NewPreviewRegistry(), nil, nil)
	req := &PreviewResolverRequest{
		Locator:  &resourcetree.ResourceLocator{},
		Engine:   &commonModels.Engine{EngineType: "minio"},
		Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{}},
		ItemType: "object",
	}

	if _, err := resolver.resolveProviderByMeta(req, &PreviewRequest{Engine: &models.Engine{EngineType: "minio"}, Table: "unknown.bin"}); err == nil {
		t.Fatal("expected error for unmapped meta")
	}
}

func TestBuildMetadataDeclaresOwnerVerifiedQueryFacts(t *testing.T) {
	itemID := uint(7)
	resolver := NewPreviewResolver(nil, nil, nil)
	relational := resolver.buildMetadata(withOwnerQueryPath(t, &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{EngineID: 11, Path: []string{"analytics", "users"}, Type: "table"}, Engine: &commonModels.Engine{ID: 11, Name: "pg", EngineType: "postgresql"},
		Metadata: &commonModels.MetaNode{}, MetaItemID: &itemID, ItemFullName: "analytics.users", ItemScannedDepth: "deep",
	}))
	if !reflect.DeepEqual(relational.QueryReferences["sql"].Parts, []string{"analytics", "users"}) || !reflect.DeepEqual(relational.QueryReferences["federated_sql"].Parts, []string{"pg", "analytics", "users"}) || relational.SchemaCoverage != "complete" || relational.EngineType != "postgresql" {
		t.Fatalf("unexpected relational query facts: %#v", relational)
	}
	oceanBase := resolver.buildMetadata(withOwnerQueryPath(t, &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{EngineID: 11, Path: []string{"business", "orders"}, Type: "table"}, Engine: &commonModels.Engine{ID: 11, Name: "ob", EngineType: "oceanbase"},
		Metadata: &commonModels.MetaNode{}, MetaItemID: &itemID, ItemFullName: "business.orders", ItemScannedDepth: "deep",
	}))
	if !reflect.DeepEqual(oceanBase.QueryReferences["sql"].Parts, []string{"business", "orders"}) || len(oceanBase.QueryReferences["federated_sql"].Parts) != 0 || oceanBase.SchemaCoverage != "complete" {
		t.Fatalf("unexpected OceanBase query facts: %#v", oceanBase)
	}

	dynamic := resolver.buildMetadata(withOwnerQueryPath(t, &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{EngineID: 11, Path: []string{"Outdoor", "Persons.v2"}, Type: "collection"}, Engine: &commonModels.Engine{ID: 11, Name: "mongo", EngineType: "mongodb"},
		Metadata: &commonModels.MetaNode{}, MetaItemID: &itemID, ItemName: "Persons.v2", ItemFullName: "Outdoor.Persons.v2", ItemScannedDepth: "deep",
	}))
	if !reflect.DeepEqual(dynamic.QueryReferences["mql"].Parts, []string{"Persons.v2"}) || dynamic.SchemaCoverage != "sampled" {
		t.Fatalf("unexpected dynamic query facts: %#v", dynamic)
	}

	object := resolver.buildMetadata(withOwnerQueryPath(t, &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{EngineID: 11, Path: []string{"bucket", "events.parquet"}, Type: "object"}, Engine: &commonModels.Engine{ID: 11, Name: "lake source", EngineType: "minio"},
		Metadata: &commonModels.MetaNode{}, MetaItemID: &itemID, ItemName: "events parquet", ItemFullName: "bucket/events.parquet", ItemScannedDepth: "deep",
	}))
	if !reflect.DeepEqual(object.QueryReferences["federated_sql"].Parts, []string{"lake_source", "events_parquet"}) {
		t.Fatalf("unexpected object query facts: %#v", object)
	}
}

func TestQueryReferencesPreserveSegmentsWithoutSplittingFlatFullName(t *testing.T) {
	itemID := uint(7)
	parts := []string{" 原.schema\" ", " 订单.table` "}
	request := &PreviewResolverRequest{Locator: &resourcetree.ResourceLocator{EngineID: 11, Path: parts, Type: "table"},
		Engine:     &commonModels.Engine{ID: 11, Name: "Business PostgreSQL", EngineType: "postgresql"},
		MetaItemID: &itemID, ItemFullName: "opaque display name"}
	request = withOwnerQueryPath(t, request)
	references := queryReferences(request)
	if !reflect.DeepEqual(references["sql"].Parts, parts) || !reflect.DeepEqual(references["federated_sql"].Parts, append([]string{"Business_PostgreSQL"}, parts...)) {
		t.Fatalf("physical references changed: %#v", references)
	}
	request.QueryCatalogPath = nil
	if len(queryReferences(request)) != 0 {
		t.Fatal("flat full_name was used without an owner path")
	}
}

func TestBuildResourceFactsUsesMetaSchemaWithoutPreviewRows(t *testing.T) {
	itemID := uint(51657)
	resolver := NewPreviewResolver(nil, nil, nil)
	facts, err := resolver.buildResourceFacts(withOwnerQueryPath(t, &PreviewResolverRequest{
		Locator: &resourcetree.ResourceLocator{EngineID: 11, Path: []string{"Outdoor", "Persons"}, Type: resourcetree.ResourceType("collection"), ItemID: &itemID},
		Engine:  &commonModels.Engine{ID: 11, Name: "Business MongoDB", EngineType: "mongodb"},
		Metadata: &commonModels.MetaNode{Attributes: map[string]interface{}{
			"item": map[string]interface{}{"data_type": "table", "layout": "single"},
			"type_info": map[string]interface{}{"table": map[string]interface{}{
				"fields": []interface{}{
					map[string]interface{}{"name": "_id", "path": []interface{}{"_id"}, "type": "string", "nullable": true},
					map[string]interface{}{"name": "userInfo.nickName", "path": []interface{}{"userInfo", "nickName"}, "type": "string", "nullable": true},
				},
			}},
		}},
		MetaItemID: &itemID, ItemName: "Persons", ItemFullName: "Outdoor.Persons",
		ItemFingerprint: "fingerprint", ItemType: "collection", ItemScannedDepth: "deep",
	}))
	if err != nil {
		t.Fatalf("buildResourceFacts() error = %v", err)
	}
	if !reflect.DeepEqual(facts.QueryReferences["mql"].Parts, []string{"Persons"}) || facts.SchemaCoverage != "sampled" || len(facts.Fields) != 2 {
		t.Fatalf("unexpected resource facts: %#v", facts)
	}
	if facts.Fields[1].Name != "userInfo.nickName" || len(facts.Fields[1].Path) != 2 {
		t.Fatalf("nested field facts missing: %#v", facts.Fields)
	}
}

func TestPhysicalWhitespacePreviewRefsRemainDistinct(t *testing.T) {
	attrs := map[string]interface{}{"item": map[string]interface{}{"refs": []interface{}{map[string]interface{}{"path": " models /TEST.PNG", "role": "texture"}, map[string]interface{}{"path": " models / TEST.PNG ", "role": "texture_1"}}}, "storage": map[string]interface{}{"physical_path": " models /model.3ds "}}
	refs := refRefsFromMetaAttributes(attrs)
	if len(refs) != 2 || refs[0].Ref.Path != " models /TEST.PNG" || refs[1].Ref.Path != " models / TEST.PNG " {
		t.Fatalf("preview refs changed: %#v", refs)
	}
	if got := physicalPathFromMetaAttributes(attrs); got != " models /model.3ds " {
		t.Fatalf("physical path changed: %q", got)
	}
}

// Positive fixtures explicitly bind an owner catalog path; production obtains
// this only through tenant-bound Meta ancestor facts.
func withOwnerQueryPath(t *testing.T, req *PreviewResolverRequest) *PreviewResolverRequest {
	t.Helper()
	registered, err := plugin.Get(req.Engine.EngineType)
	if err != nil {
		t.Fatal(err)
	}
	path, err := resourcetree.EngineCatalogPathFromLocator(registered.(plugin.EngineCatalogModelProvider).EngineCatalogModel(), req.Locator)
	if err != nil {
		t.Fatal(err)
	}
	req.QueryCatalogPath = &path
	return req
}

func TestIcebergItemMetaOnlyExposesStructure(t *testing.T) {
	const tableUUID = "c49115b7-9523-410a-b92a-405b4910d4c9"
	req := &PreviewResolverRequest{Engine: &commonModels.Engine{EngineType: "iceberg_rest"}, ItemType: "table", Metadata: &commonModels.MetaNode{
		Attributes: map[string]any{"item": map[string]any{"format": "iceberg", "layout": "single", "data_type": "table"},
			"type_info": map[string]any{"table": map[string]any{"native": map[string]any{"table_uuid": tableUUID, "metadata_location": "s3://hidden/path", "credential": "hidden"}}}},
	}}
	result := new(models.TablePreview)
	new(PreviewResolver).attachItemMeta(result, req)
	got := fmt.Sprint(result.ItemMeta.Attributes)
	if strings.Contains(got, "hidden") || !strings.Contains(got, tableUUID) {
		t.Fatal(got)
	}
}

func TestRustFSRuntimeTablesOnlyExposePrimaryObject(t *testing.T) {
	for _, name := range []string{"feather", "orc", "tsv"} {
		attrs := map[string]any{"item": map[string]any{"data_type": "table", "format": name, "layout": "single"}}
		req := &PreviewResolverRequest{Engine: &commonModels.Engine{}, ItemType: "object", Locator: &resourcetree.ResourceLocator{Type: resourcetree.TypeObject}, Metadata: &commonModels.MetaNode{Attributes: attrs}}
		for _, kind := range []string{"minio", "rustfs"} {
			req.Engine.EngineType = kind
			want := "builtin:file-table"
			if kind == "rustfs" && name != "tsv" {
				want = "builtin:object-catalog"
			}
			if got := providerNamesForMeta(req, &PreviewRequest{Table: "sample." + name, Engine: req.Engine, Attributes: attrs}); !reflect.DeepEqual(got, []string{want}) {
				t.Fatalf("%s %s got %v", kind, name, got)
			}
		}
	}
}
