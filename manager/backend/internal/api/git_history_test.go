package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	"github.com/addp/common/models"
	"github.com/addp/manager/internal/service"
	"github.com/gin-gonic/gin"
)

func TestGitHistoryRechecksSelectedCommitAndImages(t *testing.T) {
	const sha = "1234567890123456789012345678901234567890"
	var checks, opens, denyAt atomic.Int32
	var denyImage atomic.Bool
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		write := func(body string) { _, _ = w.Write([]byte(body)) }
		switch r.URL.Path {
		case "/user/repos":
			write(`[{"id":1,"full_name":"team/repo","name":"repo","owner":{"login":"team"}}]`)
		case "/repos/team/repo/branches":
			write(`[{"name":"main","commit":{"sha":"` + sha + `"}}]`)
		case "/repos/team/repo/tags":
			write("[]")
		case "/repos/team/repo/commits":
			if r.URL.Query().Get("path") != "README.md" || r.URL.Query().Get("sha") != sha {
				t.Error("invalid path")
			}
			write(`[{"sha":"` + sha + `","commit":{"message":"snapshot","author":{"name":"Reader","email":"private@example.org"}}}]`)
		case "/repos/team/repo/git/trees/" + sha:
			write(`{"tree":[{"path":"README.md","type":"blob","mode":"100644","sha":"` + sha + `"},{"path":"ok.png","type":"blob","mode":"100644","sha":"` + strings.Repeat("2", 40) + `"}]}`)
		case "/repos/team/repo/git/blobs/" + sha:
			opens.Add(1)
			write(`{"size":5,"encoding":"base64","content":"aGVsbG8="}`)
		case "/repos/team/repo/git/blobs/" + strings.Repeat("2", 40):
			opens.Add(1)
			write(`{"size":8,"encoding":"base64","content":"iVBORw0KGgo="}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer remote.Close()
	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/system/engines/9":
			json.NewEncoder(w).Encode(map[string]any{"id": 9, "tenant_id": 1, "engine_type": "git", "version": 8, "lifecycle_state": "active", "connection_status": "online", "connection_info": map[string]any{"base_url": remote.URL, "provider": "github", "token": "test-token"}})
		case "/api/v1/system/engine-access/read-observations/current-source":
			var q struct {
				Targets []plugin.EngineCatalogPath `json:"targets"`
				Version string                     `json:"git_history_engine_version"`
			}
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.Version != "8" || len(q.Targets) != 1 || r.Header.Get("Authorization") != "Bearer addp_at_reader" {
				t.Error("incorrect authorization proof")
				w.WriteHeader(403)
				return
			}
			if checks.Add(1) == denyAt.Load() || (denyImage.Load() && strings.HasSuffix(q.Targets[0].StringPath(), "ok.png")) {
				w.WriteHeader(403)
				return
			}
			w.Write([]byte(`{"observed_at":"2026-12-01T12:00:00Z"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer system.Close()
	meta := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, name, kind := 1, "README.md", "branch"
		if r.URL.Path == "/api/v1/meta/items/2" {
			id, name = 2, "ok.png"
		}
		if r.URL.Path == "/api/v1/meta/items/3" {
			id, name, kind = 3, "ok.png", "tag"
		}
		path := gitplugin.FilePath(gitplugin.RefPath(9, []string{"team"}, "repo", kind, "main"), name)
		json.NewEncoder(w).Encode(map[string]any{"id": id, "engine_id": 9, "tenant_id": 1, "name": name, "full_name": path.StoragePath(), "item_type": "file", "fingerprint": models.GenerateItemFingerprint(9, path.StoragePath()), "attributes": map[string]any{"item": map[string]any{"layout": "single", "format": "markdown", "data_type": "document"}, "storage": map[string]any{"catalog_path": path, "physical_path": name}}})
	}))
	defer meta.Close()
	token := client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) { return "test-service", nil })
	svc := service.NewMetadataService(nil, client.NewSystemClient(system.URL, token), client.NewMetaClient(meta.URL, token), nil, nil)
	svc.SetObjectSourceReadChecker(client.NewSystemServiceClient(system.URL, nil, nil))
	h := NewExplorerHandler(nil, nil, svc, apiDownloadProtectionGate{}, nil)
	router := gin.New()
	router.Use(func(c *gin.Context) { setTenantAuthContextForTest(c, 1, 33); c.Next() })
	router.GET("/list", h.GitHistory)
	router.GET("/content", h.GitHistoryContent)
	query := "?locator=" + url.QueryEscape("addp://engine/9/path/team/repo/main/README.md?type=file&item_id=1")
	get := func(uri string, status int) string {
		t.Helper()
		checks.Store(0)
		req := httptest.NewRequest("GET", uri, nil)
		req.Header.Set("Authorization", "Bearer addp_at_reader")
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		if out.Code != status || out.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("got %d want %d: %s", out.Code, status, out.Body.String())
		}
		return out.Body.String()
	}
	denyAt.Store(1)
	get("/list"+query, 403)
	denyAt.Store(0)
	if body := get("/list"+query, 200); !strings.Contains(body, "snapshot") || strings.Contains(body, "private@example.org") || checks.Load() != 2 {
		t.Fatal("unsafe history projection")
	}
	content := "/content" + query + "&revision="
	get(content+"main", 400)
	get(content+strings.Repeat("f", 40), 403)
	image := func(id string) string {
		return content + sha + "&image_locator=" + url.QueryEscape("addp://engine/9/path/team/repo/main/ok.png?type=file&item_id="+id)
	}
	get(image("3"), 403)
	denyImage.Store(true)
	get(image("2"), 403)
	if opens.Load() != 0 {
		t.Fatal("denied source was opened")
	}
	denyImage.Store(false)
	if body := get(image("2"), 200); body != "\x89PNG\r\n\x1a\n" || checks.Load() != 6 {
		t.Fatal("missing image checks")
	}
	if body := get(content+sha, 200); body != "hello" || checks.Load() != 3 {
		t.Fatal("missing delivery checks")
	}
	denyAt.Store(3)
	if body := get(content+sha, 403); strings.Contains(body, "hello") {
		t.Fatal("revoked bytes returned")
	}
}
