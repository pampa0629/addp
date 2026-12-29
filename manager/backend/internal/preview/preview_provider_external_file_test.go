package preview

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	"github.com/addp/common/format/external"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/manager/internal/models"
	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/ipc"
	"github.com/apache/arrow-go/v18/arrow/memory"
)

func TestExternalObjectTableUsesFilePreview(t *testing.T) {
	attrs := externalPreviewTestAttributes("LAS")
	req := &PreviewResolverRequest{
		Engine: &commonModels.Engine{EngineType: "minio"}, ItemType: "object",
		Locator:  &resourcetree.ResourceLocator{Type: resourcetree.TypeObject},
		Metadata: &commonModels.MetaNode{Attributes: attrs},
	}
	providerReq := &PreviewRequest{Table: "well.las", Attributes: attrs}
	if got := providerNamesForMeta(req, providerReq); !reflect.DeepEqual(got, []string{"builtin:file-table"}) {
		t.Fatalf("external table preview routes = %v", got)
	}
	req.Engine.EngineType = "s3"
	if got := providerNamesForMeta(req, providerReq); len(got) != 0 {
		t.Fatalf("unsupported external table routed to %v", got)
	}
}

func TestBindExternalTableProviderForFileUsesSelectedSystemRelease(t *testing.T) {
	const digest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const pluginID = "geology.well-log-las"
	const pluginVersion = "1.0.0"
	manifest := format.ExternalTableRelease{Protocol: format.ExternalTableProtocol, Descriptor: format.FormatDescriptor{
		ID: pluginID, Version: pluginVersion, Format: format.FormatType("well_log_las"), DataType: "table", Layouts: []string{"single"},
		Identification: format.FormatIdentification{Extensions: []string{".las"}},
	}}
	rawManifest, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	host := httptest.NewServer(http.NotFoundHandler())
	defer host.Close()
	hostURL, err := url.Parse(host.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(hostURL.Port())
	if err != nil {
		t.Fatal(err)
	}
	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/system/runtime/format-bindings/well_log_las" {
			_ = json.NewEncoder(w).Encode(commonClient.ExternalFormatBinding{EngineID: 7, ManifestDigest: digest, Manifest: rawManifest})
			return
		}
		if r.URL.Path == "/api/v1/system/runtime/engine-descriptors/7" {
			_ = json.NewEncoder(w).Encode(commonModels.EngineRuntimeDescriptor{ID: 7, EngineType: "geopython_workflow", IsBuiltin: true, LifecycleState: "active", RuntimeEndpoint: &commonModels.EngineRuntimeEndpoint{Protocol: "http", Host: hostURL.Hostname(), Port: port}})
			return
		}
		http.NotFound(w, r)
	}))
	defer system.Close()
	resolver := NewPreviewResolver(NewPreviewRegistry(), nil, nil, commonClient.NewSystemServiceClient(system.URL, previewRuntimeTokenSource{}, system.Client()))
	tenant := uint(7)
	attrs := map[string]interface{}{
		"item":    map[string]interface{}{"data_type": "table", "format": "well_log_las", "layout": "single", "format_plugin": map[string]interface{}{"id": pluginID, "version": pluginVersion}},
		"storage": map[string]interface{}{"content_hash": "sha256-las"},
	}
	providerReq := &PreviewRequest{
		Locator: "addp://engine/14/path/well.las", Engine: &models.Engine{ID: 14, EngineType: "nfs", ConnectionInfo: models.ConnectionInfo{"mount_path": "/mnt/nfs"}},
		EnginePlugin: &recordingContentPlugin{engineType: "nfs", content: []byte("~Version\n")}, ItemType: "file", Table: "well.las", TenantID: &tenant,
		ProviderPath: plugin.FileItemPath(14, "well.las"), Attributes: attrs,
		CheckNativeTableRead: func(context.Context, plugin.EngineCatalogPath) error { return nil },
	}
	req := &PreviewResolverRequest{TenantID: &tenant}
	if err := resolver.bindRuntimeScopeTableReader(context.Background(), req, providerReq); err != nil {
		t.Fatal(err)
	}
	if providerReq.RuntimeTableProvider == nil || providerReq.RuntimeTableProvider.Format() != format.FormatType("well_log_las") {
		t.Fatalf("runtime table provider = %#v", providerReq.RuntimeTableProvider)
	}
}

func TestExternalObjectTablePreview(t *testing.T) {
	const source = "verified LAS file contents"
	schema := arrow.NewSchema([]arrow.Field{{Name: "DEPT", Type: arrow.PrimitiveTypes.Float64, Nullable: true}}, nil)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != source {
			t.Errorf("host received %q, %v", body, err)
		}
		switch r.URL.Path {
		case "/inspect":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"table":{"row_count":3,"fields":[{"name":"DEPT","type":"double","nullable":true}]},"format_info":{}}`)
		case "/read":
			if r.URL.Query().Get("offset") != "2" || r.URL.Query().Get("limit") != "2" {
				t.Errorf("wrong page request: %s", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/vnd.apache.arrow.stream")
			builder := array.NewRecordBuilder(memory.DefaultAllocator, schema)
			defer builder.Release()
			builder.Field(0).(*array.Float64Builder).AppendNull()
			record := builder.NewRecordBatch()
			defer record.Release()
			writer := ipc.NewWriter(w, ipc.WithSchema(schema))
			if err := writer.Write(record); err != nil {
				t.Error(err)
			}
			if err := writer.Close(); err != nil {
				t.Error(err)
			}
		default:
			t.Errorf("unexpected host call %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client, err := external.NewTableClient(server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		name      string
		body      string
		denyAt    int
		wantErr   error
		wantCalls int32
	}{
		{"tail page preserves null and exact total", source, 0, nil, 2},
		{"no grant never opens the source", source, 1, ErrSourceAuthorizationRequired, 0},
		{"changed bytes never reach host", source + "!", 0, ErrPreviewSourceRefreshRequired, 0},
		{"revoked before send", source, 2, ErrSourceAuthorizationRequired, 0},
		{"revoked before batch delivery", source, 4, ErrSourceAuthorizationRequired, 2},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			calls.Store(0)
			tenant := uint(7)
			target := plugin.ObjectItemPath(12, "samples", "well.las")
			store := &recordingContentPlugin{engineType: "minio", content: []byte(scenario.body)}
			checks := 0
			req := &PreviewRequest{Engine: &models.Engine{ID: 12, EngineType: "minio"}, EnginePlugin: store,
				TenantID: &tenant, ProviderPath: target, PhysicalPath: "samples/well.las", Locator: "sample", ScannedDepth: "deep",
				Page: 2, PageSize: 2, Attributes: externalPreviewTestAttributes(source),
			}
			req.externalTable = func(context.Context) (*external.TableClient, format.ExternalTableRelease, error) {
				return client, format.ExternalTableRelease{Descriptor: format.FormatDescriptor{ID: "test.external-table", Version: "2"}}, nil
			}
			req.CheckNativeTableRead = func(_ context.Context, got plugin.EngineCatalogPath) error {
				if !reflect.DeepEqual(target, got) {
					t.Fatalf("authorization checked a different target: %v", got)
				}
				checks++
				if checks == scenario.denyAt {
					return ErrSourceAuthorizationRequired
				}
				return nil
			}
			page, err := NewFileTablePreviewProvider().Preview(t.Context(), req)
			if !errors.Is(err, scenario.wantErr) || calls.Load() != scenario.wantCalls {
				t.Fatalf("preview err=%v, host calls=%d", err, calls.Load())
			}
			if scenario.wantErr != nil {
				if page != nil || (scenario.denyAt == 1 && store.openedPath.EngineID != 0) {
					t.Fatalf("denied preview opened the source or returned a page: %+v", page)
				}
				return
			}
			if page == nil || !reflect.DeepEqual(page.Total, models.ExactPreviewTotal(3)) || page.HasMore ||
				!reflect.DeepEqual(page.Rows, []map[string]interface{}{{"DEPT": nil}}) {
				t.Fatalf("unexpected last page: %+v", page)
			}
		})
	}
}

func TestExternalObjectTablePreviewConvertsTypedArrowValues(t *testing.T) {
	const source = "verified typed table contents"
	observed := time.Date(2026, time.January, 2, 3, 4, 5, 6_000_000, time.UTC)
	schema := arrow.NewSchema([]arrow.Field{
		{Name: "NAME", Type: arrow.BinaryTypes.String, Nullable: true},
		{Name: "COUNT", Type: arrow.PrimitiveTypes.Int64, Nullable: true},
		{Name: "DAY", Type: arrow.FixedWidthTypes.Date32, Nullable: true},
		{Name: "OBSERVED", Type: &arrow.TimestampType{Unit: arrow.Microsecond, TimeZone: "UTC"}, Nullable: true},
		{Name: "PAYLOAD", Type: arrow.BinaryTypes.Binary, Nullable: true},
	}, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/inspect":
			fmt.Fprint(w, `{"table":{"row_count":1,"fields":[{"name":"NAME","type":"string","nullable":true},{"name":"COUNT","type":"bigint","nullable":true},{"name":"DAY","type":"date","nullable":true},{"name":"OBSERVED","type":"timestamp","nullable":true},{"name":"PAYLOAD","type":"bytes","nullable":true}]},"format_info":{}}`)
		case "/read":
			w.Header().Set("Content-Type", "application/vnd.apache.arrow.stream")
			builder := array.NewRecordBuilder(memory.DefaultAllocator, schema)
			defer builder.Release()
			builder.Field(0).(*array.StringBuilder).Append("typed")
			builder.Field(1).(*array.Int64Builder).Append(7)
			builder.Field(2).(*array.Date32Builder).Append(arrow.Date32FromTime(observed))
			stamp, err := arrow.TimestampFromTime(observed, arrow.Microsecond)
			if err != nil {
				t.Error(err)
				return
			}
			builder.Field(3).(*array.TimestampBuilder).Append(stamp)
			builder.Field(4).(*array.BinaryBuilder).Append([]byte{1, 2, 3})
			record := builder.NewRecordBatch()
			defer record.Release()
			writer := ipc.NewWriter(w, ipc.WithSchema(schema))
			if err := writer.Write(record); err != nil {
				t.Error(err)
			}
			if err := writer.Close(); err != nil {
				t.Error(err)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := external.NewTableClient(server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	tenant := uint(7)
	target := plugin.ObjectItemPath(12, "samples", "typed.orc")
	req := &PreviewRequest{Engine: &models.Engine{ID: 12, EngineType: "minio"},
		EnginePlugin: &recordingContentPlugin{engineType: "minio", content: []byte(source)},
		TenantID:     &tenant, ProviderPath: target, PhysicalPath: "samples/typed.orc", Locator: "typed", ScannedDepth: "deep", Page: 1, PageSize: 20,
		Attributes: externalPreviewTestAttributes(source)}
	req.externalTable = func(context.Context) (*external.TableClient, format.ExternalTableRelease, error) {
		return client, format.ExternalTableRelease{Descriptor: format.FormatDescriptor{ID: "test.external-table", Version: "2"}}, nil
	}
	req.CheckNativeTableRead = func(context.Context, plugin.EngineCatalogPath) error { return nil }

	page, err := NewFileTablePreviewProvider().Preview(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	want := []map[string]interface{}{{
		"NAME": "typed", "COUNT": int64(7), "DAY": observed.Truncate(24 * time.Hour), "OBSERVED": observed, "PAYLOAD": []byte{1, 2, 3},
	}}
	if page == nil || !reflect.DeepEqual(page.Rows, want) || !reflect.DeepEqual(page.Total, models.ExactPreviewTotal(1)) {
		t.Fatalf("typed external preview = %+v, want rows=%+v total=1", page, want)
	}
}

func externalPreviewTestAttributes(source string) map[string]interface{} {
	return map[string]interface{}{
		"item": map[string]interface{}{
			"format": "test_external_table", "data_type": "table", "layout": "single",
			"format_plugin": map[string]interface{}{"id": "test.external-table", "version": "1"},
		},
		"storage": map[string]interface{}{"content_hash": fmt.Sprintf("%x", sha256.Sum256([]byte(source))),
			"content_hash_algorithm": "sha256", "total_size": len(source)},
	}
}
