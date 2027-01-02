package migration

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
)

func TestExactNativeObjectGrantsForwardMigrationAgainstPostgres(t *testing.T) {
	t.Run("JPEG single file and object", testJPEGCompositionUpgrade)
	t.Run("HTML main file preserves JPEG", testHTMLCompositionUpgrade)
	t.Run("GIM single model file", testGIMCompositionUpgrade)
	t.Run("GIM single model object", func(t *testing.T) {
		testAuthorizationFactsMigration(t, "000382_gim_object_grants.up.sql", 382, 0, func(db *sql.DB) func() {
			obj := plugin.ObjectItemPath(39, "models", "3d/line.GIM")
			checkSingleFileComposition(t, db, "gim", obj, "model", false, false)
			return func() {
				checkSingleFileComposition(t, db, "gim", obj, "model", false, true)
				checkSingleFileComposition(t, db, "gim", obj, "main", false, false)
				checkSingleFileComposition(t, db, "gim", obj, "model", true, false)
				checkSingleFileComposition(t, db, "gim", plugin.ObjectItemPath(39, "models", "line.gim.txt"), "model", false, false)
				checkSingleFileComposition(t, db, "gim", plugin.FileItemPath(39, "models/line.gim"), "model", false, true)
				for _, format := range []string{"kml", "kmz"} {
					checkSingleFileComposition(t, db, format, plugin.ObjectItemPath(39, "models", "line."+format), "container", false, false)
				}
			}
		})
	})
	testAuthorizationFactsMigration(t, "000297_exact_native_object_grants.up.sql", 297, 0, func(db *sql.DB) func() {
		check := func(target plugin.EngineCatalogPath, mode string, want bool) {
			t.Helper()
			raw, err := json.Marshal(target)
			if err != nil {
				t.Fatal(err)
			}
			var expression string
			if err := db.QueryRow("SELECT pg_get_expr(conbin,conrelid) FROM pg_constraint WHERE conrelid='system.engine_access_grants'::regclass AND conname='source_grant_file_composition'").Scan(&expression); err != nil {
				t.Fatal(err)
			}
			var actual bool
			if err := db.QueryRow("SELECT "+expression+" FROM (SELECT $1::jsonb AS catalog_path,$2::bigint AS engine_id,NULL::jsonb AS file_composition,NULL::jsonb AS metadata_target,$3::text AS approval_mode) g", string(raw), target.EngineID, mode).Scan(&actual); err != nil || actual != want {
				t.Fatalf("exact object constraint want=%v got=%v error=%v", want, actual, err)
			}
		}
		target := plugin.ObjectItemPath(39, "addp-demo", "tables/订单.csv")
		check(target, "independent", false)
		return func() {
			check(target, "independent", true)
			check(target, "catalog", false)
			check(plugin.FileItemPath(39, "tables/订单.csv"), "independent", false)
		}
	})
}

func TestExactNativeObjectGrantsCompositionModesForwardMigrationAgainstPostgres(t *testing.T) {
	testAuthorizationFactsMigration(t, "000298_preserve_file_composition_grant_modes.up.sql", 298, 0, func(db *sql.DB) func() {
		check := func(restored bool) {
			t.Helper()
			var expression string
			if err := db.QueryRow("SELECT pg_get_expr(conbin,conrelid) FROM pg_constraint WHERE conrelid='system.engine_access_grants'::regclass AND conname='source_grant_file_composition'").Scan(&expression); err != nil {
				t.Fatal(err)
			}
			for _, target := range []plugin.EngineCatalogPath{plugin.FileItemPath(39, "images/a.tif"), plugin.ObjectItemPath(39, "images", "a.tif")} {
				composition, err := authorizationfacts.NewScannedFileCompositionBoundary("tiff", "single", []authorizationfacts.FileCompositionRef{{Target: target, Role: "image", Required: true, Primary: true}})
				if err != nil {
					t.Fatal(err)
				}
				rawTarget, _ := json.Marshal(target)
				rawComposition, _ := json.Marshal(composition)
				for _, mode := range []string{"independent", "upload_creation", "task_production", "catalog"} {
					for _, withComposition := range []bool{false, true} {
						var encoded any
						if withComposition {
							encoded = string(rawComposition)
						}
						object := target.Segments[len(target.Segments)-1].Term == plugin.EngineCatalogTermObject
						want := withComposition && (mode == "independent" || restored && (mode == "upload_creation" || mode == "task_production")) || !withComposition && object && mode == "independent"
						var actual bool
						if err := db.QueryRow("SELECT "+expression+" FROM (SELECT $1::jsonb AS catalog_path,39::bigint AS engine_id,$2::jsonb AS file_composition,NULL::jsonb AS metadata_target,$3::text AS approval_mode) g", string(rawTarget), encoded, mode).Scan(&actual); err != nil || actual != want {
							t.Fatalf("restored=%v object=%v mode=%s composition=%v: got=%v want=%v err=%v", restored, object, mode, withComposition, actual, want, err)
						}
					}
				}
			}
		}
		check(false)
		return func() { check(true) }
	})
}

func testJPEGCompositionUpgrade(t *testing.T) {
	testAuthorizationFactsMigration(t, "000356_jpeg_file_composition.up.sql", 356, 0, func(db *sql.DB) func() {
		check := func(target plugin.EngineCatalogPath, role string, extra, want bool) {
			t.Helper()
			checkSingleFileComposition(t, db, "jpeg", target, role, extra, want)
		}
		file := plugin.FileItemPath(39, "images/a.JPG")
		object := plugin.ObjectItemPath(39, "images", "a.jpeg")
		check(file, "image", false, false)
		check(object, "image", false, false)
		return func() {
			check(file, "image", false, true)
			check(object, "image", false, true)
			check(file, "image", true, false)
			check(object, "model", false, false)
			check(plugin.FileItemPath(39, "images/a.jpg.txt"), "image", false, false)
		}
	})
}

func testHTMLCompositionUpgrade(t *testing.T) {
	testAuthorizationFactsMigration(t, "000357_html_file_grants.up.sql", 357, 0, func(db *sql.DB) func() {
		page := plugin.FileItemPath(39, "images/viewer.HTML")
		checkSingleFileComposition(t, db, "html", page, "main", false, false)
		return func() {
			checkSingleFileComposition(t, db, "html", page, "main", false, true)
			checkSingleFileComposition(t, db, "html", page, "image", false, false)
			checkSingleFileComposition(t, db, "html", page, "main", true, false)
			checkSingleFileComposition(t, db, "html", plugin.FileItemPath(39, "images/a.html.txt"), "main", false, false)
			checkSingleFileComposition(t, db, "html", plugin.ObjectItemPath(39, "images", "a.html"), "main", false, false)
			checkSingleFileComposition(t, db, "jpeg", plugin.FileItemPath(39, "images/a.JPG"), "image", false, true)
			checkSingleFileComposition(t, db, "jpeg", plugin.ObjectItemPath(39, "images", "a.jpeg"), "image", false, true)
			checkSingleFileComposition(t, db, "jpeg", page, "image", false, false)
			checkSingleFileComposition(t, db, "jpeg", plugin.FileItemPath(39, "images/a.jpg"), "main", false, false)
			checkSingleFileComposition(t, db, "jpeg", plugin.FileItemPath(39, "images/a.jpg"), "image", true, false)
		}
	})
}

func testGIMCompositionUpgrade(t *testing.T) {
	testAuthorizationFactsMigration(t, "000381_gim_file_grants.up.sql", 381, 0, func(db *sql.DB) func() {
		model := plugin.FileItemPath(39, "models/line.GIM")
		checkSingleFileComposition(t, db, "gim", model, "model", false, false)
		return func() {
			checkSingleFileComposition(t, db, "gim", model, "model", false, true)
			checkSingleFileComposition(t, db, "gim", model, "main", false, false)
			checkSingleFileComposition(t, db, "gim", model, "container", false, false)
			checkSingleFileComposition(t, db, "gim", model, "model", true, false)
			checkSingleFileComposition(t, db, "gim", plugin.FileItemPath(39, "models/line.gim.txt"), "model", false, false)
			checkSingleFileComposition(t, db, "gim", plugin.ObjectItemPath(39, "models", "line.gim"), "model", false, false)
			checkSingleFileComposition(t, db, "html", plugin.FileItemPath(39, "images/viewer.html"), "main", false, true)
			checkSingleFileComposition(t, db, "jpeg", plugin.ObjectItemPath(39, "images", "a.jpeg"), "image", false, true)
		}
	})
}

func checkSingleFileComposition(t *testing.T, db *sql.DB, format string, target plugin.EngineCatalogPath, role string, extra, want bool) {
	t.Helper()
	refs := []authorizationfacts.FileCompositionRef{{Target: target, Role: role, Primary: true, Required: true}}
	if extra {
		refs = append(refs, authorizationfacts.FileCompositionRef{Target: plugin.FileItemPath(39, "images/a.jgw"), Role: "world_file"})
	}
	raw, err := json.Marshal(authorizationfacts.FileCompositionBoundary{Format: format, Refs: refs})
	if err != nil {
		t.Fatal(err)
	}
	path, err := json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	var got bool
	if err := db.QueryRow("SELECT system.valid_source_file_composition($1::jsonb,$2::jsonb,39) IS TRUE", string(raw), string(path)).Scan(&got); err != nil || got != want {
		t.Fatalf("%s %s role=%s extra=%v valid=%t want=%t: %v", format, target.StringPath(), role, extra, got, want, err)
	}
}
