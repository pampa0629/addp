package scanruntime

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	commonJSON "github.com/addp/common/jsonmap"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/models"
	metaRepo "github.com/addp/meta/internal/repository"
)

// Exercise the production Git provider through both HTTP protocols. The branch
// moves independently of the immutable commit used by a running scan.
func TestGitIncremental(t *testing.T) {
	for _, provider := range []string{"github", "gitlab"} {
		t.Run(provider, func(t *testing.T) {
			db := openObjectCatalogScanTestDB(t)
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			pool.SetMaxOpenConns(1)
			t.Cleanup(func() { pool.Close() })
			repo := metaRepo.NewScanRepository(db)
			runtime := NewFilesystemCatalogRuntime(db, slog.Default(), repo, nil)
			var tip, repositories, refs, trees, docs, reads atomic.Int32
			var fail, move atomic.Bool
			oid := func(n int32) string { return strings.Repeat(string('a'+n), 40) }
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				enc := json.NewEncoder(w)
				p := strings.TrimPrefix(r.URL.Path, "/api/v4")
				switch p {
				case "/user/repos", "/projects":
					repositories.Add(1)
					enc.Encode([]any{map[string]any{"id": 7, "full_name": "team/repo", "name": "repo", "owner": map[string]string{"login": "team"}, "path_with_namespace": "team/repo", "path": "repo", "namespace": map[string]string{"full_path": "team"}}})
					return
				case "/repos/team/repo/branches", "/projects/7/repository/branches":
					refs.Add(1)
					sha := oid(tip.Load())
					enc.Encode([]any{map[string]any{"name": "main", "commit": map[string]string{"id": sha, "sha": sha}}})
					return
				case "/repos/team/repo/tags", "/projects/7/repository/tags":
					enc.Encode([]any{})
					return
				}
				rev := r.URL.Query().Get("ref")
				if len(rev) != 40 {
					t.Errorf("not pinned: %q", rev)
					w.WriteHeader(400)
					return
				}
				n := int32(rev[0] - 'a')
				if p == "/repos/team/repo/contents" || p == "/projects/7/repository/tree" || p == "/repos/team/repo/contents/doc" {
					trees.Add(1)
					if move.Swap(false) {
						tip.Store(1)
					}
					if fail.Load() {
						w.WriteHeader(503)
						return
					}
					entry := func(name, kind, sha string) any {
						if provider == "gitlab" {
							if kind == "file" {
								kind = "blob"
							} else {
								kind = "tree"
							}
						}
						return map[string]any{"name": name, "type": kind, "sha": sha, "id": sha, "size": 3}
					}
					if strings.HasSuffix(p, "/doc") || r.URL.Query().Get("path") == "doc" {
						docs.Add(1)
						enc.Encode([]any{entry("note.md", "file", oid(5))})
						return
					}
					name := "old.md"
					if n >= 2 {
						name = "new.md"
					}
					entries := []any{entry("doc", "dir", oid(4)), entry(name, "file", oid(n))}
					if n == 0 {
						entries = append(entries, entry("delete.md", "file", oid(3)))
					}
					if n == 3 {
						entries = []any{entry("new.md", "file", oid(2))}
					} else if n == 4 {
						entries = []any{}
					}
					enc.Encode(entries)
					return
				}
				reads.Add(1)
				name := p[strings.LastIndex(p, "/")+1:]
				value := strings.Repeat(string('A'+n), 3)
				if name == "note.md" {
					value = "doc"
				}
				enc.Encode(map[string]any{"name": name, "file_name": name, "type": "file", "content": base64.StdEncoding.EncodeToString([]byte(value)), "size": 3, "encoding": "base64", "sha": oid(n), "blob_id": oid(n)})
			}))
			defer srv.Close()
			engine := &commonModels.Engine{ID: 91, EngineType: "git", Name: "demo", ConnectionInfo: commonModels.ConnectionInfo{"provider": provider, "base_url": srv.URL, "token": "fixture"}}
			branch := gitplugin.RefPath(91, []string{"team"}, "repo", "branch", "main")
			var summary *models.GitFileChanges
			scan := func(depth string, force bool) error {
				repositories.Store(0)
				refs.Store(0)
				trees.Store(0)
				docs.Store(0)
				reads.Store(0)
				reporter := &recursiveScanReporter{}
				_, err := runtime.ScanCatalogPaths(t.Context(), engine, 1, []plugin.EngineCatalogPath{branch}, depth, force, reporter)
				last := reporter.snapshots[len(reporter.snapshots)-1]
				observed := models.ObserveScanProgress(commonModels.JSONMap{"scan_progress": last})
				if observed == nil {
					t.Fatal("missing progress")
				}
				summary = observed.GitChanges
				if err != nil && summary != nil {
					t.Fatal("published partial changes on failure")
				}
				return err
			}
			run := func(depth string, force bool, want models.GitFileChanges) {
				t.Helper()
				if err := scan(depth, force); err != nil {
					t.Fatal(err)
				}
				if summary == nil || *summary != want {
					t.Fatalf("depth=%s force=%t changes=%+v want %+v", depth, force, summary, want)
				}
				if repositories.Load() != 1 {
					t.Errorf("repository list calls per scan = %d, want 1", repositories.Load())
				}
			}
			item := func(name string, exists bool) *models.MetaItem {
				t.Helper()
				v, ok, err := repo.FindItemByFullName(1, 91, branch.StoragePath()+"/"+name)
				if err != nil || exists != ok {
					t.Fatalf("%s: found=%v err=%v", name, ok, err)
				}
				return v
			}
			run("basic", false, models.GitFileChanges{Added: 3})
			if reads.Load() != 0 {
				t.Fatal("basic read content")
			}
			move.Store(true)
			run("deep", false, models.GitFileChanges{Unchanged: 3})
			if reads.Load() != 3 {
				t.Errorf("initial deep scan fetched %d file bodies for 3 files", reads.Load())
			}
			first := item("old.md", true)
			hash := func(v *models.MetaItem) string { return commonJSON.String(v.Attributes, "storage", "content_hash") }
			if hash(first) != fmt.Sprintf("%x", sha256.Sum256([]byte("AAA"))) || first.SizeBytes == nil || *first.SizeBytes != 3 || refs.Load() != 1 {
				t.Fatalf("initial deep scan hash=%s ref listings=%d", hash(first), refs.Load())
			}
			rangeNode := func() models.MetaNode {
				t.Helper()
				var n models.MetaNode
				if err := db.Where("tenant_id=? AND engine_id=? AND full_name=?", 1, 91, branch.StoragePath()).First(&n).Error; err != nil {
					t.Fatal(err)
				}
				return n
			}
			before := rangeNode()
			old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
			if err := db.Model(&before).Update("scanned_at", old).Error; err != nil {
				t.Fatal(err)
			}
			tip.Store(0)
			run("deep", false, models.GitFileChanges{Unchanged: 3})
			verified := rangeNode()
			if verified.ScannedAt == nil || !verified.ScannedAt.After(old) || verified.ScannedDepth != "deep" || verified.ScanStatus != "completed" {
				t.Fatalf("reused range status=%s depth=%s at=%v", verified.ScanStatus, verified.ScannedDepth, verified.ScannedAt)
			}
			if trees.Load() != 0 || reads.Load() != 0 || refs.Load() != 1 {
				t.Fatalf("unchanged: trees=%d reads=%d refs=%d", trees.Load(), reads.Load(), refs.Load())
			}
			run("basic", false, models.GitFileChanges{Unchanged: 3})
			verified = rangeNode()
			if verified.ScannedDepth != "deep" || verified.ScannedAt == nil || trees.Load() != 0 || reads.Load() != 0 {
				t.Fatal("basic verification lost deep facts or invalidated checkpoint")
			}
			tip.Store(1)
			fail.Store(true)
			if scan("deep", false) == nil {
				t.Fatal("accepted failed listing")
			}
			item("delete.md", true)
			failed := rangeNode()
			if failed.ScanStatus != "failed" || failed.ScannedDepth != verified.ScannedDepth || failed.ScannedAt == nil || !failed.ScannedAt.Equal(*verified.ScannedAt) {
				t.Errorf("listing failure status=%s depth=%s at=%v", failed.ScanStatus, failed.ScannedDepth, failed.ScannedAt)
			}
			fail.Store(false)
			run("deep", false, models.GitFileChanges{Modified: 1, Deleted: 1, Unchanged: 1})
			changed := item("old.md", true)
			if changed.ID != first.ID || hash(changed) == hash(first) || docs.Load() != 0 || reads.Load() != 1 {
				t.Fatalf("same-size edit missed or untouched subtree fetched: docs=%d reads=%d", docs.Load(), reads.Load())
			}
			item("delete.md", false)
			// A basic scan must not attach the new blob ID to old deep facts.
			tip.Store(0)
			run("basic", false, models.GitFileChanges{Modified: 1, Added: 1, Unchanged: 1})
			basic := item("old.md", true)
			if basic.ScannedDepth != models.ScannedDepthBasic || hash(basic) != "" || reads.Load() != 0 {
				t.Fatalf("stale deep facts after basic rediscovery: depth=%s hash=%s", basic.ScannedDepth, hash(basic))
			}
			run("deep", false, models.GitFileChanges{Unchanged: 3})
			if hash(item("old.md", true)) != hash(first) || reads.Load() == 0 {
				t.Fatal("deep upgrade skipped after branch reset")
			}
			tip.Store(2)
			run("deep", false, models.GitFileChanges{Added: 1, Deleted: 2, Unchanged: 1})
			item("old.md", false)
			item("new.md", true)
			item("doc/note.md", true)
			// A missing local member invalidates a matching remote snapshot.
			if err := db.Delete(item("doc/note.md", true)).Error; err != nil {
				t.Fatal(err)
			}
			run("deep", false, models.GitFileChanges{Added: 1, Unchanged: 1})
			item("doc/note.md", true)
			if docs.Load() == 0 || reads.Load() == 0 {
				t.Fatal("did not restore missing local member")
			}
			run("deep", true, models.GitFileChanges{Unchanged: 2})
			if docs.Load() == 0 || reads.Load() == 0 {
				t.Fatal("forced scan reused checkpoint")
			}
			tip.Store(3)
			run("deep", false, models.GitFileChanges{Unchanged: 1, Deleted: 1})
			item("doc/note.md", false)
			tip.Store(4)
			if provider == "github" {
				// An empty Contents response is ambiguous, not a confirmed removal.
				if scan("deep", false) == nil {
					t.Fatal("accepted unavailable GitHub directory")
				}
				item("new.md", true)
			} else {
				run("deep", false, models.GitFileChanges{Deleted: 1})
				run("deep", false, models.GitFileChanges{})
			}
		})
	}
}

func TestGitFileReaderWindows(t *testing.T) {
	branch := gitplugin.RefPath(91, []string{"team"}, "repo", "branch", "main")
	path := gitplugin.FilePath(branch, "note.md")
	base := &recordingObjectContentReader{content: "abcdef"}
	snapshot := &gitSnapshot{objects: map[string]string{catalogPathKey(branch): strings.Repeat("a", 40)}}
	r := &gitFileReader{gitSnapshotReader: gitSnapshotReader{base, snapshot}, key: catalogPathKey(path)}
	open := func(offset, length int64) io.ReadCloser {
		t.Helper()
		stream, err := r.OpenContent(t.Context(), nil, path, plugin.ReadOptions{Offset: offset, Length: length})
		if err != nil {
			t.Fatal(err)
		}
		return stream
	}
	check := func(stream io.ReadCloser, want string) {
		t.Helper()
		defer stream.Close()
		b, err := io.ReadAll(stream)
		if err != nil || string(b) != want {
			t.Fatalf("read %q, want %q, err=%v", b, want, err)
		}
	}
	part := open(2, 2)
	check(open(0, 0), "abcdef")
	check(part, "cd")
	check(open(4, 99), "ef")
	check(open(10, 0), "")
	if _, err := r.OpenContent(t.Context(), nil, path, plugin.ReadOptions{Offset: -1}); err == nil {
		t.Fatal("negative offset allowed")
	}
	if _, err := r.OpenContent(t.Context(), nil, gitplugin.FilePath(branch, "other.md"), plugin.ReadOptions{}); err == nil {
		t.Fatal("returned bytes for a different file")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.OpenContent(ctx, nil, path, plugin.ReadOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled read: %v", err)
	}
	if len(base.openedPaths) != 1 {
		t.Fatalf("opens: %v", base.openedPaths)
	}
}

func TestGitFileChangeAfterIndividualRefresh(t *testing.T) {
	item := func(hash string) *models.MetaItem {
		return &models.MetaItem{Attributes: models.JSONMap{"storage": map[string]any{"content_hash": hash}}}
	}
	for _, tc := range []struct {
		before, after string
		want          models.GitFileChanges
	}{
		{"a", "a", models.GitFileChanges{Unchanged: 1}},
		{"a", "b", models.GitFileChanges{Modified: 1}},
		{"", "b", models.GitFileChanges{Uncompared: 1}},
		{"a", "", models.GitFileChanges{Uncompared: 1}},
	} {
		if got := gitFileChange(item(tc.before), item(tc.after), strings.Repeat("b", 40)); got != tc.want {
			t.Errorf("before=%q after=%q got %+v want %+v", tc.before, tc.after, got, tc.want)
		}
	}
}
