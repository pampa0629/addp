package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/engine/plugin"
	commoni18n "github.com/addp/common/middleware/i18n"
	commonModels "github.com/addp/common/models"
	"github.com/addp/manager/internal/service"
	"github.com/gin-gonic/gin"
)

type parquetContentReadCheck func(context.Context, uint, string, plugin.EngineCatalogPath, int64) error

func (f parquetContentReadCheck) CheckManagerParquetRead(ctx context.Context, tenant uint, credential string, target plugin.EngineCatalogPath, version int64) error {
	return f(ctx, tenant, credential, target, version)
}

func TestMinIOParquetContentChecksCurrentGrantBeforeDelivery(t *testing.T) {
	const source, original = "bucket/geo/points.parquet", "PAR1 original bytes"
	previous, previousErr := plugin.Get("minio")
	plugin.Register(newAPIDownloadTestObjectPlugin("minio", map[string]string{source: original}))
	t.Cleanup(func() {
		if previousErr == nil {
			plugin.Register(previous)
		} else {
			plugin.Unregister("minio")
		}
	})
	metadata := service.NewMetadataService(nil, apiDownloadTestSystemClient(t, 9, "minio"), apiDownloadTestMetaItemClient(t, `{
		"id":1,"tenant_id":1,"engine_id":9,"item_type":"object","name":"points.parquet","full_name":"bucket/geo/points.parquet",
		"attributes":{"item":{"layout":"single","format":"parquet","data_type":"table"},"storage":{"physical_path":"bucket/geo/points.parquet"}}
	}`), nil, nil)
	download := NewDownloadHandler(metadata, apiDownloadProtectionGate{})
	explorer := NewExplorerHandler(nil, nil, metadata, apiDownloadProtectionGate{}, nil)
	router := gin.New()
	router.Use(func(c *gin.Context) { setTenantAuthContextForTest(c, 1, 1); c.Next() })
	router.GET("/downloads/file", download.DownloadFile)
	router.GET("/storage-stream", explorer.StorageStream)
	router.GET("/storage-assets/:engine_id/items/:item_id/*storage_ref", explorer.StorageAsset)
	locator := "addp://engine/9/path/" + source + "?type=object&item_id=1"
	streamURL := "/storage-stream?locator=" + urlQueryEscape(locator) + "&storage_ref=" + urlQueryEscape(source)
	for _, route := range []struct {
		name, url, rangeHeader, body string
		status                       int
	}{
		{name: "download", url: "/downloads/file?locator=" + urlQueryEscape(locator), body: original, status: 200},
		{name: "stream", url: streamURL, body: original, status: 200},
		{name: "stream Range", url: streamURL, rangeHeader: "bytes=5-12", body: original[5:13], status: 206},
		{name: "asset Range", url: "/storage-assets/9/items/1/" + source, rangeHeader: "bytes=5-12", body: original[5:13], status: 206},
	} {
		t.Run(route.name, func(t *testing.T) {
			for _, scenario := range []struct {
				name   string
				denyAt int
				status int
				checks int
			}{
				{name: "current grant", status: route.status, checks: 3},
				{name: "revoked before source access", denyAt: 1, status: 403, checks: 1},
				{name: "revoked before open", denyAt: 2, status: 403, checks: 2},
				{name: "revoked before response", denyAt: 3, status: 403, checks: 3},
			} {
				t.Run(scenario.name, func(t *testing.T) {
					checks := 0
					metadata.SetParquetContentChecker(parquetContentReadCheck(func(_ context.Context, tenant uint, credential string, target plugin.EngineCatalogPath, version int64) error {
						checks++
						if tenant != 1 || credential != "addp_at_current_user" || target.EngineID != 9 || target.StringPath() != source || version != 1 {
							return errors.New("content read used a different source authorization target")
						}
						if checks == scenario.denyAt {
							return client.ErrManagerPreviewReadDenied
						}
						return nil
					}))
					req := httptest.NewRequest(http.MethodGet, route.url, nil)
					req.Header.Set("Authorization", "Bearer addp_at_current_user")
					if route.rangeHeader != "" {
						req.Header.Set("Range", route.rangeHeader)
					}
					resp := httptest.NewRecorder()
					router.ServeHTTP(resp, req)
					if resp.Code != scenario.status || checks != scenario.checks || resp.Header().Get("Cache-Control") != "no-store" {
						t.Fatalf("status=%d checks=%d cache=%q", resp.Code, checks, resp.Header().Get("Cache-Control"))
					}
					if scenario.denyAt == 0 && resp.Body.String() != route.body {
						t.Fatal("response did not preserve the requested bytes")
					}
					if scenario.denyAt == 0 && route.rangeHeader != "" && resp.Header().Get("Content-Range") != fmt.Sprintf("bytes 5-12/%d", len(original)) {
						t.Fatal("response Content-Range did not match the requested slice")
					}
					if scenario.denyAt != 0 && (strings.Contains(resp.Body.String(), route.body) || resp.Header().Get("Content-Disposition") != "" || resp.Header().Get("Content-Range") != "") {
						t.Fatal("denied request returned content or resource headers")
					}
				})
			}
		})
	}
}

func TestDownloadFileModelCompositionPreservesExactBytes(t *testing.T) {
	for _, object := range []bool{false, true} {
		for _, format := range []string{"ifc", "3ds", "dae", "obj"} {
			t.Run(fmt.Sprintf("%s/object=%v", format, object), func(t *testing.T) {
				parent := "models/" + format
				if object {
					parent = "bucket/" + parent
				}
				primary := parent + "/model." + format
				// Downloading does not parse model formats. Include non-text bytes to
				// verify that both streaming and bundling preserve the entire payload.
				files := map[string]string{primary: "model\x00\xff\x80\r\n" + format}
				refs := []map[string]interface{}{{"path": primary, "role": "model", "required": true, "primary": true}}
				if format == "3ds" || format == "dae" {
					files[parent+"/texture.png"] = "texture\x00\xfe\x81\r\n"
					refs = append(refs, map[string]interface{}{"path": parent + "/texture.png", "role": "texture", "required": true})
				}
				if format == "obj" {
					for index, name := range []string{"paint blue.mtl", "paint red.mtl", "blue/color.png", "red/color.png"} {
						files[parent+"/"+name] = name + "\x00\xfe\r\n"
						refs = append(refs, map[string]interface{}{"path": parent + "/" + name, "role": []string{"material_library", "material_library_2", "texture", "texture_2"}[index], "required": true})
					}
				}
				engineType := "ftp"
				if object {
					engineType = "minio"
				}
				previous, previousErr := plugin.Get(engineType)
				itemType := "file"
				if object {
					plugin.Register(newAPIDownloadTestObjectPlugin(engineType, files))
					itemType = "object"
				} else {
					plugin.Register(newAPIDownloadTestFilePlugin(engineType, files))
				}
				t.Cleanup(func() {
					if previousErr == nil {
						plugin.Register(previous)
					} else {
						plugin.Unregister(engineType)
					}
				})
				item, err := json.Marshal(map[string]interface{}{
					"id": 1, "tenant_id": 1, "engine_id": 9, "item_type": itemType, "name": "model." + format, "full_name": primary, "fingerprint": commonModels.GenerateItemFingerprint(9, primary),
					"attributes": map[string]interface{}{"storage": map[string]interface{}{"physical_path": primary}, "format_info": apiDownloadModelNative(format), "item": map[string]interface{}{"layout": "single", "format": format, "data_type": "model_3d", "refs": refs}},
				})
				if err != nil {
					t.Fatal(err)
				}
				metadata := service.NewMetadataService(nil, apiDownloadTestSystemClient(t, 9, engineType), apiDownloadTestMetaItemClient(t, string(item)), nil, nil)
				metadata.SetFileSourceReadChecker(apiModelReadChecker(func(context.Context, string, client.ManagerFileExpectedSource) error { return nil }))
				handler := NewDownloadHandler(metadata, apiDownloadProtectionGate{})
				router := gin.New()
				router.Use(func(c *gin.Context) { setTenantAuthContextForTest(c, 1, 1); c.Next() })
				router.GET("/downloads/file", handler.DownloadFile)
				locator := "addp://engine/9/path/" + primary + "?type=" + itemType + "&item_id=1"
				response := httptest.NewRecorder()
				request := httptest.NewRequest(http.MethodGet, "/downloads/file?locator="+urlQueryEscape(locator), nil)
				request.Header.Set("Authorization", "Bearer addp_at_model_user")
				router.ServeHTTP(response, request)
				if response.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200", response.Code)
				}
				name := "model." + format
				if len(refs) == 1 {
					if !bytes.Equal(response.Body.Bytes(), []byte(files[primary])) {
						t.Fatal("single-file download differs from its original bytes")
					}
				} else {
					name += ".zip"
					if response.Header().Get("Content-Type") != "application/zip" {
						t.Fatal("multi-ref model download must return application/zip")
					}
					archive, err := zip.NewReader(bytes.NewReader(response.Body.Bytes()), int64(response.Body.Len()))
					if err != nil {
						t.Fatal(err)
					}
					if len(archive.File) != len(refs) {
						t.Fatal("bundle must contain exactly the primary and confirmed texture")
					}
					seen := map[string]bool{}
					for _, entry := range archive.File {
						original, ok := files[parent+"/"+entry.Name]
						if !ok || seen[entry.Name] {
							t.Fatalf("unexpected or duplicate member %q", entry.Name)
						}
						seen[entry.Name] = true
						content, err := entry.Open()
						if err != nil {
							t.Fatal(err)
						}
						raw, err := io.ReadAll(content)
						_ = content.Close()
						if err != nil || !bytes.Equal(raw, []byte(original)) || sha256.Sum256(raw) != sha256.Sum256([]byte(original)) {
							t.Fatalf("member %q differs from its original bytes", entry.Name)
						}
					}
				}
				if kind, params, err := mime.ParseMediaType(response.Header().Get("Content-Disposition")); err != nil || kind != "attachment" || params["filename"] != name {
					t.Fatal("logical-object download filename differs")
				}
				t.Logf("format=%s status=%d bytes=%d refs=%d content_type=%q disposition=%q", format, response.Code, response.Body.Len(), len(refs), response.Header().Get("Content-Type"), response.Header().Get("Content-Disposition"))
			})
		}
	}
}

func TestDownloadFileBundlesObjectShapefileByLocator(t *testing.T) {
	t.Parallel()

	engineType := "api_locator_download_test_object_bundle"
	plugin.Register(newAPIDownloadTestObjectPlugin(engineType, map[string]string{
		"gischain/data/farmland.shp": "shape",
		"gischain/data/farmland.shx": "index",
		"gischain/data/farmland.dbf": "attrs",
	}))
	t.Cleanup(func() { plugin.Unregister(engineType) })

	systemClient := apiDownloadTestSystemClient(t, 9, engineType)
	metaClient := apiDownloadTestMetaItemClient(t, `{
		"id": 1,
		"tenant_id": 1,
		"engine_id": 9,
		"item_type": "object",
		"name": "farmland.shp",
		"full_name": "gischain/data/farmland.shp",
		"attributes": {
			"item": {
				"layout": "multi",
				"format": "shapefile",
				"refs": [
					{"path":"data/farmland.shp","role":"main","required":true,"primary":true},
					{"path":"data/farmland.shx","role":"index","required":true},
					{"path":"data/farmland.dbf","role":"attributes","required":true}
				]
			}
		}
	}`)
	metadataService := service.NewMetadataService(nil, systemClient, metaClient, nil, nil)
	handler := NewDownloadHandler(metadataService, apiDownloadProtectionGate{})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 1)
		c.Next()
	})
	router.GET("/downloads/file", handler.DownloadFile)

	locator := "addp://engine/9/path/gischain/data/farmland.shp?type=object&item_id=1"
	req := httptest.NewRequest(http.MethodGet, "/downloads/file?locator="+urlQueryEscape(locator), nil)
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)

	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.Code, resp.Body.String())
	}
	if got := resp.Header().Get("Content-Type"); got != "application/zip" {
		t.Fatalf("Content-Type = %q, want application/zip", got)
	}
	zipReader, err := zip.NewReader(bytes.NewReader(resp.Body.Bytes()), int64(resp.Body.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader() error = %v", err)
	}
	names := make([]string, 0, len(zipReader.File))
	for _, file := range zipReader.File {
		names = append(names, file.Name)
	}
	sort.Strings(names)
	want := []string{"farmland.dbf", "farmland.shp", "farmland.shx"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("zip entries = %#v, want %#v", names, want)
	}
}

func TestDownloadFileDeniesManagedRawContent(t *testing.T) {
	t.Parallel()

	engineType := "api_locator_download_test_managed"
	plugin.Register(newAPIDownloadTestObjectPlugin(engineType, map[string]string{
		"bucket/report.pdf": "secret",
	}))
	t.Cleanup(func() { plugin.Unregister(engineType) })

	metadataService := service.NewMetadataService(nil, apiDownloadTestSystemClient(t, 9, engineType), apiDownloadTestMetaItemClient(t, `{
		"id": 1,
		"tenant_id": 1,
		"engine_id": 9,
		"item_type": "object",
		"name": "report.pdf",
		"full_name": "bucket/report.pdf",
		"attributes": {"item":{"layout":"single","format":"pdf"},"storage":{"physical_path":"report.pdf","bucket":"bucket"}}
	}`), nil, nil)
	handler := NewDownloadHandler(metadataService, apiDownloadProtectionGate{err: dataprotection.ErrDenied})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 1)
		c.Next()
	})
	router.GET("/downloads/file", handler.DownloadFile)

	locator := "addp://engine/9/path/bucket/report.pdf?type=object&item_id=1"
	req := httptest.NewRequest(http.MethodGet, "/downloads/file?locator="+urlQueryEscape(locator), nil)
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)

	if resp.Code != http.StatusForbidden || !strings.Contains(resp.Body.String(), "security_protection_required") {
		t.Fatalf("response = %d %s, want stable protection denial", resp.Code, resp.Body.String())
	}
}

func TestStorageStreamDeniesManagedRawContent(t *testing.T) {
	t.Parallel()

	engineType := "api_storage_stream_test_managed"
	plugin.Register(newAPIDownloadTestObjectPlugin(engineType, map[string]string{
		"bucket/report.pdf": "secret",
	}))
	t.Cleanup(func() { plugin.Unregister(engineType) })

	metadataService := service.NewMetadataService(nil, apiDownloadTestSystemClient(t, 9, engineType), apiDownloadTestMetaItemClient(t, `{
		"id": 1,
		"tenant_id": 1,
		"engine_id": 9,
		"item_type": "object",
		"name": "report.pdf",
		"full_name": "bucket/report.pdf",
		"attributes": {"item":{"layout":"single","format":"pdf"},"storage":{"physical_path":"report.pdf","bucket":"bucket"}}
	}`), nil, nil)
	handler := NewExplorerHandler(nil, nil, metadataService, apiDownloadProtectionGate{err: dataprotection.ErrDenied}, nil)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 1)
		c.Next()
	})
	router.GET("/storage-stream", handler.StorageStream)

	locator := "addp://engine/9/path/bucket/report.pdf?type=object&item_id=1"
	req := httptest.NewRequest(http.MethodGet, "/storage-stream?locator="+urlQueryEscape(locator)+"&storage_ref=bucket%2Freport.pdf", nil)
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)

	if resp.Code != http.StatusForbidden || !strings.Contains(resp.Body.String(), "security_protection_required") {
		t.Fatalf("response = %d %s, want stable protection denial", resp.Code, resp.Body.String())
	}
}

func TestNFSStandaloneTIFFRangeRequiresCurrentExactFileRead(t *testing.T) {
	const source = "images/source.tif"
	previous, previousErr := plugin.Get("nfs")
	plugin.Register(newAPIDownloadTestFilePlugin("nfs", map[string]string{source: "TIFF bytes"}))
	t.Cleanup(func() {
		if previousErr == nil {
			plugin.Register(previous)
		} else {
			plugin.Unregister("nfs")
		}
	})
	metadata := service.NewMetadataService(nil, apiDownloadTestSystemClient(t, 9, "nfs"), apiTIFFRangeMetaClient(t, `{
		"id":1,"tenant_id":1,"engine_id":9,"item_type":"file","name":"source.tif","full_name":"images/source.tif",
		"attributes":{"item":{"layout":"single","format":"tiff","data_type":"media"},"storage":{"physical_path":"images/source.tif"}}
	}`, apiTIFFRangeFacts(t, "single", []authorizationfacts.FileCompositionRef{{Target: plugin.FileItemPath(9, source), Role: "image", Required: true, Primary: true}})), nil, nil)
	checks := 0
	revokeBeforeOpen := false
	metadata.SetFileSourceReadChecker(apiModelReadChecker(func(_ context.Context, credential string, scope client.ManagerFileExpectedSource) error {
		checks++
		refs := scope.FileComposition.Refs
		if credential != "addp_at_current_user" || scope.EngineVersion != "1" ||
			scope.FileComposition.Format != "tiff" || scope.FileComposition.SourceLayout != "single" ||
			len(refs) != 1 || refs[0].Target.StringPath() != source || refs[0].Role != "image" || !refs[0].Primary || !refs[0].Required {
			t.Fatal("expected current User and exact TIFF boundary")
		}
		if revokeBeforeOpen && checks == 2 {
			return client.ErrManagerPreviewReadDenied
		}
		return nil
	}))
	handler := NewExplorerHandler(nil, nil, metadata, apiDownloadProtectionGate{}, nil)
	router := gin.New()
	router.Use(func(c *gin.Context) { setTenantAuthContextForTest(c, 1, 1); c.Next() })
	router.GET("/storage-stream", handler.StorageStream)
	locator := "addp://engine/9/path/images/source.tif?type=file&item_id=1"
	request := func(storageRef, byteRange, token string) *httptest.ResponseRecorder {
		t.Helper()
		checks = 0
		req := httptest.NewRequest(http.MethodGet, "/storage-stream?locator="+urlQueryEscape(locator)+"&storage_ref="+urlQueryEscape(storageRef), nil)
		req.Header.Set("Range", byteRange)
		req.Header.Set("Authorization", "Bearer "+token)
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		return resp
	}
	if resp := request(source, "bytes=0-65536", "addp_at_current_user"); resp.Code != http.StatusPartialContent ||
		resp.Header().Get("Content-Range") != "bytes 0-9/10" || resp.Body.String() != "TIFF bytes" || checks != 2 {
		t.Fatalf("Range status=%d body=%q checks=%d", resp.Code, resp.Body.String(), checks)
	}
	if resp := request(source, "", "addp_at_current_user"); resp.Code != http.StatusForbidden || checks != 0 {
		t.Fatalf("full stream status=%d checks=%d", resp.Code, checks)
	}
	if resp := request(source, "bytes=0-65536", "addp_rat_ticket"); resp.Code != http.StatusUnauthorized || checks != 0 {
		t.Fatalf("ticket status=%d checks=%d", resp.Code, checks)
	}
	if resp := request("images/sibling.tif", "bytes=0-65536", "addp_at_current_user"); resp.Code != http.StatusBadRequest || checks != 0 {
		t.Fatalf("sibling status=%d checks=%d", resp.Code, checks)
	}
	revokeBeforeOpen = true
	if resp := request(source, "bytes=0-65536", "addp_at_current_user"); resp.Code != http.StatusForbidden || checks != 2 {
		t.Fatalf("revoked status=%d checks=%d", resp.Code, checks)
	}
}

func TestStorageAssetDeniesManagedRawContent(t *testing.T) {
	t.Parallel()

	engineType := "api_storage_asset_test_managed"
	plugin.Register(newAPIDownloadTestObjectPlugin(engineType, map[string]string{
		"bucket/tiles/city/Data/0.s3m": "secret",
	}))
	t.Cleanup(func() { plugin.Unregister(engineType) })

	metadataService := service.NewMetadataService(nil, apiDownloadTestSystemClient(t, 9, engineType), apiDownloadTestMetaItemClient(t, `{
		"id": 1,
		"tenant_id": 1,
		"engine_id": 9,
		"item_type": "object",
		"name": "city",
		"full_name": "bucket/tiles/city",
		"attributes": {"item":{"layout":"whole","format":"s3m"},"storage":{"physical_path":"tiles/city","bucket":"bucket"}}
	}`), nil, nil)
	handler := NewExplorerHandler(nil, nil, metadataService, apiDownloadProtectionGate{err: dataprotection.ErrDenied}, nil)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 1)
		c.Next()
	})
	router.GET("/storage-assets/:engine_id/items/:item_id/*storage_ref", handler.StorageAsset)

	req := httptest.NewRequest(http.MethodGet, "/storage-assets/9/items/1/bucket/tiles/city/Data/0.s3m", nil)
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)

	if resp.Code != http.StatusForbidden || !strings.Contains(resp.Body.String(), "security_protection_required") {
		t.Fatalf("response = %d %s, want stable protection denial", resp.Code, resp.Body.String())
	}
}

func TestDownloadFileRejectsDatabaseLocator(t *testing.T) {
	t.Parallel()

	metadataService := service.NewMetadataService(nil, apiDownloadTestSystemClient(t, 9, "postgresql"), nil, nil, nil)
	handler := NewDownloadHandler(metadataService, nil)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/downloads/file", handler.DownloadFile)

	locator := "addp://engine/9/path/public/roads?type=table&item_id=1"
	req := httptest.NewRequest(http.MethodGet, "/downloads/file?locator="+urlQueryEscape(locator), nil)
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)

	if resp.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", resp.Code, resp.Body.String())
	}
}

func urlQueryEscape(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(value, "?", "%3F"), "&", "%26")
}

func apiDownloadTestSystemClient(t *testing.T, engineID uint, engineType string) *client.SystemClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != fmt.Sprintf("/api/v1/system/engines/%d", engineID) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":                engineID,
			"tenant_id":         1,
			"name":              "engine",
			"engine_type":       engineType,
			"connection_info":   map[string]interface{}{},
			"version":           1,
			"lifecycle_state":   "active",
			"connection_status": "online",
		})
	}))
	t.Cleanup(server.Close)
	return client.NewSystemClient(server.URL, client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) {
		return "addp_at_test_service_token", nil
	}))
}

func apiDownloadTestMetaItemClient(t *testing.T, itemJSON string) *client.MetaClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/meta/items/1" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(itemJSON))
	}))
	t.Cleanup(server.Close)
	return client.NewMetaClient(server.URL, client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) {
		return "test-token", nil
	}))
}

type apiDownloadProtectionGate struct {
	err error
}

func (g apiDownloadProtectionGate) RequireUnmanaged(_ context.Context, _ int64, _ []dataprotection.ResourceReference, _ time.Time) error {
	return g.err
}

func (g apiDownloadProtectionGate) Gate(_ int64, _ dataprotection.ResourceReference, _ time.Time) projectionstore.GateResult {
	return projectionstore.GateResult{}
}
func (apiDownloadProtectionGate) PrepareQueryProtection(context.Context, int64, plugin.EngineCatalogModelSpec, plugin.PreparedQuery, string, dataprotection.SubjectReference, *dataprotection.QueryRoleSelection, time.Time, ...string) (*dataprotection.PreparedTableProtection, error) {
	return nil, dataprotection.ErrDenied
}

type apiDownloadTestFilePlugin struct {
	engineType    string
	files         map[string]string
	objectCatalog bool
}

func newAPIDownloadTestFilePlugin(engineType string, files map[string]string) *apiDownloadTestFilePlugin {
	copied := map[string]string{}
	for path, content := range files {
		copied[strings.Trim(path, "/")] = content
	}
	return &apiDownloadTestFilePlugin{engineType: engineType, files: copied}
}

func newAPIDownloadTestObjectPlugin(engineType string, files map[string]string) *apiDownloadTestFilePlugin {
	p := newAPIDownloadTestFilePlugin(engineType, files)
	p.objectCatalog = true
	return p
}

func (p *apiDownloadTestFilePlugin) Type() string         { return p.engineType }
func (p *apiDownloadTestFilePlugin) DisplayName() string  { return p.engineType }
func (p *apiDownloadTestFilePlugin) EngineOrigin() string { return "general" }
func (p *apiDownloadTestFilePlugin) TestConnection(context.Context, plugin.ConnectionInfo) error {
	return nil
}
func (p *apiDownloadTestFilePlugin) ValidateConnectionInfo(plugin.ConnectionInfo) error {
	return nil
}
func (p *apiDownloadTestFilePlugin) DefaultPort() int          { return 0 }
func (p *apiDownloadTestFilePlugin) RequiredFields() []string  { return nil }
func (p *apiDownloadTestFilePlugin) SensitiveFields() []string { return nil }
func (p *apiDownloadTestFilePlugin) Capabilities() plugin.EngineCapabilities {
	if p.objectCatalog {
		return plugin.NewObjectCapabilities(p.engineType)
	}
	return plugin.NewFileCapabilities(p.engineType)
}
func (p *apiDownloadTestFilePlugin) StoreSemantics() plugin.StoreSemantics {
	return plugin.StoreSemanticsFromCapabilities(p.Capabilities())
}
func (p *apiDownloadTestFilePlugin) DescribeEngineCatalogFacts(_ context.Context, _ plugin.ConnectionInfo, itemPath plugin.EngineCatalogPath, _ plugin.EngineCatalogFactsOptions) (*plugin.EngineCatalogFacts, error) {
	filePath := strings.Trim(itemPath.StringPath(), "/")
	content, ok := p.files[filePath]
	if !ok {
		return nil, fmt.Errorf("file not found: %s", filePath)
	}
	now := time.Unix(0, 0)
	sizeBytes := int64(len(content))
	return &plugin.EngineCatalogFacts{
		Path: itemPath,
		Kind: p.itemKind(),
		Storage: &plugin.EngineCatalogStorageFacts{
			Name:      filePath,
			Path:      filePath,
			SizeBytes: &sizeBytes,
		},
		UpdatedAt: &now,
	}, nil
}

func (p *apiDownloadTestFilePlugin) itemKind() string {
	if p.objectCatalog {
		return plugin.EngineCatalogKindObject
	}
	return plugin.EngineCatalogKindFile
}
func (p *apiDownloadTestFilePlugin) OpenContent(_ context.Context, _ plugin.ConnectionInfo, itemPath plugin.EngineCatalogPath, opts plugin.ReadOptions) (io.ReadCloser, error) {
	filePath := strings.Trim(itemPath.StringPath(), "/")
	content, ok := p.files[filePath]
	if !ok {
		return nil, fmt.Errorf("file not found: %s", filePath)
	}
	reader := strings.NewReader(content)
	if opts.Length > 0 {
		return io.NopCloser(io.NewSectionReader(reader, opts.Offset, opts.Length)), nil
	}
	return io.NopCloser(reader), nil
}

func TestDownloadFileRejectsMalformedRawCompositionWithLocalizedError(t *testing.T) {
	for _, object := range []bool{false, true} {
		for _, lang := range []string{"zh-cn", "en"} {
			for _, bad := range []string{"models/model.obj", "../secret", "/absolute", "models/./a", "models//a", "models/model.obj/child"} {
				t.Run(fmt.Sprintf("%v/%s/%s", object, lang, bad), func(t *testing.T) {
					engineType := fmt.Sprintf("api_bad_bundle_%v_%s_%s", object, lang, bad)
					primary := "models/model.obj"
					itemType := "file"
					if object {
						primary = "bucket/" + primary
						itemType = "object"
						if strings.HasPrefix(bad, "models/") {
							bad = "bucket/" + bad
						}
					}
					files := map[string]string{primary: "must not be read"}
					if object {
						plugin.Register(newAPIDownloadTestObjectPlugin(engineType, files))
					} else {
						plugin.Register(newAPIDownloadTestFilePlugin(engineType, files))
					}
					t.Cleanup(func() { plugin.Unregister(engineType) })
					refs := []map[string]interface{}{{"path": primary, "primary": true, "required": true}, {"path": bad, "required": true}}
					item, err := json.Marshal(map[string]interface{}{"id": 1, "tenant_id": 1, "engine_id": 9, "item_type": itemType, "name": "model.obj", "full_name": primary, "attributes": map[string]interface{}{"item": map[string]interface{}{"layout": "single", "format": "obj", "refs": refs}}})
					if err != nil {
						t.Fatal(err)
					}
					metadata := service.NewMetadataService(nil, apiDownloadTestSystemClient(t, 9, engineType), apiDownloadTestMetaItemClient(t, string(item)), nil, nil)
					handler := NewDownloadHandler(metadata, apiDownloadProtectionGate{})
					router := gin.New()
					router.Use(commoni18n.I18nMiddleware())
					router.Use(func(c *gin.Context) { setTenantAuthContextForTest(c, 1, 1); c.Next() })
					router.GET("/downloads/file", handler.DownloadFile)
					locator := "addp://engine/9/path/" + primary + "?type=" + itemType + "&item_id=1"
					req := httptest.NewRequest(http.MethodGet, "/downloads/file?locator="+urlQueryEscape(locator), nil)
					req.Header.Set("Accept-Language", lang)
					response := httptest.NewRecorder()
					router.ServeHTTP(response, req)
					var body struct {
						Error string `json:"error"`
						Code  string `json:"error_code"`
					}
					if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
						t.Fatal(err)
					}
					word := "组成"
					if lang == "en" {
						word = "composition"
					}
					if response.Code != http.StatusBadRequest || body.Code != "download_bundle_invalid" || !strings.Contains(body.Error, word) || response.Header().Get("Content-Type") == "application/zip" {
						t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
					}
				})
			}
		}
	}
}

type apiModelReadChecker func(context.Context, string, client.ManagerFileExpectedSource) error

func (f apiModelReadChecker) CheckManagerFileRead(ctx context.Context, credential string, scope client.ManagerFileExpectedSource) error {
	return f(ctx, credential, scope)
}
func apiDownloadModelNative(format string) map[string]interface{} {
	switch format {
	case "3ds", "dae":
		return map[string]interface{}{format: map[string]interface{}{"scan_complete": true, "texture_refs": []string{"texture.png"}}}
	case "obj":
		return map[string]interface{}{"obj": map[string]interface{}{"composition_complete": true, "material_libraries": []map[string]interface{}{
			{"reference": "paint blue.mtl", "texture_refs": []string{"blue/color.png"}}, {"reference": "paint red.mtl", "texture_refs": []string{"red/color.png"}},
		}}}
	}
	return map[string]interface{}{}
}

func TestNFSHTMLRequiresExactAttachmentAuthorization(t *testing.T) {
	const source = "exports/city.html"
	const original = "<script>window.untrusted=true</script>"
	previous, previousErr := plugin.Get("nfs")
	plugin.Register(newAPIDownloadTestFilePlugin("nfs", map[string]string{source: original}))
	t.Cleanup(func() {
		if previousErr == nil {
			plugin.Register(previous)
		} else {
			plugin.Unregister("nfs")
		}
	})
	composition, err := authorizationfacts.NewFileCompositionBoundary("html", []authorizationfacts.FileCompositionRef{{Target: plugin.FileItemPath(9, source), Role: "main", Primary: true, Required: true}})
	if err != nil {
		t.Fatal(err)
	}
	facts := &authorizationfacts.AuthorizationFacts{SchemaVersion: authorizationfacts.AuthorizationFactsSchemaV1, EngineID: 9, ItemType: "file", FullName: source, ItemFingerprint: commonModels.GenerateItemFingerprint(9, source), BasisState: authorizationfacts.AuthorizationBasisComplete, ObservedAt: time.Now().UTC(), Boundary: &authorizationfacts.AuthorizationBoundary{Layout: "single", FileComposition: composition}}
	hash, err := facts.ComputeBoundaryHash()
	if err != nil {
		t.Fatal(err)
	}
	facts.BoundaryHash = &hash
	metadata := service.NewMetadataService(nil, apiDownloadTestSystemClient(t, 9, "nfs"), apiTIFFRangeMetaClient(t, `{
 "id":1,"tenant_id":1,"engine_id":9,"item_type":"file","name":"city.html","full_name":"exports/city.html",
 "attributes":{"item":{"layout":"single","format":"html","data_type":"document"},"storage":{"physical_path":"exports/city.html","engine_type":"nfs"}}
 }`, facts), nil, nil)
	router := gin.New()
	router.Use(func(c *gin.Context) { setTenantAuthContextForTest(c, 1, 1); c.Next() })
	router.GET("/downloads/file", NewDownloadHandler(metadata, apiDownloadProtectionGate{}).DownloadFile)
	explorer := NewExplorerHandler(nil, nil, metadata, apiDownloadProtectionGate{}, nil)
	router.GET("/storage-stream", explorer.StorageStream)
	router.GET("/storage-assets/:engine_id/items/:item_id/*storage_ref", explorer.StorageAsset)
	locator := urlQueryEscape("addp://engine/9/path/" + source + "?type=file&item_id=1")
	download := "/downloads/file?locator=" + locator
	for _, c := range []struct {
		name, url, token      string
		denyAt, status, calls int
	}{
		{"granted", download, "addp_at_user", 0, 200, 2},
		{"denied", download, "addp_at_user", 1, 403, 1},
		{"revoked before open", download, "addp_at_user", 2, 403, 2},
		{"resource ticket", download, "addp_rat_ticket", 0, 401, 0},
		{"no inline stream", "/storage-stream?locator=" + locator + "&storage_ref=" + urlQueryEscape(source), "addp_at_user", 0, 403, 0},
		{"no inline asset", "/storage-assets/9/items/1/" + source, "addp_at_user", 0, 403, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			checks := 0
			metadata.SetFileSourceReadChecker(apiModelReadChecker(func(_ context.Context, token string, expected client.ManagerFileExpectedSource) error {
				checks++
				refs := expected.FileComposition.Refs
				if expected.EngineVersion != "1" || token != "addp_at_user" || expected.FileComposition.Format != "html" || len(refs) != 1 || refs[0].Target.StringPath() != source || refs[0].Role != "main" || !refs[0].Required || !refs[0].Primary {
					t.Fatal("lost exact source")
				}
				if checks == c.denyAt {
					return client.ErrManagerPreviewReadDenied
				}
				return nil
			}))
			req := httptest.NewRequest(http.MethodGet, c.url, nil)
			req.Header.Set("Authorization", "Bearer "+c.token)
			resp := httptest.NewRecorder()
			router.ServeHTTP(resp, req)
			if resp.Code != c.status || checks != c.calls {
				t.Fatalf("status=%d checks=%d body=%q", resp.Code, checks, resp.Body.String())
			}
			if c.status == 200 {
				if resp.Header().Get("Content-Type") != "application/octet-stream" || resp.Header().Get("Content-Disposition") != "attachment; filename=city.html" || resp.Header().Get("X-Content-Type-Options") != "nosniff" || resp.Body.String() != original {
					t.Fatalf("invalid attachment %v", resp.Header())
				}
			} else if resp.Header().Get("Content-Disposition") != "" || strings.Contains(resp.Body.String(), original) {
				t.Fatal("unauthorized bytes delivered")
			}
		})
	}
}
