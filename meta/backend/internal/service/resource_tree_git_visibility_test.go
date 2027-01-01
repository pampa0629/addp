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

	ref.Metadata["scan_status"], ref.Metadata["scanned_depth"], ref.Metadata["scanned_at"] = "completed", "deep", "2026-10-01T15:00:00Z"
	file.Metadata["scan_status"] = "completed"
	navigationTargets := []plugin.EngineCatalogPath{}
	allowNodes := true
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
			result.Targets = append(result.Targets, authorization.SourceMetadataTargetCheck{Target: target, Visible: allowNodes})
		}
		return result, nil
	})
	metadataCheck, _ := metadataVisibility(ctx)
	resolve := func(_ context.Context, id uint) (plugin.EngineCatalogPath, error) {
		if id != itemID {
			t.Fatalf("unexpected item id %d", id)
		}
		return filePath, nil
	}
	filtered, err := filterMetadataResourceTree(ctx, root, engineID, resolve, metadataCheck)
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
	visibleRef := filtered.Children[0].Children[0].Children[0]
	if visibleRef.Metadata["scan_status"] != "completed" || visibleRef.Children[0].Metadata["scan_status"] != nil {
		t.Fatal("range facts must only describe nodes")
	}
	allowNodes = false
	filtered, err = filterMetadataResourceTree(ctx, root, engineID, resolve, metadataCheck)
	if err != nil || filtered == nil {
		t.Fatalf("exact file should remain visible: %v", err)
	}
	raw, _ := json.Marshal(filtered)
	if !strings.Contains(string(raw), "README.md") || strings.Contains(string(raw), "scan_status") || strings.Contains(string(raw), "scanned_depth") || strings.Contains(string(raw), "scanned_at") {
		t.Fatalf("exact file leaked range facts: %s", raw)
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

func TestGitVisibleRangeScanFacts(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	tenant, engine := uint(7), uint(49)
	svc := newResourceTreeTestServiceWithDB(t, db, tenant, engine)
	svc.engineService.cacheEngine(tenant, &commonModels.Engine{ID: engine, TenantID: &tenant, Name: "Git", EngineType: "git", LifecycleState: "active"})
	at := time.Date(2026, 12, 15, 10, 11, 12, 0, time.UTC)
	ref := gitplugin.RefPath(engine, []string{"org"}, "repo", "branch", "main")
	var parent *uint
	for i, part := range ref.Segments {
		path := ref
		path.Segments = ref.Segments[:i+1]
		n := models.MetaNode{TenantID: tenant, EngineID: engine, ParentNodeID: parent, Depth: i + 1, NodeType: part.Term, Name: part.Name, FullName: path.StoragePath(),
			Attributes: models.JSONMap{"storage": map[string]any{"catalog_path": path, "git_listing": "private"}, "scan_status": "private"}}
		if part.Term == "ref" {
			n.Name, n.ScanStatus, n.ScannedDepth, n.ScannedAt, n.ScanError = part.GitRefNodeName(), "failed", "deep", &at, "private"
		}
		created := createResourceTreeNode(t, db, n)
		parent = &created.ID
	}
	loc, err := resourcetree.LocatorFromCatalogPath(ref, resourcetree.TypeRef, parent, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithMetadataVisibility(t.Context(), func(context.Context, []plugin.EngineCatalogPath) (*authorization.SourceMetadataCheck, error) {
		t.Fatal("no items in this fixture")
		return nil, nil
	})
	allow := true
	ctx = WithNavigationVisibility(ctx, func(_ context.Context, q authorization.SourceNavigationCheckRequest) (*authorization.SourceMetadataCheck, error) {
		r := &authorization.SourceMetadataCheck{ObservedAt: time.Now()}
		for _, path := range q.Targets {
			r.Targets = append(r.Targets, authorization.SourceMetadataTargetCheck{Target: path, Visible: allow})
		}
		return r, nil
	})
	check := func(n *resourcetree.TreeNode) {
		t.Helper()
		m := n.Metadata
		raw, _ := json.Marshal(m)
		if m["scan_status"] != "failed" || m["scanned_depth"] != "deep" || m["scanned_at"] != at.Format(time.RFC3339) || m["item_count"] != 0 || strings.Contains(string(raw), "private") {
			t.Errorf("bad range projection: %s", raw)
		}
	}
	n, err := svc.GetNode(ctx, tenant, engine, loc.ToURI())
	if err != nil {
		t.Fatal(err)
	}
	check(n)
	a, err := svc.GetExpandedAncestors(ctx, tenant, engine, loc.ToURI())
	if err != nil {
		t.Fatal(err)
	}
	check(a.Ancestors[len(a.Ancestors)-1])
	if _, ok := a.Ancestors[0].Metadata["scanned_at"]; ok {
		t.Error("invented parent success time")
	}
	allow = false
	if n, err := svc.GetNode(ctx, tenant, engine, loc.ToURI()); err == nil || n != nil {
		t.Fatal("node visible after revocation")
	}
}
