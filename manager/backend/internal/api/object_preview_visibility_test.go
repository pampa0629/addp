package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/elasticsearch"
	"github.com/addp/common/engine/plugins/ftp"
	gitplugin "github.com/addp/common/engine/plugins/git"
	"github.com/addp/common/engine/plugins/hdfs"
	"github.com/addp/common/engine/plugins/minio"
	"github.com/addp/common/engine/plugins/nfs"
	"github.com/addp/common/engine/plugins/rustfs"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/preview"
	"github.com/gin-gonic/gin"
)

type objectVisibilityFixture struct {
	expected                 *plugin.EngineCatalogPath
	visible, readable, wrong bool
	err                      error
	calls                    int
}

func (f *objectVisibilityFixture) CheckManagerObjectPreview(_ context.Context, credential string, targets []plugin.EngineCatalogPath) (*authorization.SourceObjectPreviewCheck, error) {
	f.calls++
	if f.expected != nil && (len(targets) != 1 || !reflect.DeepEqual(*f.expected, targets[0])) {
		return nil, errors.New("lost Git catalog identity")
	}
	if credential != "addp_at_original_user" {
		return nil, errors.New("wrong original credential")
	}
	if f.err != nil {
		return nil, f.err
	}
	fp := ""
	if f.visible {
		fp = commonmodels.GenerateItemFingerprint(targets[0].EngineID, targets[0].StoragePath())
	}
	if f.wrong {
		fp = strings.Repeat("f", 64)
	}
	return &authorization.SourceObjectPreviewCheck{ObservedAt: time.Now(), Targets: []authorization.SourceVisibilityTargetCheck{{SourceMetadataTargetCheck: authorization.SourceMetadataTargetCheck{Target: targets[0], Visible: f.visible}, ContentReadable: f.readable, ItemFingerprint: fp}}}, nil
}

type objectVisibilityProvider struct {
	kind   string
	calls  int
	during func()
}

func (p *objectVisibilityProvider) Name() string {
	switch p.kind {
	case "rustfs":
		return "builtin:object-catalog"
	case "elasticsearch":
		return "builtin:document-record-set"
	case "minio", "hdfs", "ftp":
		return "builtin:file-table"
	default:
		return "builtin:file-catalog"
	}
}
func (p *objectVisibilityProvider) Preview(context.Context, *preview.PreviewRequest) (*models.TablePreview, error) {
	p.calls++
	if p.during != nil {
		p.during()
	}
	return &models.TablePreview{Mode: "object", Columns: []string{}, Rows: []map[string]interface{}{{"station": "private-sample-row"}}, Object: &models.ObjectPreview{Path: "images/private.tif", URL: "https://private.invalid/content"}}, nil
}

func TestObjectPreviewVisibilityAndFinalRecheck(t *testing.T) {
	for _, fixture := range []struct{ kind, format string }{
		{"git", "markdown"}, {"elasticsearch", "index"}, {"ftp", "csv"}, {"ftp", "json"}, {"ftp", "parquet"}, {"ftp", "geojson"}, {"ftp", "jpeg"}, {"ftp", "tiff"}, {"hdfs", "csv"}, {"hdfs", "json"}, {"hdfs", "parquet"}, {"nfs", "tiff"}, {"nfs", "kml"}, {"nfs", "kmz"}, {"nfs", "netcdf"}, {"rustfs", "tiff"}, {"minio", "parquet"}, {"minio", "geojson"},
		{"rustfs", "tsv"}, {"rustfs", "feather"}, {"rustfs", "orc"}, {"rustfs", "excel"}, {"rustfs", "geopackage"},
		{"rustfs", "netcdf"}, {"rustfs", "pdf"}, {"rustfs", "docx"}, {"rustfs", "pptx"}, {"rustfs", "glb"},
	} {
		t.Run(fixture.kind+"/"+fixture.format, func(t *testing.T) {
			exerciseObjectPreviewVisibilityAndFinalRecheck(t, fixture.kind, fixture.format)
		})
	}
}
func exerciseObjectPreviewVisibilityAndFinalRecheck(t *testing.T, kind, format string) {
	// Formal resolver and HTTP owner; only System observations and Provider I/O
	// are fixtures. No running service or real authorization is mutated.
	previous, previousErr := plugin.Get(kind)
	switch kind {
	case "git":
		plugin.Register(&gitplugin.Plugin{})
	case "elasticsearch":
		plugin.Register(&elasticsearch.ElasticsearchPlugin{})
	case "ftp":
		plugin.Register(&ftp.FTPPlugin{})
	case "hdfs":
		plugin.Register(&hdfs.HDFSPlugin{})
	case "rustfs":
		plugin.Register(&rustfs.RustFSPlugin{})
	case "minio":
		plugin.Register(&minio.MinIOPlugin{})
	default:
		plugin.Register(&nfs.NFSPlugin{})
	}
	t.Cleanup(func() {
		if previousErr == nil {
			plugin.Register(previous)
		} else {
			plugin.Unregister(kind)
		}
	})
	for _, tc := range []struct {
		name                  string
		visible, readable     bool
		during                string
		err                   error
		wrong, noChecker      bool
		badLocator            bool
		status, reads, checks int
		private               bool
	}{
		{name: "no target Grant", status: 404, checks: 1},
		{name: "metadata only", visible: true, status: 200, checks: 1},
		{name: "current read", visible: true, readable: true, status: 200, reads: 1, checks: 2, private: true},
		{name: "withdrawn before request", status: 404, checks: 1},
		{name: "expired before request", status: 404, checks: 1},
		{name: "revoke in flight", visible: true, readable: true, during: "hide", status: 404, reads: 1, checks: 2},
		{name: "expire in flight", visible: true, readable: true, during: "hide", status: 404, reads: 1, checks: 2},
		{name: "read withdrawn metadata retained", visible: true, readable: true, during: "metadata", status: 200, reads: 1, checks: 2},
		{name: "dependency before provider", err: client.ErrMetadataQueryUnavailable, status: 503, checks: 1},
		{name: "dependency after provider", visible: true, readable: true, during: "outage", status: 503, reads: 1, checks: 2},
		{name: "credential rejected", err: client.ErrMetadataCredentialRejected, status: 401, checks: 1},
		{name: "function rejected", err: client.ErrMetadataQueryDenied, status: 403, checks: 1},
		{name: "different formal item", visible: true, wrong: true, status: 404, checks: 1},
		{name: "checker unavailable", noChecker: true, status: 503},
		{name: "different locator path for an authorized item ID", visible: true, readable: true, badLocator: true, status: 404},
	} {
		if tc.badLocator && kind != "minio" && kind != "git" {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			attributes := map[string]interface{}{"schema_version": 1, "item": map[string]interface{}{"data_type": "media", "format": "tiff", "layout": "single", "refs": []map[string]interface{}{{"path": "images/private.tif"}}},
				"storage":     map[string]interface{}{"physical_path": "images/private.tif", "content_versions": map[string]interface{}{"sha256": "private-version-digest"}},
				"format_info": map[string]interface{}{"tiff": map[string]interface{}{"page_summary": "private-page-directory"}}, "type_info": map[string]interface{}{"media": map[string]interface{}{"statistics": "private-statistics"}}}
			itemType := "file"
			if kind == "rustfs" {
				itemType = "object"
			}
			fullName, name := "images/private.tif", "private.tif"
			var gitPath *plugin.EngineCatalogPath
			if kind == "git" {
				path := gitplugin.FilePath(gitplugin.RefPath(9, []string{"team", "nested"}, "repo", gitplugin.KindBranch, "feature/api"), "docs/private.md")
				gitPath = &path
				fullName, name = path.StoragePath(), "private.md"
				attributes["item"] = map[string]interface{}{"data_type": "document", "format": format, "layout": "single"}
				attributes["storage"] = map[string]interface{}{"physical_path": fullName, "catalog_path": path, "content_versions": map[string]interface{}{"sha256": "private-version-digest"}}
			}
			if format == "kml" || format == "kmz" || format == "netcdf" {
				name = "private." + format
				if format == "netcdf" {
					name = "private.nc"
				}
				fullName = "maps/" + name
				attributes["item"] = map[string]interface{}{"data_type": "container", "format": format, "layout": "single"}
				attributes["storage"] = map[string]interface{}{"physical_path": fullName, "content_versions": map[string]interface{}{"sha256": "private-version-digest"}}
			}
			if kind == "elasticsearch" {
				itemType, fullName, name = "index", "orders.v1", "orders.v1"
				attributes["item"] = map[string]interface{}{"data_type": "table", "layout": "single"}
			}
			if kind == "hdfs" || kind == "ftp" && format != "tiff" {
				name = "private." + format
				fullName = "samples/" + name
				dataType := "table"
				if format == "jpeg" {
					dataType = "media"
				}
				attributes["item"] = map[string]interface{}{"data_type": dataType, "format": format, "layout": "single"}
				attributes["storage"] = map[string]interface{}{"engine_type": kind, "physical_path": fullName, "content_versions": map[string]interface{}{"sha256": "private-version-digest"}}
			}
			if kind == "minio" {
				itemType, fullName, name = "object", "samples/data/private."+format, "private."+format
				attributes["item"] = map[string]interface{}{"data_type": "table", "format": format, "layout": "single"}
				attributes["storage"] = map[string]interface{}{"physical_path": fullName, "content_versions": map[string]interface{}{"sha256": "private-version-digest"}}
			}
			item, _ := json.Marshal(map[string]interface{}{"id": 1, "tenant_id": 1, "engine_id": 9, "item_type": itemType, "name": name, "full_name": fullName,
				"fingerprint": commonmodels.GenerateItemFingerprint(9, fullName), "scanned_depth": "deep", "size_bytes": 987654, "row_count": 12345, "attributes": attributes})
			provider := &objectVisibilityProvider{kind: kind}
			if kind == "ftp" && (format == "jpeg" || format == "tiff") {
				provider.kind = "file"
			}
			registry := preview.NewPreviewRegistry()
			registry.Register(provider)
			resolver := preview.NewPreviewResolver(registry, apiDownloadTestSystemClient(t, 9, kind), apiDownloadTestMetaItemClient(t, string(item)))
			fixture := &objectVisibilityFixture{expected: gitPath, visible: tc.visible, readable: tc.readable, err: tc.err, wrong: tc.wrong}
			provider.during = func() {
				switch tc.during {
				case "hide":
					fixture.visible = false
					fixture.readable = false
				case "metadata":
					fixture.readable = false
				case "outage":
					fixture.err = client.ErrMetadataQueryUnavailable
				}
			}
			handler := NewExplorerHandler(nil, resolver, nil, nil, nil)
			if !tc.noChecker {
				handler.SetObjectPreviewChecker(fixture)
			}
			router := gin.New()
			router.Use(func(c *gin.Context) { setTenantAuthContextForTest(c, 1, 33); c.Next() })
			router.GET("/preview", handler.Preview)
			locatorPath := fullName
			if tc.badLocator {
				locatorPath = "samples/data/neighbor." + format
			}
			query := "/preview?locator=" + urlQueryEscape("addp://engine/9/path/"+locatorPath+"?type="+itemType+"&item_id=1")
			if gitPath != nil {
				id := uint(1)
				loc, err := resourcetree.LocatorFromCatalogPath(*gitPath, resourcetree.TypeFile, nil, &id)
				if err != nil {
					t.Fatal(err)
				}
				if tc.badLocator {
					loc.CatalogPath.Segments[4].Kind = gitplugin.KindTag
				}
				query = "/preview?locator=" + urlQueryEscape(loc.ToURI())
			}
			if (format == "kml" || format == "kmz") && tc.reads == 0 {
				// A saved layer URL must still check the parent Grant before
				// selecting GeoPython or opening another page.
				query += "&child_name=sites&page=2"
			}
			req := httptest.NewRequest("GET", query, nil)
			req.Header.Set("Authorization", "Bearer addp_at_original_user")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			if response.Code != tc.status || provider.calls != tc.reads || fixture.calls != tc.checks {
				t.Fatalf("status=%d reads=%d checks=%d body=%s", response.Code, provider.calls, fixture.calls, response.Body.String())
			}
			if response.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("cacheable preview")
			}
			raw := response.Body.String()
			if tc.private {
				if !strings.Contains(raw, "private-version-digest") || !strings.Contains(raw, "private.invalid/content") || !strings.Contains(raw, "private-sample-row") {
					t.Fatal("read preview lost current full response")
				}
				return
			}
			for _, secret := range []string{"private-version-digest", "private-page-directory", "private-statistics", "private.invalid", "private-sample-row", "987654", "12345", "content_versions", "physical_path", "\"refs\""} {
				if strings.Contains(raw, secret) {
					t.Fatalf("restricted fact escaped: %s", secret)
				}
			}
			var body map[string]interface{}
			if json.Unmarshal(response.Body.Bytes(), &body) != nil {
				t.Fatal("invalid JSON")
			}
			if tc.status != 200 {
				if len(body) > 2 || body["data"] != nil || strings.Contains(raw, fullName) {
					t.Fatal("denial leaked target")
				}
				return
			}
			if body["preview_type"] != "metadata_only" {
				t.Fatal("metadata was routed to content preview")
			}
			data := body["data"].(map[string]interface{})
			if data["mode"] != "metadata_only" || data["object"] != nil || data["item_meta"] == nil || len(data["rows"].([]interface{})) != 0 {
				t.Fatal("unsafe metadata-only shape")
			}
			meta := data["item_meta"].(map[string]interface{})
			if meta["full_name"] != fullName || meta["row_count"] != nil || len(meta["attributes"].([]interface{})) != 2 {
				t.Fatal("metadata allowlist missing or oversized")
			}
		})
	}
}

func objectPreviewFingerprint() string {
	return commonmodels.GenerateItemFingerprint(9, "images/private.tif")
}
