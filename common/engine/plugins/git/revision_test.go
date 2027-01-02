package git

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/addp/common/engine/plugin"
)

func TestGitRevisionWindowAndPinnedBlob(t *testing.T) {
	for _, kind := range []string{ProviderGitHub, ProviderGitLab} {
		t.Run(kind, func(t *testing.T) {
			sha, tree, blob := strings.Repeat("1", 40), strings.Repeat("2", 40), strings.Repeat("3", 40)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				write := func(s string) { _, _ = w.Write([]byte(s)) }
				switch r.URL.Path {
				case "/user/repos":
					write(`[{"id":7,"full_name":"org/repo","name":"repo","owner":{"login":"org"}}]`)
				case "/api/v4/projects":
					write(`[{"id":7,"path_with_namespace":"org/repo","path":"repo","namespace":{"full_path":"org"}}]`)
				case "/repos/org/repo/commits", "/api/v4/projects/7/repository/commits":
					ref := "sha"
					if kind == ProviderGitLab {
						ref = "ref_name"
						if q.Get("follow") != "false" {
							t.Error("rename following")
						}
					}
					if q.Get(ref) != sha || q.Get("path") != "dir/a.md" {
						t.Error("lost source identity")
					}
					page, _ := strconv.Atoi(q.Get("page"))
					size, _ := strconv.Atoi(q.Get("per_page"))
					if page < 1 || size < 1 || size > 100 {
						http.Error(w, "window", 400)
						return
					}
					rows := []map[string]string{}
					for i := (page - 1) * size; i < min(page*size, 112); i++ {
						id := fmt.Sprintf("%040x", i+1)
						rows = append(rows, map[string]string{"sha": id, "id": id})
					}
					_ = json.NewEncoder(w).Encode(rows)
				case "/repos/org/repo/git/trees/" + sha:
					write(`{"tree":[{"path":"dir","type":"tree","mode":"040000","sha":"` + tree + `"}]}`)
				case "/repos/org/repo/git/trees/" + tree:
					write(`{"tree":[{"path":"a.md","type":"blob","mode":"100644","sha":"` + blob + `"},{"path":"link","type":"blob","mode":"120000","sha":"` + blob + `"}]}`)
				case "/api/v4/projects/7/repository/tree":
					if q.Get("ref") != sha || q.Get("path") != "dir" {
						t.Error("wrong tree")
					}
					write(`[{"path":"dir/a.md","type":"blob","mode":"100644","id":"` + blob + `"},{"path":"dir/link","type":"blob","mode":"120000","id":"` + blob + `"}]`)
				case "/repos/org/repo/git/blobs/" + blob, "/api/v4/projects/7/repository/blobs/" + blob:
					write(`{"size":5,"encoding":"base64","content":"aGVsbG8="}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			p := NewWithHTTPClient(server.Client())
			info := plugin.ConnectionInfo{"provider": kind, "base_url": server.URL, "token": "fixture"}
			ref := RefPath(7, []string{"org"}, "repo", "commit", sha)
			target := FilePath(ref, "dir/a.md")
			for _, tc := range [][3]int{{99, 11, 11}, {101, 20, 11}, {0, 110, 110}, {112, 10, 0}} {
				rows, err := p.ListContentRevisions(t.Context(), info, target, plugin.ContentRevisionListOptions{Offset: tc[0], Limit: tc[1]})
				if err != nil || len(rows) != tc[2] {
					t.Fatalf("window %v: %v %d", tc, err, len(rows))
				}
				for i, row := range rows {
					if row.Revision != fmt.Sprintf("%040x", i+tc[0]+1) {
						t.Fatal("wrong order")
					}
				}
			}
			got, err := p.ReadRevisionFile(t.Context(), info, target, sha, 100)
			if err != nil || string(got) != "hello" {
				t.Fatalf("content: %q %v", got, err)
			}
			for _, file := range []string{"dir/link", "dir/missing"} {
				if _, err = p.ReadRevisionFile(t.Context(), info, FilePath(ref, file), sha, 100); err == nil {
					t.Fatal(file)
				}
			}
			if _, err = p.ReadRevisionFile(t.Context(), info, target, "main", 100); err == nil {
				t.Error("moving SHA")
			}
			if _, err = p.ReadRevisionFile(t.Context(), info, target, sha, 4); err == nil {
				t.Error("size budget")
			}
		})
	}
}
