package migration

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
)

func TestGitNativeFileGrantsForwardMigrationAgainstPostgres(t *testing.T) {
	testAuthorizationFactsMigration(t, "000372_git_native_file_grants.up.sql", 372, 0, func(db *sql.DB) func() {
		target := gitplugin.FilePath(
			gitplugin.RefPath(49, []string{"pampa0629"}, "gischain", gitplugin.KindBranch, "feature/api"),
			"docs/README.md",
		)
		binding, err := authorizationfacts.NativeCandidateBinding(target)
		if err != nil {
			t.Fatal(err)
		}
		// Exercise the historical constraint with its original flat identity.
		binding.ItemFingerprint, binding.BoundaryHash = binding.PreviousGitIdentity()
		raw, err := json.Marshal(target)
		if err != nil {
			t.Fatal(err)
		}
		return func() {
			var valid bool
			if err := db.QueryRow(`SELECT system.valid_source_git_file_path($1::jsonb,49)`, string(raw)).Scan(&valid); err != nil || !valid {
				t.Fatalf("Git file path valid=%t err=%v", valid, err)
			}
			if err := db.QueryRow(`SELECT system.valid_source_single_identity($1::jsonb,49,$2)`, string(raw), binding.ItemFingerprint).Scan(&valid); err != nil || !valid {
				t.Fatalf("Git file identity valid=%t err=%v", valid, err)
			}

			invalid := target
			invalid.Segments = append([]plugin.EngineCatalogSegment(nil), target.Segments...)
			invalid.Segments[len(invalid.Segments)-1].Term = "directory"
			invalid.Segments[len(invalid.Segments)-1].Kind = "directory"
			bad, _ := json.Marshal(invalid)
			if err := db.QueryRow(`SELECT system.valid_source_git_file_path($1::jsonb,49)`, string(bad)).Scan(&valid); err != nil || valid {
				t.Fatalf("Git directory leaf valid=%t err=%v", valid, err)
			}

			constraint := func(name, action, mode string, composition any, target plugin.EngineCatalogPath, targetBinding authorizationfacts.Binding) bool {
				t.Helper()
				encodedTarget, err := json.Marshal(target)
				if err != nil {
					t.Fatal(err)
				}
				var expression string
				if err := db.QueryRow(`SELECT pg_get_expr(conbin,conrelid) FROM pg_constraint WHERE conrelid='system.engine_access_grants'::regclass AND conname=$1`, name).Scan(&expression); err != nil {
					t.Fatal(err)
				}
				query := "SELECT " + expression + " FROM (SELECT $1::jsonb AS catalog_path,49::bigint AS engine_id,$2::text AS item_fingerprint,$3::text AS boundary_hash,NULL::boolean AS node_recursive,NULL::jsonb AS metadata_target,$4::jsonb AS file_composition,NULL::jsonb AS scope_boundary,$5::text AS approval_mode,$6::text AS action) g"
				var got bool
				if err := db.QueryRow(query, string(encodedTarget), targetBinding.ItemFingerprint, targetBinding.BoundaryHash, composition, mode, action).Scan(&got); err != nil {
					t.Fatal(err)
				}
				return got
			}
			// Migration 372 introduced the Git identity predicate. Migration 373
			// repairs the constraint branch order that selects it for Git paths.
			if constraint("source_grant_identity", "metadata_read", "independent", nil, target, binding) {
				t.Fatal("Git metadata grant passed source_grant_identity")
			}
			if constraint("source_grant_identity", "read", "catalog", nil, target, binding) {
				t.Fatal("Git catalog grant passed source_grant_identity")
			}
			if !constraint("source_grant_file_composition", "read", "independent", nil, target, binding) {
				t.Fatal("Git native read grant failed source_grant_file_composition")
			}
			if constraint("source_grant_file_composition", "read", "independent", `{"format":"html"}`, target, binding) {
				t.Fatal("Git native file composition was accepted")
			}
			object := plugin.ObjectItemPath(49, "addp-demo", "tables/orders.csv")
			objectBinding, err := authorizationfacts.NativeCandidateBinding(object)
			if err != nil {
				t.Fatal(err)
			}
			if !constraint("source_grant_file_composition", "read", "independent", nil, object, objectBinding) {
				t.Fatal("existing native object grant compatibility was lost")
			}
		}
	})
}

func TestGitNativeFileGrantIdentityOrderMigration(t *testing.T) {
	target := gitplugin.FilePath(
		gitplugin.RefPath(49, []string{"pampa0629"}, "gischain", gitplugin.KindBranch, "main"),
		"README.md",
	)
	binding, err := authorizationfacts.NativeCandidateBinding(target)
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the historical constraint with its original flat identity.
	binding.ItemFingerprint, binding.BoundaryHash = binding.PreviousGitIdentity()
	raw, err := json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	testAuthorizationFactsMigration(t, "000373_git_native_file_grant_identity_order.up.sql", 373, 0, func(db *sql.DB) func() {
		return func() {
			var valid bool
			if err := db.QueryRow(`SELECT system.valid_source_git_file_path($1::jsonb,49)`, string(raw)).Scan(&valid); err != nil || !valid {
				t.Fatalf("Git file path valid=%t err=%v", valid, err)
			}
			var expression string
			if err := db.QueryRow(`SELECT pg_get_expr(conbin,conrelid) FROM pg_constraint WHERE conrelid='system.engine_access_grants'::regclass AND conname='source_grant_identity'`).Scan(&expression); err != nil {
				t.Fatal(err)
			}
			query := "SELECT " + expression + " FROM (SELECT $1::jsonb AS catalog_path,49::bigint AS engine_id,$2::text AS item_fingerprint,$3::text AS boundary_hash,NULL::boolean AS node_recursive,NULL::jsonb AS metadata_target,NULL::jsonb AS file_composition,NULL::jsonb AS scope_boundary,$4::text AS approval_mode,$5::text AS action) g"
			if err := db.QueryRow(query, string(raw), binding.ItemFingerprint, binding.BoundaryHash, "independent", "read").Scan(&valid); err != nil || !valid {
				t.Fatalf("Git native source_grant_identity valid=%t err=%v", valid, err)
			}
		}
	})
}
