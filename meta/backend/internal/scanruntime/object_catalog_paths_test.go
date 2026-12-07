package scanruntime

import (
	"context"
	"errors"
	"testing"

	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/scanresource"
)

func TestResolveObjectCatalogTargetDistinguishesObjectAndPrefix(t *testing.T) {
	t.Parallel()

	sizeBytes := int64(100)
	provider := objectScanTargetProvider{
		items: map[string]plugin.EngineCatalogEntry{
			"addp/contain/shapefile.zip": {
				Name: "shapefile.zip",
				Path: plugin.ObjectItemPath(9, "addp", "contain/shapefile.zip"),
				Kind: plugin.EngineCatalogKindObject,
				Term: plugin.EngineCatalogTermObject,
				Role: plugin.EngineCatalogRoleLeaf,
				Storage: &plugin.EngineCatalogStorageFacts{
					Path:      "addp/contain/shapefile.zip",
					SizeBytes: &sizeBytes,
				},
			},
		},
	}
	resource := &commonModels.Engine{ID: 9, EngineType: provider.Type()}

	objectTarget, err := resolveObjectCatalogTarget(context.Background(), resource, provider, "addp/contain/shapefile.zip")
	if err != nil {
		t.Fatalf("resolve object target: %v", err)
	}
	if objectTarget.Bucket != "addp" || objectTarget.Object != "contain/shapefile.zip" || objectTarget.Prefix != "" {
		t.Fatalf("object target = %#v, want exact object", objectTarget)
	}

	prefixTarget, err := resolveObjectCatalogTarget(context.Background(), resource, provider, "addp/contain")
	if err != nil {
		t.Fatalf("resolve prefix target: %v", err)
	}
	if prefixTarget.Bucket != "addp" || prefixTarget.Prefix != "contain" || prefixTarget.Object != "" {
		t.Fatalf("prefix target = %#v, want prefix", prefixTarget)
	}
}

func TestObjectCatalogRechecksBeforeEnumerationAndLookup(t *testing.T) {
	denied := errors.New("management revoked")
	ctx := scanresource.WithCollectionReadCheck(t.Context(), func(context.Context, *commonModels.Engine) error {
		return denied
	})
	resource := &commonModels.Engine{ID: 9}
	// A nil provider panics if execution reaches source I/O after revocation.
	if _, err := listObjectCatalogLeaves(ctx, resource, nil, "addp", "las", true); !errors.Is(err, denied) {
		t.Fatalf("enumeration error = %v", err)
	}
	if _, err := resolveObjectCatalogTarget(ctx, resource, nil, "addp/las/well.las"); !errors.Is(err, denied) {
		t.Fatalf("lookup error = %v", err)
	}
}

type objectScanTargetProvider struct {
	items map[string]plugin.EngineCatalogEntry
}

func (p objectScanTargetProvider) Type() string         { return "object-scan-target-test" }
func (p objectScanTargetProvider) DisplayName() string  { return "object scan target test" }
func (p objectScanTargetProvider) EngineOrigin() string { return "general" }
func (p objectScanTargetProvider) TestConnection(context.Context, plugin.ConnectionInfo) error {
	return nil
}
func (p objectScanTargetProvider) ValidateConnectionInfo(plugin.ConnectionInfo) error { return nil }
func (p objectScanTargetProvider) DefaultPort() int                                   { return 0 }
func (p objectScanTargetProvider) RequiredFields() []string                           { return nil }
func (p objectScanTargetProvider) SensitiveFields() []string                          { return nil }
func (p objectScanTargetProvider) Capabilities() plugin.EngineCapabilities {
	return plugin.NewObjectCapabilities(p.Type())
}
func (p objectScanTargetProvider) StoreSemantics() plugin.StoreSemantics {
	return plugin.StoreSemantics{}
}
func (p objectScanTargetProvider) EngineCatalogModel() plugin.EngineCatalogModelSpec {
	return plugin.ObjectCatalogModel()
}
func (p objectScanTargetProvider) ListChildren(context.Context, plugin.ConnectionInfo, plugin.EngineCatalogPath, plugin.ListOptions) ([]plugin.EngineCatalogEntry, error) {
	var entries []plugin.EngineCatalogEntry
	for _, n := range p.items {
		entries = append(entries, n)
	}
	return entries, nil
}
func (p objectScanTargetProvider) ResolvePath(_ context.Context, _ plugin.ConnectionInfo, path plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
	node, ok := p.items[path.StringPath()]
	if !ok {
		return nil, nil
	}
	return &node, nil
}

func TestWarehouseExcludedFromObjectScan(t *testing.T) {
	const bucket = "lake"
	store := &commonModels.Engine{ID: 9, CatalogWarehouses: []plugin.WarehouseBinding{{StorageEngineID: 9, Bucket: bucket, Prefix: "sales"}}}
	provider := objectScanTargetProvider{items: map[string]plugin.EngineCatalogEntry{}}
	for _, key := range []string{"sales/part.parquet", "sales_old/part.parquet"} {
		p := plugin.ObjectItemPath(store.ID, bucket, key)
		provider.items[key] = plugin.EngineCatalogEntry{Role: plugin.EngineCatalogRoleLeaf, Path: p}
	}
	got, err := listObjectCatalogLeaves(t.Context(), store, provider, bucket, "", true)
	if err != nil || len(got) != 1 || got[0].Path.StringPath() != "lake/sales_old/part.parquet" {
		t.Fatalf("physical scan returned %v, %v", got, err)
	}
	for _, raw := range []string{"lake/sales/", "lake/sales/part.parquet"} {
		if _, err := resolveObjectCatalogTarget(t.Context(), store, provider, raw); err == nil {
			t.Fatalf("accepted explicit path %s", raw)
		}
	}
	var rt ObjectStorageCatalogRuntime
	if _, err := rt.ScanLeaf(t.Context(), store, 1, provider.items["sales/part.parquet"], "deep", true); err == nil {
		t.Fatal("exact leaf escaped the catalog binding")
	}
}
