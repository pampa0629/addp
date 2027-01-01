package engineaccess

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	"github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Use the Git CLI only in a fresh repository. Serve immutable trees and blobs
// through the same GitHub Contents API used by the scan and preview plugins.
func gitScopeRepo(t *testing.T) (string, func(...string) string, func(string, string)) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Errorf("git %s: %v %s", args[0], err, out)
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, text string) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.invalid")
	write("doc/seed.md", "branch-seed")
	write("tools/control.md", "outside")
	git("add", ".")
	git("commit", "-qm", "seed")
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		switch r.URL.Path {
		case "/user/repos":
			fmt.Fprint(w, `[{"id":1,"full_name":"team/repo","name":"repo","default_branch":"main","owner":{"login":"team"}}]`)
		case "/repos/team/repo/branches", "/repos/team/repo/tags":
			prefix := "refs/heads"
			if strings.HasSuffix(r.URL.Path, "/tags") {
				prefix = "refs/tags"
			}
			refs := []any{}
			for _, line := range strings.Split(git("for-each-ref", "--format=%(refname:strip=2) %(objectname)", prefix), "\n") {
				if name, sha, ok := strings.Cut(line, " "); ok {
					refs = append(refs, map[string]any{"name": name, "commit": map[string]string{"sha": sha}})
				}
			}
			enc.Encode(refs)
		default:
			relative, ok := strings.CutPrefix(r.URL.Path, "/repos/team/repo/contents")
			rev := r.URL.Query().Get("ref")
			if !ok || len(rev) != 40 || strings.Trim(rev, "0123456789abcdef") != "" {
				http.NotFound(w, r)
				return
			}
			relative = strings.TrimPrefix(relative, "/")
			tree := rev + ":" + relative
			if strings.HasSuffix(relative, ".md") {
				data := git("show", tree)
				enc.Encode(map[string]any{"name": path.Base(relative), "path": relative, "type": "file", "sha": git("rev-parse", tree), "size": len(data), "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(data))})
				return
			}
			entries := []any{}
			for _, line := range strings.Split(git("ls-tree", "-l", tree), "\n") {
				fields := strings.Fields(line)
				if len(fields) != 5 {
					w.WriteHeader(500)
					return
				}
				kind := "dir"
				var size int
				if fields[1] == "blob" {
					kind = "file"
					fmt.Sscan(fields[3], &size)
				}
				entries = append(entries, map[string]any{"name": fields[4], "path": path.Join(relative, fields[4]), "type": kind, "sha": fields[2], "size": size})
			}
			enc.Encode(entries)
		}
	}))
	t.Cleanup(source.Close)
	return source.URL, git, write
}

// Keep each module's internals in its own test binary. Closing stdin stops
// its loopback-only httptest server, including on failure of the parent.
func gitScopePeer(t *testing.T, module, name string, setup any) string {
	t.Helper()
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	defer wr.Close()
	cmd := exec.Command(filepath.Join(os.Getenv("ADDP_GIT_SCOPE_TEST_DIR"), module), "-test.run=^TestGitScope"+name+"$", "-test.timeout=2m")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	cmd.Dir = "../../../../" + module + "/backend/internal/" + map[string]string{"manager": "api", "meta": "service"}[module]
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.ExtraFiles = []*os.File{wr}
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	wr.Close()
	t.Cleanup(func() {
		input.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("%s: %v", module, err)
		}
	})
	if err = json.NewEncoder(input).Encode(setup); err != nil {
		t.Fatal(err)
	}
	var endpoint string
	if err = json.NewDecoder(rd).Decode(&endpoint); err != nil {
		t.Fatal(module, err)
	}
	return endpoint
}

func exerciseGitScopeScan(t *testing.T, db *gorm.DB, svc *Service, command CreateIndependentGrantInput, credential string, identity shared.AuthContext) {
	ctx := t.Context()
	tenant, engineID := uint(command.Actor.TenantID), uint(command.EngineID)
	source, git, write := gitScopeRepo(t)
	engine := models.Engine{ID: engineID, TenantID: &tenant, EngineType: "git", Name: "Git fixture", Version: 1, LifecycleState: "active", ConnectionStatus: "online", ConnectionInfo: models.ConnectionInfo{"base_url": source, "provider": "github", "token": "fixture"}}
	metaURL := gitScopePeer(t, "meta", "Meta", engine)
	meta := client.NewMetaClient(metaURL, client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) { return "test-service", nil }))
	svc.WithAuthorizationFactsReader(meta).WithNodeIdentityReader(meta)
	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == fmt.Sprintf("/api/v1/system/engines/%d", engineID) {
			json.NewEncoder(w).Encode(engine)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+credential {
			w.WriteHeader(401)
			return
		}
		var req shared.SourceMetadataCheckRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		var result any
		var err error
		switch r.URL.Path {
		case "/api/v1/system/engine-access/metadata-checks/manager-object-preview":
			result, err = svc.CheckManagerObjectPreview(r.Context(), credential, req)
		case "/api/v1/system/engine-access/read-observations/current-source":
			result, err = svc.ObserveCurrentSourceRead(authenticatedManagerReadRequest(r.Context(), svc, credential), credential, SourceReadCheckRequest{Targets: req.Targets})
		default:
			http.NotFound(w, r)
			return
		}
		if errors.Is(err, commonapi.ErrForbidden) {
			w.WriteHeader(403)
			return
		}
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		json.NewEncoder(w).Encode(result)
	}))
	t.Cleanup(system.Close)
	manager := gitScopePeer(t, "manager", "Manager", map[string]any{"Meta": metaURL, "System": system.URL, "Identity": identity})
	branch := gitplugin.RefPath(engineID, []string{"team"}, "repo", gitplugin.KindBranch, "main")
	scan := func() map[string]uint {
		t.Helper()
		resp, err := http.Post(metaURL+"/scan", "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var items []models.MetaItem
		if err := json.NewDecoder(resp.Body).Decode(&items); err != nil || resp.StatusCode != 200 {
			t.Fatalf("scan %d %v", resp.StatusCode, err)
		}
		index := map[string]uint{}
		for _, item := range items {
			if index[item.FullName] != 0 {
				t.Fatal("duplicate", item.FullName)
			}
			index[item.FullName] = item.ID
		}
		t.Log("scan", index)
		return index
	}
	requestPreview := func(target plugin.EngineCatalogPath, id uint, want string) {
		t.Helper()
		name := target.StringPath()
		loc, err := resourcetree.LocatorFromCatalogPath(target, resourcetree.TypeFile, nil, &id)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, "GET", manager+"/api/v1/manager/preview?locator="+url.QueryEscape(loc.ToURI()), nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+credential)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body struct {
			Data struct {
				Object struct{ Content struct{ Text string } }
			}
		}
		err = json.NewDecoder(resp.Body).Decode(&body)
		status := 200
		if want == "" {
			status = 404
		}
		if err != nil || resp.StatusCode != status || body.Data.Object.Content.Text != want {
			t.Fatalf("%s status=%d want %d text=%q want %q err=%v", name, resp.StatusCode, status, body.Data.Object.Content.Text, want, err)
		}
		t.Log(name, resp.StatusCode)
	}
	preview := func(items map[string]uint, target plugin.EngineCatalogPath, want string) {
		t.Helper()
		name := target.StringPath()
		id := items[name]
		if id == 0 {
			t.Fatal("not scanned", name)
		}
		facts, err := meta.ReadAuthorizationFacts(ctx, tenant, []string{models.GenerateItemFingerprint(engineID, name)})
		if err != nil || facts == nil || len(facts.Data) != 1 || facts.Data[0].Facts == nil {
			t.Fatal(name, err)
		}
		if _, err := facts.Data[0].Facts.ProvePrimaryTarget(target); err != nil {
			t.Fatalf("%s identity: %v, facts=%+v", name, err, facts.Data[0].Facts)
		}
		requestPreview(target, id, want)
	}
	seed := gitplugin.FilePath(branch, "doc/seed.md")
	future := gitplugin.FilePath(branch, "doc/nested/new.md")
	moved := gitplugin.FilePath(branch, "tools/new.md")
	before := scan()
	if before[future.StringPath()] != 0 {
		t.Fatal("future file already exists")
	}
	preview(before, seed, "")
	command.CatalogPath = gitplugin.DirectoryPath(branch, "doc")
	command.RequestID = uuid.New()
	grant, err := svc.CreateIndependentGrant(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	preview(before, seed, "branch-seed")
	write("doc/nested/new.md", "new-after-grant")
	git("add", ".")
	git("commit", "-qm", "new file")
	after := scan()
	preview(after, future, "new-after-grant")
	preview(after, gitplugin.FilePath(branch, "tools/control.md"), "")
	git("mv", "doc/nested/new.md", "tools/new.md")
	git("commit", "-qm", "move outside")
	outside := scan()
	if outside[future.StringPath()] != 0 {
		t.Fatal("old file still live")
	}
	requestPreview(future, after[future.StringPath()], "")
	preview(outside, moved, "")
	preview(outside, seed, "branch-seed")
	// Same display path, different commits. A failed rescan must not
	// transfer the authorization or replace the scanned branch with a tag.
	git("tag", "main")
	write("doc/seed.md", "branch-next")
	git("commit", "-qam", "advance branch")
	resp, err := http.Post(metaURL+"/scan", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("ambiguous scan: %d", resp.StatusCode)
	}
	tag := gitplugin.RefPath(engineID, []string{"team"}, "repo", gitplugin.KindTag, "main")
	other := command
	other.RequestID, other.CatalogPath = uuid.New(), tag
	if actual, err := svc.CreateIndependentGrant(ctx, other); !errors.Is(err, commonapi.ErrNotFound) || actual != nil {
		t.Fatalf("tag grant: created=%t err=%v", actual != nil, err)
	}
	requestPreview(gitplugin.FilePath(tag, "doc/seed.md"), outside[seed.StringPath()], "")
	preview(outside, seed, "branch-next")
	if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{Actor: command.Actor, EngineID: command.EngineID, RequestID: grant.RequestID, Reason: "End directory test"}); err != nil {
		t.Fatal(err)
	}
	preview(outside, seed, "")
	expiry := testDatabaseClock(t, db)().Add(5 * time.Second)
	command.RequestID, command.CatalogPath, command.ExpiryMode, command.ExpiresAt = uuid.New(), branch, shared.SharingExpiryAtTime, &expiry
	if _, err := svc.CreateIndependentGrant(ctx, command); err != nil {
		t.Fatal(err)
	}
	preview(outside, moved, "new-after-grant")
	waitForSourceGrantExpiry(t, ctx, db, expiry)
	preview(outside, moved, "")
	var revoked int64
	if err := db.Table("system.engine_access_grant_revocations").Where("request_id=?", command.RequestID).Count(&revoked).Error; err != nil || revoked != 0 {
		t.Fatalf("Git expiry created a revocation: %d err=%v", revoked, err)
	}
}
