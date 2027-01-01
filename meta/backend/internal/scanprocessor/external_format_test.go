package scanprocessor

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	commonJSON "github.com/addp/common/jsonmap"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/models"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanresource"
)

type scanOwnerToken string

func (s scanOwnerToken) Token(context.Context, uint) (string, error)   { return string(s), nil }
func (s scanOwnerToken) PlatformToken(context.Context) (string, error) { return string(s), nil }

func TestExternalMatchAddsIdentityAllowsRuntimeBoundTableOverride(t *testing.T) {
	if externalMatchAddsIdentity(format.FormatORC, format.FormatORC, false) {
		t.Fatal("same runtime-bound table identity should not add a second match")
	}
	if !externalMatchAddsIdentity(format.FormatCSV, format.FormatORC, false) {
		t.Fatal("different format identity should remain ambiguous")
	}
	if !externalMatchAddsIdentity(format.FormatORC, format.FormatORC, true) {
		t.Fatal("a second external match should remain ambiguous")
	}
	if !externalMatchAddsIdentity(format.FormatLAS, format.FormatLAS, false) {
		t.Fatal("non-runtime-bound built-in identity must remain reserved")
	}
}

func TestBasicLASRescanUsesContentAndPreservesItem(t *testing.T) {
	const manifest = `{"protocol":"addp.format.table/v1","descriptor":{"id":"geology.well-log-las","version":"1","format":"well_log_las","data_type":"table","layouts":["single"],"identification":{"extensions":[".las"]}}}`
	const digest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	enabled := true
	matchAll := false
	probes := 0
	var hostPort int
	binding := client.ExternalFormatBinding{EngineID: 7, ManifestDigest: digest, Manifest: json.RawMessage(manifest)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer owner" {
			t.Error("missing scan owner")
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/system/runtime/format-bindings":
			choices := []client.ExternalFormatBinding{}
			if enabled && r.URL.Query().Get("extension") == ".las" {
				choices = append(choices, binding)
			}
			json.NewEncoder(w).Encode(choices)
		case "/api/v1/system/runtime/format-bindings/well_log_las":
			json.NewEncoder(w).Encode(binding)
		case "/api/v1/system/runtime/engine-descriptors/7":
			json.NewEncoder(w).Encode(commonModels.EngineRuntimeDescriptor{ID: 7, EngineType: "geopython_workflow", IsBuiltin: true, LifecycleState: "active", RuntimeEndpoint: &commonModels.EngineRuntimeEndpoint{Protocol: "http", Host: "127.0.0.1", Port: hostPort}})
		case "/api/formats/well_log_las/" + digest + "/probe":
			data, err := io.ReadAll(r.Body)
			if err != nil || len(data) > 8192 {
				t.Errorf("bad prefix %d: %v", len(data), err)
			}
			probes++
			json.NewEncoder(w).Encode(map[string]bool{"matched": matchAll || strings.HasPrefix(string(data), "~Version")})
		default:
			t.Error("unexpected basic call", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	endpoint, _ := url.Parse(server.URL)
	hostPort, _ = strconv.Atoi(endpoint.Port())
	repo := metaRepo.NewScanRepository(openObjectCatalogProcessorTestDB(t))
	parent, err := repo.UpsertNode(1, 7, nil, "bucket", "addp", strPtr("addp"), scanresource.ObjectBucketNodeAttributes("addp"))
	if err != nil {
		t.Fatal(err)
	}
	p := New(repo, nil, nil)
	p.formatSystem = client.NewSystemServiceClient(server.URL, scanOwnerToken("owner"), server.Client())
	engine := &commonModels.Engine{ID: 7, EngineType: "minio"}
	run := func(ctx context.Context, name, raw string) (*models.MetaItem, error) {
		res := scanresource.StorageResource{RootName: "addp", Path: name, FullPath: "addp/" + name, Format: "las", SizeBytes: int64(len(raw)), ETag: "version1", EngineCatalogPath: plugin.ObjectItemPath(7, "addp", name)}
		plan := scanresource.PlanObjectSingleItem(7, res, name, "object")
		r, err := p.Process(ctx, ObjectSingleInput(engine, 1, 7, parent, plan, res, plan.Attributes, name, staticObjectContentReader{content: raw}, nil, "basic"))
		return r.Item, err
	}
	ctx := scanresource.WithCollectionReadCheck(t.Context(), func(context.Context, *commonModels.Engine) error { return nil })
	ctx = scanresource.WithCommittedContentTargets(ctx, []plugin.EngineCatalogPath{plugin.ObjectItemPath(7, "addp", "well.las"), plugin.ObjectItemPath(7, "addp", "cloud.las"), plugin.ObjectItemPath(7, "addp", "unknown.las"), plugin.ObjectItemPath(7, "addp", "readme.txt")})
	old, err := repo.UpsertItemWithDepth(1, 7, parent, "object", "well.las", "addp/well.las", models.JSONMap{
		"storage":   map[string]any{"bucket": "addp", "name": "well.las", "physical_path": "addp/well.las"},
		"item":      map[string]any{"format": "las", "data_type": "point_cloud", "layout": "single"},
		"type_info": map[string]any{"point_cloud": map[string]any{"point_count": 12}},
	}, nil, nil, nil, models.ScannedDepthDeep)
	if err != nil {
		t.Fatal(err)
	}
	well := "~Version\n" + strings.Repeat("1 ", 5000)
	for _, tc := range []struct{ name, raw, format string }{
		{"well.las", well, "well_log_las"}, {"cloud.las", "LASF" + strings.Repeat("\x00", 223), "las"}, {"unknown.las", "no LAS content", "unknown"},
	} {
		item, err := run(ctx, tc.name, tc.raw)
		if err != nil {
			t.Fatal(err)
		}
		if commonJSON.String(item.Attributes, "item", "format") != tc.format {
			t.Fatalf("%s: %#v", tc.name, item.Attributes)
		}
		if tc.name == "well.las" && (item.ID != old.ID || item.ScannedDepth != "basic" || len(commonJSON.Section(item.Attributes, "type_info.point_cloud")) != 0 || commonJSON.String(item.Attributes, "item.format_plugin", "id") != "geology.well-log-las") {
			t.Fatalf("stale or replaced item: %+v", item)
		}
	}
	if _, err := run(ctx, "outside.las", well); err == nil {
		t.Fatal("outside target accepted")
	}
	if _, err := run(ctx, "readme.txt", "unrelated content"); err != nil || probes != 3 {
		t.Fatalf("unrelated file triggered a probe, probes=%d err=%v", probes, err)
	}
	matchAll = true
	ambiguous, err := run(ctx, "cloud.las", "LASF"+strings.Repeat("\x00", 223))
	if err != nil || commonJSON.String(ambiguous.Attributes, "item", "format") != "unknown" {
		t.Fatalf("ambiguous match=%+v err=%v", ambiguous, err)
	}
	newItem, err := run(t.Context(), "unscoped.las", well)
	if err != nil || commonJSON.String(newItem.Attributes, "item", "format") != "unknown" || probes != 4 {
		t.Fatalf("unscoped item=%+v probes=%d err=%v", newItem, probes, err)
	}
	enabled = false
	if _, err := run(ctx, "well.las", well); err == nil {
		t.Fatal("disabled reader silently replaced a proven item")
	}
	stored, found, err := repo.FindItemByFullName(1, 7, "addp/well.las")
	if err != nil || !found || stored.ID != old.ID || commonJSON.String(stored.Attributes, "item", "format") != "well_log_las" || probes != 4 {
		t.Fatalf("stored=%+v probes=%d err=%v", stored, probes, err)
	}
}

func TestExternalTableFactsKeepOneFormatNamespace(t *testing.T) {
	for _, tc := range []struct {
		name       string
		info, want map[string]any
	}{
		{"field_sample", map[string]any{"field_sample": map[string]any{"unit": "m"}}, map[string]any{"unit": "m"}},
		{"well_log_las", map[string]any{"well_log_las": map[string]any{"step": 0, "curve_units": map[string]any{"GR": "API"}}}, map[string]any{"step": 0, "curve_units": map[string]any{"GR": "API"}}},
		{"feather", map[string]any{"source_version": "v1"}, map[string]any{"source_version": "v1"}},
		{"mixed", map[string]any{"mixed": map[string]any{"unit": "m"}, "source_version": "v2"}, map[string]any{"mixed": map[string]any{"unit": "m"}, "source_version": "v2"}},
		{"isolated", map[string]any{"format_info": map[string]any{"other": "foreign"}}, map[string]any{"format_info": map[string]any{"other": "foreign"}}},
		{"empty", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attrs := models.JSONMap{"format_info": map[string]any{
				tc.name: map[string]any{tc.name: map[string]any{"stale": true}},
				"other": map[string]any{"unit": "ft"},
			}}
			applyExternalTableFacts(attrs, format.FormatType(tc.name), format.TableDescribeResult{FormatInfo: tc.info})
			want := map[string]any{"other": map[string]any{"unit": "ft"}}
			if tc.want != nil {
				want[tc.name] = tc.want
			}
			if !reflect.DeepEqual(attrs["format_info"], want) {
				t.Fatalf("format_info = %#v, want %#v", attrs["format_info"], want)
			}
		})
	}
}
