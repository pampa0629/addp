package authorizationfacts

import (
	"testing"

	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
)

func TestGitFileTargetIdentity(t *testing.T) {
	target := gitplugin.FilePath(gitplugin.RefPath(49, []string{"pampa0629"}, "gischain", gitplugin.KindBranch, "feature/api"), "docs/README.md")
	itemType, fullName, err := nativeSingleIdentity(target)
	if err != nil || itemType != plugin.EngineCatalogTermFile || fullName != "pampa0629/gischain/branch:feature%2Fapi/docs/README.md" {
		t.Fatalf("identity=(%q,%q), err=%v", itemType, fullName, err)
	}
	binding, err := NativeCandidateBinding(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := binding.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestGitPathIsNotIcebergTarget(t *testing.T) {
	target := gitplugin.FilePath(gitplugin.RefPath(49, []string{"pampa0629"}, "gischain", gitplugin.KindBranch, "main"), "README.md")
	if IsIcebergTarget(target) {
		t.Fatal("Git service path was classified as Iceberg")
	}
}

func TestGitTypedStorageAndHistoricalBoundary(t *testing.T) {
	const oid = "0123456789012345678901234567890123456789"
	identities := map[string]bool{}
	oldHashes := map[string]bool{}
	var flat string
	for _, kind := range []string{"branch", "tag", "commit"} {
		p := gitplugin.FilePath(gitplugin.RefPath(49, []string{"team"}, "repo", kind, oid), "doc/seed.md")
		b, err := NativeCandidateBinding(p)
		if err != nil || identities[b.ItemFingerprint] {
			t.Fatal("typed collision", kind, err)
		}
		identities[b.ItemFingerprint] = true
		fp, hash := b.PreviousGitIdentity()
		if fp == "" || hash == "" || (flat != "" && flat != fp) || oldHashes[hash] {
			t.Fatal("historical boundary lost kind", kind)
		}
		flat = fp
		oldHashes[hash] = true
		b.ItemFingerprint, b.BoundaryHash = fp, hash
		if b.Validate() == nil {
			t.Fatal("flat identity allowed for new grant")
		}
	}
	ref := func(kind, name string) plugin.EngineCatalogPath {
		return gitplugin.RefPath(49, []string{"team"}, "repo", kind, name)
	}
	if ref("branch", "feature/api").StoragePath() == ref("branch", "feature%2Fapi").StoragePath() {
		t.Fatal("percent collision")
	}
	if ref("branch", "feature/api").StoragePath() == gitplugin.DirectoryPath(ref("branch", "feature"), "api").StoragePath() {
		t.Fatal("directory collision")
	}
	for _, name := range []string{"main", oid[:12], "HEAD"} {
		p := ref("commit", name)
		if IsGitNodeIdentityTarget(p) || IsGitFileTarget(gitplugin.FilePath(p, "seed.md")) {
			t.Fatal("movable commit identity", name)
		}
	}
}
