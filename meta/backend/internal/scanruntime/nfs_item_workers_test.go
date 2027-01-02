package scanruntime

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/authorization"
	"github.com/addp/common/engine/plugin"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metaitem"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanresource"
	"gorm.io/gorm/logger"
)

type nfsItemIndexer struct {
	boundaryIndexer
	active, peak atomic.Int32
	ready        chan struct{}
	mu           sync.Mutex
	indexed      []string
	delay        time.Duration
}

func (i *nfsItemIndexer) IndexTechnicalMetadata(_ context.Context, _ *commonmodels.Engine, _ uint, _ *models.MetaNode, items ...*models.MetaItem) bool {
	for _, item := range items {
		if strings.HasPrefix(item.Name, "single-") {
			n := i.active.Add(1)
			defer i.active.Add(-1)
			for old := i.peak.Load(); n > old; old = i.peak.Load() {
				if i.peak.CompareAndSwap(old, n) {
					if n == nfsDirectoryWorkers && i.ready != nil {
						close(i.ready)
					}
					break
				}
			}
			if i.ready != nil {
				select {
				case <-i.ready:
				case <-time.After(time.Second):
					return false
				}
			}
			time.Sleep(i.delay)
		}
		i.mu.Lock()
		i.indexed = append(i.indexed, item.FullName)
		i.mu.Unlock()
	}
	return true
}

func nfsItemFixture(t testing.TB, count int) (*FilesystemCatalogRuntime, *commonmodels.Engine, *filesystemScanTestProvider, *models.MetaNode, *nfsItemIndexer, context.Context) {
	t.Helper()
	db := metatest.OpenMetadataDB(t)
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	// SQLite ATTACH is connection-local. Only the test store needs serialization.
	pool.SetMaxOpenConns(1)
	db.Logger = logger.Default.LogMode(logger.Silent)
	t.Cleanup(func() { pool.Close() })
	index := &nfsItemIndexer{}
	runtime := NewFilesystemCatalogRuntime(db, slog.New(slog.NewTextHandler(io.Discard, nil)), metaRepo.NewScanRepository(db), index)
	resource := &commonmodels.Engine{ID: 26, EngineType: "nfs"}
	p := &filesystemScanTestProvider{entriesByPath: map[string][]plugin.EngineCatalogEntry{}, content: "0123456789abcdef"}
	for i := 0; i < count; i++ {
		p.entriesByPath["3d"] = append(p.entriesByPath["3d"], progressFile(fmt.Sprintf("3d/single-%02d.txt", i)))
	}
	_, node, err := runtime.ensureFilesystemScanRoot(1, resource, p, "3d")
	if err != nil {
		t.Fatal(err)
	}
	root := plugin.FileDirectoryPath(26, "3d")
	ctx := scanresource.WithMetadataRefreshScope(t.Context(), &authorization.MetadataRefreshScope{
		Query:  authorization.MetadataRefreshQuery{Kind: "node", Target: root},
		Ranges: []authorization.MetadataRefreshRange{{Node: &authorization.SourceNodeScope{Target: root, Recursive: true}}},
	})
	return runtime, resource, p, node, index, ctx
}

func TestNFSDirectoryWorkersRespectOwnership(t *testing.T) {
	for _, depth := range []string{"basic", "deep"} {
		t.Run(depth, func(t *testing.T) {
			runtime, engine, p, node, index, ctx := nfsItemFixture(t, 6)
			const manifest = "3d/scene/metadata.xml"
			const leaf = "3d/scene/Data/tile.osgb"
			p.entriesByPath["3d"] = append(p.entriesByPath["3d"], progressDirectory("3d/scene"), progressFile("3d/roads.shp"), progressFile("3d/roads.dbf"), progressFile("3d/roads.shx"))
			p.entriesByPath["3d/scene"] = []plugin.EngineCatalogEntry{progressFile(manifest), progressDirectory("3d/scene/Data")}
			p.entriesByPath["3d/scene/Data"] = []plugin.EngineCatalogEntry{progressFile(leaf)}
			p.contentByPath = map[string]string{manifest: "<ModelMetadata><SRS>EPSG:4549</SRS></ModelMetadata>"}
			for name, data := range boundaryShapefileContent(t) {
				p.contentByPath["3d/"+name] = data
			}
			for _, entry := range p.entriesByPath["3d"] {
				if body, found := p.contentByPath["3d/"+entry.Name]; found {
					*entry.Storage.SizeBytes = int64(len(body))
				}
			}
			recorder := &recursiveScanReporter{}
			ctx, _ = scanflow.WithFileProgress(ctx, recorder)
			reader := scanresource.BoundRefreshReader(ctx, engine, p)
			plan, err := runtime.prepareFileScan(ctx, reader, p, nil, engine, []string{"3d"}, depth)
			if err != nil {
				t.Fatal(err)
			}
			if !plan.claimed[leaf] || !plan.claimed["3d/roads.dbf"] || !plan.claimed["3d/roads.shx"] {
				t.Fatalf("claims %v", plan.claimed)
			}
			index.ready = make(chan struct{})
			count, _, err := runtime.scanPreparedDirectory(ctx, reader, p, nil, engine, 1, "3d", node, "file", depth, true, plan)
			if err != nil || count != 8 || index.peak.Load() != nfsDirectoryWorkers {
				t.Fatalf("count=%d peak=%d err=%v", count, index.peak.Load(), err)
			}
			want := []string{"3d/roads.shp", "3d/scene"}
			for i := 0; i < 6; i++ {
				want = append(want, fmt.Sprintf("3d/single-%02d.txt", i))
			}
			slices.Sort(index.indexed)
			if !slices.Equal(index.indexed, want) {
				t.Fatalf("index %v", index.indexed)
			}
			last := recorder.snapshots[len(recorder.snapshots)-1]
			if last.ItemsPlanned != 8 || last.ItemsCompleted != 8 || last.ItemsSucceeded != 8 || last.ItemsFailed != 0 {
				t.Fatalf("progress %+v", last)
			}
		})
	}
}

// Fixed cost per remote index delivery. This measures the local directory
// pipeline with synthetic I/O and never touches a live NFS export.
func BenchmarkNFSIndependentItems(b *testing.B) {
	for _, delay := range []time.Duration{0, time.Millisecond} {
		for _, workers := range []int{1, 2, 4} {
			b.Run(fmt.Sprintf("index-%s/%d", delay, workers), func(b *testing.B) {
				runtime, engine, p, node, index, ctx := nfsItemFixture(b, 24)
				index.delay = delay
				files, _, _ := splitFileCatalogEntries(p.entriesByPath["3d"])
				reader := scanresource.BoundRefreshReader(ctx, engine, p)
				ctx, _ = scanflow.WithFileProgress(ctx, nil)
				b.ResetTimer()
				for n := 0; n < b.N; n++ {
					index.indexed = nil
					scanFileItems(ctx, files, workers, func(call context.Context, file metaitem.StorageFileRef) fileSingleItemScanResult {
						r := runtime.scanSingleFileItem(fileSingleItemScanInput{ctx: scanflow.WithFileItemProgress(call), contentReader: reader, resource: engine, tenantID: 1, parentNode: node, file: file, itemTerm: "file", scanDepth: "deep", isDeepScan: true, force: true})
						if !r.persisted || r.err != nil || r.fullName != file.Path {
							b.Errorf("item %s: %v", file.Path, r.err)
						}
						return r
					})
					if len(index.indexed) != len(files) {
						b.Fatal("missing index documents")
					}
				}
			})
		}
	}

}

func TestNFSAmbiguousIdentityStopsBeforeDispatch(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		runtime, engine, p, _, index, ctx := nfsItemFixture(t, 2)
		entries := p.entriesByPath["3d"]
		if duplicate {
			entries[1] = entries[0]
		} else {
			entries[1].Name = entries[0].Name
		}
		if plan, err := runtime.prepareFileScan(ctx, p, p, nil, engine, []string{"3d"}, "basic"); err == nil || plan != nil || len(index.indexed) != 0 {
			t.Fatalf("ambiguous plan admitted: %v %v", plan, err)
		}
	}
}

func TestFileWorkerProgressDoesNotMixPaths(t *testing.T) {
	recorder := &recursiveScanReporter{}
	ctx, total := scanflow.WithFileProgress(t.Context(), recorder)
	a := scanflow.FileProgressFrom(scanflow.WithFileItemProgress(ctx))
	b := scanflow.FileProgressFrom(scanflow.WithFileItemProgress(ctx))
	a.Operation("hashing", "a")
	a.Update(func(s *models.ScanProgress) { s.CurrentBytesTotal = 12; s.CurrentBytesRead = 4 })
	b.Operation("hashing", "b")
	b.Update(func(s *models.ScanProgress) {
		s.CurrentBytesTotal = 32
		s.CurrentBytesRead = 20
		s.CurrentRangesRead = 2
	})
	total.ItemDone(true)
	a.Update(func(s *models.ScanProgress) { s.CurrentBytesRead += 3 })
	last := recorder.snapshots[len(recorder.snapshots)-1]
	if last.CurrentPath != "a" || last.CurrentBytesTotal != 12 || last.CurrentBytesRead != 7 || last.CurrentRangesRead != 0 || last.ItemsSucceeded != 1 {
		t.Fatalf("mixed snapshots: %+v", last)
	}
}

func TestNFSWorkerFailureBlocksReconciliation(t *testing.T) {
	runtime, engine, p, node, index, ctx := nfsItemFixture(t, 4)
	if _, err := runtime.repo.UpsertItemWithDepth(1, 26, node, "file", "old.txt", "3d/old.txt", models.JSONMap{}, nil, nil, nil, "basic"); err != nil {
		t.Fatal(err)
	}
	if err := runtime.db.Exec(`CREATE TRIGGER meta.reject_item BEFORE INSERT ON meta_item WHEN NEW.name IN ('single-01.txt','single-03.txt') BEGIN SELECT RAISE(ABORT, 'fixture write failed'); END`).Error; err != nil {
		t.Fatal(err)
	}
	rec := &recursiveScanReporter{}
	ctx, _ = scanflow.WithFileProgress(ctx, rec)
	index.ready = make(chan struct{})
	count, _, err := runtime.scanDirectoryForTest(ctx, p, p, nil, engine, 1, "3d", node, true, "file", "basic", true)
	failures, samples := scanflow.FailedTargetDetails(err)
	if count != 2 || failures != 2 || len(samples) != 2 || samples[0].Target != "3d/single-01.txt" || samples[1].Target != "3d/single-03.txt" {
		t.Fatalf("count=%d error=%v samples=%v", count, err, samples)
	}
	if _, found, err := runtime.repo.FindItemByFullName(1, 26, "3d/old.txt"); err != nil || !found {
		t.Fatalf("incomplete scan removed old item: %v", err)
	}
	last := rec.snapshots[len(rec.snapshots)-1]
	if last.ItemsCompleted != 4 || last.ItemsFailed != 2 || last.ItemsSucceeded != 2 || len(index.indexed) != 2 {
		t.Fatalf("unexpected progress %+v index %v", last, index.indexed)
	}
}
