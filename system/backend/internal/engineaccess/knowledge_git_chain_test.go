//go:build git_scope_integration

package engineaccess

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	shared "github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	"github.com/addp/common/models"
	"github.com/addp/common/schema"
	"github.com/addp/common/secretcipher"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/migration"
	"github.com/addp/system/internal/testsupport"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Only scripts/test/knowledge-git-sync-chain.sh provisions these ephemeral ports.
// The Python peer owns the listener and index. All coordination uses private pipes.
func TestKnowledgeGitChain(t *testing.T) {
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	port, err := strconv.ParseUint(os.Getenv("CHAIN_PG_PORT"), 10, 16)
	must(err)
	password := os.Getenv("POSTGRES_PASSWORD")
	if port == 0 || len(password) != 48 {
		t.Fatal("use disposable chain runner")
	}
	if _, err = hex.DecodeString(password); err != nil {
		t.Fatal("invalid fixture configuration")
	}
	dsn := fmt.Sprintf("postgres://postgres:%s@127.0.0.1:%d/addp_test?sslmode=disable", password, port)
	testsupport.RequireDisposablePostgresDSN(t, dsn)
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	must(err)
	pool, err := db.DB()
	must(err)
	defer pool.Close()
	var clean bool
	must(db.Raw("SELECT NOT EXISTS (SELECT FROM pg_namespace WHERE nspname IN ('system','knowledge','meta','common'))").Scan(&clean).Error)
	if !clean {
		t.Fatal("expected empty disposable database")
	}
	must(migration.NewRunner(dsn).Run(ctx))
	must(schema.InitializeCommon(db))
	identity := iam.NewRepository(db)
	createUser := func(name string) int64 {
		p := &iam.Principal{PrincipalType: iam.PrincipalTypeUser, Status: iam.PrincipalStatusActive, AuthorizationVersion: 1}
		must(identity.Transaction(ctx, func(tx *iam.Repository) error {
			if err := tx.CreatePrincipal(ctx, p); err != nil {
				return err
			}
			return tx.CreateUser(ctx, &iam.User{ID: p.ID, DisplayName: name})
		}))
		return p.ID
	}
	admin, editor := createUser("Source administrator"), createUser("Departing editor")
	tenant, err := iam.NewPlatformTenantService(identity, time.Now).Create(ctx, iam.CreateTenantInput{
		Code:                            "git_sync",
		Name:                            "Git sync",
		InitialAdministratorPrincipalID: admin,
		ActorPrincipalID:                admin,
	})
	must(err)
	owner, err := identity.LockTenantMembership(ctx, tenant.ID, admin)
	must(err)
	members := iam.NewTenantMembershipService(identity, time.Now)
	author, err := members.EstablishMembership(ctx, iam.EstablishTenantMembershipInput{
		TenantID:    tenant.ID,
		PrincipalID: editor,
		SourceType:  iam.TenantMembershipSourceManual,
	})
	must(err)
	approver := createUser("Engine owner")
	sourceOwner, err := members.EstablishMembership(ctx, iam.EstablishTenantMembershipInput{
		TenantID:    tenant.ID,
		PrincipalID: approver,
		SourceType:  iam.TenantMembershipSourceManual,
	})
	must(err)
	roles := iam.NewTenantRoleService(identity, time.Now)
	role, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{
		TenantID:         tenant.ID,
		RoleKey:          "custom.chain_source",
		Name:             "Isolated source management",
		PermissionKeys:   []string{"system.engine_access_grant.create", "system.engine_access_grant.revoke"},
		ActorPrincipalID: admin,
	})
	must(err)
	_, err = roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{
		TenantID:         tenant.ID,
		MembershipID:     sourceOwner.Membership.ID,
		RoleIDs:          []int64{role.ID},
		ActorPrincipalID: admin,
		Reason:           "Test source administration",
	})
	must(err)
	principal, err := identity.GetPrincipal(ctx, approver)
	must(err)
	actor := Actor{
		TenantID:             tenant.ID,
		PrincipalID:          approver,
		MembershipID:         sourceOwner.Membership.ID,
		AuthorizationVersion: principal.AuthorizationVersion,
		TokenExpiresAt:       time.Now().Add(10 * time.Minute),
	}
	source, git, write := gitScopeRepo(t)
	key := make([]byte, 32)
	_, err = rand.Read(key)
	must(err)
	encrypted, err := secretcipher.Encrypt("fixture", key)
	must(err)
	tid := uint(tenant.ID)
	creator, membership := uint(approver), uint(sourceOwner.Membership.ID)
	engine := models.Engine{
		TenantID:              &tid,
		CreatedBy:             &creator,
		CreatedByMembershipID: &membership,
		Name:                  "Isolated Git",
		EngineType:            "git",
		ConnectionStatus:      "online",
		ConnectionInfo:        models.ConnectionInfo{"provider": "github", "base_url": source, "token": encrypted},
	}
	must(db.Table("system.engines").Create(&engine).Error)
	engine.ConnectionInfo["token"] = "fixture"
	metaURL := gitScopePeer(t, "meta", "Knowledge", map[string]any{"Engine": engine, "DSN": dsn + "&search_path=meta,public"})
	meta := client.NewMetaClient(metaURL, client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) { return "test-service", nil }))
	svc := NewService(NewRepository(db), func(e *models.Engine) bool { return e.EngineType == "git" }).WithAuthorizationFactsReader(meta)
	svc.WithIndependentTargetVerifier(independentVerifierFunc(func(c context.Context, tenantID int64, path plugin.EngineCatalogPath) (int64, error) {
		if tenantID != tenant.ID || path.EngineID != engine.ID {
			return 0, fmt.Errorf("wrong scope")
		}
		_, err := gitplugin.NewWithHTTPClient(http.DefaultClient).ResolvePath(c, plugin.ConnectionInfo(engine.ConnectionInfo), path)
		return engine.Version, err
	}))
	scan := func() models.MetaItem {
		t.Helper()
		resp, err := http.Post(metaURL+"/scan", "application/json", nil)
		must(err)
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("Meta scan %d", resp.StatusCode)
		}
		var items []models.MetaItem
		must(json.NewDecoder(resp.Body).Decode(&items))
		for _, item := range items {
			if item.Name == "seed.md" && item.Fingerprint != "" {
				return item
			}
		}
		t.Fatal("missing Git scan result")
		return models.MetaItem{}
	}
	item := scan()
	secret := make([]byte, 24)
	_, err = rand.Read(secret)
	must(err)
	runtimePassword := hex.EncodeToString(secret)
	must(db.Exec("CREATE ROLE addp_system_runtime LOGIN NOINHERIT PASSWORD '" + runtimePassword + "'").Error)
	// Column-level UPDATE permits FOR SHARE without making the runtime a table owner.
	must(db.Exec(`GRANT USAGE ON SCHEMA system TO addp_system_runtime;
 GRANT SELECT, UPDATE(id) ON system.engines TO addp_system_runtime;
 GRANT SELECT, UPDATE(revision) ON system.knowledge_git_sources TO addp_system_runtime`).Error)
	runtimeDSN := fmt.Sprintf("postgres://addp_system_runtime:%s@127.0.0.1:%d/addp_test?sslmode=disable&search_path=system,public", runtimePassword, port)
	system := gitScopePeer(t, "system", "System", map[string]any{"DSN": runtimeDSN, "Tenant": tenant.ID, "Key": key, "Meta": metaURL})
	cmd := exec.CommandContext(ctx, "./venv/bin/python", "-u", "tests/git_sync_chain.py")
	cmd.Dir = "../../../../knowledge/backend"
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "PYTHONPATH=.", "PYTHONUNBUFFERED=1"}
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	must(err)
	out, err := cmd.StdoutPipe()
	must(err)
	must(cmd.Start())
	defer func() {
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	send, recv := json.NewEncoder(in), json.NewDecoder(out)
	blob := func() string { return git("rev-parse", "HEAD:doc/seed.md") }
	must(send.Encode(map[string]any{
		"dsn":         dsn,
		"search_port": os.Getenv("CHAIN_SEARCH_PORT"),
		"search_key":  os.Getenv("MEILI_MASTER_KEY"),
		"system":      system,
		"tenant":      tid,
		"engine":      engine.ID,
		"item":        item.ID,
		"fp":          item.Fingerprint,
		"blob":        blob(),
		"owner":       owner.ID,
		"editor":      editor,
		"membership":  author.Membership.ID,
	}))
	var scopes []KnowledgeGitScope
	must(recv.Decode(&scopes))
	if len(scopes) != 2 || scopes[0].LibraryID == scopes[1].LibraryID {
		t.Fatal("expected two distinct publications")
	}
	approve := func(scope KnowledgeGitScope) {
		t.Helper()
		_, err := svc.IssueKnowledgeGitSource(ctx, actor, int64(engine.ID), ApproveKnowledgeGitSource{
			KnowledgeGitScope: scope,
			ExpiryMode:        shared.SharingExpiryUntilRevoked,
			Reason:            "isolated chain",
		})
		must(err)
	}
	signal := func(stage string) {
		t.Helper()
		must(send.Encode(map[string]string{"stage": stage, "blob": blob()}))
		var ack string
		must(recv.Decode(&ack))
		if ack != stage {
			t.Fatal("unexpected stage", ack)
		}
		t.Log("verified", stage)
	}
	approve(scopes[0])
	signal("startup")
	end, err := members.EndMembership(ctx, iam.ChangeTenantMembershipInput{
		TenantID:    tenant.ID,
		PrincipalID: editor,
		Reason:      "isolated departure",
	})
	must(err)
	if end.Membership.Status != iam.TenantMembershipStatusEnded {
		t.Fatal("membership still active")
	}
	signal("departed")
	change := func(text string) {
		t.Helper()
		write("doc/seed.md", text)
		git("add", "doc/seed.md")
		git("commit", "-qm", "isolated update")
		next := scan()
		if next.ID != item.ID || next.Fingerprint != item.Fingerprint {
			t.Fatal("file identity changed")
		}
	}
	change("orchidplum")
	signal("only-a")
	change("jadehorizon")
	signal("a-replaced")
	// Wait for a real candidate write before racing the next change or revocation.
	change("coppervalley")
	signal("competing-workers")
	change("pineharbor")
	signal("burst-writing")
	change("lilacmeadow")
	change("indigofjord")
	signal("burst-finished")
	change("saffronhill")
	signal("revoke-writing")
	must(svc.RevokeKnowledgeGitSource(ctx, actor, int64(engine.ID), scopes[0].Revision, "isolated revoke"))
	signal("revoked-in-flight")
	approve(scopes[1])
	change("silvercedar")
	signal("only-b")
	change("crimsonridge")
	signal("worker-crashed")
	signal("recovered")
	change("azureglacier")
	signal("notification-dropped")
	signal("scheduled-recovery")
	must(svc.RevokeKnowledgeGitSource(ctx, actor, int64(engine.ID), scopes[1].Revision, "isolated revoke"))
	change("quartzforest")
	signal("both-revoked")
}
