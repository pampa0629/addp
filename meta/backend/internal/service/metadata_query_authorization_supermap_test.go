package service

import (
	"testing"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metaitem"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanflow"
	"github.com/addp/meta/internal/scanprocessor"
	"github.com/addp/meta/internal/scanresource"
)

func TestSuperMapSourcesProjectIndependentReadBoundaries(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	svc := NewMetadataQueryService(db)
	for _, tc := range []struct{ format, layout, dataType string }{{"smwu", "single", "document"}, {"udb", "multi", "container"}} {
		t.Run(tc.format, func(t *testing.T) {
			engineID := uint(856)
			if tc.format == "smwu" {
				engineID = 857
			}
			item := seedFileAuthorizationFacts(t, db, engineID, tc.format)
			item.Name = "China400_E-map." + tc.format
			item.FullName = "models/" + item.Name
			item.Fingerprint = commonmodels.GenerateItemFingerprint(item.EngineID, item.FullName)
			identity := map[string]any{"format": tc.format, "layout": tc.layout, "data_type": tc.dataType}
			item.Attributes = models.JSONMap{"item": identity, "storage": map[string]any{"physical_path": item.FullName}}
			refs := []map[string]any{{"path": item.FullName, "role": "main", "primary": true, "required": true}}
			if tc.format == "udb" {
				refs = append(refs, map[string]any{"path": "models/China400_E-map.udd", "role": "attributes", "required": true, "primary": false})
				identity["refs"] = refs
			}
			observe := func() *authorizationfacts.AuthorizationFacts {
				t.Helper()
				if err := db.Save(&item).Error; err != nil {
					t.Fatal(err)
				}
				facts, err := svc.GetDataItemAuthorizationFacts(t.Context(), item.TenantID, item.Fingerprint)
				if err != nil {
					t.Fatal(err)
				}
				return facts
			}
			facts := observe()
			if facts.BasisState != authorizationfacts.AuthorizationBasisComplete || facts.Boundary == nil || facts.Boundary.FileComposition == nil || len(facts.Boundary.FileComposition.Refs) != len(refs) {
				t.Fatalf("unexpected facts %+v", facts)
			}
			if tc.format == "udb" {
				for _, bad := range []string{"models/other.udd", "outside/China400_E-map.udd", item.FullName} {
					refs[1]["path"] = bad
					if badFacts := observe(); badFacts.Boundary != nil && badFacts.Boundary.FileComposition != nil {
						t.Fatalf("admitted %s", bad)
					}
				}
				identity["refs"] = refs[:1]
				if badFacts := observe(); badFacts.Boundary != nil && badFacts.Boundary.FileComposition != nil {
					t.Fatal("admitted incomplete UDB")
				}
			}
		})
	}
}

func TestSuperMapBasicScanPreservesWorkspaceAndSource(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	resource := &commonmodels.Engine{ID: 856, EngineType: "nfs"}
	root := models.MetaNode{TenantID: 7, EngineID: resource.ID, NodeType: "root", Name: "NFS"}
	if err := db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	dir := models.MetaNode{TenantID: 7, EngineID: resource.ID, NodeType: "dir", Name: "maps", FullName: "maps", ParentNodeID: &root.ID}
	if err := db.Create(&dir).Error; err != nil {
		t.Fatal(err)
	}
	candidates := scanflow.ContentCandidateSet{DirPath: dir.FullName, ResolveOptions: metaitem.ResolveOptions{IncludeSingleResources: true}, EngineCatalogPathFor: plugin.FileItemPathForEngine(resource.ID)}
	for _, filename := range []string{"atlas.smwu", "land.udb", "land.udd"} {
		path := dir.FullName + "/" + filename
		candidates.Files = append(candidates.Files, metaitem.StorageFileRef{Name: filename, Path: path, EngineCatalogPath: plugin.FileItemPath(resource.ID, path)})
	}
	found, err := scanflow.ResolveContentCandidates(t.Context(), nil, nil, resource.ID, candidates)
	if err != nil || len(found.Items) != 2 {
		t.Fatalf("expected two DataItems, got %+v, %v", found, err)
	}
	expected := map[string]int{"maps/atlas.smwu": 1, "maps/land.udb": 2}
	processor := scanprocessor.New(repository.NewScanRepository(db), nil, nil)
	svc := NewMetadataQueryService(db)
	for _, item := range found.Items {
		plan, ok := scanresource.PlanFileDetectedItem(resource.ID, dir.FullName, item, "file")
		if !ok {
			t.Fatal("missing plan for", item)
		}
		input := scanprocessor.FileDetectedInput(resource, 7, &dir, plan, item, nil, nil, "basic")
		if item.Layout == "single" {
			input = scanprocessor.FileSingleInput(resource, 7, &dir, candidates.Files[0], item, "file", plan.ItemName, plan.FullName, nil, nil, "basic")
		}
		result, err := processor.Process(t.Context(), input)
		if err != nil {
			t.Fatal(err)
		}
		facts, err := svc.GetDataItemAuthorizationFacts(t.Context(), 7, result.Item.Fingerprint)
		if err != nil {
			t.Fatal(err)
		}
		if facts.Boundary == nil || facts.Boundary.FileComposition == nil || len(facts.Boundary.FileComposition.Refs) != expected[plan.FullName] {
			t.Fatalf("scan of %s produced invalid boundary: %+v (attributes %+v)", plan.FullName, facts, result.Item.Attributes)
		}
		delete(expected, plan.FullName)
	}
	if len(expected) != 0 {
		t.Fatal("missing scanned sources", expected)
	}
}
