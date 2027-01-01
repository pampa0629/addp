package engineaccess

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	commonmodels "github.com/addp/common/models"
	"github.com/google/uuid"
)

func TestServerRootGrantUsesCatalogLevels(t *testing.T) {
	if !authorizationfacts.RootHasDirectItems("redis") || authorizationfacts.RootHasDirectItems("postgresql") {
		t.Fatal("only the direct leaf model skips namespace enumeration")
	}
	if authorizationfacts.NodeIdentityMatchesEngine("redis", plugin.TabularNamespacePath(8, "database", "db")) {
		t.Fatal("Redis does not expose a grantable database node")
	}
}

func TestPersistentNodeGrantHasOneExplicitTargetVariant(t *testing.T) {
	recursive := false
	input := CreateIndependentGrantInput{Actor: Actor{TenantID: 1, PrincipalID: 2, MembershipID: 3, AuthorizationVersion: 4}, EngineID: 8,
		RequestID: uuid.New(), CatalogPath: plugin.TabularNamespacePath(8, "schema", "a.b/ c"), NodeRecursive: &recursive,
		RecipientType: "user", RecipientID: 7, Action: shared.SourceAccessRead, ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Explicit node scope"}
	grant, err := prepareIndependentGrant(input)
	if err != nil || grant.NodeRecursive == nil || *grant.NodeRecursive || grant.ItemFingerprint != "" || grant.BoundaryHash != "" {
		t.Fatalf("node variant: %+v %v", grant, err)
	}
	recursive = true
	if *grant.NodeRecursive {
		t.Fatal("request mutation enlarged persisted scope")
	}
	for _, mutation := range []func(*CreateIndependentGrantInput){
		func(i *CreateIndependentGrantInput) { i.NodeRecursive = nil },
		func(i *CreateIndependentGrantInput) { i.ItemFingerprint = "fingerprint" },
		func(i *CreateIndependentGrantInput) { i.ExpectedBoundaryHash = "digest" },
		func(i *CreateIndependentGrantInput) {
			i.CatalogPath = plugin.TabularItemPath(8, "schema", "public", "table")
		},
		func(i *CreateIndependentGrantInput) { i.CatalogPath = plugin.TabularNamespacePath(8, "catalog", "db") },
	} {
		bad := input
		mutation(&bad)
		if _, err := prepareIndependentGrant(bad); !errors.Is(err, commonapi.ErrBadRequest) {
			t.Fatalf("ambiguous target accepted: %+v %v", bad, err)
		}
	}
	database := input
	database.CatalogPath = plugin.TabularNamespacePath(8, "database", "db")
	if _, err := prepareIndependentGrant(database); err != nil {
		t.Fatalf("canonical database namespace: %v", err)
	}
	root := input
	root.CatalogPath = plugin.EngineCatalogRootPath(plugin.TabularCatalogModel("schema"), 8)
	if _, err := prepareIndependentGrant(root); err != nil {
		t.Fatalf("canonical engine root: %v", err)
	}
	changed := *grant
	changed.NodeRecursive = &recursive
	if sameIndependentGrant(grant, &changed) {
		t.Fatal("recursive expansion treated as same command")
	}
}

func TestCreateGrantOnlyForDirectPersonalTimeBoundDirectory(t *testing.T) {
	direct, recursive := false, true
	expiry := time.Now().Add(time.Hour)
	base := CreateIndependentGrantInput{EngineID: 8, RequestID: uuid.New(), CatalogPath: plugin.FileDirectoryPath(8, "folder/nested"), NodeRecursive: &direct, RecipientType: "user", RecipientID: 7, Action: shared.SourceAccessCreate, ExpiryMode: shared.SharingExpiryAtTime, ExpiresAt: &expiry, Reason: "New workflow results"}
	if grant, err := prepareIndependentGrant(base); err != nil || grant.Action != "create" || grant.NodeRecursive == nil || *grant.NodeRecursive {
		t.Fatalf("valid create: %v", err)
	}
	for i, mutate := range []func(*CreateIndependentGrantInput){
		func(v *CreateIndependentGrantInput) { v.NodeRecursive = &recursive },
		func(v *CreateIndependentGrantInput) { v.NodeRecursive = nil },
		func(v *CreateIndependentGrantInput) { v.CatalogPath = plugin.FileRootPath(8) },
		func(v *CreateIndependentGrantInput) {
			v.CatalogPath = plugin.TabularNamespacePath(8, "schema", "folder")
		},
		func(v *CreateIndependentGrantInput) { v.RecipientType = "department" },
		func(v *CreateIndependentGrantInput) { v.RecipientType = "project_group" },
		func(v *CreateIndependentGrantInput) {
			v.ExpiryMode = shared.SharingExpiryUntilRevoked
			v.ExpiresAt = nil
		},
		func(v *CreateIndependentGrantInput) { v.ExpiresAt = nil },
	} {
		input := base
		mutate(&input)
		if _, err := prepareIndependentGrant(input); !errors.Is(err, commonapi.ErrBadRequest) {
			t.Fatalf("invalid case %d: %v", i, err)
		}
	}
}

func TestValidateSourceGrantTargetAcceptsGitNativeFile(t *testing.T) {
	target := gitplugin.FilePath(gitplugin.RefPath(49, []string{"pampa0629"}, "gischain", gitplugin.KindBranch, "main"), "README.md")
	binding, err := authorizationfacts.NativeCandidateBinding(target)
	if err != nil {
		t.Fatal(err)
	}
	catalogPath, err := json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	grant := &sourceGrant{
		RequestID:       uuid.New(),
		ApprovalMode:    approvalModeIndependent,
		CatalogPath:     catalogPath,
		ItemFingerprint: binding.ItemFingerprint,
		BoundaryHash:    binding.BoundaryHash,
		RecipientType:   "user",
		RecipientID:     31,
		Action:          shared.SourceAccessRead,
	}
	if err := validateSourceGrantTarget(grant); err != nil {
		t.Fatalf("Git native file grant rejected: %v", err)
	}
	if got := commonmodels.GenerateItemFingerprint(target.EngineID, target.StoragePath()); got != grant.ItemFingerprint {
		t.Fatalf("unexpected Git item fingerprint %q", grant.ItemFingerprint)
	}
}

func TestPrepareIndependentGrantAcceptsGitNativeFile(t *testing.T) {
	target := gitplugin.FilePath(gitplugin.RefPath(49, []string{"pampa0629"}, "gischain", gitplugin.KindBranch, "main"), "README.md")
	binding, err := authorizationfacts.NativeCandidateBinding(target)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := prepareIndependentGrant(CreateIndependentGrantInput{
		EngineID: 49, RequestID: uuid.New(), CatalogPath: target,
		ItemFingerprint: binding.ItemFingerprint, ExpectedBoundaryHash: binding.BoundaryHash,
		RecipientType: "user", RecipientID: 31, Action: shared.SourceAccessRead,
		ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "Git native file grant",
	})
	if err != nil {
		t.Fatalf("Git native file grant rejected during preparation: %v", err)
	}
	if grant == nil || grant.ItemFingerprint != binding.ItemFingerprint {
		t.Fatalf("unexpected prepared Git grant: %+v", grant)
	}
}
