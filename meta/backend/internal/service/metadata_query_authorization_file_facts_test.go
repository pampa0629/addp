package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format/plugins/envi"
	"github.com/addp/common/format/plugins/fbx"
	commonModels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metaattr"
	"github.com/addp/meta/internal/metaitem"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
	metaRepo "github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/scanprocessor"
	"gorm.io/gorm"
)

func seedFileAuthorizationFacts(t *testing.T, db *gorm.DB, engineID uint, format string) models.MetaItem {
	t.Helper()
	root := models.MetaNode{TenantID: 7, EngineID: engineID, NodeType: "root", Name: "FTP", FullName: ""}
	if err := db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	dir := models.MetaNode{TenantID: 7, EngineID: engineID, ParentNodeID: &root.ID, NodeType: "dir", Name: "models", FullName: "models"}
	if err := db.Create(&dir).Error; err != nil {
		t.Fatal(err)
	}
	name := "panel." + format
	if format == "envi" {
		name = "panel.img"
	}
	refs := []map[string]any{{"path": "models/" + name, "role": "model", "required": true, "primary": true}}
	if format == "3ds" || format == "dae" || format == "obj" || format == "gltf" {
		refs = append(refs, map[string]any{"path": "models/TEST.PNG", "role": "texture", "required": true})
	}
	if format == "obj" {
		refs = append(refs, map[string]any{"path": "models/model.mtl", "role": "material_library", "required": true})
	}
	item := models.MetaItem{TenantID: 7, EngineID: engineID, NodeID: dir.ID, ItemType: "file", Name: name, FullName: "models/" + name, ScannedDepth: "basic",
		Attributes: models.JSONMap{"item": map[string]any{"layout": "single", "data_type": "model_3d", "format": format, "refs": refs},
			"storage":     map[string]any{"physical_path": "models/" + name},
			"format_info": map[string]any{format: map[string]any{"texture_refs": []string{"TEST.PNG"}, "scan_complete": true}}}}
	if format == "obj" {
		item.Attributes["format_info"] = map[string]any{"obj": map[string]any{"composition_complete": true, "material_libraries": []map[string]any{{"reference": "model.mtl", "texture_refs": []string{"TEST.PNG"}}}}}
	}
	if format == "stl" || format == "glb" || format == "fbx" {
		item.Attributes["format_info"] = map[string]any{format: map[string]any{"composition_complete": true}}
	}
	if format == "fbx" {
		item.Attributes["format_info"].(map[string]any)["fbx"].(map[string]any)["profile"] = fbx.Profile
	}
	if format == "gltf" {
		refs[0]["role"] = "manifest"
		refs[1]["role"] = "image"
		item.Attributes["item"].(map[string]any)["layout"] = "multi"
		item.Attributes["format_info"] = map[string]any{"gltf": map[string]any{"composition_complete": true}}
	}
	if format == "envi" {
		refs[0]["role"] = "raster"
		refs = append(refs, map[string]any{"path": "models/panel.HDR", "role": "header", "required": true, "primary": false})
		item.Attributes["item"] = map[string]any{"layout": "multi", "data_type": "media", "format": "envi", "refs": refs}
		item.Attributes["format_info"] = map[string]any{"envi": map[string]any{"profile": envi.Profile, "composition_complete": true, "header_path": "models/panel.HDR", "header_sha256": strings.Repeat("a", 64)}}
	}
	item.Fingerprint = commonModels.GenerateItemFingerprint(engineID, item.FullName)
	if err := db.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	// Reload decoded JSON to exercise the actual persisted representation.
	if err := db.First(&item, item.ID).Error; err != nil {
		t.Fatal(err)
	}
	return item
}

func exerciseFileAuthorizationFacts(t *testing.T, db *gorm.DB) {
	t.Helper()
	t.Run("legacy Runtime table resolves storage type through the same-tenant engine resolver", func(t *testing.T) {
		item := seedFileAuthorizationFacts(t, db, 8128, "well_log_las")
		item.Name, item.FullName = "well-log-legacy.las", "models/well-log-legacy.las"
		item.Fingerprint = commonModels.GenerateItemFingerprint(item.EngineID, item.FullName)
		item.Attributes["item"] = map[string]any{
			"layout": "single", "data_type": "table", "format": "well_log_las",
			"format_plugin": map[string]any{"id": "geology.well-log-las", "version": "1.0.0"},
		}
		item.Attributes["storage"] = map[string]any{"physical_path": item.FullName}
		if err := db.Save(&item).Error; err != nil {
			t.Fatal(err)
		}
		resolverCalled := false
		facts, err := NewMetadataQueryService(db).WithEngineTypeResolver(func(_ context.Context, tenantID, engineID uint) (string, error) {
			resolverCalled = true
			if tenantID != item.TenantID || engineID != item.EngineID {
				t.Fatalf("resolver scope = tenant %d engine %d", tenantID, engineID)
			}
			return "nfs", nil
		}).GetDataItemAuthorizationFacts(t.Context(), item.TenantID, item.Fingerprint)
		if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisComplete || facts.SingleFileRead == nil {
			t.Fatalf("legacy external table facts = %+v, err=%v", facts, err)
		}
		if !resolverCalled {
			t.Fatal("legacy external table did not resolve its engine type")
		}
		if facts.SingleFileRead.FileComposition == nil || !facts.SingleFileRead.FileComposition.ExternalTableFile() {
			t.Fatalf("legacy external table binding = %+v", facts.SingleFileRead)
		}
	})
	t.Run("Runtime-backed external table on NFS has a content boundary", func(t *testing.T) {
		item := seedFileAuthorizationFacts(t, db, 8129, "well_log_las")
		item.Name, item.FullName = "well-log-validation.las", "models/well-log-validation.las"
		item.Fingerprint = commonModels.GenerateItemFingerprint(item.EngineID, item.FullName)
		item.Attributes["item"] = map[string]any{
			"layout": "single", "data_type": "table", "format": "well_log_las",
			"format_plugin": map[string]any{"id": "geology.well-log-las", "version": "1.0.0"},
		}
		item.Attributes["storage"] = map[string]any{"physical_path": item.FullName, "engine_type": "nfs"}
		if err := db.Save(&item).Error; err != nil {
			t.Fatal(err)
		}
		facts, err := NewMetadataQueryService(db).GetDataItemAuthorizationFacts(t.Context(), item.TenantID, item.Fingerprint)
		if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisComplete || facts.SingleFileRead == nil {
			t.Fatalf("external table facts = %+v, err=%v", facts, err)
		}
		binding := *facts.SingleFileRead
		primary, err := binding.PrimaryTarget()
		if err != nil || primary.StringPath() != item.FullName || binding.FileComposition == nil || !binding.FileComposition.ExternalTableFile() ||
			binding.FileComposition.ExternalPlugin.ID != "geology.well-log-las" || binding.FileComposition.ExternalPlugin.Version != "1.0.0" {
			t.Fatalf("external table binding = %+v, primary=%+v, err=%v", binding, primary, err)
		}
	})
	t.Run("KML, KMZ and HTML scanned single-file boundaries", func(t *testing.T) {
		for i, format := range []string{"kml", "kmz", "html"} {
			item := seedFileAuthorizationFacts(t, db, uint(8130+i), format)
			identity := map[string]any{"format": format, "data_type": "container", "layout": "single"}
			role := "container"
			if format == "html" {
				identity["data_type"] = "document"
				item.Attributes["storage"] = map[string]any{"physical_path": item.FullName, "engine_type": "nfs"}
				role = "main"
			}
			item.Attributes["item"] = identity
			meta := NewMetadataQueryService(db)
			factsFor := func() *authorizationfacts.AuthorizationFacts {
				t.Helper()
				if err := db.Save(&item).Error; err != nil {
					t.Fatal(err)
				}
				facts, err := meta.GetDataItemAuthorizationFacts(context.Background(), item.TenantID, item.Fingerprint)
				if err != nil {
					t.Fatal(err)
				}
				return facts
			}
			first := factsFor()
			binding, err := first.ProvePrimaryTarget(plugin.FileItemPath(item.EngineID, item.FullName))
			if err != nil || len(binding.FileComposition.Refs) != 1 || binding.FileComposition.Refs[0].Role != role {
				t.Fatalf("%s primary binding = %+v, err=%v", format, binding, err)
			}
			refs := []map[string]any{{"path": item.FullName, "role": "main", "required": true, "primary": true}}
			identity["refs"] = refs
			explicit := factsFor()
			if explicit.BoundaryHash == nil || *explicit.BoundaryHash != binding.BoundaryHash {
				t.Fatalf("%s explicit single main changed identity: %+v", format, explicit)
			}
			identity["refs"] = append(refs, map[string]any{"path": "models/extra.png", "role": "texture", "required": true})
			external := factsFor()
			if external.Boundary == nil || external.Boundary.FileComposition != nil || external.Boundary.MetadataTarget == nil {
				t.Fatalf("%s sidecar must remain metadata only: %+v", format, external)
			}
		}
	})
	t.Run("NetCDF requires a complete exact segment", func(t *testing.T) {
		item := seedFileAuthorizationFacts(t, db, 8140, "netcdf")
		item.Name, item.FullName = "grid.NC4", "models/grid.NC4"
		item.Fingerprint = commonModels.GenerateItemFingerprint(item.EngineID, item.FullName)
		identity := map[string]any{"format": "netcdf", "data_type": "container", "layout": "single"}
		item.Attributes["item"] = identity
		item.Attributes["storage"] = map[string]any{"physical_path": item.FullName}
		proof := map[string]any{"driver": "netCDF", "encoding": "CDF-1", "scan_complete": true, "source_version": "sha256:" + strings.Repeat("a", 64)}
		item.Attributes["format_info"] = map[string]any{"netcdf": proof}
		target := plugin.FileItemPath(item.EngineID, item.FullName)
		meta := NewMetadataQueryService(db)
		readFacts := func() *authorizationfacts.AuthorizationFacts {
			t.Helper()
			if err := db.Save(&item).Error; err != nil {
				t.Fatal(err)
			}
			facts, err := meta.GetDataItemAuthorizationFacts(t.Context(), item.TenantID, item.Fingerprint)
			if err != nil {
				t.Fatal(err)
			}
			return facts
		}
		check := func(wantContent bool) {
			t.Helper()
			facts := readFacts()
			if !wantContent {
				if facts.Boundary == nil || facts.Boundary.MetadataTarget == nil || facts.Boundary.FileComposition != nil {
					t.Fatalf("want metadata-only NetCDF facts: %+v", facts)
				}
				return
			}
			binding, err := facts.ProvePrimaryTarget(target)
			if err != nil || binding.FileComposition == nil || len(binding.FileComposition.Refs) != 1 ||
				binding.FileComposition.Refs[0].Role != "container" || !binding.FileComposition.Refs[0].Required {
				t.Fatalf("want exact NetCDF composition: %+v, %v", facts, err)
			}
		}
		check(true)
		proof["encoding"] = "NetCDF-4"
		check(false)
		proof["composition"] = map[string]any{"profile": "root_numeric_v1", "complete": true}
		check(true)
		version := proof["source_version"]
		proof["source_version"] = "missing-digest"
		check(false)
		proof["source_version"] = version
		identity["refs"] = []map[string]any{
			{"path": item.FullName, "role": "main", "required": true, "primary": true},
			{"path": "models/other.nc", "role": "texture", "required": true},
		}
		check(false)
	})
	t.Run("JPEG and scanned TIFF composition", func(t *testing.T) {
		for i, kind := range []string{"jpeg", "tiff"} {
			item := seedFileAuthorizationFacts(t, db, uint(790+i), kind)
			name := []string{"photo.jpg", "ortho.tif"}[i]
			item.FullName = "models/" + name
			item.Name = name
			item.Fingerprint = commonModels.GenerateItemFingerprint(item.EngineID, item.FullName)
			item.Attributes["item"] = map[string]any{"format": kind, "data_type": "media", "layout": "single"}
			item.Attributes["storage"] = map[string]any{"physical_path": item.FullName}
			item.Attributes["format_info"] = map[string]any{"tiff": map[string]any{"profile": "geotiff"}}
			if err := db.Save(&item).Error; err != nil {
				t.Fatal(err)
			}
			svc := NewMetadataQueryService(db)
			get := func() *authorizationfacts.AuthorizationFacts {
				v, err := svc.GetDataItemAuthorizationFacts(t.Context(), item.TenantID, item.Fingerprint)
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			v := get()
			if v.Boundary == nil || !v.Boundary.FileComposition.ImageFormat() || len(v.Boundary.FileComposition.Refs) != 1 {
				t.Fatalf("missing image content boundary: %+v", v)
			}
			if kind == "tiff" {
				// Profile affects content processing, not the Meta DataItem identity.
				item.Attributes["format_info"] = map[string]any{"tiff": map[string]any{"profile": "plain_tiff"}}
				item.Attributes["item"] = map[string]any{"format": kind, "data_type": "media", "layout": "multi", "refs": []map[string]any{{"path": item.FullName, "role": "main", "primary": true, "required": true}}}
				if err := db.Save(&item).Error; err != nil {
					t.Fatal(err)
				}
				multi := get()
				if multi.Boundary != nil && multi.Boundary.FileComposition != nil {
					t.Fatal("one-ref multi TIFF admitted as content composition")
				}
				item.Attributes = models.JSONMap(metaattr.BuildAttributes(metaattr.DataItemAttributesInput{
					Attributes: item.Attributes, Layout: "multi", DataType: datatype.Media, Format: "tiff", PhysicalPath: item.FullName,
					RefList: []metaattr.ItemRefAttributesInput{
						{Path: item.FullName, Role: "main", Primary: true, Required: true},
						{Path: item.FullName + ".aux.xml", Role: "auxiliary_metadata"},
					},
				}))
				if err := db.Save(&item).Error; err != nil {
					t.Fatal(err)
				}
				pam := get()
				if pam.BasisState != authorizationfacts.AuthorizationBasisComplete || pam.Boundary == nil || pam.Boundary.FileComposition == nil ||
					pam.Boundary.Layout != "multi" || len(pam.Boundary.FileComposition.Refs) != 2 ||
					pam.Boundary.FileComposition.Refs[1].Required || pam.BoundaryHash == nil || *pam.BoundaryHash == *v.BoundaryHash {
					t.Fatalf("Meta PAM identity/optional membership lost: %+v", pam)
				}
				refs := item.Attributes["item"].(map[string]any)["refs"].([]map[string]any)
				for _, auxiliary := range []struct{ path, role string }{
					{"models/ortho.hdr", "header"}, {"models/ortho.tfw", "world_file"},
					{"models/ortho.prj", "crs"}, {item.FullName + ".ovr", "overview"},
					{item.FullName + ".msk", "mask"},
				} {
					previous := get()
					refs = append(refs, map[string]any{"path": auxiliary.path, "role": auxiliary.role, "required": false})
					item.Attributes["item"].(map[string]any)["refs"] = refs
					if err := db.Save(&item).Error; err != nil {
						t.Fatal(err)
					}
					current := get()
					if current.BasisState != authorizationfacts.AuthorizationBasisComplete || current.Boundary == nil ||
						current.Boundary.FileComposition == nil || len(current.Boundary.FileComposition.Refs) != len(refs) ||
						current.BoundaryHash == nil || *current.BoundaryHash == *previous.BoundaryHash {
						t.Fatalf("dynamic TIFF member lost: %+v", current)
					}
					for _, ref := range current.Boundary.FileComposition.Refs {
						if !ref.Primary && ref.Required {
							t.Fatal("optional TIFF member rewritten as required")
						}
					}
				}
				withMask := get()
				item.Attributes["item"].(map[string]any)["refs"] = refs[:len(refs)-1]
				if err := db.Save(&item).Error; err != nil {
					t.Fatal(err)
				}
				withoutMask := get()
				if withoutMask.Boundary == nil || withoutMask.Boundary.FileComposition == nil ||
					len(withoutMask.Boundary.FileComposition.Refs) != len(refs)-1 ||
					withoutMask.BoundaryHash == nil || *withoutMask.BoundaryHash == *withMask.BoundaryHash {
					t.Fatal("Meta-refreshed mask removal did not change the complete boundary")
				}
			}
			item.Attributes["item"].(map[string]any)["refs"] = []map[string]any{{"path": item.FullName + ".aux.xml", "role": "image", "primary": true, "required": true}}
			if err := db.Save(&item).Error; err != nil {
				t.Fatal(err)
			}
			v = get()
			if v.Boundary != nil && v.Boundary.FileComposition != nil {
				t.Fatal("accepted substituted ref")
			}
		}
	})
	for i, fixture := range []struct{ kind, format string }{{"file", "ifc"}, {"file", "3ds"}, {"file", "dae"}, {"object", "ifc"}, {"object", "3ds"}, {"object", "dae"}, {"file", "obj"}, {"object", "obj"}, {"file", "stl"}, {"object", "stl"}, {"file", "glb"}, {"object", "glb"}, {"file", "gltf"}, {"object", "gltf"}, {"file", "fbx"}, {"object", "fbx"}, {"file", "envi"}, {"object", "envi"}} {
		format := fixture.format
		t.Run(fixture.kind+"/"+format, func(t *testing.T) {
			item := seedFileAuthorizationFacts(t, db, uint(350+i), format)
			if fixture.kind == "object" {
				if err := db.Model(&models.MetaNode{}).Where("engine_id = ? AND node_type = ?", item.EngineID, "root").Update("node_type", "service").Error; err != nil {
					t.Fatal(err)
				}
				if err := db.Model(&models.MetaNode{}).Where("engine_id = ? AND node_type = ?", item.EngineID, "dir").Update("node_type", "bucket").Error; err != nil {
					t.Fatal(err)
				}
				item.ItemType = "object"
				if err := db.Model(&item).Update("item_type", "object").Error; err != nil {
					t.Fatal(err)
				}
			}
			s := NewMetadataQueryService(db)
			facts, err := s.GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
			if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisComplete {
				t.Fatalf("file facts=%+v err=%v", facts, err)
			}
			raw, err := json.Marshal(facts)
			if err != nil {
				t.Fatal(err)
			}
			var wire map[string]any
			if err := json.Unmarshal(raw, &wire); err != nil {
				t.Fatal(err)
			}
			boundary := wire["boundary"].(map[string]any)
			if boundary["file_composition"] == nil || boundary["native_target"] != nil {
				t.Fatal("file boundary used native or missing composition", string(raw))
			}
			hash := *facts.BoundaryHash
			if err := db.Model(&item).Updates(map[string]any{"size_bytes": 9999, "scanned_depth": "deep", "scanned_at": time.Now()}).Error; err != nil {
				t.Fatal(err)
			}
			current, err := s.GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
			if err != nil || current.BoundaryHash == nil || *current.BoundaryHash != hash {
				t.Fatal("I/O or deep facts changed composition", err)
			}
			if strings.Contains(string(raw), "physical_path") || strings.Contains(string(raw), "texture_refs") {
				t.Fatal("private attributes escaped fact projection")
			}
			if format == "stl" || format == "glb" || format == "gltf" || format == "fbx" || format == "envi" {
				native := item.Attributes["format_info"].(map[string]any)[format].(map[string]any)
				native["composition_complete"] = false
				native["scan_complete"] = true
				if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
					t.Fatal(err)
				}
				incomplete, err := s.GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
				if err != nil || incomplete.BasisState != authorizationfacts.AuthorizationBasisComplete || incomplete.Boundary.MetadataTarget == nil {
					t.Fatalf("metadata identity missing for incomplete content: %+v %v", incomplete, err)
				}
				if _, err := incomplete.ApprovedBinding(); err == nil {
					t.Fatal("unfinished content became readable")
				}
				native["composition_complete"] = true
				if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
					t.Fatal(err)
				}
			}
			if format == "fbx" {
				native := item.Attributes["format_info"].(map[string]any)["fbx"].(map[string]any)
				for _, profile := range []any{nil, "other", true} {
					native["profile"] = profile
					if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
						t.Fatal(err)
					}
					denied, err := s.GetDataItemAuthorizationFacts(t.Context(), 7, item.Fingerprint)
					if err != nil || denied.BasisState != authorizationfacts.AuthorizationBasisComplete || denied.Boundary.MetadataTarget == nil {
						t.Fatalf("FBX metadata identity missing: %+v %v", denied, err)
					}
					if _, err := denied.ApprovedBinding(); err == nil {
						t.Fatal("unproven FBX profile became readable")
					}
				}
				native["profile"] = fbx.Profile
				attrs := item.Attributes["item"].(map[string]any)
				originalRefs := attrs["refs"].([]any)
				attrs["refs"] = append(append([]any{}, originalRefs...), map[string]any{"path": "models/extra.png", "role": "texture", "required": true})
				if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
					t.Fatal(err)
				}
				denied, err := s.GetDataItemAuthorizationFacts(t.Context(), 7, item.Fingerprint)
				if err != nil || denied.BasisState != authorizationfacts.AuthorizationBasisComplete || denied.Boundary.MetadataTarget == nil {
					t.Fatalf("FBX metadata identity missing: %+v %v", denied, err)
				}
				if _, err := denied.ApprovedBinding(); err == nil {
					t.Fatal("FBX unsupported dependency acquired content proof")
				}
				attrs["refs"] = originalRefs
			}
			if format == "ifc" {
				delete(item.Attributes["item"].(map[string]any), "refs")
			} else if format != "stl" && format != "glb" && format != "fbx" {
				refs := item.Attributes["item"].(map[string]any)["refs"].([]any)
				refs[0], refs[1] = refs[1], refs[0]
			}
			if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
				t.Fatal(err)
			}
			current, err = s.GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
			if err != nil || current.BoundaryHash == nil || *current.BoundaryHash != hash {
				t.Fatal("equivalent single composition changed boundary", err)
			}
			if format == "3ds" || format == "dae" {
				refs := item.Attributes["item"].(map[string]any)["refs"].([]any)
				refs[0].(map[string]any)["path"] = "models/OTHER.PNG"
				item.Attributes["format_info"].(map[string]any)[format].(map[string]any)["texture_refs"] = []string{"OTHER.PNG"}
				if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
					t.Fatal(err)
				}
				current, err = s.GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
				if err != nil || current.BoundaryHash == nil || *current.BoundaryHash == hash {
					t.Fatal("changed texture target retained approved boundary", err)
				}
			}
		})
	}
	changes := []struct {
		name   string
		state  authorizationfacts.AuthorizationBasisState
		mutate func(models.JSONMap)
	}{
		{"unknown declaration", authorizationfacts.AuthorizationBasisIncomplete, func(a models.JSONMap) { delete(a, "format_info") }},
		{"unfinished declaration", authorizationfacts.AuthorizationBasisIncomplete, func(a models.JSONMap) {
			a["format_info"].(map[string]any)["3ds"].(map[string]any)["scan_complete"] = false
		}},
		{"string completeness flag", authorizationfacts.AuthorizationBasisIncomplete, func(a models.JSONMap) {
			a["format_info"].(map[string]any)["3ds"].(map[string]any)["scan_complete"] = "true"
		}},
		{"null declaration", authorizationfacts.AuthorizationBasisIncomplete, func(a models.JSONMap) {
			a["format_info"].(map[string]any)["3ds"].(map[string]any)["texture_refs"] = nil
		}},
		{"missing texture", authorizationfacts.AuthorizationBasisIncomplete, func(a models.JSONMap) {
			a["item"].(map[string]any)["refs"] = a["item"].(map[string]any)["refs"].([]any)[:1]
		}},
		{"case mismatch", authorizationfacts.AuthorizationBasisIncomplete, func(a models.JSONMap) {
			a["format_info"].(map[string]any)["3ds"].(map[string]any)["texture_refs"] = []string{"test.png"}
		}},
		{"outside declaration", authorizationfacts.AuthorizationBasisNeedsRefresh, func(a models.JSONMap) {
			a["format_info"].(map[string]any)["3ds"].(map[string]any)["texture_refs"] = []string{"../TEST.PNG"}
		}},
		{"extra undeclared ref", authorizationfacts.AuthorizationBasisNeedsRefresh, func(a models.JSONMap) {
			refs := a["item"].(map[string]any)["refs"].([]any)
			a["item"].(map[string]any)["refs"] = append(refs, map[string]any{"path": "models/secret.txt", "role": "texture_2", "required": true})
		}},
		{"duplicate ref", authorizationfacts.AuthorizationBasisNeedsRefresh, func(a models.JSONMap) {
			refs := a["item"].(map[string]any)["refs"].([]any)
			a["item"].(map[string]any)["refs"] = append(refs, refs[1])
		}},
		{"optional required ref", authorizationfacts.AuthorizationBasisNeedsRefresh, func(a models.JSONMap) {
			a["item"].(map[string]any)["refs"].([]any)[1].(map[string]any)["required"] = false
		}},
		{"string required flag", authorizationfacts.AuthorizationBasisNeedsRefresh, func(a models.JSONMap) {
			a["item"].(map[string]any)["refs"].([]any)[1].(map[string]any)["required"] = "true"
		}},
		{"wrong entrypoint", authorizationfacts.AuthorizationBasisNeedsRefresh, func(a models.JSONMap) { a["storage"].(map[string]any)["physical_path"] = "models" }},
		{"padded declaration cannot use an unpadded ref", authorizationfacts.AuthorizationBasisIncomplete, func(a models.JSONMap) {
			a["format_info"].(map[string]any)["3ds"].(map[string]any)["texture_refs"] = []string{" TEST.PNG"}
		}},
		{"unsupported format", authorizationfacts.AuthorizationBasisUnsupported, func(a models.JSONMap) { a["item"].(map[string]any)["format"] = "max" }},
	}
	for i, ref := range []string{"", "textures/TEST.PNG", "图%20.PNG", " TEST.PNG", " TEST.PNG ", " "} {
		t.Run("exact/"+ref, func(t *testing.T) {
			item := seedFileAuthorizationFacts(t, db, uint(550+i), "3ds")
			refs := item.Attributes["item"].(map[string]any)["refs"].([]any)
			declarations := []string{}
			if ref == "" {
				refs = refs[:1]
			} else {
				refs[1].(map[string]any)["path"] = "models/" + ref
				declarations = []string{ref}
			}
			item.Attributes["item"].(map[string]any)["refs"] = refs
			item.Attributes["format_info"].(map[string]any)["3ds"].(map[string]any)["texture_refs"] = declarations
			if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
				t.Fatal(err)
			}
			facts, err := NewMetadataQueryService(db).GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
			if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisComplete {
				t.Fatalf("exact declaration rejected %+v %v", facts, err)
			}
		})
	}
	for i, tc := range changes {
		t.Run(tc.name, func(t *testing.T) {
			item := seedFileAuthorizationFacts(t, db, uint(400+i), "3ds")
			tc.mutate(item.Attributes)
			if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
				t.Fatal(err)
			}
			facts, err := NewMetadataQueryService(db).GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
			if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisComplete || facts.Boundary.MetadataTarget == nil {
				t.Fatalf("metadata identity missing for %s: facts=%+v err=%v", tc.name, facts, err)
			}
			if _, err := facts.ApprovedBinding(); err == nil {
				t.Fatal("unsafe composition acquired content proof")
			}
		})
	}
	t.Run("parent ownership", func(t *testing.T) {
		item := seedFileAuthorizationFacts(t, db, 500, "3ds")
		if err := db.Model(&models.MetaNode{}).Where("id = ?", item.NodeID).Update("engine_id", 501).Error; err != nil {
			t.Fatal(err)
		}
		facts, err := NewMetadataQueryService(db).GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
		if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisIncomplete || facts.Boundary != nil {
			t.Fatalf("foreign parent accepted %+v %v", facts, err)
		}
	})
}

func TestFileDataItemAuthorizationFacts(t *testing.T) {
	exerciseFileAuthorizationFacts(t, metatest.OpenMetadataDB(t))
}

func TestDAEFileAuthorizationFactsDecodeURIsExactlyOnce(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	for i, tc := range []struct {
		raw, path string
		state     authorizationfacts.AuthorizationBasisState
	}{
		{"texture%20A.PNG", "models/texture A.PNG", authorizationfacts.AuthorizationBasisComplete},
		{"texture%2520A.PNG", "models/texture%20A.PNG", authorizationfacts.AuthorizationBasisComplete},
		{"texture%2520A.PNG", "models/texture A.PNG", authorizationfacts.AuthorizationBasisIncomplete},
		{"texture%2.PNG", "models/texture.PNG", authorizationfacts.AuthorizationBasisNeedsRefresh},
		{"%2e%2e/outside.PNG", "models/outside.PNG", authorizationfacts.AuthorizationBasisNeedsRefresh},
		{"https://host/texture.PNG", "models/texture.PNG", authorizationfacts.AuthorizationBasisNeedsRefresh},
		{"texture.BMP", "models/texture.BMP", authorizationfacts.AuthorizationBasisNeedsRefresh},
	} {
		item := seedFileAuthorizationFacts(t, db, uint(2900+i), "dae")
		refs := item.Attributes["item"].(map[string]any)["refs"].([]any)
		refs[1].(map[string]any)["path"] = tc.path
		item.Attributes["format_info"].(map[string]any)["dae"].(map[string]any)["texture_refs"] = []string{tc.raw}
		if err := db.Model(&item).Update("attributes", item.Attributes).Error; err != nil {
			t.Fatal(err)
		}
		facts, err := NewMetadataQueryService(db).GetDataItemAuthorizationFacts(t.Context(), 7, item.Fingerprint)
		if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisComplete {
			t.Fatalf("%s: %+v %v", tc.raw, facts, err)
		}
		_, proofErr := facts.ApprovedBinding()
		if (proofErr == nil) != (tc.state == authorizationfacts.AuthorizationBasisComplete) {
			t.Fatal("DAE content proof did not preserve strict URI validation", proofErr)
		}
	}
}

func TestGeoJSONSingleFileAuthorizationFacts(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	item := seedFileAuthorizationFacts(t, db, 55, "geojson")
	item.Attributes["item"] = map[string]any{"layout": "single", "data_type": "table", "format": "geojson"}
	if err := db.Save(&item).Error; err != nil {
		t.Fatal(err)
	}
	facts, err := NewMetadataQueryService(db).GetDataItemAuthorizationFacts(context.Background(), 7, item.Fingerprint)
	if err != nil || facts.BasisState != authorizationfacts.AuthorizationBasisComplete || facts.Boundary.FileComposition == nil || facts.Boundary.FileComposition.Format != "geojson" {
		t.Fatalf("GeoJSON content boundary %+v: %v", facts, err)
	}
}

func TestHDFSSingleFileReadProof(t *testing.T) {
	exerciseHDFSSingleFileReadProof(t, metatest.OpenMetadataDB(t))
}
func exerciseHDFSSingleFileReadProof(t *testing.T, db *gorm.DB) {
	exerciseTableFileReadProof(t, db, "hdfs")
}
func TestFTPSingleFileReadProof(t *testing.T) {
	exerciseTableFileReadProof(t, metatest.OpenMetadataDB(t), "ftp")
}
func exerciseTableFileReadProof(t *testing.T, db *gorm.DB, kind string) {
	for i, format := range []string{"csv", "json", "parquet"} {
		item := seedFileAuthorizationFacts(t, db, uint(330+i), format)
		item.Attributes["item"] = map[string]any{"layout": "single", "data_type": "table", "format": format}
		read := func(want bool) string {
			t.Helper()
			if err := db.Save(&item).Error; err != nil {
				t.Fatal(err)
			}
			facts, err := NewMetadataQueryService(db).GetDataItemAuthorizationFacts(t.Context(), 7, item.Fingerprint)
			if err != nil || facts.Boundary == nil || facts.Boundary.MetadataTarget == nil || (facts.SingleFileRead != nil) != want {
				t.Fatalf("%s read=%v: %+v %v", format, want, facts, err)
			}
			raw, err := json.Marshal(facts)
			var decoded authorizationfacts.AuthorizationFacts
			if err != nil || json.Unmarshal(raw, &decoded) != nil || (decoded.SingleFileRead != nil) != want {
				t.Fatal("inconsistent wire facts", err)
			}
			return *facts.BoundaryHash
		}
		before := read(false)
		var parent models.MetaNode
		if err := db.First(&parent, item.NodeID).Error; err != nil {
			t.Fatal(err)
		}
		scan := func(depth, payload string) {
			t.Helper()
			file := metaitem.StorageFileRef{Name: item.Name, Path: item.FullName, EngineCatalogPath: plugin.FileItemPath(item.EngineID, item.FullName), Size: int64(len(payload))}
			reader := refreshContentReader{engineType: kind, content: map[string][]byte{file.Path: []byte(payload)}}
			result, err := scanprocessor.New(metaRepo.NewScanRepository(db), nil, nil).Process(t.Context(), scanprocessor.FileSingleInput(
				&commonModels.Engine{ID: item.EngineID, EngineType: kind}, 7, &parent, file, metaitem.InferSingleResourceItem(file), "file", file.Name, file.Path, reader, nil, depth))
			if err != nil || result.Item == nil || result.Item.ID != item.ID {
				t.Fatal(kind, "rescan", depth, err)
			}
			item = *result.Item
		}
		scan("basic", "")
		if format == "json" {
			// A suffix identifies a document. Only records identified by a deep scan are tables.
			read(false)
			scan("deep", `[{"id":1},{"id":2}]`)
		}
		storage := item.Attributes["storage"].(map[string]any)
		if read(true) != before {
			t.Fatal("existing metadata identity changed")
		}
		storage["physical_path"] = "other/" + item.Name
		read(false)
		storage["physical_path"] = item.FullName
		item.Attributes["item"].(map[string]any)["refs"] = []map[string]any{{"path": "other/" + item.Name, "role": "main", "required": true, "primary": true}}
		read(false)
	}
}

// A recognized suffix or a completed generic scan cannot stand in for the
// managed GIM inspection, even if the caller can navigate the bucket.
func TestGIMObjectAuthorizationRequiresMatchingScan(t *testing.T) {
	for _, tc := range []struct {
		engine, term, depth string
		want                authorizationfacts.AuthorizationBasisState
	}{
		{"minio", "object", "basic", authorizationfacts.AuthorizationBasisIncomplete},
		{"minio", "object", "deep", authorizationfacts.AuthorizationBasisIncomplete},
		{"minio", "file", "deep", authorizationfacts.AuthorizationBasisUnsupported},
		{"nfs", "object", "deep", authorizationfacts.AuthorizationBasisUnsupported},
		{"rustfs", "object", "deep", authorizationfacts.AuthorizationBasisUnsupported},
	} {
		t.Run(tc.engine+"/"+tc.term+"/"+tc.depth, func(t *testing.T) {
			const name = "models/line.gim"
			item := models.MetaItem{TenantID: 7, EngineID: 71, Name: "line.gim", FullName: name, ItemType: tc.term, ScannedDepth: tc.depth, Attributes: models.JSONMap{
				"item":    map[string]any{"layout": "single", "data_type": "model_3d", "format": "gim"},
				"storage": map[string]any{"physical_path": name, "engine_type": tc.engine},
			}}
			facts := &authorizationfacts.AuthorizationFacts{SchemaVersion: authorizationfacts.AuthorizationFactsSchemaV1, EngineID: 71, ItemType: tc.term, FullName: name, ItemFingerprint: commonModels.GenerateItemFingerprint(71, name), ObservedAt: time.Now()}
			if err := projectFileAuthorizationFacts(nil, item, facts); err != nil || facts.BasisState != tc.want || facts.Boundary != nil {
				t.Fatalf("unexpected GIM projection %+v err=%v", facts, err)
			}
		})
	}
}
