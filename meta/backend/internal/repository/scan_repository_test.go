package repository

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/infra/database/databasetest"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/models"
	"github.com/go-sql-driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestUpsertNodeUsesExplicitFullNameAsSemanticKey(t *testing.T) {
	db := openScanRepositoryTestDB(t)
	repo := NewScanRepository(db)

	root, err := repo.UpsertNode(1, 26, nil, "root", "", strPtr(""), models.JSONMap{"schema_version": 1, "storage": map[string]interface{}{"path": "/"}})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	renamedRoot, err := repo.UpsertNode(1, 26, nil, "root", ".", strPtr(""), models.JSONMap{"schema_version": 1, "storage": map[string]interface{}{"path": "/"}})
	if err != nil {
		t.Fatalf("upsert renamed root: %v", err)
	}
	if renamedRoot.ID != root.ID {
		t.Fatalf("root id = %d, want %d", renamedRoot.ID, root.ID)
	}
	if renamedRoot.Name != "." {
		t.Fatalf("root name = %q, want .", renamedRoot.Name)
	}

	lake, err := repo.UpsertNode(1, 26, root, "dir", "lake", strPtr("lake"), models.JSONMap{"schema_version": 1, "storage": map[string]interface{}{"path": "/lake/"}})
	if err != nil {
		t.Fatalf("create lake: %v", err)
	}
	renamedLake, err := repo.UpsertNode(1, 26, renamedRoot, "dir", "lake", strPtr("lake"), models.JSONMap{"schema_version": 1, "storage": map[string]interface{}{"path": "/lake/"}})
	if err != nil {
		t.Fatalf("upsert lake with renamed parent: %v", err)
	}
	if renamedLake.ID != lake.ID {
		t.Fatalf("lake id = %d, want %d", renamedLake.ID, lake.ID)
	}
	if renamedLake.ParentNodeID == nil || *renamedLake.ParentNodeID != renamedRoot.ID {
		t.Fatalf("lake parent = %v, want %d", renamedLake.ParentNodeID, renamedRoot.ID)
	}

	var count int64
	if err := db.Model(&models.MetaNode{}).Where("engine_id = ?", 26).Count(&count).Error; err != nil {
		t.Fatalf("count nodes: %v", err)
	}
	if count != 2 {
		t.Fatalf("node count = %d, want 2", count)
	}
}

func TestEnsureCatalogRootNodeCanBeFinalized(t *testing.T) {
	db := openScanRepositoryTestDB(t)
	repo := NewScanRepository(db)
	resource := &commonModels.Engine{ID: 25, Name: "Business Neo4j", EngineType: "catalog-root-test"}

	root, err := EnsureEngineCatalogRootNode(repo, 1, resource, catalogRootTestPlugin{})
	if err != nil {
		t.Fatalf("EnsureEngineCatalogRootNode() error = %v", err)
	}
	if root.ScanStatus == "completed" {
		t.Fatal("test setup unexpectedly completed root node")
	}

	if err := repo.FinalizeNodeStateWithDepth(root, "completed", "", models.ScannedDepthDeep); err != nil {
		t.Fatalf("finalize root node: %v", err)
	}

	var got models.MetaNode
	if err := db.Where("id = ?", root.ID).First(&got).Error; err != nil {
		t.Fatalf("query root node: %v", err)
	}
	if got.ScanStatus != "completed" || got.ScannedDepth != models.ScannedDepthDeep {
		t.Fatalf("root scan status/depth = %q/%q, want completed/deep", got.ScanStatus, got.ScannedDepth)
	}
}

func openScanRepositoryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS meta").Error; err != nil {
		t.Fatalf("attach meta schema: %v", err)
	}
	if err := db.Exec(`
		CREATE TABLE meta.meta_node (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			tenant_id INTEGER NOT NULL,
			engine_id INTEGER NOT NULL,
			parent_node_id INTEGER,
			node_type TEXT NOT NULL,
			name TEXT NOT NULL,
			depth INTEGER NOT NULL,
			path TEXT,
			full_name TEXT,
			scan_status TEXT,
			scanned_depth TEXT,
			scanned_at DATETIME,
			scan_error TEXT,
			attributes JSON,
			created_at DATETIME,
			deleted_at DATETIME
		)
	`).Error; err != nil {
		t.Fatalf("create meta_node table: %v", err)
	}
	if err := db.Exec(`
		CREATE TABLE meta.meta_item (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			tenant_id INTEGER NOT NULL,
			engine_id INTEGER NOT NULL,
			node_id INTEGER NOT NULL,
			item_type TEXT NOT NULL,
			name TEXT NOT NULL,
			full_name TEXT,
			fingerprint TEXT NOT NULL,
			row_count INTEGER,
			size_bytes INTEGER,
			data_updated_at DATETIME,
			scanned_at DATETIME,
			scanned_depth TEXT,
			attributes JSON,
			created_at DATETIME,
			deleted_at DATETIME,
			index_delete_operation_id TEXT NOT NULL DEFAULT ''
		)
	`).Error; err != nil {
		t.Fatalf("create meta_item table: %v", err)
	}
	if err := db.Exec(`CREATE TABLE meta.object_index_deletions (
		fingerprint TEXT PRIMARY KEY, tenant_id INTEGER NOT NULL, engine_id INTEGER NOT NULL,
		operation_id TEXT NOT NULL, confirmed BOOLEAN NOT NULL, restored BOOLEAN NOT NULL
	)`).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func strPtr(s string) *string {
	return &s
}

type catalogRootTestPlugin struct{}

func (catalogRootTestPlugin) Type() string         { return "catalog-root-test" }
func (catalogRootTestPlugin) DisplayName() string  { return "Catalog Root Test" }
func (catalogRootTestPlugin) EngineOrigin() string { return "general" }
func (catalogRootTestPlugin) DefaultPort() int     { return 0 }
func (catalogRootTestPlugin) RequiredFields() []string {
	return nil
}
func (catalogRootTestPlugin) SensitiveFields() []string {
	return nil
}
func (catalogRootTestPlugin) ValidateConnectionInfo(plugin.ConnectionInfo) error {
	return nil
}
func (catalogRootTestPlugin) TestConnection(context.Context, plugin.ConnectionInfo) error {
	return nil
}
func (catalogRootTestPlugin) Capabilities() plugin.EngineCapabilities {
	return plugin.EngineCapabilities{}
}
func (catalogRootTestPlugin) EngineCatalogModel() plugin.EngineCatalogModelSpec {
	return plugin.GraphCatalogModel()
}

var _ plugin.EnginePlugin = catalogRootTestPlugin{}
var _ plugin.EngineCatalogModelProvider = catalogRootTestPlugin{}

func TestUpsertNodeConcurrentIdentity(t *testing.T) {
	parent := &models.MetaNode{ID: 45, Path: "45", Depth: 1, FullName: "lake"}
	for _, tc := range []struct {
		name, key string
		parent    *models.MetaNode
		fullName  *string
		tenant    uint
		reuse     bool
	}{
		{"root", "uq_meta_node_root", nil, nil, 1, true},
		{"child", "meta_node.uq_meta_node_child", parent, nil, 1, true},
		{"semantic rename", "uq_meta_node_full_name", parent, strPtr("lake.data"), 1, true},
		{"different full name", "uq_meta_node_child", parent, strPtr("lake.other"), 1, false},
		{"other tenant", "uq_meta_node_child", parent, nil, 2, false},
		{"soft deleted", "uq_meta_node_child", parent, nil, 1, false},
		{"unrelated key", "PRIMARY", parent, nil, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openScanRepositoryTestDB(t)
			repo := NewScanRepository(db)
			winner, err := repo.UpsertNode(1, 26, tc.parent, "directory", "data", nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "soft deleted" {
				if err := db.Delete(winner).Error; err != nil {
					t.Fatal(err)
				}
			}
			databasetest.InsertRace(t, db, "meta_node", tc.key)
			name := "data"
			if tc.key == "uq_meta_node_full_name" {
				name = "renamed"
			}
			got, err := repo.UpsertNode(tc.tenant, 26, tc.parent, "directory", name, tc.fullName, models.JSONMap{"tag": "second"})
			if tc.reuse {
				if err != nil || got == nil || got.ID != winner.ID || got.Path != winner.Path || got.FullName != winner.FullName || got.Name != name {
					t.Fatalf("winner %+v, result %+v: %v", winner, got, err)
				}
			} else {
				var duplicate *mysql.MySQLError
				if got != nil || !errors.As(err, &duplicate) || duplicate.Number != 1062 {
					t.Fatalf("unrelated row reused: %+v, %v", got, err)
				}
			}
			var rows []models.MetaNode
			if err := db.Unscoped().Find(&rows).Error; err != nil || len(rows) != 1 || rows[0].ID != winner.ID || rows[0].TenantID != 1 || rows[0].FullName != winner.FullName || (rows[0].Attributes["tag"] == "second") != tc.reuse {
				t.Fatalf("unexpected persisted nodes: %+v, %v", rows, err)
			}
		})
	}
}

func TestObjectPathAndFingerprintAreExact(t *testing.T) {
	db := openScanRepositoryTestDB(t)
	repo := NewScanRepository(db)
	const dir = "资料🧭/%_原样/"
	const root = "bucket/资料🧭/%_原样"
	node, err := repo.UpsertNode(1, 26, nil, "dir", "%_原样", strPtr(root), nil)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]uint{}
	for _, name := range []string{"A", "a", "Ａ", " a", "a ", " ", "e", "é", "e\u0301", "中文", "中文🧭", "中文🌐", "%_", "\\目录"} {
		path := root + "/" + name
		attrs := models.JSONMap{"storage": map[string]any{"bucket": "bucket", "path": dir, "name": name}}
		item, err := repo.UpsertItem(1, 26, node, "file", name, path, attrs, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		// Compute from the original bytes, independently of Meta path assembly.
		want := fmt.Sprintf("%x", sha256.Sum256([]byte("26:"+path)))
		if item.Fingerprint != want || item.ID == 0 {
			t.Fatalf("unexpected identity for %q: %d %s", path, item.ID, item.Fingerprint)
		}
		ids[path] = item.ID
	}
	for path, id := range ids {
		item, found, err := repo.FindItemByFullName(1, 26, path)
		if err != nil || !found || item.ID != id || item.FullName != path {
			t.Fatalf("path %q, expected id %d: %v", path, id, err)
		}
		got, err := repo.GetItemByFingerprint(1, item.Fingerprint)
		if err != nil || got.ID != id || got.FullName != path {
			t.Fatalf("fingerprint for %q: %v", path, err)
		}
		for _, wrong := range []string{strings.ToUpper(item.Fingerprint), item.Fingerprint + " "} {
			if _, err := repo.GetItemByFingerprint(1, wrong); !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatalf("inexact fingerprint matched %q: %v", path, err)
			}
		}
		if _, err := repo.GetItemByFingerprint(2, item.Fingerprint); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("cross-tenant fingerprint %q: %v", path, err)
		}
	}
	for _, prefix := range []string{root, "bucket/资料🧭/%", "bucket/资料🧭/__原样", root + " ", "bucket/资料🧭/%_原"} {
		found, err := repo.HasItemsWithin(t.Context(), 1, 26, prefix, false)
		if err != nil || found != (prefix == root) {
			t.Fatalf("literal prefix %q found=%t err=%v", prefix, found, err)
		}
	}
}
