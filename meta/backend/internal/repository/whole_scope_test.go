package repository

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/models"
	"gorm.io/gorm"
)

func TestWholeScopeReconciliationUsesOwnedParentEdges(t *testing.T) {
	db := openScanRepositoryTestDB(t)
	repo := NewScanRepository(db)
	root, err := repo.UpsertNode(7, 9, nil, "root", "NFS", strPtr(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := repo.UpsertNode(7, 9, root, "dir", "统计 %", strPtr("统计 %"), nil)
	if err != nil {
		t.Fatal(err)
	}
	child, err := repo.UpsertNode(7, 9, scope, "dir", "old", strPtr("统计 %/old"), nil)
	if err != nil {
		t.Fatal(err)
	}
	sibling, err := repo.UpsertNode(7, 9, root, "dir", "统计 %-other", strPtr("统计 %-other"), nil)
	if err != nil {
		t.Fatal(err)
	}
	attrs := models.JSONMap{"item": map[string]any{"layout": "whole"}}
	whole, err := repo.UpsertItemWithDepth(7, 9, scope, "file", scope.Name, scope.FullName, attrs, nil, nil, nil, "basic")
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range []*models.MetaNode{scope, child, sibling} {
		if _, err := repo.UpsertItemWithDepth(7, 9, owner, "file", "old.txt", owner.FullName+"/old.txt", models.JSONMap{}, nil, nil, nil, "basic"); err != nil {
			t.Fatal(err)
		}
	}
	// Cached hierarchy text cannot redirect cleanup to a same-prefix sibling.
	if err := db.Model(child).Update("path", sibling.Path+"/fake").Error; err != nil {
		t.Fatal(err)
	}
	var removed []models.MetaItem
	if err := repo.Transaction(func(r *ScanRepository) error { var err error; removed, err = r.ReconcileWholeScope(whole); return err }); err != nil {
		t.Fatal(err)
	}
	if len(removed) != 2 {
		t.Fatalf("removed %d items, want scope/internal components only", len(removed))
	}
	var nodes []models.MetaNode
	if err := db.Find(&nodes).Error; err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 3 {
		t.Fatalf("wrong remaining nodes: %+v", nodes)
	}
	var items []models.MetaItem
	if err := db.Find(&items).Error; err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("whole/sibling not preserved: %+v", items)
	}
	if err := db.First(&models.MetaItem{}, whole.ID).Error; err != nil {
		t.Fatal("whole scope reconciliation deleted its owner", err)
	}
}

func TestCompositionLockSet(t *testing.T) {
	db := openScanRepositoryTestDB(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	pool, err := db.DB()
	must(err)
	defer pool.Close()
	root := models.MetaNode{ID: 1, TenantID: 7, EngineID: 9, NodeType: "dir", Name: "root"}
	must(db.Create(&root).Error)
	must(db.Create(&models.MetaNode{ID: 2, TenantID: 7, EngineID: 9, NodeType: "dir", Name: "child", ParentNodeID: &root.ID}).Error)
	for _, row := range []struct {
		id, tenant, engine, node uint
		name                     string
	}{
		{8, 7, 9, 1, "primary"}, {3, 7, 9, 1, "part"}, {6, 7, 9, 2, "nested"}, {4, 8, 9, 2, "part"}, {5, 7, 10, 1, "part"}, {7, 7, 9, 3, "sibling"},
	} {
		must(db.Create(&models.MetaItem{ID: row.id, TenantID: row.tenant, EngineID: row.engine, NodeID: row.node, ItemType: "file", Name: row.name, FullName: row.name, Fingerprint: commonModels.GenerateItemFingerprint(row.engine, row.name)}).Error)
	}
	var locked [][]uint
	must(db.Callback().Query().After("gorm:query").Register("test:lockset", func(tx *gorm.DB) {
		if ids, ok := tx.Statement.Dest.(*[]uint); ok {
			if _, ok := tx.Statement.Clauses["FOR"]; !ok {
				return
			}
			if !strings.Contains(tx.Statement.SQL.String(), "`id` IN (") || strings.Contains(tx.Statement.SQL.String(), "WITH RECURSIVE") {
				t.Error("expected exact primary batch lock")
			}
			locked = append(locked, slices.Clone(*ids))
		}
	}))
	for _, tc := range []struct {
		id     uint
		whole  bool
		claims []string
		want   [][]uint
	}{
		{0, false, nil, nil}, {0, false, []string{"part"}, [][]uint{{3, 8}}},
		{8, false, []string{"part"}, [][]uint{{3, 8}}}, {0, true, nil, [][]uint{{3, 6, 8}, {2}}},
	} {
		locked = nil
		must(NewScanRepository(db).Transaction(func(r *ScanRepository) error {
			return r.LockComposition(t.Context(), &root, models.MetaItem{ID: tc.id, ItemType: "file", Name: "primary", FullName: "primary", Attributes: models.JSONMap{}}, tc.claims, tc.whole)
		}))
		if !reflect.DeepEqual(locked, tc.want) {
			t.Errorf("locked=%v want %v", locked, tc.want)
		}
	}
}
