package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format/plugins/gim"
	"github.com/addp/common/jsonmap"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanresource"
	"github.com/addp/meta/internal/scanruntime"
	"gorm.io/gorm"
)

type gimScanSource struct{ fileFactsScanProvider }

func (*gimScanSource) Type() string { return "nfs" }
func (p *gimScanSource) OpenContent(_ context.Context, _ plugin.ConnectionInfo, target plugin.EngineCatalogPath, _ plugin.ReadOptions) (io.ReadCloser, error) {
	if target.EngineID != p.engineID || target.StringPath() != p.primary {
		return nil, fmt.Errorf("unexpected GIM source")
	}
	p.streams++
	return io.NopCloser(bytes.NewReader(p.content)), nil
}

type gimScanToken struct{}

func (gimScanToken) Token(context.Context, uint) (string, error)   { return "fixture", nil }
func (gimScanToken) PlatformToken(context.Context) (string, error) { return "fixture", nil }

func TestGIMScanToExactRead(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	tenant := uint(7)
	const name = "models/grid.GIM"
	target := plugin.FileItemPath(71, name)
	engine := &commonModels.Engine{ID: 71, TenantID: &tenant, EngineType: "nfs"}
	p := &gimScanSource{fileFactsScanProvider{engineID: 71, primary: name, content: []byte("fixture")}}
	size := int64(len(p.content))
	p.entries = []plugin.EngineCatalogEntry{{Name: "grid.GIM", Path: target, Term: plugin.EngineCatalogTermFile, Kind: plugin.EngineCatalogKindFile, Role: plugin.EngineCatalogRoleLeaf, Storage: &plugin.EngineCatalogStorageFacts{Path: name, SizeBytes: &size}}}
	prev, err := plugin.Get("nfs")
	plugin.Register(p)
	defer func() {
		plugin.Unregister("nfs")
		if err == nil {
			plugin.Register(prev)
		}
	}()
	var unmatched, untrusted atomic.Bool
	var calls atomic.Int32
	rt := gimScanRuntime(t, db, &unmatched, &untrusted, &calls)
	ctx := scanresource.WithCollectionReadCheck(t.Context(), func(context.Context, *commonModels.Engine) error { return nil })
	ctx = scanresource.WithMetadataRefreshScope(ctx, &authorization.MetadataRefreshScope{Query: authorization.MetadataRefreshQuery{Kind: "node"}, Ranges: []authorization.MetadataRefreshRange{{Node: &authorization.SourceNodeScope{Target: plugin.FileDirectoryPath(71, "models"), Recursive: true}}}})
	scan := func(ctx context.Context, depth string) error {
		_, err := rt.FilesystemCatalog.ScanPaths(ctx, engine, tenant, []string{"models"}, depth, true, nil)
		return err
	}
	item := func() models.MetaItem {
		t.Helper()
		var items []models.MetaItem
		if err := db.Where("tenant_id=? AND engine_id=?", tenant, 71).Find(&items).Error; err != nil || len(items) != 1 || items[0].FullName != name {
			t.Fatalf("scan items=%+v err=%v", items, err)
		}
		return items[0]
	}
	prove := func(want bool) {
		t.Helper()
		facts, err := NewMetadataQueryService(db).GetDataItemAuthorizationFacts(t.Context(), tenant, item().Fingerprint)
		if err != nil {
			t.Fatal(err)
		}
		b, err := facts.ProvePrimaryTarget(target)
		if (err == nil) != want || want && (b.FileComposition == nil || len(b.FileComposition.Refs) != 1 || b.FileComposition.Format != "gim") {
			t.Fatalf("want proof %v, facts=%+v binding=%+v err=%v", want, facts, b, err)
		}
		if _, err := facts.ProvePrimaryTarget(plugin.FileItemPath(71, "models/other.gim")); err == nil {
			t.Fatal("sibling authorized")
		}
	}
	if err := scan(ctx, "basic"); err != nil {
		t.Fatal(err)
	}
	initial := item()
	if jsonmap.String(initial.Attributes, "item", "format") != "gim" || p.streams != 0 || calls.Load() != 0 {
		t.Fatalf("bad candidate %+v reads=%d", initial, p.streams)
	}
	prove(false)
	untrusted.Store(true)
	if err := scan(ctx, "deep"); err == nil || p.streams != 0 {
		t.Fatalf("untrusted host err=%v reads=%d", err, p.streams)
	}
	untrusted.Store(false)
	if err := scan(t.Context(), "deep"); err == nil || p.streams != 0 {
		t.Fatalf("missing scope err=%v reads=%d", err, p.streams)
	}
	if err := scan(ctx, "deep"); err != nil {
		t.Fatal(err)
	}
	deep := item()
	if deep.ID != initial.ID || deep.ScannedDepth != "deep" || !gim.ValidFacts(deep.Attributes) || jsonmap.String(deep.Attributes, "storage", "content_hash") != fmt.Sprintf("%x", sha256.Sum256(p.content)) || p.streams != 1 || calls.Load() != 2 {
		t.Fatalf("bad inspection %+v reads=%d invokes=%d", deep, p.streams, calls.Load())
	}
	prove(true)
	if err := scan(ctx, "basic"); err != nil {
		t.Fatal(err)
	}
	prove(true)
	size++
	if err := scan(ctx, "basic"); err != nil {
		t.Fatal(err)
	}
	if refreshed := item(); refreshed.ScannedDepth != "basic" || len(jsonmap.Section(refreshed.Attributes, "format_info.gim")) != 0 || p.streams != 1 {
		t.Fatalf("stale GIM after size change %+v", refreshed)
	}
	prove(false)
	size--
	unmatched.Store(true)
	p.content = []byte("invalid")
	if err := scan(ctx, "deep"); err != nil {
		t.Fatal(err)
	}
	rejected := item()
	if rejected.ID != initial.ID || jsonmap.String(rejected.Attributes, "item", "format") != "unknown" || len(jsonmap.Section(rejected.Attributes, "format_info.gim")) != 0 || calls.Load() != 3 {
		t.Fatalf("stale GIM %+v", rejected)
	}
	prove(false)
}

func gimScanRuntime(t *testing.T, db *gorm.DB, unmatched, untrusted *atomic.Bool, calls *atomic.Int32) *scanruntime.Runtimes {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/system/runtime/engine-descriptors":
			fmt.Fprintf(w, `{"page":1,"page_size":100,"total":1,"data":[{"id":9,"managed_model3d":%t,"is_builtin":true,"engine_type":"model3d_workflow","connection_status":"online","lifecycle_state":"active","runtime_endpoint":{"host":"127.0.0.1","port":%d,"protocol":"http"},"capabilities":{"schema_version":"engine.capabilities/v1","engine_type":"model3d_workflow","engine_family":"workflow","compute":{"workflow":{"supported":true,"runtime_api":"addp.workflow/v1","dynamic_operators":true}}}}]}`, !untrusted.Load(), r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr).Port)
		case "/api/operators":
			fmt.Fprint(w, `{"operators":[{"name":"gim_probe","engine_type":"model3d_workflow","execution_modes":["direct"],"effects":["read"]},{"name":"gim_inspect","engine_type":"model3d_workflow","execution_modes":["direct"],"effects":["read"]}]}`)
		case "/api/operators/gim_probe/invoke":
			calls.Add(1)
			if unmatched.Load() {
				fmt.Fprint(w, `{"status":"success","result":{"outcome":"not_matched"}}`)
				return
			}
			fmt.Fprint(w, `{"status":"success","result":{"outcome":"matched"}}`)
		case "/api/operators/gim_inspect/invoke":
			calls.Add(1)
			fmt.Fprint(w, `{"status":"success","result":{"outcome":"matched","summary":{"envelope":"GIMPKGT","project_kind":"line","expanded_bytes":128,"file_count":5,"cbm_count":4,"node_count":4,"edge_count":3,"missing_child_count":0,"tower_count":1,"wire_count":0}}}`)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	rt := scanruntime.NewRuntimes(db, slog.New(slog.NewTextHandler(io.Discard, nil)), metaRepo.NewScanRepository(db), nil)
	rt.SetContainerInspector(NewWorkflowContainerInspector(NewEngineService(db, client.NewSystemServiceClient(server.URL, gimScanToken{}, server.Client()))))
	return rt
}

func TestGIMMinIOObjectScan(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	tenant := uint(7)
	const name = "assets/models/grid.GIM"
	provider := &wholeFactsProvider{kind: "minio", id: 71, object: true, files: map[string][]byte{name: []byte("fixture")}}
	previous, err := plugin.Get("minio")
	plugin.Register(provider)
	t.Cleanup(func() {
		plugin.Unregister("minio")
		if err == nil {
			plugin.Register(previous)
		}
	})
	engine := &commonModels.Engine{ID: 71, TenantID: &tenant, EngineType: "minio"}
	var unmatched, untrusted atomic.Bool
	var calls atomic.Int32
	rt := gimScanRuntime(t, db, &unmatched, &untrusted, &calls)
	ctx := scanresource.WithCollectionReadCheck(t.Context(), func(context.Context, *commonModels.Engine) error { return nil })
	ctx = scanresource.WithMetadataRefreshScope(ctx, &authorization.MetadataRefreshScope{Query: authorization.MetadataRefreshQuery{Kind: "node"}, Ranges: []authorization.MetadataRefreshRange{{Node: &authorization.SourceNodeScope{Target: plugin.ObjectDirectoryPath(71, "assets", "models"), Recursive: true}}}})
	scan := func(ctx context.Context, depth string, force bool) error {
		_, err := rt.ObjectCatalog.ScanPaths(ctx, engine, tenant, []string{name}, nil, depth, force, nil)
		return err
	}
	item := func() models.MetaItem {
		t.Helper()
		var got models.MetaItem
		if err := db.Where("engine_id=? AND tenant_id=? AND full_name=?", 71, tenant, name).First(&got).Error; err != nil {
			t.Fatal(err)
		}
		return got
	}
	if err := scan(ctx, "basic", true); err != nil {
		t.Fatal(err)
	}
	initial := item()
	if initial.ItemType != "object" || jsonmap.String(initial.Attributes, "item", "format") != "gim" || gim.ValidFacts(initial.Attributes) || provider.reads != 0 {
		t.Fatal("invalid basic candidate")
	}
	if err := scan(t.Context(), "deep", true); err == nil || provider.reads != 0 {
		t.Fatalf("unscoped scan err=%v reads=%d", err, provider.reads)
	}
	if err := scan(ctx, "deep", false); err != nil {
		t.Fatal(err)
	}
	deep := item()
	if deep.ID != initial.ID || deep.ScannedDepth != "deep" || !gim.ValidFacts(deep.Attributes) || jsonmap.String(deep.Attributes, "storage", "engine_type") != "minio" || jsonmap.String(deep.Attributes, "storage", "physical_path") != name || jsonmap.String(deep.Attributes, "storage", "content_hash") != fmt.Sprintf("%x", sha256.Sum256(provider.files[name])) || provider.reads != 1 || calls.Load() != 2 {
		t.Fatalf("invalid object scan: depth=%s reads=%d calls=%d valid=%t", deep.ScannedDepth, provider.reads, calls.Load(), gim.ValidFacts(deep.Attributes))
	}
	if err := scan(ctx, "deep", false); err != nil || provider.reads != 1 || calls.Load() != 2 {
		t.Fatalf("unchanged confirmed object should not be reopened: %v", err)
	}
	// Earlier MinIO scans could mark an object deep without inspecting GIM.
	delete(deep.Attributes, "format_info")
	if err := db.Model(&deep).Update("attributes", deep.Attributes).Error; err != nil {
		t.Fatal(err)
	}
	if gim.ValidFacts(item().Attributes) {
		t.Fatal("legacy object retained a summary")
	}
	if err := scan(ctx, "deep", false); err != nil {
		t.Fatal(err)
	}
	if repaired := item(); repaired.ID != deep.ID || !gim.ValidFacts(repaired.Attributes) || provider.reads != 2 || calls.Load() != 4 {
		t.Fatalf("unchanged legacy object skipped: reads=%d calls=%d", provider.reads, calls.Load())
	}
	unmatched.Store(true)
	provider.files[name] = []byte("invalid")
	if err := scan(ctx, "deep", true); err != nil {
		t.Fatal(err)
	}
	rejected := item()
	if rejected.ID != initial.ID || jsonmap.String(rejected.Attributes, "item", "format") != "unknown" || len(jsonmap.Section(rejected.Attributes, "format_info.gim")) != 0 || calls.Load() != 5 {
		t.Fatal("invalid content retained GIM facts")
	}
}
