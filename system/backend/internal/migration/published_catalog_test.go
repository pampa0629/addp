package migration

import (
	"database/sql"
	"os"
	"reflect"
	"slices"
	"testing"

	commonauth "github.com/addp/common/authorization"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	"github.com/addp/system/internal/iam"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const manifestRepositoryRoot = "../../../.."

// The observer runs a standalone test binary. Only the public authorization
// manifests and the runtime account are needed after the resumed installation.
func TestOceanBasePublishedCatalog(t *testing.T) {
	root := os.Getenv("ADDP_TEST_OCEANBASE_IAM_MANIFESTS")
	if root == "" {
		t.Skip("requires the disposable OceanBase System installation")
	}
	if os.Getenv("ADDP_DATABASE_DEPLOY_USER") != "" || os.Getenv("ADDP_DATABASE_DEPLOY_PASSWORD") != "" {
		t.Fatal("catalog verification received deployment credentials")
	}
	db, err := bootstrap.OpenPlatformRuntime(database.Config{}, "system", &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if !database.IsOceanBase(db) {
		t.Fatal("catalog verification requires OceanBase")
	}
	assertInstalledMachineCatalog(t, pool)
	assertManifestCatalog(t, pool, "oceanbase", root)
}

// Check the complete active catalog, including roles and permissions never
// present in the immutable installation snapshots.
func assertManifestCatalog(t *testing.T, db *sql.DB, dialect, root string) {
	t.Helper()
	catalog, err := commonauth.LoadRepositoryAuthorizationCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	// The pending query-draft delegation decision predates MySQL IAM 17.
	// Assert the exact states; an unreviewed change in either direction must fail.
	mysqlCatalog := dialect == "mysql" || dialect == "oceanbase"
	if !mysqlCatalog && dialect != "postgres" {
		t.Fatalf("unknown IAM catalog dialect %q", dialect)
	}
	var active []commonauth.PermissionDescriptor
	foundDraft, foundRole := false, false
	for _, p := range catalog.Permissions {
		if p.Status != "active" {
			continue
		}
		if p.Key == "copilot.sql.execute" {
			foundDraft = true
			if !p.Delegable || p.OwnerModule != "copilot" || !slices.Equal(p.AllowedScopeTypes, []string{"tenant"}) {
				t.Fatal("review query.draft.generate catalog contract before changing delegation")
			}
			if mysqlCatalog {
				continue
			}
			p.Delegable = false
		}
		active = append(active, p)
	}
	assertInstalledPermissionDescriptors(t, db, active, true)
	want := make(map[string]commonauth.BuiltinRoleDescriptor)
	for _, role := range catalog.Roles {
		if role.Key == "tenant.ai_user" {
			foundRole = true
			// TestRepositoryPermissionManifests pins all twelve keys.
			if role.RoleType != "tenant_builtin" || !slices.Equal(role.AllowedPrincipalTypes, []string{"user"}) ||
				!slices.Equal(role.AllowedScopeTypes, []string{"tenant"}) || !slices.Contains(role.Permissions, "copilot.sql.execute") {
				t.Fatal("review deferred AI role before changing its permissions")
			}
			if mysqlCatalog {
				continue
			}
		}
		want[role.Key] = role
	}
	if !foundDraft || !foundRole {
		t.Fatal("review the pending query draft catalog difference before removing it")
	}
	rows, err := db.Query(`SELECT role_key,role_type,name_i18n_key,description_i18n_key,
        allowed_scope_types,allowed_principal_types,immutable
        FROM system.roles WHERE tenant_id IS NULL AND status='active'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	actual := make(map[string]commonauth.BuiltinRoleDescriptor)
	for rows.Next() {
		var r commonauth.BuiltinRoleDescriptor
		var scopes, principals iam.DBStringList
		var immutable bool
		if err := rows.Scan(&r.Key, &r.RoleType, &r.NameI18nKey, &r.DescriptionI18nKey, &scopes, &principals, &immutable); err != nil {
			t.Fatal(err)
		}
		if _, duplicate := actual[r.Key]; duplicate || !immutable {
			t.Fatalf("duplicate or mutable builtin role %q", r.Key)
		}
		r.AllowedScopeTypes, r.AllowedPrincipalTypes = scopes, principals
		actual[r.Key] = r
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	bindings, err := db.Query(`SELECT r.role_key,p.permission_key,b.source_type
        FROM system.role_permissions b JOIN system.roles r ON r.id=b.role_id
        JOIN system.permissions p ON p.id=b.permission_id
        WHERE r.tenant_id IS NULL AND r.status='active' AND p.status='active'`)
	if err != nil {
		t.Fatal(err)
	}
	defer bindings.Close()
	n := 0
	for bindings.Next() {
		var key, permission, source string
		if err := bindings.Scan(&key, &permission, &source); err != nil {
			t.Fatal(err)
		}
		if source != "product" {
			t.Errorf("unexpected source %q for %s/%s", source, key, permission)
		}
		r := actual[key]
		r.Permissions = append(r.Permissions, permission)
		actual[key] = r
		n++
	}
	if err := bindings.Err(); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s IAM: %d active permissions expected, %d built-in roles, %d bindings", dialect, len(active), len(actual), n)
	for key, got := range actual {
		slices.Sort(got.Permissions)
		if expected, ok := want[key]; !ok {
			t.Errorf("unexpected active built-in role %q", key)
		} else if !reflect.DeepEqual(expected, got) {
			t.Errorf("different built-in role %q: database=%+v manifest=%+v", key, got, expected)
		}
		delete(want, key)
	}
	for key := range want {
		t.Errorf("missing active built-in role %q", key)
	}
}
