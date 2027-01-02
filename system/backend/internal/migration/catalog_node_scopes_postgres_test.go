package migration

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	"github.com/addp/common/models"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

func TestCatalogNodeScopesForwardMigrationAgainstPostgres(t *testing.T) {
	t.Run("Git ref identity", testGitRefIdentityMigration)
	t.Run("Git read version scope", testGitVersionScopeMigration)
	testAuthorizationFactsMigration(t, "000312_business_node_profiles.up.sql", 312, 0, func(db *sql.DB) func() {
		owner, tenant := seedInitializedMigrationTenant(t, db, "business-nodes", "Business nodes")
		type grantActor struct {
			membership int64
			version    int64
		}
		readActor := func() grantActor {
			t.Helper()
			var actor grantActor
			if err := db.QueryRow(`SELECT m.id,p.authorization_version FROM system.tenant_memberships m
                JOIN system.principals p ON p.id=m.principal_id WHERE m.principal_id=$1 AND m.tenant_id=$2`, owner, tenant).Scan(&actor.membership, &actor.version); err != nil {
				t.Fatal(err)
			}
			return actor
		}
		beforeUpgrade := readActor()
		engines := map[string]uint{}
		for _, kind := range []string{"gaussdb", "ftp", "rustfs", "iceberg_rest", "git", "nfs"} {
			var id uint
			if err := db.QueryRow(`INSERT INTO system.engines(tenant_id,name,engine_type,connection_info,identity_key,lifecycle_state,is_builtin)
				VALUES($1,$2,$3,'{}','{"host":"fixture.invalid"}','active',false) RETURNING id`, tenant, "Business node "+kind, kind).Scan(&id); err != nil {
				t.Fatal(err)
			}
			engines[kind] = id
		}
		check := func(actor grantActor, path plugin.EngineCatalogPath, recursive bool, action, wantConstraint string) {
			t.Helper()
			raw, err := json.Marshal(path)
			if err != nil {
				t.Fatal(err)
			}
			_, err = db.Exec(`INSERT INTO system.engine_access_grants(request_id,approval_mode,tenant_id,engine_id,catalog_path,item_fingerprint,boundary_hash,node_recursive,recipient_type,recipient_id,action,expiry_mode,operator_principal_id,operator_membership_id,operator_authorization_version,reason)
				VALUES($1,'independent',$2,$3,$4::jsonb,'','',$5,'user',$6,$7,'until_revoked',$6,$8,$9,'Business node profile fixture')`, uuid.New(), tenant, path.EngineID, string(raw), recursive, owner, action, actor.membership, actor.version)
			if wantConstraint == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var violation *pq.Error
			if !errors.As(err, &violation) || violation.Code != "23514" || violation.Constraint != wantConstraint {
				t.Fatalf("expected constraint %s for %v, got %v", wantConstraint, path, err)
			}
		}
		gaussRoot := plugin.EngineCatalogRootPath(plugin.TabularCatalogModel(plugin.EngineCatalogTermSchema), engines["gaussdb"])
		roots := []plugin.EngineCatalogPath{gaussRoot, plugin.FileRootPath(engines["ftp"]), plugin.ObjectRootPath(engines["rustfs"])}
		for _, root := range roots {
			check(beforeUpgrade, root, true, "read", "source_grant_node_engine")
		}
		return func() {
			check(beforeUpgrade, plugin.FileDirectoryPath(engines["ftp"], "existing"), false, "read", "")
			grants := func(before359 bool) string {
				t.Helper()
				var snapshot string
				// v359 adds nullable provenance and v378 adds current-only access.
				// Require both exact defaults and all original column values.
				row := "to_jsonb(g)"
				if before359 {
					row += " || jsonb_build_object('creator_origin_id', NULL, 'version_scope', 'current')"
				}
				if err := db.QueryRow(`SELECT jsonb_agg(`+row+` ORDER BY request_id)::text
					FROM system.engine_access_grants g WHERE tenant_id=$1`, tenant).Scan(&snapshot); err != nil {
					t.Fatal(err)
				}
				return snapshot
			}
			checkOriginal := func() {
				t.Helper()
				var name, digest string
				if err := db.QueryRow(`SELECT filename,sha256 FROM system.schema_migration_checksums WHERE version=312`).Scan(&name, &digest); err != nil {
					t.Fatal(err)
				}
				if name != "000312_business_node_profiles.up.sql" || digest != "682c2350b4177d2270bb52887aebcc900e25a840807edea2a4556d54fcaac3a8" {
					t.Fatalf("unexpected deployed migration: %s %s", name, digest)
				}
			}
			ledger := func() string {
				t.Helper()
				var snapshot string
				if err := db.QueryRow(`SELECT jsonb_agg(to_jsonb(c) ORDER BY version)::text
                    FROM system.schema_migration_checksums c`).Scan(&snapshot); err != nil {
					t.Fatal(err)
				}
				return snapshot
			}
			checkOriginal()
			saved := grants(true)
			runner := NewRunner(os.Getenv("ADDP_SYSTEM_POSTGRES_TEST_DSN"))
			var current grantActor
			var applied string
			for pass := range 2 {
				if err := runner.Run(t.Context()); err != nil {
					t.Fatal(err)
				}
				checkOriginal()
				if grants(false) != saved {
					t.Fatal("migration changed existing Grants")
				}
				if pass == 0 {
					current = readActor()
					applied = ledger()
					if current.membership != beforeUpgrade.membership || current.version <= beforeUpgrade.version {
						t.Fatalf("expected role changes to advance the same actor: before=%+v after=%+v", beforeUpgrade, current)
					}
				} else if readActor() != current || ledger() != applied {
					t.Fatal("migration replay changed actor identity or the migration ledger")
				}
			}
			check(beforeUpgrade, plugin.FileDirectoryPath(engines["ftp"], "stale"), false, "read", "engine_access_grant_actor")
			if grants(false) != saved {
				t.Fatal("rejected stale actor changed existing Grants")
			}
			// Git and FileGDB share the exact identity predicate. Only a whole
			// .gdb path with its own fingerprint may qualify as a directory item.
			for _, name := range []string{"data.gdb", "ordinary"} {
				path := plugin.FileDirectoryPath(engines["nfs"], name)
				raw, err := json.Marshal(path)
				if err != nil {
					t.Fatal(err)
				}
				var own, other bool
				if err := db.QueryRow(`SELECT system.valid_source_single_identity($1::jsonb,$2,$3),
					system.valid_source_single_identity($1::jsonb,$2,$4)`, string(raw), path.EngineID,
					models.GenerateItemFingerprint(path.EngineID, path.StringPath()), models.GenerateItemFingerprint(path.EngineID, "other.gdb")).Scan(&own, &other); err != nil || own != (name == "data.gdb") || other {
					t.Fatalf("directory identity %s: own=%v other=%v err=%v", name, own, other, err)
				}
			}
			gitID := engines["git"]
			ns := []string{"group"}
			repository := gitplugin.RepositoryPath(gitID, ns, "project")
			ref := gitplugin.RefPath(gitID, ns, "project", gitplugin.KindBranch, "feature/api")
			file := gitplugin.FilePath(ref, "README.md")
			dir := gitplugin.DirectoryPath(ref, "docs")
			nestedFile := gitplugin.FilePath(dir, "README.md")
			check(current, repository, true, "read", "")
			check(current, dir, false, "metadata_read", "")
			check(current, dir, false, "create", "source_grant_node_engine")
			check(current, file, true, "read", "source_grant_identity")
			check(current, gitplugin.DirectoryPath(repository, "docs"), true, "read", "source_grant_identity")
			check(current, gitplugin.RepositoryPath(gitID, ns, "a/b"), true, "read", "source_grant_identity")
			check(current, gitplugin.RefPath(gitID, ns, "project", "unknown", "main"), true, "read", "source_grant_identity")
			assertNodeCoverage(t, db, gitplugin.RootPath(gitID), file, true, true)
			assertNodeCoverage(t, db, gitplugin.NamespacePath(gitID, ns), file, true, true)
			assertNodeCoverage(t, db, repository, file, false, false)
			assertNodeCoverage(t, db, repository, file, true, true)
			assertNodeCoverage(t, db, ref, file, false, true)
			assertNodeCoverage(t, db, ref, nestedFile, false, false)
			assertNodeCoverage(t, db, dir, nestedFile, false, true)
			assertNodeCoverage(t, db, repository, dir, true, false)
			assertNodeCoverage(t, db, repository, gitplugin.FilePath(repository, "README.md"), true, false)
			assertNodeCoverage(t, db, gitplugin.RefPath(gitID, ns, "project", gitplugin.KindTag, "feature/api"), file, true, false)
			assertNodeCoverage(t, db, gitplugin.RepositoryPath(gitID+1, ns, "project"), file, true, false)

			iceberg := engines["iceberg_rest"]
			roots = append(roots, plugin.EngineCatalogRootPath(plugin.IcebergCatalogModel(), iceberg))
			parent := plugin.TabularNamespacePath(iceberg, "namespace", "a")
			nested := plugin.TabularNamespacePath(iceberg, "namespace", "a")
			nested.Segments = append(nested.Segments, plugin.EngineCatalogSegment{Term: "namespace", Kind: "namespace", Name: "b"})
			mixed := plugin.TabularNamespacePath(iceberg, "namespace", "a")
			mixed.Segments = append(mixed.Segments, plugin.EngineCatalogSegment{Term: "schema", Kind: "namespace", Name: "b"})
			check(current, mixed, true, "read", "source_grant_identity")
			table := nested
			table.Segments = append(table.Segments, plugin.EngineCatalogSegment{Term: "table", Kind: "table", Name: "events"})
			for _, test := range []struct {
				scope           plugin.EngineCatalogPath
				recursive, want bool
			}{
				{parent, false, false}, {parent, true, true}, {nested, false, true},
				{plugin.TabularNamespacePath(iceberg, "namespace", "a.b"), true, false},
			} {
				assertNodeCoverage(t, db, test.scope, table, test.recursive, test.want)
			}
			nodes := []plugin.EngineCatalogPath{
				nested,
				plugin.TabularNamespacePath(engines["gaussdb"], "schema", "sales"),
				plugin.FileDirectoryPath(engines["ftp"], "samples"),
				plugin.ObjectDirectoryPath(engines["rustfs"], "data", ""),
				plugin.ObjectDirectoryPath(engines["rustfs"], "data", "samples"),
			}
			for _, action := range []string{"metadata_read", "read"} {
				for _, root := range roots {
					check(current, root, true, action, "")
				}
				for _, node := range nodes {
					check(current, node, false, action, "")
				}
			}
			check(current, plugin.ObjectRootPath(engines["rustfs"]), false, "read", "source_grant_node_engine")
		}
	})
}

func TestCatalogDatabaseNamespaceForwardMigrationAgainstPostgres(t *testing.T) {
	testAuthorizationFactsMigration(t, "000315_catalog_database_namespace.up.sql", 315, 0, func(db *sql.DB) func() {
		const engine = 9
		namespace := plugin.TabularNamespacePath(engine, "database", "sales")
		root := plugin.EngineCatalogRootPath(plugin.TabularCatalogModel("database"), engine)
		item := plugin.TabularItemPath(engine, "database", "sales", "orders")
		check := func(scope, target plugin.EngineCatalogPath, recursive, want bool) {
			t.Helper()
			assertNodeCoverage(t, db, scope, target, recursive, want)
		}
		check(namespace, item, false, false)
		return func() {
			check(namespace, item, false, true)
			check(root, item, true, true)
			check(root, item, false, false)
			check(namespace, plugin.TabularItemPath(engine, "database", "sales_archive", "orders"), true, false)
			check(namespace, plugin.TabularItemPath(engine, "schema", "sales", "orders"), true, false)
			check(namespace, plugin.TabularItemPath(engine+1, "database", "sales", "orders"), true, false)
		}
	})
}

func assertNodeCoverage(t *testing.T, db *sql.DB, scope, target plugin.EngineCatalogPath, recursive, want bool) {
	t.Helper()
	path, err := json.Marshal(scope)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	var covered bool
	if err := db.QueryRow("SELECT system.source_node_covers($1::jsonb,$2,$3::jsonb)", string(path), recursive, string(leaf)).Scan(&covered); err != nil || covered != want {
		t.Fatalf("scope %v recursive=%t target %v: got %t, want %t, err=%v", scope, recursive, target, covered, want, err)
	}
}

func gitMigrationFileGrant(t *testing.T, db *sql.DB) (uint, func(string, string) authorizationfacts.Binding, func(uuid.UUID, authorizationfacts.Binding) error) {
	t.Helper()
	owner, tenant := seedInitializedMigrationTenant(t, db, "git-ref", "Git ref")
	var id uint
	if err := db.QueryRow(`INSERT INTO system.engines(tenant_id,name,engine_type,connection_info,identity_key,lifecycle_state,is_builtin) VALUES($1,'Git fixture','git','{}','{"host":"fixture.invalid"}','active',false) RETURNING id`, tenant).Scan(&id); err != nil {
		t.Fatal(err)
	}
	target := func(kind, name string) authorizationfacts.Binding {
		b, err := authorizationfacts.NativeCandidateBinding(gitplugin.FilePath(gitplugin.RefPath(id, []string{"team"}, "repo", kind, name), "doc/seed.md"))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	issue := func(request uuid.UUID, b authorizationfacts.Binding) error {
		raw, err := json.Marshal(b.NativeTarget)
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.Exec(`INSERT INTO system.engine_access_grants(request_id,approval_mode,tenant_id,engine_id,catalog_path,item_fingerprint,boundary_hash,recipient_type,recipient_id,action,expiry_mode,operator_principal_id,operator_membership_id,operator_authorization_version,reason)
 SELECT $1,'independent',$2,$3,$4::jsonb,$5,$6,'user',$7,'read','until_revoked',$7,m.id,p.authorization_version,'Git migration fixture'
 FROM system.tenant_memberships m JOIN system.principals p ON p.id=m.principal_id WHERE m.principal_id=$7 AND m.tenant_id=$2`, request, tenant, id, string(raw), b.ItemFingerprint, b.BoundaryHash, owner)
		return err
	}
	return id, target, issue
}

func testGitVersionScopeMigration(t *testing.T) {
	testAuthorizationFactsMigration(t, "000378_git_read_version_scope.up.sql", 378, 0, func(db *sql.DB) func() {
		_, target, issue := gitMigrationFileGrant(t, db)
		request := uuid.New()
		original := target("branch", "feature/api")
		if err := issue(request, original); err != nil {
			t.Fatal(err)
		}
		return func() {
			var scope, fp, hash string
			if err := db.QueryRow("SELECT version_scope,item_fingerprint,boundary_hash FROM system.engine_access_grants WHERE request_id=$1", request).Scan(&scope, &fp, &hash); err != nil || scope != "current" || fp != original.ItemFingerprint || hash != original.BoundaryHash {
				t.Fatal("old grant changed", scope, err)
			}
		}
	})
}

func testGitRefIdentityMigration(t *testing.T) {
	testAuthorizationFactsMigration(t, "000375_git_ref_identity.up.sql", 375, 0, func(db *sql.DB) func() {
		id, target, issue := gitMigrationFileGrant(t, db)
		old := target("branch", "feature/api%2Fv1")
		old.ItemFingerprint, old.BoundaryHash = old.PreviousGitIdentity()
		request := uuid.New()
		if err := issue(request, old); err != nil {
			t.Fatal(err)
		}
		return func() {
			raw, _ := json.Marshal(old.NativeTarget)
			var intact bool
			if err := db.QueryRow(`SELECT item_fingerprint=$1 AND boundary_hash=$2 AND catalog_path=$3::jsonb FROM system.engine_access_grants WHERE request_id=$4`, old.ItemFingerprint, old.BoundaryHash, string(raw), request).Scan(&intact); err != nil || !intact {
				t.Fatal("history changed", err)
			}
			var pg *pq.Error
			if err := issue(uuid.New(), old); !errors.As(err, &pg) || pg.Constraint != "source_grant_identity" {
				t.Fatal("old identity accepted", err)
			}
			for _, b := range []authorizationfacts.Binding{target("branch", "feature/api%2Fv1"), target("tag", "feature/api%2Fv1"), target("commit", "0123456789012345678901234567890123456789")} {
				raw, _ := json.Marshal(b.NativeTarget)
				var fp string
				if err := db.QueryRow("SELECT system.git_file_fingerprint($1::jsonb,$2)", string(raw), id).Scan(&fp); err != nil || fp != b.ItemFingerprint {
					t.Fatal("inconsistent Git fingerprint", err)
				}
				err := issue(uuid.New(), b)
				if b.NativeTarget.Segments[3].Kind == "branch" {
					if !errors.As(err, &pg) || pg.Constraint != "engine_access_grant_relation_exists" {
						t.Fatal("duplicate historical grant not blocked", err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
			}
		}
	})
}
