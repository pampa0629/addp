package scanruntime

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"testing"

	"github.com/addp/common/engine/plugin"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/meta/internal/models"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanresource"
)

type sceneInventory struct {
	filesystemScanTestProvider
	opened []string
}

func (s *sceneInventory) OpenContent(ctx context.Context, conn plugin.ConnectionInfo, p plugin.EngineCatalogPath, opts plugin.ReadOptions) (io.ReadCloser, error) {
	s.opened = append(s.opened, p.StringPath())
	return s.filesystemScanTestProvider.OpenContent(ctx, conn, p, opts)
}

func TestSceneIdentityAcrossScanDepths(t *testing.T) {
	for _, tc := range []struct{ name, manifest, body, leaf string }{
		{"osgb_scene", "metadata.xml", "<ModelMetadata><SRS>EPSG:4549</SRS></ModelMetadata>", "tile.osgb"},
		{"3dtiles", "tileset.json", `{"asset":{"version":"1.1"},"root":{"geometricError":0,"content":{"uri":"Data/root.b3dm"}}}`, "root.b3dm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const scope = "3d/scene"
			manifest, leaf := scope+"/"+tc.manifest, scope+"/Data/"+tc.leaf
			p := &sceneInventory{filesystemScanTestProvider: filesystemScanTestProvider{
				entriesByPath: map[string][]plugin.EngineCatalogEntry{
					"3d":            {progressDirectory(scope), progressFile("3d/independent.osgb")},
					scope:           {progressFile(manifest), progressDirectory(scope + "/Data")},
					scope + "/Data": {progressFile(leaf)},
				}, contentByPath: map[string]string{manifest: tc.body}}}
			db := openObjectCatalogScanTestDB(t)
			repo := metaRepo.NewScanRepository(db)
			runtime := NewFilesystemCatalogRuntime(db, slog.Default(), repo, nil)
			engine := &commonmodels.Engine{ID: 26, EngineType: "nfs"}
			_, parent, err := runtime.ensureFilesystemScanRoot(1, engine, p, scope)
			if err != nil {
				t.Fatal(err)
			}
			var identity string
			var sceneID uint
			for _, depth := range []string{"basic", "deep", "basic"} {
				p.opened = nil
				recorder := &recursiveScanReporter{}
				ctx, _ := scanflow.WithFileProgress(t.Context(), recorder)
				plan, err := runtime.prepareFileScan(ctx, p, p, nil, engine, []string{"3d"}, depth)
				if err != nil {
					t.Fatal(err)
				}
				got := recorder.snapshots[len(recorder.snapshots)-1]
				if !plan.complete || got.FilesDiscovered != 3 || got.ItemsPlanned != 2 || !reflect.DeepEqual(p.opened, []string{manifest}) {
					t.Fatalf("%s: files=%d items=%d opens=%v", depth, got.FilesDiscovered, got.ItemsPlanned, p.opened)
				}
				d := plan.directories[scope].detection
				if d == nil || !d.Exclusive || len(d.Items) != 1 || !d.Claims[leaf] || plan.claimed["3d/independent.osgb"] {
					t.Fatalf("%s: bad scene claims: %+v", depth, d)
				}
				item := d.Items[0]
				key, ok := scanresource.PlanFileDetectedItem(26, scope, item, "file")
				if !ok || item.Format != tc.name || item.Layout != "whole" || len(item.RefList) != 1 || item.RefList[0].Path != manifest || key.FullName != scope || key.Fingerprint == "" || (identity != "" && key.Fingerprint != identity) {
					t.Fatalf("%s: unstable scene: %+v", depth, item)
				}
				identity = key.Fingerprint
				n, _, err := runtime.scanPreparedDirectory(ctx, p, p, nil, engine, 1, scope, parent, "file", depth, true, plan)
				if err != nil || n != 1 {
					t.Fatalf("%s: persisted=%d err=%v", depth, n, err)
				}
				var saved []models.MetaItem
				if err := db.Find(&saved).Error; err != nil || len(saved) != 1 || saved[0].Fingerprint != identity || (sceneID != 0 && saved[0].ID != sceneID) {
					t.Fatalf("%s: identity changed, count=%d err=%v", depth, len(saved), err)
				}
				sceneID = saved[0].ID
			}
			p.missingDirectories = map[string]bool{scope + "/Data": true}
			if _, err := runtime.prepareFileScan(t.Context(), p, p, nil, engine, []string{"3d"}, "basic"); err == nil {
				t.Fatal("failed listing accepted")
			}
			p.missingDirectories = nil
			p.contentErr = errors.New("manifest unavailable")
			if _, err := runtime.prepareFileScan(t.Context(), p, p, nil, engine, []string{"3d"}, "basic"); !errors.Is(err, p.contentErr) {
				t.Fatalf("unreadable manifest allowed fallback: %v", err)
			}
		})
	}
}
