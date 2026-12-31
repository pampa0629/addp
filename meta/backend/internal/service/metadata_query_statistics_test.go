package service

import (
	"context"
	"testing"
	"time"

	"github.com/addp/common/authorization"
	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
)

func TestAllNodeQueriesShareCurrentSubtreeStatistics(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	svc := NewMetadataQueryService(db)
	stamp := time.Date(2026, 9, 15, 1, 2, 3, 0, time.UTC)
	root := createAncestorNode(t, db, models.MetaNode{TenantID: 7, EngineID: 9, NodeType: "service", Name: "MinIO", FullName: "", ScannedAt: &stamp, ScanStatus: "completed"})
	dir := createAncestorNode(t, db, models.MetaNode{TenantID: 7, EngineID: 9, ParentNodeID: &root.ID, NodeType: "prefix", Name: "doc", FullName: "addp/doc", ScannedAt: &stamp, ScanStatus: "completed"})
	size := int64(42)
	item := createAncestorItem(t, db, models.MetaItem{TenantID: 7, EngineID: 9, NodeID: dir.ID, ItemType: "object", Name: "report.md", FullName: "addp/doc/report.md", Fingerprint: "report", SizeBytes: &size})
	check := func(nodes []models.MetaNodeLite, err error) {
		t.Helper()
		if err != nil || len(nodes) == 0 {
			t.Fatalf("query: %#v, %v", nodes, err)
		}
		for _, n := range nodes {
			if n.ItemCount != 1 || n.TotalSizeBytes != 42 || !n.HasChildren {
				t.Fatalf("statistics missing: %#v", n)
			}
			if n.ScannedAt == nil || *n.ScannedAt != stamp.Format(time.RFC3339) || n.ScanStatus != "completed" {
				t.Fatalf("query modified scan facts: %#v", n)
			}
		}
	}
	n, err := svc.GetMetaNodeByID(7, dir.ID)
	if err != nil {
		t.Fatal(err)
	}
	check([]models.MetaNodeLite{*n}, nil)
	n, err = svc.GetNodeByCatalogPath(7, 9, "addp/doc")
	if err != nil {
		t.Fatal(err)
	}
	check([]models.MetaNodeLite{*n}, nil)
	check(svc.GetNodeChildren(7, root.ID))
	check(svc.GetNodeAncestors(7, dir.ID))
	ancestors, err := svc.GetItemAncestors(7, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	check(ancestors.Ancestors, nil)
	tree, err := svc.GetMetadataTree(t.Context(), 7, 9)
	if err != nil {
		t.Fatal(err)
	}
	check(tree.TopNodes, nil)
	check(tree.ChildNodes, nil)

	// Same service instance: no stale cache after deletion, and no false expand arrow.
	if err := db.Delete(&models.MetaItem{}, item.ID).Error; err != nil {
		t.Fatal(err)
	}
	n, err = svc.GetMetaNodeByID(7, dir.ID)
	if err != nil || n.ItemCount != 0 || n.TotalSizeBytes != 0 || n.HasChildren {
		t.Fatalf("deleted item: %#v, %v", n, err)
	}
	if _, err := svc.GetMetaNodeByID(8, dir.ID); err == nil {
		t.Fatal("cross-tenant node query succeeded")
	}
}

func TestVisibilityTreeSkipsSourceStatisticsButPreservesAuthorizedProjection(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	tenant, engine := uint(7), uint(9)
	svc := newResourceTreeTestServiceWithDB(t, db, tenant, engine)
	svc.engineService.cacheEngine(tenant, &commonModels.Engine{
		ID: engine, TenantID: &tenant, Name: "Warehouse", EngineType: "postgresql", LifecycleState: "active",
	})
	root := createResourceTreeNode(t, db, models.MetaNode{TenantID: tenant, EngineID: engine, NodeType: "server", Name: "Warehouse", FullName: "", Depth: 1, ScanStatus: "completed"})
	schema := createResourceTreeNode(t, db, models.MetaNode{TenantID: tenant, EngineID: engine, ParentNodeID: &root.ID, NodeType: "schema", Name: "public", FullName: "public", Depth: 2, ScanStatus: "completed",
		Attributes: models.JSONMap{
			"storage": map[string]interface{}{
				"catalog_path": map[string]interface{}{
					"version":   "catalog.path/v1",
					"engine_id": engine,
					"segments":  []interface{}{map[string]interface{}{"term": "schema", "kind": "namespace", "name": "public"}},
				},
				"physical_path": "private-source-detail",
			},
			"private": "private-node-detail",
		}})
	createResourceTreeItem(t, db, models.MetaItem{TenantID: tenant, EngineID: engine, NodeID: schema.ID, ItemType: "table", Name: "documents", FullName: "public.documents", Fingerprint: "documents"})

	light, err := svc.metadataQueryService.GetMetadataTreeForVisibility(t.Context(), tenant, engine)
	if err != nil {
		t.Fatal(err)
	}
	if len(light.TopNodes) != 1 || len(light.ChildNodes) != 1 || light.TopNodes[0].ItemCount != 0 || light.ChildNodes[0].ItemCount != 0 || light.ChildNodes[0].HasChildren {
		t.Fatalf("visibility query loaded source statistics: %#v", light)
	}
	storage, ok := light.ChildNodes[0].Attributes["storage"].(map[string]interface{})
	if !ok || storage["physical_path"] != nil || light.ChildNodes[0].Attributes["private"] != nil || storage["catalog_path"] == nil {
		t.Fatalf("visibility query lost or exposed provider identity attributes: %#v", light.ChildNodes[0].Attributes)
	}

	full, err := svc.metadataQueryService.GetMetadataTree(t.Context(), tenant, engine)
	if err != nil {
		t.Fatal(err)
	}
	if len(full.TopNodes) != 1 || len(full.ChildNodes) != 1 || full.TopNodes[0].ItemCount != 1 || full.ChildNodes[0].ItemCount != 1 || !full.ChildNodes[0].HasChildren {
		t.Fatalf("admin query lost source statistics: %#v", full)
	}

	ctx := WithMetadataVisibility(t.Context(), func(_ context.Context, targets []plugin.EngineCatalogPath) (*authorization.SourceMetadataCheck, error) {
		result := &authorization.SourceMetadataCheck{ObservedAt: time.Now()}
		for _, target := range targets {
			result.Targets = append(result.Targets, authorization.SourceMetadataTargetCheck{Target: target, Visible: true})
		}
		return result, nil
	})
	ctx = WithNavigationVisibility(ctx, func(_ context.Context, query authorization.SourceNavigationCheckRequest) (*authorization.SourceMetadataCheck, error) {
		result := &authorization.SourceMetadataCheck{ObservedAt: time.Now()}
		for _, target := range query.Targets {
			result.Targets = append(result.Targets, authorization.SourceMetadataTargetCheck{Target: target, Visible: true})
		}
		return result, nil
	})
	visible, err := svc.GetTree(ctx, tenant, engine, -1)
	if err != nil {
		t.Fatal(err)
	}
	if visible.Metadata["item_count"] != 1 || len(visible.Children) != 1 || visible.Children[0].Metadata["item_count"] != 1 || len(visible.Children[0].Children) != 1 {
		t.Fatalf("authorized projection lost counts or descendants: %#v", visible)
	}
}
