package service

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/authorization"
	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
)

func TestGitVisibilityUsesStructuredRefKindForNavigation(t *testing.T) {
	const engineID = uint(49)
	rootPath := gitplugin.RootPath(engineID)
	namespacePath := gitplugin.NamespacePath(engineID, []string{"pampa0629"})
	repositoryPath := gitplugin.RepositoryPath(engineID, []string{"pampa0629"}, "gischain")
	refPath := gitplugin.RefPath(engineID, []string{"pampa0629"}, "gischain", gitplugin.KindBranch, "main")
	filePath := gitplugin.FilePath(refPath, "README.md")

	node := func(path plugin.EngineCatalogPath, typ resourcetree.ResourceType, nodeID uint, label string) *resourcetree.TreeNode {
		locator, err := resourcetree.LocatorFromCatalogPath(path, typ, &nodeID, nil)
		if err != nil {
			t.Fatal(err)
		}
		return &resourcetree.TreeNode{
			ID: locator.ToURI(), Locator: locator.ToURI(), Label: label, Type: string(typ),
			Metadata: map[string]interface{}{
				"engine_id": engineID, "engine_type": "git", "full_name": path.StoragePath(),
				"node_id": nodeID, "storage": map[string]interface{}{"catalog_path": path},
			}, Children: []*resourcetree.TreeNode{}, HasChildren: true,
		}
	}
	root := node(rootPath, resourcetree.TypeService, 621, "GitHub pampa0629 addp")
	namespace := node(namespacePath, resourcetree.TypeNamespace, 622, "pampa0629")
	repository := node(repositoryPath, resourcetree.TypeRepository, 623, "gischain")
	ref := node(refPath, resourcetree.TypeRef, 624, "main")
	itemID := uint(50005)
	fileLocator, err := resourcetree.LocatorFromCatalogPath(filePath, resourcetree.TypeFile, nil, &itemID)
	if err != nil {
		t.Fatal(err)
	}
	file := &resourcetree.TreeNode{ID: fileLocator.ToURI(), Locator: fileLocator.ToURI(), Label: "README.md", Type: "file", Metadata: map[string]interface{}{"engine_id": engineID, "engine_type": "git", "item_id": itemID, "full_name": filePath.StoragePath()}, Children: []*resourcetree.TreeNode{}}
	root.Children = []*resourcetree.TreeNode{namespace}
	namespace.Children = []*resourcetree.TreeNode{repository}
	repository.Children = []*resourcetree.TreeNode{ref}
	ref.Children = []*resourcetree.TreeNode{file}

	navigationTargets := []plugin.EngineCatalogPath{}
	ctx := WithNavigationVisibility(WithMetadataVisibility(context.Background(), func(_ context.Context, targets []plugin.EngineCatalogPath) (*authorization.SourceMetadataCheck, error) {
		result := &authorization.SourceMetadataCheck{ObservedAt: time.Now()}
		for _, target := range targets {
			result.Targets = append(result.Targets, authorization.SourceMetadataTargetCheck{Target: target, Visible: true})
		}
		return result, nil
	}), func(_ context.Context, query authorization.SourceNavigationCheckRequest) (*authorization.SourceMetadataCheck, error) {
		navigationTargets = append(navigationTargets, query.Targets...)
		result := &authorization.SourceMetadataCheck{ObservedAt: time.Now()}
		for _, target := range query.Targets {
			result.Targets = append(result.Targets, authorization.SourceMetadataTargetCheck{Target: target, Visible: true})
		}
		return result, nil
	})
	metadataCheck, _ := metadataVisibility(ctx)
	filtered, err := filterMetadataResourceTree(ctx, root, engineID, func(_ context.Context, id uint) (plugin.EngineCatalogPath, error) {
		if id != itemID {
			t.Fatalf("unexpected item id %d", id)
		}
		return filePath, nil
	}, metadataCheck)
	if err != nil {
		t.Fatal(err)
	}
	if len(navigationTargets) != 4 {
		t.Fatalf("navigation targets = %d, want root, namespace, repository and ref", len(navigationTargets))
	}
	gotRef := navigationTargets[len(navigationTargets)-1]
	if gotRef.Segments[len(gotRef.Segments)-1].Term != gitplugin.TermRef || gotRef.Segments[len(gotRef.Segments)-1].Kind != gitplugin.KindBranch {
		t.Fatalf("ref target = %+v, want branch kind", gotRef)
	}
	if filtered == nil || len(filtered.Children) != 1 || len(filtered.Children[0].Children) != 1 || len(filtered.Children[0].Children[0].Children) != 1 {
		t.Fatalf("filtered Git tree lost repository/ref path: %+v", filtered)
	}
}

func TestGitItemVisibilityPreservesOnlyAuthorizedCatalogIdentity(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	tenant, engine := uint(7), uint(49)
	svc := newResourceTreeTestServiceWithDB(t, db, tenant, engine)
	svc.engineService.cacheEngine(tenant, &commonModels.Engine{ID: engine, TenantID: &tenant, EngineType: "git", LifecycleState: "active"})
	var ids []uint
	var want []plugin.EngineCatalogPath
	for _, kind := range []string{"branch", "tag"} {
		path := gitplugin.FilePath(gitplugin.RefPath(engine, []string{"org"}, "repo", kind, "release/v1"), "README.md")
		item := createResourceTreeItem(t, db, models.MetaItem{
			TenantID: tenant, EngineID: engine, ItemType: "file", Name: "README.md",
			FullName: path.StoragePath(), Fingerprint: commonModels.GenerateItemFingerprint(engine, path.StoragePath()),
			Attributes: models.JSONMap{"storage": map[string]any{"catalog_path": path, "physical_path": "private"}},
		})
		ids = append(ids, item.ID)
		want = append(want, path)
	}
	items, err := svc.metadataQueryService.GetItemsByIDs(tenant, ids)
	if err != nil {
		t.Fatal(err)
	}
	for _, allowed := range want {
		ctx := WithMetadataVisibility(t.Context(), func(_ context.Context, targets []plugin.EngineCatalogPath) (*authorization.SourceMetadataCheck, error) {
			result := &authorization.SourceMetadataCheck{ObservedAt: time.Now()}
			for _, target := range targets {
				result.Targets = append(result.Targets, authorization.SourceMetadataTargetCheck{Target: target, Visible: reflect.DeepEqual(target, allowed)})
			}
			return result, nil
		})
		visible, err := svc.FilterMetadataItems(ctx, tenant, items)
		if err != nil || len(visible) != 1 {
			t.Fatalf("visibility: %v, %v", visible, err)
		}
		path, ok := resourcetree.CatalogPathFromAttributes(visible[0].Attributes)
		raw, _ := json.Marshal(visible[0])
		if !ok || !reflect.DeepEqual(*path, allowed) || visible[0].FullName != allowed.StoragePath() || strings.Contains(string(raw), "private") {
			t.Fatalf("missing or unsafe Git identity: %s", raw)
		}
	}
}
