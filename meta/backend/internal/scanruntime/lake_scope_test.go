package scanruntime

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/models"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanresource"
)

type lakeCatalog struct {
	scanStateProvider
	markers  []string
	observed []string
	fail     bool
}

func (p *lakeCatalog) HasDirectoryMarker(_ context.Context, _ plugin.ConnectionInfo, target plugin.EngineCatalogPath) (bool, error) {
	p.observed = append(p.observed, target.StringPath())
	if p.fail {
		return false, errors.New("private storage error")
	}
	return slices.Contains(p.markers, target.StringPath()), nil
}
func (p *lakeCatalog) ResolvePath(ctx context.Context, info plugin.ConnectionInfo, target plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
	return (&objectRefGroupScanTestProvider{buckets: []string{"addp"}, content: "basic"}).ResolvePath(ctx, info, target)
}

func TestObjectLakePartitionAndConflict(t *testing.T) {
	ctx := t.Context()
	db := openObjectCatalogScanTestDB(t)
	repo := metaRepo.NewScanRepository(db)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	runtime := NewObjectStorageCatalogRuntime(db, logger, repo, nil)
	const key = "旧表%_table/day=1/data.parquet"
	p := &lakeCatalog{scanStateProvider: scanStateProvider{paths: []string{key}}}
	pluginRegisterForTest(t, p)
	engine := &commonModels.Engine{ID: 9, Name: "store", EngineType: p.Type()}
	leaf, err := p.ResolvePath(ctx, nil, plugin.ObjectItemPath(9, "addp", key))
	if err != nil {
		t.Fatal(err)
	}
	if result, err := runtime.ScanLeaf(ctx, engine, 1, *leaf, "basic", true); err != nil || result.Items != 1 {
		t.Fatalf("ordinary leaf: %+v %v", result, err)
	}
	if !slices.Equal(p.observed, []string{"addp/旧表%_table/day=1/_delta_log", "addp/旧表%_table/day=1/.hoodie", "addp/旧表%_table/_delta_log", "addp/旧表%_table/.hoodie", "addp/_delta_log", "addp/.hoodie"}) {
		t.Fatal(p.observed)
	}
	item, found, err := repo.FindItemByFullName(1, 9, "addp/"+key)
	if err != nil || !found {
		t.Fatal(err)
	}
	for _, root := range []string{"addp/旧表ZZtable", "addp/旧表%_table/day=10"} {
		if err := lakeConflict(ctx, repo, 1, 9, root); err != nil {
			t.Fatal(err)
		}
	}
	if lakeConflict(ctx, repo, 2, 9, "addp/旧表%_table") != nil || lakeConflict(ctx, repo, 1, 10, "addp/旧表%_table") != nil {
		t.Fatal("crossed tenant or engine")
	}
	p.observed = nil
	bounded := scanresource.WithCommittedContentTargets(ctx, []plugin.EngineCatalogPath{plugin.ObjectItemPath(9, "addp", "elsewhere.parquet")})
	if _, err := runtime.ScanLeaf(bounded, engine, 1, *leaf, "basic", true); err == nil || len(p.observed) != 0 {
		t.Fatalf("marker observations escaped the committed target: %v", p.observed)
	}
	p.markers = []string{"addp/旧表%_table/.hoodie"}
	for _, depth := range []string{"basic", "deep"} {
		if _, err := runtime.ScanLeaf(ctx, engine, 1, *leaf, depth, true); err == nil {
			t.Fatal("accepted exact lake leaf")
		}
		if _, err := runtime.ScanRefGroups(ctx, engine, 1, []models.ScanRefGroup{{Primary: "addp/" + key, Refs: []models.ScanRef{{Path: "addp/" + key, Role: "main", Required: true}}}}, depth, true, nil); err == nil || !strings.Contains(err.Error(), "Grant") {
			t.Fatalf("ref group: %v", err)
		}
		if _, err := NewItemRefreshRuntime(repo, nil, logger).RefreshKnownItemByIDWithPlugin(ctx, p, engine, 1, item.ID, "", nil, depth); err == nil || !strings.Contains(err.Error(), "Grant") {
			t.Fatalf("refresh: %v", err)
		}
		for _, paths := range [][]string{{key}, {}, {"旧表%_table/day=1/other.txt"}} {
			p.paths = paths
			if _, err := runtime.ScanPaths(ctx, engine, 1, []string{"addp/旧表%_table/day=1/"}, nil, depth, true, nil); err == nil || !strings.Contains(err.Error(), "Grant") {
				t.Fatalf("partition %v: %v", paths, err)
			}
		}
	}
	p.fail = true
	if _, err := runtime.ScanLeaf(ctx, engine, 1, *leaf, "basic", true); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("probe failure leaked or ignored: %v", err)
	}
	p.paths = []string{key, "旧表%_table/.hoodie/hoodie.properties", "旧表%_table_new/a.parquet"}
	p.observed = nil
	result, err := runtime.ScanPaths(ctx, engine, 1, []string{"addp"}, nil, "basic", true, nil)
	if err == nil || !strings.Contains(err.Error(), "Grant") || len(p.observed) > 0 {
		t.Fatalf("full scan %+v %v probes=%v", result, err, p.observed)
	}
	if _, found, err := repo.FindItemByFullName(1, 9, "addp/旧表%_table_new/a.parquet"); err != nil || !found {
		t.Fatalf("ordinary sibling lost: %v", err)
	}
	kept, err := repo.GetItemByID(1, item.ID)
	if err != nil || kept.Fingerprint != item.Fingerprint || kept.IndexDeleteOperationID != "" {
		t.Fatalf("existing item changed: %+v %v", kept, err)
	}
}

func TestLakeMarkerDoesNotSplitWholeParquet(t *testing.T) {
	for _, object := range []bool{true, false} {
		db := openObjectCatalogScanTestDB(t)
		repo := metaRepo.NewScanRepository(db)
		log := slog.New(slog.NewTextHandler(io.Discard, nil))
		obj := &lakeCatalog{scanStateProvider: scanStateProvider{paths: []string{"orders/day=1/part-1.parquet", "orders/day=2/part-2.parquet"}}}
		file := filesystemScanTestProvider{entriesByPath: map[string][]plugin.EngineCatalogEntry{
			"":             {progressDirectory("orders")},
			"orders":       {progressDirectory("orders/day=1"), progressDirectory("orders/day=2")},
			"orders/day=1": {progressFile(obj.paths[0])},
			"orders/day=2": {progressFile(obj.paths[1])},
		}}
		var provider plugin.EnginePlugin = file
		root := "orders"
		id := uint(26)
		if object {
			provider = obj
			root = "addp/orders"
			id = 9
		}
		pluginRegisterForTest(t, provider)
		engine := &commonModels.Engine{ID: id, Name: "store", EngineType: provider.Type()}
		scan := func() error {
			if object {
				_, err := NewObjectStorageCatalogRuntime(db, log, repo, nil).ScanPaths(t.Context(), engine, 1, []string{"addp"}, nil, "basic", true, nil)
				return err
			}
			_, err := NewFilesystemCatalogRuntime(db, log, repo, nil).ScanPaths(t.Context(), engine, 1, nil, "basic", true, nil)
			return err
		}
		if err := scan(); err != nil {
			t.Fatal(err)
		}
		if ok, err := repo.IsWholeParquet(1, id, root); err != nil || !ok {
			t.Fatalf("missing original whole %s %v", root, err)
		}
		obj.paths = append(obj.paths, "orders/day=1/_delta_log/txn.json")
		file.entriesByPath["orders/day=1"] = append(file.entriesByPath["orders/day=1"], progressDirectory("orders/day=1/_delta_log"))
		if err := scan(); err == nil || !strings.Contains(err.Error(), "Grant") {
			t.Fatalf("missing whole conflict %s %v", root, err)
		}
		var items []models.MetaItem
		if err := db.Find(&items).Error; err != nil || len(items) != 1 || items[0].FullName != root {
			t.Fatalf("split %s items=%+v %v", root, items, err)
		}
	}
}

func TestFilesystemLakeRootAndPartial(t *testing.T) {
	db := openObjectCatalogScanTestDB(t)
	repo := metaRepo.NewScanRepository(db)
	runtime := NewFilesystemCatalogRuntime(db, slog.New(slog.NewTextHandler(io.Discard, nil)), repo, nil)
	leaf := progressFile("lake/d=1/data.parquet")
	p := filesystemScanTestProvider{entriesByPath: map[string][]plugin.EngineCatalogEntry{
		"":         {progressDirectory("lake"), progressDirectory("lake_old")},
		"lake":     {progressDirectory("lake/d=1"), progressDirectory("lake/.hoodie")},
		"lake/d=1": {leaf},
		"lake_old": {progressDirectory("lake_old/.hoodie_backup"), progressFile("lake_old/readme.parquet")},
	}}
	pluginRegisterForTest(t, p)
	engine := &commonModels.Engine{ID: 26, Name: "files", EngineType: p.Type()}
	if got, err := runtime.ScanPaths(t.Context(), engine, 1, nil, "basic", true, nil); err != nil || got.Items != 1 {
		t.Fatalf("full %+v %v", got, err)
	}
	if _, found, err := repo.FindItemByFullName(1, 26, "lake_old/readme.parquet"); err != nil || !found {
		t.Fatalf("sibling: %v", err)
	}
	for _, depth := range []string{"basic", "deep"} {
		if _, err := runtime.ScanPaths(t.Context(), engine, 1, []string{"lake/d=1"}, depth, true, nil); err == nil {
			t.Fatal("accepted partial file directory")
		}
		if _, err := runtime.ScanLeaf(t.Context(), engine, 1, leaf, depth, true); err == nil {
			t.Fatal("accepted exact file")
		}
	}
	ctx := scanresource.WithCommittedContentTargets(t.Context(), []plugin.EngineCatalogPath{leaf.Path})
	if err := scanresource.VerifyParquetLeaf(ctx, engine, p, "", "lake/d=1/data.parquet"); err == nil {
		t.Fatal("accepted committed file under a marker")
	}
}
