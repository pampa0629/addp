package service

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	metaErrors "github.com/addp/meta/internal/errors"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
	"gorm.io/gorm"
)

func TestExpandedFileBatches(t *testing.T) {
	exerciseExpandedFileBatches(t, metatest.OpenMetadataDB(t))
}

func expandedFileDecisions(targets []plugin.EngineCatalogPath) *authorization.SourceMetadataCheck {
	result := &authorization.SourceMetadataCheck{ObservedAt: time.Now()}
	for _, target := range targets {
		name := target.StringPath()
		result.Targets = append(result.Targets, authorization.SourceMetadataTargetCheck{Target: target, Visible: name == "data/000.nc" || name == "data/400.nc"})
	}
	return result
}

func exerciseExpandedFileBatches(t *testing.T, db *gorm.DB) {
	tenant, engine := uint(7), uint(14)
	svc := newResourceTreeTestServiceWithDB(t, db, tenant, engine)
	svc.engineService.cacheEngine(tenant, &commonModels.Engine{ID: engine, TenantID: &tenant, Name: "Files", EngineType: "nfs", LifecycleState: "active"})
	root := createResourceTreeNode(t, db, models.MetaNode{TenantID: tenant, EngineID: engine, NodeType: "root", Name: "Files"})
	dir := createResourceTreeNode(t, db, models.MetaNode{TenantID: tenant, EngineID: engine, ParentNodeID: &root.ID, NodeType: "dir", Name: "data", FullName: "data", Depth: 1})
	items := make([]models.MetaItem, 401)
	for i := range items {
		name := fmt.Sprintf("%03d.nc", i)
		full := "data/" + name
		items[i] = models.MetaItem{TenantID: tenant, EngineID: engine, NodeID: dir.ID, ItemType: "file", Name: name, FullName: full, Fingerprint: commonModels.GenerateItemFingerprint(engine, full)}
	}
	if err := db.CreateInBatches(items, 80).Error; err != nil {
		t.Fatal(err)
	}
	const locator = "addp://engine/14/path/data/000.nc?type=file&item_id=9999"
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var calls, active, candidates, factReads atomic.Int32
	// Hold one call until the other worker has consumed the tail batch.
	tail := make(chan struct{})
	check := func(ctx context.Context, targets []plugin.EngineCatalogPath) (*authorization.SourceMetadataCheck, error) {
		if active.Add(1) > 2 {
			t.Error("more than two concurrent checks")
		}
		defer active.Add(-1)
		candidates.Add(int32(len(targets)))
		factReads.Add(int32((len(targets) + authorizationfacts.MaxAuthorizationFactsQueryItems - 1) / authorizationfacts.MaxAuthorizationFactsQueryItems))
		switch calls.Add(1) {
		case 1:
			select {
			case <-tail:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		case 3:
			close(tail)
		}
		return expandedFileDecisions(targets), nil
	}
	ctx = WithNavigationVisibility(ctx, func(_ context.Context, q authorization.SourceNavigationCheckRequest) (*authorization.SourceMetadataCheck, error) {
		if active.Load() != 0 {
			t.Error("navigation overlapped with file checks")
		}
		return expandedFileDecisions(q.Targets), nil
	})
	got, err := svc.GetExpandedAncestors(WithMetadataVisibility(ctx, check), tenant, engine, locator)
	if err != nil || calls.Load() != 3 || candidates.Load() != 401 || active.Load() != 0 {
		t.Fatalf("calls=%d candidates=%d active=%d err=%v", calls.Load(), candidates.Load(), active.Load(), err)
	}
	if factReads.Load() != 7 {
		t.Fatalf("expected 3+3+1 fact chunks, got %d", factReads.Load())
	}
	serial := WithMetadataVisibility(ctx, func(_ context.Context, targets []plugin.EngineCatalogPath) (*authorization.SourceMetadataCheck, error) {
		return expandedFileDecisions(targets), nil
	})
	chain, err := svc.GetAncestors(serial, tenant, engine, locator)
	if err != nil || len(chain.Ancestors) != 3 || chain.TargetLocator == locator {
		t.Fatalf("path: %+v err=%v", chain, err)
	}
	for i := 0; i < 2; i++ {
		node, err := svc.GetNode(serial, tenant, engine, chain.Ancestors[i].Locator)
		if err != nil {
			t.Fatal(err)
		}
		chain.Ancestors[i] = node
	}
	if !reflect.DeepEqual(got, chain) || got.Ancestors[0].Metadata["item_count"] != 2 || len(got.Ancestors[1].Children) != 2 {
		t.Fatal("expanded path differs from serial visible children")
	}
	denied := WithMetadataVisibility(ctx, func(_ context.Context, targets []plugin.EngineCatalogPath) (*authorization.SourceMetadataCheck, error) {
		result := expandedFileDecisions(targets)
		for i := range result.Targets {
			result.Targets[i].Visible = false
		}
		return result, nil
	})
	if result, err := svc.GetExpandedAncestors(denied, tenant, engine, locator); result != nil || !errors.Is(err, metaErrors.ErrNodeNotFound) {
		t.Fatalf("revoked path: %+v err=%v", result, err)
	}
}

func TestExpandedFileBatchesCancelSiblings(t *testing.T) {
	unavailable := errors.New("unavailable")
	for _, tc := range []struct {
		name string
		want error
	}{
		{"dependency", unavailable}, {"incomplete", commonapi.ErrForbidden}, {"cancel", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			var calls atomic.Int32
			var stopped atomic.Bool
			check := func(ctx context.Context, targets []plugin.EngineCatalogPath) (*authorization.SourceMetadataCheck, error) {
				switch calls.Add(1) {
				case 1:
					<-ctx.Done()
					stopped.Store(true)
					return nil, ctx.Err()
				case 2:
					switch tc.name {
					case "dependency":
						return nil, unavailable
					case "incomplete":
						return expandedFileDecisions(targets[:1]), nil
					case "cancel":
						cancel()
						return nil, ctx.Err()
					}
				}
				return nil, errors.New("unexpected batch")
			}
			got, err := observeExpandedFileVisibility(ctx, make([]plugin.EngineCatalogPath, 401), check)
			if !errors.Is(err, tc.want) || got != nil || !stopped.Load() || calls.Load() != 2 {
				t.Fatalf("got=%v err=%v calls=%d stopped=%v", got, err, calls.Load(), stopped.Load())
			}
		})
	}
}

func TestExpandedFileBatchSizes(t *testing.T) {
	for n := 1_153; n <= 1_200; n++ {
		sizes := expandedFileBatchSizes(n)
		if len(sizes) != 6 {
			t.Fatalf("n=%d batches=%d", n, len(sizes))
		}
		total, facts := 0, 0
		for _, size := range sizes {
			if size < 1 || size > metadataBatchSize {
				t.Fatalf("n=%d invalid size=%d", n, size)
			}
			total += size
			facts += (size + authorizationfacts.MaxAuthorizationFactsQueryItems - 1) / authorizationfacts.MaxAuthorizationFactsQueryItems
		}
		wantFacts := 18 + (n-1_152+7)/8
		if total != n || facts != wantFacts {
			t.Fatalf("n=%d total=%d facts=%d want=%d", n, total, facts, wantFacts)
		}
	}
}

func TestExpandedFileBatchBoundaries(t *testing.T) {
	paths := make([]plugin.EngineCatalogPath, 1200)
	for i := range paths {
		paths[i] = plugin.FileItemPath(14, fmt.Sprintf("data/%04d.nc", i))
	}
	for n := 1_153; n <= 1_200; n++ {
		parts := expandedFileBatches(paths[:n])
		if len(parts) != 6 {
			t.Fatalf("n=%d batches=%d", n, len(parts))
		}
		total := 0
		facts := 0
		for _, batch := range parts {
			if len(batch) == 0 || cap(batch) != len(batch) || !(authorization.SourceMetadataCheckRequest{Targets: batch}).Valid() {
				t.Fatalf("n=%d invalid batch size=%d", n, len(batch))
			}
			total += len(batch)
			facts += (len(batch) + authorizationfacts.MaxAuthorizationFactsQueryItems - 1) / authorizationfacts.MaxAuthorizationFactsQueryItems
		}
		wantFacts := 18 + (n-1_152+7)/8
		if total != n || facts != wantFacts {
			t.Fatalf("n=%d total=%d facts=%d want=%d", n, total, facts, wantFacts)
		}
	}
}

func TestExpandedFileBatchOrderAndFallback(t *testing.T) {
	paths := make([]plugin.EngineCatalogPath, 1201)
	for i := range paths {
		paths[i] = plugin.FileItemPath(14, fmt.Sprintf("data/%04d.nc", i))
	}
	for _, tc := range []struct {
		n     int
		sizes []int
	}{
		{200, []int{200}}, {201, []int{192, 9}}, {384, []int{192, 192}}, {385, []int{193, 192}}, {400, []int{200, 200}},
		{1140, []int{192, 192, 192, 192, 192, 180}}, {1153, []int{193, 192, 192, 192, 192, 192}},
		{1168, []int{200, 200, 192, 192, 192, 192}}, {1192, []int{200, 200, 200, 200, 200, 192}},
		{1201, []int{192, 192, 192, 192, 192, 192, 49}},
	} {
		var sizes []int
		offset := 0
		for _, b := range expandedFileBatches(paths[:tc.n]) {
			if len(b) == 0 || cap(b) != len(b) || &b[0] != &paths[offset] || !(authorization.SourceMetadataCheckRequest{Targets: b}).Valid() {
				t.Fatalf("n=%d invalid batch at %d", tc.n, offset)
			}
			offset += len(b)
			sizes = append(sizes, len(b))
		}
		if offset != tc.n || !reflect.DeepEqual(sizes, tc.sizes) {
			t.Errorf("n=%d sizes=%v want=%v", tc.n, sizes, tc.sizes)
		}
	}
	// Moving the boundary must neither hide an invalid duplicate within one
	// request nor combine a repeated target from two valid requests.
	for _, index := range []int{191, 200, -1} {
		batch := append([]plugin.EngineCatalogPath(nil), paths[:384]...)
		batch[195] = plugin.EngineCatalogPath{}
		if index >= 0 {
			batch[195] = batch[index]
		}
		parts := expandedFileBatches(batch)
		if len(parts) != 2 || len(parts[0]) != 200 || len(parts[1]) != 184 {
			t.Fatalf("changed validation boundary for index %d", index)
		}
	}
}

func TestExpandedFileUnchangedBatches(t *testing.T) {
	paths := make([]plugin.EngineCatalogPath, 1200)
	for i := range paths {
		paths[i] = plugin.FileItemPath(14, fmt.Sprintf("data/%04d.nc", i))
	}
	// No boundary moves when the last batch already has at least 192 items.
	// Compare against plain chunking, independent of the Go allocator version.
	for _, n := range []int{200, 392, 1192, 1200} {
		var batches [][]plugin.EngineCatalogPath
		plain := testing.AllocsPerRun(5, func() {
			batches = slices.Collect(slices.Chunk(paths[:n], metadataBatchSize))
		})
		got := testing.AllocsPerRun(5, func() {
			batches = expandedFileBatches(paths[:n])
		})
		if got > plain {
			t.Errorf("n=%d batches=%d allocations=%g, plain chunking=%g", n, len(batches), got, plain)
		}
	}
}
