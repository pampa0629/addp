package authorizationfacts

import (
	"testing"

	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
)

func TestGitFileTargetIdentity(t *testing.T) {
	target := gitplugin.FilePath(gitplugin.RefPath(49, []string{"pampa0629"}, "gischain", gitplugin.KindBranch, "feature/api"), "docs/README.md")
	itemType, fullName, err := nativeSingleIdentity(target)
	if err != nil || itemType != plugin.EngineCatalogTermFile || fullName != target.StringPath() {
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
