package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metatest"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanresource"
	"github.com/addp/meta/internal/scanruntime"
)

// Use the same catalog and bytes for all routes. No network or real grants.
type routeSource struct {
	fileFactsScanProvider
	kind string
}

func (p *routeSource) Type() string { return p.kind }
func (p *routeSource) EngineCatalogModel() plugin.EngineCatalogModelSpec {
	if p.kind == "minio" {
		return plugin.ObjectCatalogModel()
	}
	return plugin.FileCatalogModel()
}
func (p *routeSource) HasDirectoryMarker(context.Context, plugin.ConnectionInfo, plugin.EngineCatalogPath) (bool, error) {
	return false, nil
}
func (p *routeSource) DescribeEngineCatalogFacts(_ context.Context, _ plugin.ConnectionInfo, target plugin.EngineCatalogPath, _ plugin.EngineCatalogFactsOptions) (*plugin.EngineCatalogFacts, error) {
	for _, e := range p.entries {
		if e.Path.StringPath() == target.StringPath() {
			return &plugin.EngineCatalogFacts{Path: target, Kind: e.Kind}, nil
		}
	}
	return nil, os.ErrNotExist
}

func (p *routeSource) OpenContent(_ context.Context, _ plugin.ConnectionInfo, target plugin.EngineCatalogPath, _ plugin.ReadOptions) (io.ReadCloser, error) {
	p.streams++
	if target.StringPath() != p.primary {
		return nil, fmt.Errorf("unexpected content target")
	}
	return io.NopCloser(bytes.NewReader(p.content)), nil
}

func TestScanRouteAuthorization(t *testing.T) {
	// These are Meta proofs. System separately applies engine restrictions (e.g. NFS-only containers).
	for _, kind := range []string{"nfs", "ftp", "minio"} {
		for _, group := range []struct {
			samples     string
			proof, deep bool
		}{
			{"glb stl fbx ifc obj gltf dae 3ds", true, true},
			{"jpg tif masked.tif geojson smwu", true, false},
			{"gpkg kml kmz", kind != "minio", false},
			{"png csv txt json parquet", kind == "minio", false},
			{"nc grib shp udb img pdf docx xlsx zip laz udbx skp", false, false},
			{"missing.obj missing.gltf missing.3ds missing.dae blocked.glb", false, false},
		} {
			for _, sample := range strings.Fields(group.samples) {
				t.Run(kind+"/"+sample, func(t *testing.T) {
					exerciseScanRoute(t, kind, sample, group.proof, group.deep)
				})
			}
		}
	}
}

func newRouteSource(t *testing.T, kind, ext string) *routeSource {
	t.Helper()
	const engineID = 26
	name := "model." + ext
	data := []byte("sample")

	switch ext {
	case "missing.obj":
		data = []byte("mtllib missing.mtl\nv 0 0 0\n")
	case "missing.gltf":
		data = []byte(`{"asset":{"version":"2.0"},"buffers":[{"uri":"mesh.bin","byteLength":12}]}`)
	case "missing.dae", "missing.3ds", "glb", "blocked.glb", "stl", "fbx", "ifc":
		var err error
		data, err = os.ReadFile("../../../../business/fixtures/manager/addp_online_model_fixture" + path.Ext(name))
		if err != nil {
			t.Fatal(err)
		}
	case "obj":
		data = []byte("v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n")
	case "gltf":
		data = []byte(`{"asset":{"version":"2.0"}}`)
	case "dae":
		data = []byte(`<COLLADA xmlns="http://www.collada.org/2005/11/COLLADASchema" version="1.4.1"><library_geometries><geometry><mesh/></geometry></library_geometries></COLLADA>`)
	case "3ds":
		data = []byte{0x4d, 0x4d, 12, 0, 0, 0, 0x3d, 0x3d, 6, 0, 0, 0}
	}

	entryFor := func(name string, size int64) plugin.EngineCatalogEntry {
		facts := plugin.StorageObjectFacts{Name: name, Path: "models/" + name, Size: size}
		if kind == "minio" {
			facts.Path = "bucket/" + facts.Path
			return plugin.ObjectLeafCatalogEntry(plugin.ObjectDirectoryPath(engineID, "bucket", "models"), facts)
		}
		return plugin.FileLeafCatalogEntry(plugin.FileDirectoryPath(engineID, "models"), facts)
	}
	entry := entryFor(name, int64(len(data)))
	p := &routeSource{kind: kind, fileFactsScanProvider: fileFactsScanProvider{engineID: engineID, primary: entry.Path.StringPath(), content: data, entries: []plugin.EngineCatalogEntry{entry}}}
	if ext == "masked.tif" {
		p.entries = append(p.entries, entryFor(name+".msk", 4))
	}
	old, prevErr := plugin.Get(kind)
	plugin.Register(p)
	t.Cleanup(func() {
		plugin.Unregister(kind)
		if prevErr == nil {
			plugin.Register(old)
		}
	})

	return p
}

func exerciseScanRoute(t *testing.T, kind, ext string, wantProof, deep bool) {
	t.Helper()
	p := newRouteSource(t, kind, ext)
	entry, engineID := p.entries[0], p.engineID
	db := metatest.OpenMetadataDB(t)
	repo := metaRepo.NewScanRepository(db)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine := &commonModels.Engine{ID: engineID, EngineType: kind, Name: kind}
	files := scanruntime.NewFilesystemCatalogRuntime(db, log, repo, nil)
	objects := scanruntime.NewObjectStorageCatalogRuntime(db, log, repo, nil)
	refresh := scanruntime.NewItemRefreshRuntime(repo, nil, log)
	query := NewMetadataQueryService(db)
	ctx := t.Context()
	scanLeaf := func(ctx context.Context) error {
		if kind == "minio" {
			_, err := objects.ScanLeaf(ctx, engine, 7, entry, "basic", true)
			return err
		}
		_, err := files.ScanLeaf(ctx, engine, 7, entry, "basic", true)
		return err
	}
	other := entry.Path
	other.Segments = append(other.Segments[:0:0], other.Segments...)
	other.Segments[len(other.Segments)-1].Name = "elsewhere.glb"
	restricted := scanresource.WithCommittedContentTargets(ctx, []plugin.EngineCatalogPath{other})
	if ext == "blocked.glb" {
		ctx = restricted
	}
	var id uint
	var hash string
	steps := []string{"leaf", "basic", "deep", "directory"}
	if ext == "masked.tif" {
		steps = []string{"directory", "basic", "leaf"}
	}
	for _, step := range steps {
		var err error
		before := p.lists + p.streams + p.ranges
		lists, streams := p.lists, p.streams
		switch step {
		case "leaf":
			err = scanLeaf(ctx)
			if p.lists != lists || p.streams != streams {
				t.Fatal("leaf listed siblings or opened a stream")
			}
		case "directory":
			if kind == "minio" {
				_, err = objects.ScanPaths(ctx, engine, 7, []string{path.Dir(p.primary)}, nil, "basic", true, nil)
			} else {
				_, err = files.ScanPaths(ctx, engine, 7, []string{path.Dir(p.primary)}, "basic", true, nil)
			}
		default:
			if step == "deep" && !deep {
				continue
			}
			_, err = refresh.RefreshKnownItemByIDWithPlugin(ctx, p, engine, 7, id, "", nil, step)
			if p.lists != lists || step == "basic" && before != p.lists+p.streams+p.ranges {
				t.Fatal("unexpected refresh IO")
			}
		}
		if ext == "masked.tif" && step == "leaf" {
			if err == nil || !strings.Contains(err.Error(), "multi-file item") {
				t.Fatalf("partial replacement not rejected: %v", err)
			}
		} else if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		item, ok, err := repo.FindItemByFullName(7, engineID, p.primary)
		if err != nil || !ok {
			t.Fatalf("%s missing item: %v", step, err)
		}
		f, err := query.GetDataItemAuthorizationFacts(ctx, 7, item.Fingerprint)
		if err != nil || f.BoundaryHash == nil {
			t.Fatalf("%s facts: %+v %v", step, f, err)
		}
		if _, err := f.ProveMetadataTarget(entry.Path); err != nil {
			t.Fatalf("%s lost metadata target: %v", step, err)
		}
		_, proofErr := f.ProvePrimaryTarget(entry.Path)
		if kind == "ftp" && (ext == "csv" || ext == "parquet") {
			if f.SingleFileRead == nil || f.SingleFileRead.FileComposition.Format != ext || f.SingleFileRead.BoundaryHash == *f.BoundaryHash {
				t.Fatalf("%s: missing independent content proof", step)
			}
		}
		if ext == "blocked.glb" {
			if p.ranges != 0 || proofErr == nil {
				t.Fatal("out-of-scope GLB read or admitted")
			}
			return
		}
		if (proofErr == nil) != wantProof {
			t.Errorf("%s: expected primary proof %t, got %v", step, wantProof, proofErr)
		}
		if ext == "masked.tif" && f.Boundary.Layout != "multi" {
			t.Errorf("%s lost TIFF mask", step)
		}
		if id == 0 {
			id = item.ID
			hash = *f.BoundaryHash
		}

		if item.ID != id || hash != *f.BoundaryHash {
			t.Errorf("%s changed identity or boundary", step)
		}
	}
	if deep && ext != "ifc" {
		// A failed structure observation must replace the previous successful proof.
		before := p.ranges + p.streams
		if err := scanLeaf(restricted); err != nil || before != p.ranges+p.streams {
			t.Fatalf("bounded re-identification: %v", err)
		}
		item, ok, err := repo.FindItemByFullName(7, engineID, p.primary)
		if err != nil || !ok || item.ID != id {
			t.Fatalf("lost original item: %v", err)
		}
		after, err := query.GetDataItemAuthorizationFacts(ctx, 7, item.Fingerprint)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := after.ProveMetadataTarget(entry.Path); err != nil {
			t.Fatalf("missing metadata proof after blocked reread: %v", err)
		}
		if _, err := after.ProvePrimaryTarget(entry.Path); err == nil {
			t.Errorf("blocked reread retained a stale composition")
		}
	}
}
