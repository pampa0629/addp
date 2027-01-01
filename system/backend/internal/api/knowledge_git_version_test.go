package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/middleware"
	"github.com/gin-gonic/gin"
)

func TestKnowledgeSourceGitBlobUsesTypedRevisionAndOnlyTreeMetadata(t *testing.T) {
	branch, tag, commit := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	blobs := map[string]string{branch: strings.Repeat("1", 40), tag: strings.Repeat("2", 40), commit: strings.Repeat("3", 64)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/user/repos":
			write([]map[string]any{{"id": 42, "full_name": "acme/demo", "name": "demo", "owner": map[string]string{"login": "acme"}}})
		case "/repos/acme/demo/branches", "/repos/acme/demo/tags":
			revision := branch
			if strings.HasSuffix(r.URL.Path, "tags") {
				revision = tag
			}
			write([]map[string]any{{"name": "main", "commit": map[string]string{"sha": revision}}})
		case "/repos/acme/demo/contents":
			blob, ok := blobs[r.URL.Query().Get("ref")]
			if !ok {
				t.Error("tree lookup was not pinned to a commit")
			}
			write([]map[string]string{
				{"name": "README.md", "path": "README.md", "type": "file", "sha": blob},
				{"name": "bad.md", "path": "bad.md", "type": "file", "sha": "invalid"},
			})
		default:
			t.Errorf("unexpected Git provider request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	reader := gitplugin.NewWithHTTPClient(server.Client())
	info := plugin.ConnectionInfo{"provider": "github", "base_url": server.URL, "token": "test-token"}
	lookup := func(kind, ref, file string) (string, error) {
		target := gitplugin.FilePath(gitplugin.RefPath(49, []string{"acme"}, "demo", kind, ref), file)
		return knowledgeGitBlob(context.Background(), reader, info, target)
	}
	for _, tc := range []struct{ kind, ref, revision string }{{"branch", "main", branch}, {"tag", "main", tag}, {"commit", commit, commit}} {
		if got, err := lookup(tc.kind, tc.ref, "README.md"); err != nil || got != blobs[tc.revision] {
			t.Errorf("%s: %q, %v", tc.kind, got, err)
		}
	}
	if got, err := lookup("branch", "main", "missing.md"); got != "" || !plugin.IsEngineCatalogErrorKind(err, plugin.EngineCatalogErrorNotFound) {
		t.Errorf("missing file: %q, %v", got, err)
	}
	if got, err := lookup("branch", "main", "bad.md"); got != "" || err == nil || plugin.IsEngineCatalogErrorKind(err, plugin.EngineCatalogErrorNotFound) {
		t.Errorf("invalid version: %q, %v", got, err)
	}
}

type gitTreeFixture struct {
	*gitplugin.Plugin
	calls   int
	missing bool
}

func (f *gitTreeFixture) ListChildren(_ context.Context, _ plugin.ConnectionInfo, parent plugin.EngineCatalogPath, _ plugin.ListOptions) ([]plugin.EngineCatalogEntry, error) {
	f.calls++
	if f.missing {
		return nil, nil
	}
	return []plugin.EngineCatalogEntry{{Path: gitplugin.FilePath(parent, "README.md"), Role: plugin.EngineCatalogRoleLeaf, Storage: &plugin.EngineCatalogStorageFacts{ETag: strings.Repeat("d", 40)}}}, nil
}

func TestKnowledgeSourceGitHeadRechecksGrantBeforeReturningBlob(t *testing.T) {
	original, err := plugin.Get("git")
	if err != nil {
		t.Fatal(err)
	}
	tree := &gitTreeFixture{Plugin: gitplugin.NewWithHTTPClient(nil)}
	plugin.Register(tree)
	t.Cleanup(func() { plugin.Register(original) })
	engines, engine := knowledgeHTTPTestEngine(t, "git")
	user, err := middleware.NewIAMAuthenticationMiddleware(model3DHTTPResolver{testIAMActorContext("tenant")})
	if err != nil {
		t.Fatal(err)
	}
	path := gitplugin.FilePath(gitplugin.RefPath(engine.ID, []string{"acme"}, "demo", "branch", "main"), "README.md")
	payload, err := json.Marshal(path)
	if err != nil {
		t.Fatal(err)
	}
	locator := fmt.Sprintf("addp://engine/%d/path/%s?type=file&item_id=1&catalog_path=%s", engine.ID, path.StringPath(), base64.RawURLEncoding.EncodeToString(payload))
	for _, tc := range []struct {
		name          string
		denyAt        int
		missing       bool
		status, calls int
		blob, code    string
	}{
		{"current", 0, false, 204, 1, strings.Repeat("d", 40), ""},
		{"denied", 1, false, 403, 0, "", knowledgeSourceAuthorizationRequiredCode},
		{"revoked", 2, false, 403, 1, "", knowledgeSourceAuthorizationRequiredCode},
		{"missing", 0, true, 409, 1, "", "source_version_changed"},
		{"missing after revoke", 2, true, 403, 1, "", knowledgeSourceAuthorizationRequiredCode},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree.calls, tree.missing = 0, tc.missing
			checks := 0
			h := KnowledgeSourceStreamHandler{engines: engines, observe: knowledgeSourceStreamObserverFunc(func(_ context.Context, _ string, req engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error) {
				checks++
				if len(req.Targets) != 1 || req.Targets[0].StringPath() != path.StringPath() {
					t.Fatal("unexpected grant scope")
				}
				if checks == tc.denyAt {
					return nil, commonapi.ErrForbidden
				}
				return &engineaccess.SourceReadCheck{}, nil
			})}
			r := gin.New()
			r.HEAD("/probe", user, h.Check)
			req := httptest.NewRequest(http.MethodHead, "/probe?locator="+url.QueryEscape(locator)+"&storage_ref="+url.QueryEscape(path.StringPath()), nil)
			req.Header.Set("Authorization", "Bearer fixture")
			req.Header.Set("X-ADDP-Git-Blob", "check")
			out := httptest.NewRecorder()
			r.ServeHTTP(out, req)
			if out.Code != tc.status || tree.calls != tc.calls || out.Header().Get("X-ADDP-Git-Blob") != tc.blob || out.Header().Get("X-ADDP-Error-Code") != tc.code {
				t.Fatalf("status=%d lookups=%d checks=%d headers=%v", out.Code, tree.calls, checks, out.Header())
			}
		})
	}
}
