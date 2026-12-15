package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/authorization"
	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	metaErrors "github.com/addp/meta/internal/errors"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
)

func TestExpandedAncestorsMatchesVisibleNFSNodeReads(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	tenant, engine := uint(7), uint(14)
	svc := newResourceTreeTestServiceWithDB(t, db, tenant, engine)
	svc.engineService.cacheEngine(tenant, &commonModels.Engine{ID: engine, TenantID: &tenant, Name: "Files", EngineType: "nfs", LifecycleState: "active"})
	root := createResourceTreeNode(t, db, models.MetaNode{TenantID: tenant, EngineID: engine, NodeType: "root", Name: "Files"})
	dir := func(parent models.MetaNode, name string) models.MetaNode {
		return createResourceTreeNode(t, db, models.MetaNode{TenantID: tenant, EngineID: engine, NodeType: "dir", ParentNodeID: &parent.ID, Name: name, FullName: strings.TrimPrefix(parent.FullName+"/"+name, "/")})
	}
	samples := dir(root, "format-samples")
	nc := dir(samples, "netcdf")
	dir(samples, "empty")
	other := dir(samples, "other")
	file := func(parent models.MetaNode, name string, owner uint) {
		full := parent.FullName + "/" + name
		createResourceTreeItem(t, db, models.MetaItem{TenantID: owner, EngineID: engine, NodeID: parent.ID, ItemType: "file", Name: name, FullName: full, Fingerprint: commonModels.GenerateItemFingerprint(engine, full)})
	}
	file(nc, "S40RTS_dvs.nc", tenant)
	file(nc, "peer.nc", tenant)
	file(nc, "hidden.nc", tenant)
	file(nc, "foreign.nc", 8)
	file(other, "off-path.nc", tenant)

	checks, navigation := 0, 0
	ctx := WithMetadataVisibility(t.Context(), func(_ context.Context, targets []plugin.EngineCatalogPath) (*authorization.SourceMetadataCheck, error) {
		checks++
		if len(targets) != 4 {
			t.Fatalf("unexpected candidates: %+v", targets)
		}
		result := &authorization.SourceMetadataCheck{ObservedAt: time.Now()}
		for _, target := range targets {
			result.Targets = append(result.Targets, authorization.SourceMetadataTargetCheck{Target: target, Visible: !strings.HasSuffix(target.StringPath(), "/hidden.nc")})
		}
		return result, nil
	})
	ctx = WithNavigationVisibility(ctx, func(_ context.Context, query authorization.SourceNavigationCheckRequest) (*authorization.SourceMetadataCheck, error) {
		navigation++
		result := &authorization.SourceMetadataCheck{ObservedAt: time.Now()}
		for _, target := range query.Targets {
			result.Targets = append(result.Targets, authorization.SourceMetadataTargetCheck{Target: target, Visible: target.StringPath() == "format-samples/empty"})
		}
		return result, nil
	})
	stale := "addp://engine/14/path/format-samples/netcdf/S40RTS_dvs.nc?type=file&item_id=404"
	chain, err := svc.GetAncestors(ctx, tenant, engine, stale)
	if err != nil || len(chain.Ancestors) != 4 || chain.TargetLocator == stale {
		t.Fatalf("canonical path: %+v %v", chain, err)
	}
	if _, err := svc.GetTree(ctx, tenant, engine, 1); err != nil {
		t.Fatal(err)
	}
	var expected []*resourcetree.TreeNode
	for _, ancestor := range chain.Ancestors[:3] {
		if len(ancestor.Children) != 0 {
			t.Fatal("default projection included siblings")
		}
		node, err := svc.GetNode(ctx, tenant, engine, ancestor.Locator)
		if err != nil {
			t.Fatal(err)
		}
		expected = append(expected, node)
	}
	if checks != 5 || navigation != 5 {
		t.Fatalf("separate reads: checks=%d navigation=%d", checks, navigation)
	}
	checks, navigation = 0, 0
	got, err := svc.GetExpandedAncestors(ctx, tenant, engine, stale)
	if err != nil || checks != 1 || navigation != 1 || !reflect.DeepEqual(got.Ancestors, append(expected, chain.Ancestors[3])) {
		t.Fatalf("expanded path differs: %+v checks=%d navigation=%d err=%v", got, checks, navigation, err)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "hidden.nc") || strings.Contains(string(raw), "foreign.nc") || strings.Contains(string(raw), "off-path.nc") ||
		!strings.Contains(string(raw), "peer.nc") || !strings.Contains(string(raw), "format-samples/empty") || got.Ancestors[0].Metadata["item_count"] != 3 {
		t.Fatalf("wrong visibility or depth: %s", raw)
	}
	folder, err := svc.GetExpandedAncestors(ctx, tenant, engine, chain.Ancestors[2].Locator)
	if err != nil || len(folder.Ancestors) != 3 || len(folder.Ancestors[2].Children) != 0 || !folder.Ancestors[2].HasChildren {
		t.Fatalf("expanded target instead of parent: %+v %v", folder, err)
	}
	denied := WithMetadataVisibility(ctx, func(_ context.Context, targets []plugin.EngineCatalogPath) (*authorization.SourceMetadataCheck, error) {
		result := &authorization.SourceMetadataCheck{ObservedAt: time.Now()}
		for _, target := range targets {
			result.Targets = append(result.Targets, authorization.SourceMetadataTargetCheck{Target: target, Visible: false})
		}
		return result, nil
	})
	if result, err := svc.GetExpandedAncestors(denied, tenant, engine, stale); result != nil || !errors.Is(err, metaErrors.ErrNodeNotFound) {
		t.Fatalf("another viewer inherited the path: %+v %v", result, err)
	}
}
