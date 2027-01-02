package preview

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/manager/internal/models"
)

type gimFileSource struct{ recordingContentPlugin }

func (*gimFileSource) EngineCatalogModel() plugin.EngineCatalogModelSpec {
	return plugin.FileCatalogModel()
}

func TestGIMInventoryRequiresExactCurrentRead(t *testing.T) {
	var sent atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("credential forwarded")
		}
		switch r.URL.Path {
		case "/api/operators":
			fmt.Fprint(w, `{"operators":[{"name":"gim_inventory","engine_type":"model3d_workflow","execution_modes":["direct"],"effects":["read"]}]}`)
		case "/api/operators/gim_inventory/invoke":
			sent.Add(1)
			var payload plugin.OperatorInvokeRequest
			if json.NewDecoder(r.Body).Decode(&payload) != nil || payload.BinaryPayload == nil || string(payload.BinaryPayload.Data) != "fixture" || payload.BinaryPayload.Name != "" || len(payload.Params) != 0 {
				t.Error("invalid inventory input")
			}
			fmt.Fprint(w, `{"status":"success","result":{"outcome":"matched","inventory":[
                {"id":"0000000000000001","kind":"tower","values":["N27","36","42"]},
                {"id":"0000000000000002","kind":"wire","values":["B","",""]}],
                "details":{"0000000000000001":{"paths":[]},"0000000000000002":{
                  "paths":[],"ends":["0000000000000001","0000000000000001"],"attachments":[
                    {"name":"a","anchor_mm":[0,0,100],"tips_mm":[[0,0,20]],
                     "assembly":"0000000000000003","basis":[1,0,0,0,1,0,0,0,1]},
                    {"name":"b","anchor_mm":[10,0,100],"tips_mm":[[10,0,20]]}
                  ]}},
                "gim_strings":{
                  "assemblies":{"0000000000000003":[{"kind":"insulator","mesh":"0000000000000004","pose":[1,0,0,0,1,0,0,0,1,0,0,0]}]},
                  "meshes":{"0000000000000004":{"xyz":"AAAAAAAAAAAAAAAAAACgQQAAAAAAAAAAAAAAAAAAoEEAAAAA","indices":"AAABAAIA"}}
                }}}`)
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	caps := commonModels.JSONString(`{"schema_version":"engine.capabilities/v1","engine_type":"model3d_workflow","engine_family":"workflow","compute":{"workflow":{"supported":true,"runtime_api":"addp.workflow/v1","dynamic_operators":true}}}`)
	host := commonModels.EngineRuntimeDescriptor{ID: 9, EngineType: "model3d_workflow", ManagedModel3D: true, IsBuiltin: true, ConnectionStatus: "online", LifecycleState: "active", Capabilities: &caps, RuntimeEndpoint: &commonModels.EngineRuntimeEndpoint{Protocol: "http", Host: "127.0.0.1", Port: server.Listener.Addr().(*net.TCPAddr).Port}}
	p := &gimFileSource{recordingContentPlugin{engineType: "nfs", content: []byte("fixture")}}
	prev, prevErr := plugin.Get("nfs")
	plugin.Register(p)
	defer func() {
		plugin.Unregister("nfs")
		if prevErr == nil {
			plugin.Register(prev)
		}
	}()
	const name = "models/grid.gim"
	tenant := uint(7)
	version := fmt.Sprintf("%x", sha256.Sum256(p.content))
	var summary map[string]any
	if err := json.Unmarshal([]byte(`{"envelope":"GIMPKGT","project_kind":"line","expanded_bytes":128,"file_count":5,"cbm_count":4,"node_count":4,"edge_count":3,"missing_child_count":0,"tower_count":1,"wire_count":1}`), &summary); err != nil {
		t.Fatal(err)
	}
	summary["source_sha256"] = version
	attrs := map[string]any{
		"item":        map[string]any{"layout": "single", "format": "gim", "data_type": "model_3d"},
		"storage":     map[string]any{"engine_type": "nfs", "physical_path": name, "total_size": 7, "content_hash_algorithm": "sha256", "content_hash": version},
		"type_info":   map[string]any{"model_3d": map[string]any{"model_kind": "bim_model", "size_bytes": 7}},
		"format_info": map[string]any{"gim": summary},
	}
	item := &commonModels.MetaItem{ID: 3, TenantID: tenant, EngineID: 71, ItemType: "file", Name: "grid.gim", FullName: name, Fingerprint: commonModels.GenerateItemFingerprint(71, name), Attributes: attrs, ScannedDepth: "deep"}
	req := &PreviewResolverRequest{Locator: &resourcetree.ResourceLocator{EngineID: 71, Path: []string{"models", "grid.gim"}, Type: resourcetree.TypeFile, ItemID: &item.ID}, Engine: &commonModels.Engine{ID: 71, EngineType: "nfs", Version: 2, TenantID: &tenant}, TenantID: &tenant, Metadata: &commonModels.MetaNode{Attributes: attrs, FullName: name}, MetaItem: item, MetaItemID: &item.ID, ItemType: "file", ItemName: item.Name, ItemFullName: name, ItemFingerprint: item.Fingerprint, ItemScannedDepth: "deep", PhysicalPath: name}
	run := func(wantErr error, opens bool, wantSent int32) {
		t.Helper()
		p.openedPath = plugin.EngineCatalogPath{}
		sent.Store(0)
		resolver := &PreviewResolver{runtimeListClient: previewRuntimeDescriptorClient{descriptors: []commonModels.EngineRuntimeDescriptor{host}}}
		got, err := resolver.Preview(t.Context(), req)
		if !errors.Is(err, wantErr) || (p.openedPath.EngineID != 0) != opens || sent.Load() != wantSent {
			t.Fatalf("got err=%v want=%v opened=%v sent=%d", err, wantErr, p.openedPath, sent.Load())
		}
		if err != nil {
			if got != nil {
				t.Fatal("leaked result")
			}
			return
		}
		data := got.Data.(*models.TablePreview)
		if got.PreviewType != "model_3d" || data.PreviewKind != "gim_inventory" || data.ItemMeta == nil || len(data.Rows) != 2 || data.Rows[0]["label"] != "N27" {
			t.Fatal("invalid inventory")
		}
		if data.GIMStrings == nil || len(data.GIMStrings.Assemblies) != 1 || len(data.GIMStrings.Meshes) != 1 {
			t.Fatal("missing string model")
		}
	}
	run(ErrSourceAuthorizationRequired, false, 0)
	denied := errors.New("revoked")
	checks, denyAt := 0, 1
	req.CheckModelInventoryRead = func(_ context.Context, target plugin.EngineCatalogPath) error {
		if target.StringPath() != name || target.EngineID != 71 {
			t.Fatal("incorrect file")
		}
		checks++
		if checks == denyAt {
			return denied
		}
		return nil
	}
	run(denied, false, 0)
	req.ItemScannedDepth = "basic"
	run(ErrPreviewSourceRefreshRequired, false, 0)
	req.ItemScannedDepth = "deep"
	req.Locator.Path[1] = "other.gim"
	run(ErrSourceAuthorizationRequired, false, 0)
	req.Locator.Path[1] = "grid.gim"
	host.ManagedModel3D = false
	run(ErrPreviewSourceUnavailable, false, 0)
	host.ManagedModel3D = true
	p.content = []byte("changed")
	run(ErrPreviewSourceRefreshRequired, true, 0)
	p.content = []byte("fixture")
	checks, denyAt = 0, 3
	run(denied, true, 0)
	checks, denyAt = 0, 4
	run(denied, true, 1)
	run(nil, true, 1)
	if req.CheckDatasetRead == nil {
		t.Fatal("missing response check")
	}
	denyAt = checks + 1
	if !errors.Is(req.CheckDatasetRead(t.Context()), denied) {
		t.Fatal("final revocation ignored")
	}
}
