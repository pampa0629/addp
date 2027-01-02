package service

import (
	"testing"
	"time"

	"github.com/addp/common/dataitem/authorizationfacts"
	gitplugin "github.com/addp/common/engine/plugins/git"
	commonmodels "github.com/addp/common/models"
	metamodels "github.com/addp/meta/internal/models"
)

func TestGitFileAuthorizationFacts(t *testing.T) {
	target := gitplugin.FilePath(gitplugin.RefPath(49, []string{"pampa0629"}, "gischain", gitplugin.KindBranch, "main"), "README.md")
	item := metamodels.MetaItem{ID: 50005, TenantID: 7, EngineID: 49, ItemType: "file", Name: "README.md", FullName: target.StoragePath(), Fingerprint: commonmodels.GenerateItemFingerprint(49, target.StoragePath()), Attributes: metamodels.JSONMap{
		"item":    map[string]any{"layout": "single", "data_type": "document", "format": "markdown"},
		"storage": map[string]any{"physical_path": "README.md", "catalog_path": target},
	}}
	lookup := func(uint, uint, uint) (metamodels.MetaNode, error) {
		return metamodels.MetaNode{}, nil
	}
	facts, err := projectDataItemAuthorizationFacts(item, time.Now(), lookup)
	if err != nil {
		t.Fatal(err)
	}
	if facts.BasisState != authorizationfacts.AuthorizationBasisComplete || facts.Boundary == nil || facts.Boundary.NativeTarget.StringPath() != target.StringPath() {
		t.Fatalf("facts=%+v", facts)
	}
	if facts.Document == nil || facts.Document.ItemID != int64(item.ID) || facts.Document.Format != "markdown" {
		t.Fatalf("missing Git document identity: %+v", facts.Document)
	}
	if _, err := facts.ApprovedBinding(); err != nil {
		t.Fatal(err)
	}
}

func TestGitFileAuthorizationFactsRejectsPhysicalPathOutsideRef(t *testing.T) {
	target := gitplugin.FilePath(gitplugin.RefPath(49, []string{"pampa0629"}, "gischain", gitplugin.KindBranch, "main"), "README.md")
	item := metamodels.MetaItem{ID: 50005, TenantID: 7, EngineID: 49, ItemType: "file", Name: "README.md", FullName: target.StoragePath(), Fingerprint: commonmodels.GenerateItemFingerprint(49, target.StoragePath()), Attributes: metamodels.JSONMap{
		"item":    map[string]any{"layout": "single", "data_type": "document", "format": "markdown"},
		"storage": map[string]any{"physical_path": "other/README.md", "catalog_path": target},
	}}
	lookup := func(uint, uint, uint) (metamodels.MetaNode, error) { return metamodels.MetaNode{}, nil }
	facts, err := projectDataItemAuthorizationFacts(item, time.Now(), lookup)
	if err != nil {
		t.Fatal(err)
	}
	if facts.Document != nil || facts.BasisState != authorizationfacts.AuthorizationBasisNeedsRefresh {
		t.Fatalf("basis_state=%q, want %q", facts.BasisState, authorizationfacts.AuthorizationBasisNeedsRefresh)
	}
}
