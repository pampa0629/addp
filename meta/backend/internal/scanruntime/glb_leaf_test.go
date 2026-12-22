package scanruntime

import (
	"errors"
	"io"
	"log/slog"
	"testing"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/engine/plugin"
	commonJSON "github.com/addp/common/jsonmap"
	commonModels "github.com/addp/common/models"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanresource"
)

func TestExactFileGLBComposition(t *testing.T) {
	for _, kind := range []string{"nfs", "ftp"} {
		t.Run(kind, func(t *testing.T) {
			const primary = "models/原名 %.GLB"
			db := openObjectCatalogScanTestDB(t)
			repo := metaRepo.NewScanRepository(db)
			runtime := NewFilesystemCatalogRuntime(db, slog.New(slog.NewTextHandler(io.Discard, nil)), repo, nil)
			engine := &commonModels.Engine{ID: 26, EngineType: kind}
			p := &ftpRangeStructureFixture{&ftpStructureFixture{engineType: kind, primary: primary, allowSequential: true}}
			if previous, err := plugin.Get(kind); err == nil {
				t.Cleanup(func() { plugin.Register(previous) })
			}
			pluginRegisterForTest(t, p)
			valid := scanRuntimeTestGLB([]byte(`{"asset":{"version":"2.0"},"scenes":[{}]}`))
			glass := scanRuntimeTestGLB([]byte(`{"asset":{"version":"2.0"},"extensionsUsed":["KHR_materials_transmission","KHR_materials_volume"],"materials":[{"extensions":{"KHR_materials_transmission":{"transmissionFactor":1},"KHR_materials_volume":{"thicknessFactor":0.22}}}]}`))
			external := scanRuntimeTestGLB([]byte(`{"asset":{"version":"2.0"},"images":[{"uri":"neighbor.png"}]}`))
			var id uint
			for _, tc := range []struct {
				depth      string
				raw        []byte
				complete   bool
				restricted bool
			}{
				{"deep", valid, true, false},
				{"deep", glass, true, false},
				{"basic", external, false, false},
				{"basic", valid, true, false},
				{"basic", valid, false, true},
				{"basic", glass, true, false},
				{"deep", glass, false, true},
			} {
				p.data = tc.raw
				file := progressFile(primary)
				*file.Storage.SizeBytes = int64(len(tc.raw))
				before, streams := p.ranges, p.sequential
				target := file.Path
				if tc.restricted {
					target = plugin.FileItemPath(26, "models/other.glb")
				}
				ctx := scanresource.WithCommittedContentTargets(t.Context(), []plugin.EngineCatalogPath{target})
				result, err := runtime.ScanLeaf(ctx, engine, 1, file, tc.depth, true)
				if tc.restricted && tc.depth == "deep" {
					if !errors.Is(err, commonapi.ErrForbidden) || result.Items != 0 || p.ranges != before || p.sequential != streams || p.lists != 0 {
						t.Fatalf("restricted deep leaf: %+v, %v; ranges=%d streams=%d lists=%d", result, err, p.ranges-before, p.sequential-streams, p.lists)
					}
					continue
				}
				if err != nil || result.Items != 1 || result.CatalogNodes != 0 {
					t.Fatalf("%s leaf: %+v, %v", tc.depth, result, err)
				}
				item, ok, err := repo.FindItemByFullName(1, 26, primary)
				if err != nil || !ok {
					t.Fatalf("missing exact GLB: %v", err)
				}
				if id == 0 {
					id = item.ID
				}
				glb := commonJSON.Section(item.Attributes, "format_info.glb")
				refs := scanflow.KnownItemDescriptorFromAttributes(item.Attributes).Refs
				if item.ID != id || glb["composition_complete"] != tc.complete || len(refs) != 1 || refs[0].Path != primary || !refs[0].Primary || !refs[0].Required || refs[0].Role != "model" {
					t.Fatalf("%s GLB composition: %+v, refs: %+v", tc.depth, glb, refs)
				}
				if (p.ranges > before) == tc.restricted || p.lists != 0 || tc.depth == "basic" && p.sequential != streams {
					t.Fatalf("%s I/O: ranges=%d lists=%d streams=%d", tc.depth, p.ranges, p.lists, p.sequential)
				}
			}
		})
	}
}
