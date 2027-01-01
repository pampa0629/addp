package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	"github.com/addp/common/models"
	"github.com/addp/manager/internal/objectcontent"
	"github.com/addp/manager/internal/preview"
	"github.com/addp/manager/internal/service"
	"github.com/gin-gonic/gin"
)

// Exercise the Git adapter and the actual URL produced by the preview provider.
// Meta stores a repository-relative physical path, not a generic filesystem path.
func TestGitPreviewAndImageStreamUseCurrentRepositoryGrant(t *testing.T) {
	const fullName = "team/repo/branch:main/doc/image.png"
	path := gitplugin.FilePath(gitplugin.RefPath(9, []string{"team"}, "repo", gitplugin.KindBranch, "main"), "doc/image.png")
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/user/repos":
			w.Write([]byte(`[{"id":1,"full_name":"team/repo","name":"repo","default_branch":"main","owner":{"login":"team"}}]`))
		case "/repos/team/repo/branches":
			w.Write([]byte(`[{"name":"main","commit":{"sha":"revision"}}]`))
		case "/repos/team/repo/tags":
			w.Write([]byte("[]"))
		case "/repos/team/repo/contents/doc/image.png":
			if r.URL.Query().Get("ref") != "revision" {
				http.Error(w, "wrong revision", 400)
				return
			}
			w.Write([]byte(`{"name":"image.png","path":"doc/image.png","type":"file","sha":"blob","size":8,"encoding":"base64","content":"iVBORw0KGgo="}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer source.Close()
	previous, previousErr := plugin.Get("git")
	plugin.Register(gitplugin.NewWithHTTPClient(source.Client()))
	defer func() {
		if previousErr == nil {
			plugin.Register(previous)
		} else {
			plugin.Unregister("git")
		}
	}()
	systemServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/system/engines/9" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"id": 9, "tenant_id": 1, "engine_type": "git", "version": 1,
			"lifecycle_state": "active", "connection_status": "online",
			"connection_info": map[string]any{"base_url": source.URL, "provider": "github", "token": "test-token"},
		})
	}))
	defer systemServer.Close()
	system := client.NewSystemClient(systemServer.URL, client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) { return "test-service", nil }))
	item, err := json.Marshal(map[string]any{
		"id": 1, "engine_id": 9, "tenant_id": 1, "item_type": "file", "name": "image.png", "full_name": fullName,
		"scanned_depth": "deep", "fingerprint": models.GenerateItemFingerprint(9, fullName),
		"attributes": map[string]any{
			"item":    map[string]any{"layout": "single", "format": "png", "data_type": "media"},
			"storage": map[string]any{"physical_path": "doc/image.png", "catalog_path": path},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	meta := apiDownloadTestMetaItemClient(t, string(item))
	svc := service.NewMetadataService(nil, system, meta, nil, nil)
	visibility := &objectVisibilityFixture{visible: true, readable: true, expected: &path}
	checks := 0
	svc.SetObjectSourceReadChecker(rustfsSourceReadFixture(func(_ context.Context, token string, targets []plugin.EngineCatalogPath) error {
		checks++
		if token != "addp_at_original_user" || !reflect.DeepEqual(targets, []plugin.EngineCatalogPath{path}) {
			t.Fatal("incorrect Git stream identity")
		}
		if !visibility.readable {
			return client.ErrManagerPreviewReadDenied
		}
		return nil
	}))
	registry := preview.NewPreviewRegistry()
	registry.Register(preview.NewFileCatalogPreviewProvider(nil, objectcontent.NewObjectContentRegistry()))
	resolver := preview.NewPreviewResolver(registry, system, meta)
	h := NewExplorerHandler(nil, resolver, svc, apiDownloadProtectionGate{}, nil)
	h.SetObjectPreviewChecker(visibility)
	q := NewQuickViewHandler(nil, resolver, nil)
	q.SetObjectPreviewChecker(visibility)
	router := gin.New()
	router.Use(func(c *gin.Context) { setTenantAuthContextForTest(c, 1, 33); c.Next() })
	router.GET("/preview", h.Preview)
	router.GET("/downloads/file", NewDownloadHandler(svc, apiDownloadProtectionGate{}).DownloadFile)
	router.GET("/capability", q.GetQuickViewCapabilityByLocator)
	router.GET("/api/v1/manager/storage-stream", h.StorageStream)
	get := func(url string, status int, byteRange ...string) []byte {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("Authorization", "Bearer addp_at_original_user")
		if len(byteRange) > 0 {
			req.Header.Set("Range", byteRange[0])
		}
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		if out.Code != status || out.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("status %d want %d body %s", out.Code, status, out.Body.String())
		}
		return out.Body.Bytes()
	}
	query := "?locator=" + urlQueryEscape("addp://engine/9/path/"+path.StringPath()+"?type=file&item_id=1")
	var response struct {
		Data struct{ Object struct{ URL string } }
	}
	if json.Unmarshal(get("/preview"+query, 200), &response) != nil || response.Data.Object.URL == "" || visibility.calls != 2 {
		t.Fatal("missing authorized Git preview URL")
	}
	stream := response.Data.Object.URL
	if string(get(stream, 200)) != "\x89PNG\r\n\x1a\n" || checks != 2 {
		t.Fatal("Git image bytes or checks missing")
	}
	if string(get("/downloads/file"+query, 200)) != "\x89PNG\r\n\x1a\n" || checks != 4 {
		t.Fatal("Git download did not check the same file")
	}
	if string(get(stream, 206, "bytes=1-3")) != "PNG" || checks != 6 {
		t.Fatal("Git range did not recheck the same file")
	}
	visibility.visible, visibility.readable = false, false
	get("/preview"+query, 404)
	get("/capability"+query, 404)
	get(stream, 403)
	get("/downloads/file"+query, 403)
	get(stream, 403, "bytes=1-3")
	if checks != 9 || visibility.calls != 4 {
		t.Fatal("saved URLs did not recheck current access")
	}
}
