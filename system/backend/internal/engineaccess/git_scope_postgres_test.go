package engineaccess

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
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
		out, err := cmd.Output()
		if err != nil {
			t.Errorf("git %s: %v", args[0], err)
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
	// Long-running acceptance can include a full five-minute scheduled sweep.
	timeout := 2 * time.Minute
	if deadline, ok := t.Deadline(); ok && (name == "Knowledge" || name == "System") {
		timeout = time.Until(deadline)
	}
	cmd := exec.Command(filepath.Join(os.Getenv("ADDP_GIT_SCOPE_TEST_DIR"), module), "-test.run=^TestGitScope"+name+"$", "-test.timeout="+timeout.String())
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	cmd.Dir = "../../../../" + module + "/backend/internal/" + map[string]string{"manager": "api", "meta": "service", "system": "api"}[module]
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

func exerciseGitScopeScan(t *testing.T, db *gorm.DB, svc *Service, command CreateIndependentGrantInput, credential string, identity shared.AuthContext, user userProvenance) {
	ctx := t.Context()
	// The role assignment advanced the principal version after user creation.
	version, err := strconv.ParseInt(identity.Authorization.AuthorizationVersion, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	user.AuthorizationVersion = version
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
	scan := func(paths ...plugin.EngineCatalogPath) map[string]uint {
		t.Helper()
		var body bytes.Buffer
		if len(paths) > 0 {
			if err := json.NewEncoder(&body).Encode(paths); err != nil {
				t.Fatal(err)
			}
		}
		resp, err := http.Post(metaURL+"/scan", "application/json", &body)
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
		name := target.StoragePath()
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
		name := target.StoragePath()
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
	if before[future.StoragePath()] != 0 {
		t.Fatal("future file already exists")
	}
	preview(before, seed, "")
	svc.WithIndependentTargetVerifier(independentVerifierFunc(func(c context.Context, tenantID int64, path plugin.EngineCatalogPath) (int64, error) {
		if tenantID != command.Actor.TenantID || !authorizationfacts.IsGitFileTarget(path) {
			return 0, commonapi.ErrNotFound
		}
		if _, err := gitplugin.NewWithHTTPClient(http.DefaultClient).ResolvePath(c, plugin.ConnectionInfo(engine.ConnectionInfo), path); err != nil {
			return 0, err
		}
		current, err := svc.repository.engine(c, tenantID, command.EngineID, false)
		if err != nil {
			return 0, err
		}
		return current.Version, nil
	}))
	t.Run("library source approval", func(t *testing.T) {
		e, err := svc.repository.engine(ctx, command.Actor.TenantID, command.EngineID, false)
		if err != nil {
			t.Fatal(err)
		}
		scope := KnowledgeGitScope{Revision: uuid.NewString(), LibraryID: 2, InitialGeneration: uuid.NewString(), ItemID: int64(before[seed.StoragePath()]), ItemFingerprint: models.GenerateItemFingerprint(engineID, seed.StoragePath()), SourceFormat: "markdown", ConnectionVersion: e.ConnectionVersion}
		in := ApproveKnowledgeGitSource{KnowledgeGitScope: scope, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "index linked document"}
		a, id := command.Actor, command.EngineID
		issue := func(in ApproveKnowledgeGitSource, want error) {
			t.Helper()
			row, err := svc.IssueKnowledgeGitSource(ctx, a, id, in)
			if !errors.Is(err, want) || (err == nil && (row == nil || row.KnowledgeGitScope != in.KnowledgeGitScope || row.BoundaryHash == "")) {
				t.Fatalf("issue got %v, want %v", err, want)
			}
		}
		bad := in
		bad.ExpiryMode = ""
		issue(bad, commonapi.ErrBadRequest)
		bad = in
		bad.ItemID++
		issue(bad, ErrAuthorizationBoundaryChanged)
		bad = in
		bad.ConnectionVersion++
		issue(bad, ErrIndependentGrantEngineChanged)
		bad = in
		bad.ItemFingerprint = models.GenerateItemFingerprint(engineID, gitplugin.FilePath(gitplugin.RefPath(engineID, []string{"team"}, "repo", gitplugin.KindTag, "main"), "doc/seed.md").StoragePath())
		if _, err := svc.IssueKnowledgeGitSource(ctx, a, id, bad); err == nil {
			t.Fatal("same-named tag inherited branch")
		}
		other := a
		other.TenantID++
		if _, err := svc.IssueKnowledgeGitSource(ctx, other, id, in); err == nil {
			t.Fatal("wrong tenant issued permit")
		}
		other = a
		other.PrincipalID = user.PrincipalID
		other.MembershipID = user.MembershipID
		other.AuthorizationVersion = user.AuthorizationVersion
		if _, err := svc.IssueKnowledgeGitSource(ctx, other, id, in); !errors.Is(err, commonapi.ErrForbidden) {
			t.Fatalf("reader issue %v", err)
		}
		check := func(in ApproveKnowledgeGitSource, want error) {
			t.Helper()
			scope := in.KnowledgeGitScope
			scope.ConnectionVersion = 0
			if err := svc.CheckKnowledgeGitSource(ctx, a.TenantID, id, scope); !errors.Is(err, want) {
				t.Fatalf("preflight %v want %v", err, want)
			}
		}
		issue(in, nil)
		check(in, nil)
		t.Run("leased Git sync", func(t *testing.T) {
			exerciseGitSync(t, db, svc, a, scope, engine, seed, git("rev-parse", "HEAD:doc/seed.md"))
		})
		bad = in
		bad.LibraryID++
		check(bad, commonapi.ErrForbidden)
		bad = in
		bad.InitialGeneration = uuid.NewString()
		check(bad, commonapi.ErrForbidden)
		if err := db.Exec("UPDATE system.engines SET version=version+1,connection_version=connection_version+1 WHERE id=?", id).Error; err != nil {
			t.Fatal(err)
		}
		check(in, commonapi.ErrForbidden)
		if err := db.Exec("UPDATE system.engines SET version=?,connection_version=? WHERE id=?", e.Version, e.ConnectionVersion, id).Error; err != nil {
			t.Fatal(err)
		}
		check(in, nil)
		preview(before, seed, "")
		issue(in, ErrIndependentGrantConflict)
		if _, err := svc.KnowledgeGitSource(ctx, other, id, in.Revision); !errors.Is(err, commonapi.ErrForbidden) {
			t.Fatalf("reader inspection %v", err)
		}
		if err := svc.RevokeKnowledgeGitSource(ctx, other, id, in.Revision, "not allowed"); !errors.Is(err, commonapi.ErrForbidden) {
			t.Fatalf("reader revoke %v", err)
		}
		for range 2 {
			if err := svc.RevokeKnowledgeGitSource(ctx, a, id, in.Revision, "stop"); err != nil {
				t.Fatal(err)
			}
		}
		check(in, commonapi.ErrForbidden)
		row, err := svc.KnowledgeGitSource(ctx, a, id, in.Revision)
		if err != nil || row.RevokedAt == nil || row.Reason != in.Reason || *row.RevokeReason != "stop" {
			t.Fatalf("audit readback %v", err)
		}
		issue(in, ErrIndependentGrantConflict)
		in.Revision = uuid.NewString()
		in.LibraryID++
		expiry := testDatabaseClock(t, db)().Add(time.Second)
		in.ExpiryMode = shared.SharingExpiryAtTime
		in.ExpiresAt = &expiry
		issue(in, nil)
		check(in, nil)
		waitForSourceGrantExpiry(t, ctx, db, expiry)
		check(in, commonapi.ErrForbidden)
		if err := svc.RevokeKnowledgeGitSource(ctx, a, id, in.Revision, "late"); !errors.Is(err, ErrIndependentGrantExpiry) {
			t.Fatalf("expired source %v", err)
		}
		in.Revision = uuid.NewString()
		issue(in, ErrIndependentGrantExpiry)
	})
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
	if outside[future.StoragePath()] != 0 {
		t.Fatal("old file still live")
	}
	requestPreview(future, after[future.StoragePath()], "")
	preview(outside, moved, "")
	preview(outside, seed, "branch-seed")
	// Give all three kinds the same text, including a real pinned commit.
	write("doc/seed.md", "commit-only")
	git("commit", "-qam", "pin")
	oid := git("rev-parse", "HEAD")
	write("doc/seed.md", "tag-only")
	git("commit", "-qam", "tag")
	git("tag", "main")
	git("tag", oid)
	write("doc/seed.md", "branch-next")
	git("commit", "-qam", "advance branch")
	git("branch", oid, "refs/heads/main")
	refs := []plugin.EngineCatalogPath{}
	for _, kind := range []string{"branch", "tag", "commit"} {
		refs = append(refs, gitplugin.RefPath(engineID, []string{"team"}, "repo", kind, oid))
	}
	expected := []string{"branch-next", "tag-only", "commit-only"}
	file := func(i int) plugin.EngineCatalogPath { return gitplugin.FilePath(refs[i], "doc/seed.md") }
	first := scan()
	pinned := scan(refs[2])
	all := scan()
	tag := gitplugin.RefPath(engineID, []string{"team"}, "repo", "tag", "main")
	if all[seed.StoragePath()] != outside[seed.StoragePath()] || all[file(0).StoragePath()] != first[file(0).StoragePath()] || all[file(2).StoragePath()] != pinned[file(2).StoragePath()] {
		t.Fatal("unstable item after rescan")
	}
	preview(all, seed, "branch-next")
	preview(all, gitplugin.FilePath(tag, "doc/seed.md"), "")
	ids := map[uint]bool{}
	for i := range refs {
		id := all[file(i).StoragePath()]
		if id == 0 || ids[id] {
			t.Fatalf("Git identity collision %d", id)
		}
		ids[id] = true
		preview(all, file(i), "")
	}
	revoke := func(id uuid.UUID) {
		t.Helper()
		if _, err := svc.RevokeGrant(ctx, RevokeGrantInput{Actor: command.Actor, EngineID: command.EngineID, RequestID: id, Reason: "Withdraw isolated Git grant"}); err != nil {
			t.Fatal(err)
		}
	}
	revoke(grant.RequestID)
	preview(all, seed, "")
	for i, ref := range refs {
		input := command
		input.RequestID, input.CatalogPath = uuid.New(), ref
		grant, err := svc.CreateIndependentGrant(ctx, input)
		if err != nil {
			t.Fatal(i, err)
		}
		for j := range refs {
			want := ""
			if i == j {
				want = expected[i]
			}
			preview(all, file(j), want)
		}
		requestPreview(file((i+1)%3), all[file(i).StoragePath()], "")
		revoke(grant.RequestID)
		preview(all, file(i), "")
	}
	// Check an exact grant in isolation, including withdrawal, before the
	// separate expiration pass. No node permission remains at this point.
	for i := range refs {
		input := command
		binding, err := authorizationfacts.NativeCandidateBinding(file(i))
		if err != nil {
			t.Fatal(err)
		}
		input.RequestID, input.CatalogPath = uuid.New(), file(i)
		input.NodeRecursive, input.ItemFingerprint, input.ExpectedBoundaryHash = nil, binding.ItemFingerprint, binding.BoundaryHash
		exact, err := svc.CreateIndependentGrant(ctx, input)
		if err != nil {
			t.Fatal(i, err)
		}
		preview(all, file(i), expected[i])
		for j := range refs {
			if i != j {
				preview(all, file(j), "")
			}
		}
		if i == 0 {
			// Project this real isolated row as it looked before the migration.
			// The fixture is read-only: keep all live IAM, deadline and withdrawal checks.
			var paths []plugin.EngineCatalogPath
			var bindings []authorizationfacts.Binding
			for j := range refs {
				paths = append(paths, file(j))
				b, err := authorizationfacts.NativeCandidateBinding(file(j))
				if err != nil {
					t.Fatal(err)
				}
				bindings = append(bindings, b)
			}
			checkHistoricalGitRead(t, db, user, command.Actor.TenantID, exact.RequestID, paths, bindings)
		}
		revoke(exact.RequestID)
		preview(all, file(i), "")
	}
	// Exact grants use the same Meta facts and expire by the database clock.
	expiry := testDatabaseClock(t, db)().Add(6 * time.Second)
	var requests []uuid.UUID
	for i := range refs {
		input := command
		binding, err := authorizationfacts.NativeCandidateBinding(file(i))
		if err != nil {
			t.Fatal(err)
		}
		input.RequestID, input.CatalogPath, input.ExpiryMode, input.ExpiresAt = uuid.New(), file(i), shared.SharingExpiryAtTime, &expiry
		input.NodeRecursive, input.ItemFingerprint, input.ExpectedBoundaryHash = nil, binding.ItemFingerprint, binding.BoundaryHash
		if _, err := svc.CreateIndependentGrant(ctx, input); err != nil {
			t.Fatal(i, err)
		}
		requests = append(requests, input.RequestID)
		preview(all, file(i), expected[i])
		preview(all, gitplugin.FilePath(refs[i], "tools/control.md"), "")
		for j := i + 1; j < len(refs); j++ {
			preview(all, file(j), "")
		}
	}
	waitForSourceGrantExpiry(t, ctx, db, expiry)
	for i := range refs {
		preview(all, file(i), "")
	}
	// The same database clock must also close recursive ref grants.
	expiry = testDatabaseClock(t, db)().Add(5 * time.Second)
	for i, ref := range refs {
		input := command
		input.RequestID, input.CatalogPath, input.ExpiryMode, input.ExpiresAt = uuid.New(), ref, shared.SharingExpiryAtTime, &expiry
		if _, err := svc.CreateIndependentGrant(ctx, input); err != nil {
			t.Fatal(i, err)
		}
		requests = append(requests, input.RequestID)
		preview(all, file(i), expected[i])
	}
	waitForSourceGrantExpiry(t, ctx, db, expiry)
	for i := range refs {
		preview(all, file(i), "")
	}
	var revoked int64
	if err := db.Table("system.engine_access_grant_revocations").Where("request_id IN ?", requests).Count(&revoked).Error; err != nil || revoked != 0 {
		t.Fatalf("Git expiry created a revocation: %d err=%v", revoked, err)
	}
}

func checkHistoricalGitRead(t *testing.T, db *gorm.DB, user userProvenance, tenant int64, request uuid.UUID, paths []plugin.EngineCatalogPath, bindings []authorizationfacts.Binding) {
	t.Helper()
	// Supply pre-upgrade fingerprints without updating a Grant or suspending its guards.
	query := strings.ReplaceAll(currentSourceReadRulesSQL, "system.engine_access_grants", "historical_grants")
	query = strings.Replace(query, "WITH input", `WITH historical_grants AS (
  SELECT g.request_id,g.tenant_id,g.engine_id,g.recipient_type,g.recipient_id,g.node_recursive,g.catalog_path,
         g.version_scope,g.action,g.granted_at,g.expires_at,g.expiry_mode,?::text AS item_fingerprint,?::text AS boundary_hash
  FROM system.engine_access_grants g WHERE g.request_id=?
 ), input`, 1)
	fp, hash := bindings[0].PreviousGitIdentity()
	_, wrongHash := bindings[1].PreviousGitIdentity()
	for _, action := range []string{shared.SourceAccessRead, shared.SourceAccessMetadataRead} {
		batch, err := bindSourceReadTargets(paths, bindings, action, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i := range batch {
			batch[i].PreviousGitFingerprint, batch[i].PreviousGitHash = batch[i].Binding.PreviousGitIdentity()
		}
		encoded, err := json.Marshal(batch)
		if err != nil {
			t.Fatal(err)
		}
		for _, archived := range []string{hash, wrongHash} {
			var rows []sourceReadRuleRow
			if err := db.Raw(query, fp, archived, request, tenant, user.PrincipalID, user.MembershipID, user.AuthorizationVersion, string(encoded), false).Scan(&rows).Error; err != nil {
				t.Fatal(err)
			}
			if len(rows) != len(paths) {
				t.Fatal("missing historical observations")
			}
			for i, row := range rows {
				want := "no_grant"
				if i == 0 && archived == hash {
					want = "grant"
				}
				if row.Reason != want {
					t.Fatalf("historical %s ref %d got %s want %s", action, i, row.Reason, want)
				}
			}
		}
	}
}

// Exercise System against the scan peer's current typed binding, a real Git
// blob, and the platform execution table. Keep the temporary Knowledge tables,
// installed routines and the withdrawal inside a rollback-only transaction.
func exerciseGitSync(t *testing.T, db *gorm.DB, svc *Service, a Actor, scope KnowledgeGitScope, e models.Engine, target plugin.EngineCatalogPath, blob string) {
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	exec := func(query string, args ...any) {
		t.Helper()
		if err := tx.Exec(query, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("../../../..", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	schema := "git_fixture_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	exec("CREATE SCHEMA " + schema + "; SET LOCAL search_path=" + schema + ",pg_catalog")
	exec(read("knowledge/backend/schema.sql"))
	for _, name := range []string{"000008_index_delivery", "000010_git_sync_publication", "000011_git_refresh"} {
		exec(read("knowledge/backend/migrations/" + name + ".sql"))
	}
	ddl := read("scripts/infra/install-knowledge-git-sync.sql")
	_, body, found := strings.Cut(ddl, "CREATE FUNCTION knowledge.git_sync_scope")
	if !found {
		t.Fatal("missing Git execution functions")
	}
	body, _, _ = strings.Cut(body, "DO $$")
	exec(strings.ReplaceAll("CREATE FUNCTION knowledge.git_sync_scope"+body, "knowledge.", schema+"."))
	exec("INSERT INTO library(tenant,id,name,owner_membership) OVERRIDING SYSTEM VALUE VALUES (?,?,'fixture',12)", a.TenantID, scope.LibraryID)
	exec(`INSERT INTO pdf_generation(tenant,library,engine,item,generation,digest,source_format,state,profile,git_blob,git_link)
 VALUES (?,?,?,?,?,'digest',?,'active','',?,?)`, a.TenantID, scope.LibraryID, e.ID, scope.ItemID, scope.InitialGeneration, scope.SourceFormat, blob, scope.InitialGeneration)
	exec(`INSERT INTO knowledge_git_publication(revision,tenant,library,engine,item,git_link,initial_generation,
 item_fingerprint,source_format,configured_by,configured_membership)
 SELECT ?,tenant,library,engine,item,git_link,generation,?,source_format,11,12 FROM pdf_generation`, scope.Revision, scope.ItemFingerprint)
	req := GitSyncRequest{Operation: "issue"}
	if err := tx.Raw("SELECT r->>'execution_id',r->>'lease_token' FROM claim_git_sync(?,gen_random_uuid(),'event') r", scope.Revision).Row().Scan(&req.ExecutionID, &req.LeaseToken); err != nil {
		t.Fatal(err)
	}
	service := NewService(NewRepository(tx), svc.catalogEligible).WithAuthorizationFactsReader(svc.authorizationFacts)
	authorize := func(snapshot string, want error) *GitSyncAccess {
		t.Helper()
		result, err := service.AuthorizeGitSync(t.Context(), uint(a.TenantID), 33, req, snapshot)
		if !errors.Is(err, want) {
			t.Fatalf("%s: got %v, want %v", req.Operation, err, want)
		}
		return result
	}
	ticket := authorize("", nil)
	req.AuthorizationID = ticket.AuthorizationID
	req.Operation = "read"
	access := authorize("", nil)
	if access.Target.StoragePath() != target.StoragePath() || access.LibraryID != scope.LibraryID {
		t.Fatal("unexpected file")
	}
	stream, err := gitplugin.NewWithHTTPClient(http.DefaultClient).OpenContent(t.Context(), plugin.ConnectionInfo(e.ConnectionInfo), access.Target, plugin.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	data, err := io.ReadAll(stream)
	if err != nil || string(data) != "branch-seed" {
		t.Fatal("Git content mismatch", err)
	}
	authorize(blob, nil)
	authorize("", commonapi.ErrForbidden)
	req.Operation = "probe"
	authorize("", nil)
	exec("UPDATE system.knowledge_git_sources SET revoked_at=clock_timestamp(),revoked_by=33,revoke_reason='test' WHERE revision=?", scope.Revision)
	authorize("", commonapi.ErrForbidden)
}
