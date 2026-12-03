package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/addp/common/dataitem"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	commonjson "github.com/addp/common/jsonmap"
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

type superMapTestInspector struct{ *WorkflowContainerInspector }

func (superMapTestInspector) InspectWorkspace(_ context.Context, source *commonmodels.Engine, _ uint, file, digest string) (map[string]interface{}, error) {
	return bindWorkspaceSources(source.ID, file, digest, map[string]interface{}{"workspace_sha256": digest, "maps": []map[string]interface{}{{"name": "China", "resolved": true, "sources": []map[string]interface{}{{"alias": "Land", "file": "./land.udb", "read_only": true, "datasets": []string{"parcels"}}}}}})
}

type superMapScanReader struct {
	plugin.EnginePlugin
	files map[string]string
}

func (*superMapScanReader) Type() string                          { return "nfs" }
func (*superMapScanReader) StoreSemantics() plugin.StoreSemantics { return plugin.StoreSemantics{} }
func (r *superMapScanReader) OpenContent(_ context.Context, _ plugin.ConnectionInfo, path plugin.EngineCatalogPath, _ plugin.ReadOptions) (io.ReadCloser, error) {
	data, ok := r.files[path.StringPath()]
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(strings.NewReader(data)), nil
}

func TestSuperMapScanPreservesWorkspaceAndSource(t *testing.T) {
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
	processor := scanprocessor.New(repository.NewScanRepository(db), nil, nil).WithContainerInspector(superMapTestInspector{})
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
		reader := &superMapScanReader{files: map[string]string{"maps/atlas.smwu": "definition", "maps/land.udb": "land", "maps/land.udd": "old", "other/land.udd": "other"}}
		input.ContentReader = reader
		input.ScanDepth = "deep"
		refresh := func() (*models.MetaItem, error) {
			result, err := processor.Process(t.Context(), input)
			if err != nil {
				return nil, err
			}
			var stored models.MetaItem
			err = db.First(&stored, result.Item.ID).Error
			return &stored, err
		}
		stored, err := refresh()
		if err != nil {
			t.Fatal(err)
		}
		if stored.ID != result.Item.ID {
			t.Fatal("deep scan replaced identity")
		}
		if item.Format == "smwu" {
			expected := commonmodels.GenerateItemFingerprint(resource.ID, "maps/land.udb")
			if got := commonjson.String(stored.Attributes, "format_info.smwu.maps.China.sources.Land", "data_item_fingerprint"); got != expected {
				t.Fatalf("bound source %q, want %q", got, expected)
			}
			if got := commonjson.String(stored.Attributes, "storage", "content_hash"); got != fmt.Sprintf("%x", sha256.Sum256([]byte("definition"))) {
				t.Fatal("workspace digest", got)
			}
		} else {
			first, err := dataitem.ComponentContentVersionsFromAttributes(stored.Attributes, "udb")
			if err != nil || len(first) != 2 {
				t.Fatal(first, err)
			}
			reader.files["maps/land.udd"] = "new"
			changed, err := refresh()
			if err != nil {
				t.Fatal(err)
			}
			versions, err := dataitem.ComponentContentVersionsFromAttributes(changed.Attributes, "udb")
			if err != nil || len(versions) != 2 || changed.Fingerprint != stored.Fingerprint ||
				versions[0] != first[0] || versions[1].Path != "maps/land.udd" || versions[1].SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte("new"))) || first[1].SHA256 == versions[1].SHA256 {
				t.Fatal("unexpected UDB versions", versions, err)
			}
			reader.files["maps/land.udb"] = "updated features"
			changed, err = refresh()
			if err != nil {
				t.Fatal(err)
			}
			updated, err := dataitem.ComponentContentVersionsFromAttributes(changed.Attributes, "udb")
			if err != nil || len(updated) != 2 || updated[0].SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte("updated features"))) || updated[1] != versions[1] {
				t.Fatal("unexpected versions after updating features", updated, err)
			}
			current, err := svc.GetDataItemAuthorizationFacts(t.Context(), stored.TenantID, stored.Fingerprint)
			if err != nil || current == nil || facts.BoundaryHash == nil || current.BoundaryHash == nil || *current.BoundaryHash != *facts.BoundaryHash {
				t.Fatal("editing the same UDB/UDD changed its read boundary", current, err)
			}
			delete(reader.files, "maps/land.udd")
			if _, err := refresh(); err == nil {
				t.Fatal("missing companion accepted despite other same-name file")
			}
			var latest models.MetaItem
			if err := db.First(&latest, stored.ID).Error; err != nil {
				t.Fatal(err)
			}
			afterFailure, err := dataitem.ComponentContentVersionsFromAttributes(latest.Attributes, "udb")
			if err != nil || len(afterFailure) != 2 || afterFailure[0] != updated[0] || afterFailure[1] != updated[1] {
				t.Fatal("partial version persisted", afterFailure, err)
			}
		}
		delete(expected, plan.FullName)
	}
	if len(expected) != 0 {
		t.Fatal("missing scanned sources", expected)
	}
}

func TestWorkspaceMapBindingsRequireMatchingVersionAndManagedLocation(t *testing.T) {
	const digest = "same observed version"
	for _, tc := range []struct{ dir, file, expectedPath string }{
		{"east", "./land.udb", "east/land.udb"},
		{"west", "./land.udb", "west/land.udb"},
		{"east", "../shared/land.udb", "shared/land.udb"},
		{"east", "../../land.udb", ""},
		{"east", "/outside/land.udb", ""},
		{"east", "https://example.com/land.udb", ""},
	} {
		input := map[string]any{"workspace_sha256": digest, "maps": []any{
			map[string]any{"name": "China", "resolved": true, "sources": []any{
				map[string]any{"file": tc.file, "alias": "China400", "datasets": []string{"land"}, "read_only": true},
			}},
			map[string]any{"name": "Other", "resolved": false, "sources": []any{}},
		}}
		facts, err := bindWorkspaceSources(31, tc.dir+"/atlas.smwu", digest, input)
		if err != nil {
			t.Fatal(err)
		}
		china := commonjson.Section(facts, "maps.China")
		if china["direct_sources_resolved"] != (tc.expectedPath != "") {
			t.Fatal(tc, china)
		}
		if tc.expectedPath == "" {
			if _, exists := china["sources"]; exists {
				t.Fatal("unresolved map retained partial sources", tc)
			}
		} else if got := commonjson.String(china, "sources.China400", "data_item_fingerprint"); got != commonmodels.GenerateItemFingerprint(31, tc.expectedPath) {
			t.Fatal(tc, got)
		}
		if got := commonjson.String(china, "sources.China400", "catalog_path"); got != tc.expectedPath {
			t.Fatalf("workspace source path %q, want %q", got, tc.expectedPath)
		}

		if other := commonjson.Section(facts, "maps.Other"); other["direct_sources_resolved"] != false || other["sources"] != nil {
			t.Fatal(other)
		}
		if _, err := bindWorkspaceSources(31, tc.dir+"/atlas.smwu", "changed version", input); err == nil {
			t.Fatal("stale version admitted")
		}
	}
}
