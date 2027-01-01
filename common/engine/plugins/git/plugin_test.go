package git

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/engine/plugin"
)

func TestPluginCapabilitiesAndCatalogModel(t *testing.T) {
	p := &Plugin{}
	if err := plugin.ValidatePluginCapabilities(p); err != nil {
		t.Fatalf("ValidatePluginCapabilities() error = %v", err)
	}
	caps := p.Capabilities()
	if caps.EngineType != Type || caps.EngineFamily != "file" || caps.Storage == nil || caps.Storage.Store == nil || !caps.Storage.Store.StreamRead || caps.Storage.Store.RangeRead {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
	model := p.EngineCatalogModel()
	if model.RootTerm != TermService || len(model.Levels) != 5 || model.Levels[0].Term != TermNamespace || !model.Levels[0].Repeated {
		t.Fatalf("unexpected catalog model: %+v", model)
	}
}

func TestPluginGitHubCatalogContentAndHistory(t *testing.T) {
	content := base64.StdEncoding.EncodeToString([]byte("hello from git\n"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "missing auth", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		write := func(value interface{}) { _ = json.NewEncoder(w).Encode(value) }
		switch {
		case r.URL.Path == "/user":
			write(map[string]string{"login": "acme-user"})
		case r.URL.Path == "/user/repos":
			if r.URL.Query().Get("page") == "2" {
				write([]interface{}{})
			} else {
				write([]map[string]interface{}{{"id": 42, "full_name": "acme/demo", "name": "demo", "default_branch": "main", "visibility": "private", "owner": map[string]string{"login": "acme"}}})
			}
		case r.URL.Path == "/repos/acme/demo/branches":
			write([]map[string]interface{}{{"name": "main", "commit": map[string]string{"sha": "commit-main"}}})
		case r.URL.Path == "/repos/acme/demo/tags":
			write([]map[string]interface{}{{"name": "v1.0", "commit": map[string]string{"sha": "commit-v1"}}})
		case r.URL.Path == "/repos/acme/demo/contents" && r.URL.Query().Get("ref") == "commit-main":
			write([]map[string]interface{}{{"name": "README.md", "path": "README.md", "type": "file", "sha": "blob-readme", "size": 15}, {"name": "docs", "path": "docs", "type": "dir", "sha": "tree-docs"}})
		case r.URL.Path == "/repos/acme/demo/contents/README.md":
			if r.URL.Query().Get("ref") != "commit-main" {
				http.Error(w, "moving ref was not frozen", http.StatusBadRequest)
				return
			}
			write(map[string]interface{}{"name": "README.md", "path": "README.md", "type": "file", "sha": "blob-readme", "size": 15, "encoding": "base64", "content": content})
		case r.URL.Path == "/repos/acme/demo/contents/docs":
			write([]map[string]interface{}{{"name": "guide.md", "path": "docs/guide.md", "type": "file", "sha": "blob-guide", "size": 6}})
		case r.URL.Path == "/repos/acme/demo/commits":
			if r.URL.Query().Get("sha") != "commit-main" {
				http.Error(w, "moving ref was not frozen", http.StatusBadRequest)
				return
			}
			write([]map[string]interface{}{{"sha": "commit-main", "parents": []map[string]string{{"sha": "commit-parent"}}, "commit": map[string]interface{}{"message": "update readme", "author": map[string]interface{}{"name": "Alice", "email": "alice@example.com", "date": "2025-01-01T00:00:00Z"}, "committer": map[string]interface{}{"name": "Alice", "email": "alice@example.com", "date": "2025-01-01T00:00:00Z"}}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p := NewWithHTTPClient(server.Client())
	info := plugin.ConnectionInfo{"provider": ProviderGitHub, "base_url": server.URL, "token": "test-token"}
	if err := p.ValidateConnectionInfo(info); err != nil {
		t.Fatalf("ValidateConnectionInfo() error = %v", err)
	}
	probe, err := p.ProbeConnection(t.Context(), info)
	if err != nil || probe.ServerVersion == "" {
		t.Fatalf("ProbeConnection() = %+v, %v", probe, err)
	}

	root := RootPath(7)
	entries, err := p.ListChildren(t.Context(), info, root, plugin.ListOptions{})
	if err != nil || len(entries) != 1 || entries[0].Kind != KindNamespace || entries[0].Name != "acme" {
		t.Fatalf("root children = %+v, %v", entries, err)
	}
	namespace := NamespacePath(7, []string{"acme"})
	entries, err = p.ListChildren(t.Context(), info, namespace, plugin.ListOptions{})
	if err != nil || len(entries) != 1 || entries[0].Kind != KindRepository || entries[0].Name != "demo" {
		t.Fatalf("namespace children = %+v, %v", entries, err)
	}
	repository := RepositoryPath(7, []string{"acme"}, "demo")
	entries, err = p.ListChildren(t.Context(), info, repository, plugin.ListOptions{})
	if err != nil || len(entries) != 2 || entries[0].Kind != KindBranch || entries[1].Kind != KindTag {
		t.Fatalf("repository refs = %+v, %v", entries, err)
	}
	refPath := RefPath(7, []string{"acme"}, "demo", KindBranch, "main")
	entries, err = p.ListChildren(t.Context(), info, refPath, plugin.ListOptions{})
	if err != nil || len(entries) != 2 || entries[0].Name != "docs" || entries[1].Name != "README.md" {
		t.Fatalf("ref children = %+v, %v", entries, err)
	}
	filePath := FilePath(refPath, "README.md")
	resolved, err := p.ResolvePath(t.Context(), info, filePath)
	if err != nil || resolved == nil || resolved.Storage == nil || resolved.Storage.ETag != "blob-readme" {
		t.Fatalf("resolved file = %+v, %v", resolved, err)
	}
	facts, err := p.DescribeEngineCatalogFacts(t.Context(), info, filePath, plugin.EngineCatalogFactsOptions{})
	if err != nil || facts.Storage == nil || facts.Storage.SizeBytes == nil || *facts.Storage.SizeBytes != 15 {
		t.Fatalf("file facts = %+v, %v", facts, err)
	}
	reader, err := p.OpenContent(t.Context(), info, filePath, plugin.ReadOptions{})
	if err != nil {
		t.Fatalf("OpenContent() error = %v", err)
	}
	got, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil || string(got) != "hello from git\n" {
		t.Fatalf("content = %q, %v", got, err)
	}
	partial, err := p.OpenContent(t.Context(), info, filePath, plugin.ReadOptions{Offset: 6, Length: 4})
	if err != nil {
		t.Fatalf("OpenContent partial error = %v", err)
	}
	partialBytes, _ := io.ReadAll(partial)
	_ = partial.Close()
	if string(partialBytes) != "from" {
		t.Fatalf("partial content = %q", partialBytes)
	}
	history, err := p.ListContentRevisions(t.Context(), info, filePath, plugin.ContentRevisionListOptions{Limit: 10})
	if err != nil || len(history) != 1 || history[0].Revision != "commit-main" || history[0].Message != "update readme" || !history[0].CommittedAt.Equal(time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("history = %+v, %v", history, err)
	}
}

func TestPluginRejectsInvalidGitPathAndUnknownConnectionField(t *testing.T) {
	p := &Plugin{}
	if err := p.ValidateConnectionInfo(plugin.ConnectionInfo{"provider": ProviderGitHub, "token": "token", "unexpected": "value"}); err == nil {
		t.Fatal("unknown connection field accepted")
	}
	if err := validatePath(plugin.EngineCatalogPath{Version: plugin.EngineCatalogPathVersion, EngineID: 1, Segments: []plugin.EngineCatalogSegment{{Term: TermService, Kind: KindService}}}); err != nil {
		t.Fatalf("service root rejected: %v", err)
	}
	if err := validatePath(RefPath(1, []string{"acme"}, "demo", KindBranch, "main")); err != nil {
		t.Fatalf("valid ref path rejected: %v", err)
	}
	invalid := RefPath(1, []string{"acme"}, "demo", KindBranch, "main")
	invalid.Segments = append(invalid.Segments, plugin.EngineCatalogSegment{Term: TermFile, Kind: KindFile, Name: ""})
	if err := validatePath(invalid); err == nil || !strings.Contains(err.Error(), "git") {
		t.Fatalf("invalid file path accepted: %v", err)
	}
	traversal := FilePath(RefPath(1, []string{"acme"}, "demo", KindBranch, "main"), "docs/../secret.txt")
	if err := validatePath(traversal); err == nil {
		t.Fatal("path traversal segment accepted")
	}
}

func TestDecodeContentRejectsUnsupportedEncoding(t *testing.T) {
	_, err := decodeContent(fileEntry{Encoding: "none", Content: ""})
	if err == nil || !plugin.IsEngineCatalogErrorKind(err, plugin.EngineCatalogErrorUnsupported) {
		t.Fatalf("unsupported encoding error = %v", err)
	}
}

func TestGitHubContentsEncodingNoneUsesBlobAPI(t *testing.T) {
	want := []byte("large git blob content\n")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/acme/demo/contents/data.bin":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"name": "data.bin", "path": "data.bin", "type": "file", "sha": "blob-large", "size": len(want), "encoding": "none", "content": "",
			})
		case "/repos/acme/demo/git/blobs/blob-large":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"sha": "blob-large", "size": len(want), "encoding": "base64", "content": base64.StdEncoding.EncodeToString(want),
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	api, err := newAPI(plugin.ConnectionInfo{"provider": ProviderGitHub, "base_url": server.URL, "token": "test-token"}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	entry, err := api.getFile(t.Context(), repository{FullPath: "acme/demo"}, "main", "data.bin")
	if err != nil {
		t.Fatalf("getFile() error = %v", err)
	}
	got, err := decodeContent(entry)
	if err != nil || string(got) != string(want) {
		t.Fatalf("decoded blob = %q, %v", got, err)
	}
}

func TestPluginGitLabUsesProjectIDsAndNestedNamespaces(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "gitlab-token" {
			http.Error(w, "missing token", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		write := func(value interface{}) { _ = json.NewEncoder(w).Encode(value) }
		switch {
		case r.URL.Path == "/api/v4/user":
			write(map[string]string{"username": "gitlab-user"})
		case r.URL.Path == "/api/v4/projects":
			if r.URL.Query().Get("page") == "2" {
				write([]interface{}{})
			} else {
				write([]map[string]interface{}{{"id": 99, "path_with_namespace": "group/sub/demo", "path": "demo", "default_branch": "main", "visibility": "private", "namespace": map[string]string{"full_path": "group/sub"}}})
			}
		case r.URL.Path == "/api/v4/projects/99/repository/branches":
			write([]map[string]interface{}{{"name": "main", "commit": map[string]string{"id": "gitlab-commit"}}})
		case r.URL.Path == "/api/v4/projects/99/repository/tags":
			write([]interface{}{})
		case r.URL.Path == "/api/v4/projects/99/repository/tree":
			if r.URL.Query().Get("ref") != "gitlab-commit" {
				http.Error(w, "moving ref was not frozen", http.StatusBadRequest)
				return
			}
			write([]map[string]interface{}{{"name": "README.md", "path": "README.md", "type": "blob", "id": "gitlab-blob"}})
		case r.URL.Path == "/api/v4/projects/99/repository/files/README.md":
			if r.URL.Query().Get("ref") != "gitlab-commit" {
				http.Error(w, "moving ref was not frozen", http.StatusBadRequest)
				return
			}
			write(map[string]interface{}{"file_name": "README.md", "file_path": "README.md", "size": 5, "blob_id": "gitlab-blob", "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte("hello"))})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p := NewWithHTTPClient(server.Client())
	info := plugin.ConnectionInfo{"provider": ProviderGitLab, "base_url": server.URL, "token": "gitlab-token"}
	if _, err := p.ProbeConnection(t.Context(), info); err != nil {
		t.Fatalf("ProbeConnection() error = %v", err)
	}
	rootEntries, err := p.ListChildren(t.Context(), info, RootPath(8), plugin.ListOptions{})
	if err != nil || len(rootEntries) != 1 || rootEntries[0].Name != "group" {
		t.Fatalf("root entries = %+v, %v", rootEntries, err)
	}
	nested := NamespacePath(8, []string{"group", "sub"})
	repositories, err := p.ListChildren(t.Context(), info, nested, plugin.ListOptions{})
	if err != nil || len(repositories) != 1 || repositories[0].Kind != KindRepository {
		t.Fatalf("nested namespace entries = %+v, %v", repositories, err)
	}
	refPath := RefPath(8, []string{"group", "sub"}, "demo", KindBranch, "main")
	filePath := FilePath(refPath, "README.md")
	reader, err := p.OpenContent(t.Context(), info, filePath, plugin.ReadOptions{})
	if err != nil {
		t.Fatalf("OpenContent() error = %v", err)
	}
	content, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil || string(content) != "hello" {
		t.Fatalf("content = %q, %v", content, err)
	}
}

func TestScanRepositorySnapshotIsolation(t *testing.T) {
	var lists, reads atomic.Int32
	var deny atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/repos":
			lists.Add(1)
			if deny.Load() {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			io.WriteString(w, `[{"id":1,"owner":{"login":"org"},"name":"demo","full_name":"org/demo"}]`)
		case "/repos/org/demo/contents/file.md":
			reads.Add(1)
			if deny.Load() || r.Header.Get("Authorization") != "Bearer fixture" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			io.WriteString(w, `{"type":"file","name":"file.md","content":"eA==","encoding":"base64"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p := NewWithHTTPClient(srv.Client())
	scan := p.ForScan()
	info := plugin.ConnectionInfo{"provider": "github", "token": "fixture", "base_url": srv.URL, "repository_allowlist": "org/demo"}
	file := FilePath(RefPath(8, []string{"org"}, "demo", "commit", strings.Repeat("a", 40)), "file.md")
	read := func(provider *Plugin, conn plugin.ConnectionInfo, target plugin.EngineCatalogPath) error {
		r, err := provider.OpenContent(t.Context(), conn, target, plugin.ReadOptions{})
		if err == nil {
			r.Close()
		}
		return err
	}
	for range 2 {
		if err := read(scan, info, file); err != nil {
			t.Fatal(err)
		}
	}
	for key, val := range map[string]string{"token": "changed", "repository_allowlist": "org/other", "account_scope": "other", "base_url": srv.URL + "/other", "provider": "gitlab"} {
		other := maps.Clone(info)
		other[key] = val
		if err := read(scan, other, file); err == nil {
			t.Fatalf("accepted changed %s", key)
		}
	}
	other := file
	other.EngineID++
	if err := read(scan, info, other); err == nil {
		t.Fatal("accepted changed engine")
	}
	if lists.Load() != 1 || reads.Load() != 2 {
		t.Fatalf("lists=%d reads=%d", lists.Load(), reads.Load())
	}
	deny.Store(true)
	if err := read(scan, info, file); err == nil || reads.Load() != 3 {
		t.Fatal("snapshot bypassed denied blob read")
	}
	if err := read(p.ForScan(), info, file); err == nil || lists.Load() != 2 {
		t.Fatal("next scan reused stale inventory")
	}
	if err := read(p, info, file); err == nil || lists.Load() != 3 {
		t.Fatal("interactive read reused scan inventory")
	}
	deny.Store(false)
	if err := read(p.ForScan(), info, file); err != nil || lists.Load() != 4 {
		t.Fatalf("next scan retained prior failure: %v", err)
	}
}
