package migration

import (
	"os"
	"testing"

	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
)

func TestPrepareOceanBaseTenantRoleRevocationFixture(t *testing.T) {
	if os.Getenv("ADDP_TEST_OCEANBASE_TENANT_REVOKE_FIXTURE") != "1" {
		t.Skip("requires the disposable OceanBase tenant role revocation fixture")
	}
	if os.Getenv("ADDP_DATABASE_RUNTIME_USER") != "" || os.Getenv("ADDP_DATABASE_RUNTIME_PASSWORD") != "" {
		t.Fatal("deployment fixture received runtime credentials")
	}
	db, err := bootstrap.OpenPlatformInstallation(database.Config{}, "system")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if !database.IsOceanBase(db) {
		t.Fatal("tenant role revocation fixture requires OceanBase")
	}
	db = db.WithContext(t.Context())
	for _, file := range []string{
		"001_principals.sql", "005_tenants.sql", "006_tenant_memberships.sql", "017_roles.sql",
		"018_role_assignments.sql", "028_role_assignments_before_update.sql", "030_role_assignments_after_update.sql",
	} {
		ddl, err := mysqlIAMFoundationSQL.ReadFile("mysql_iam/" + file)
		if err != nil {
			t.Fatal(err)
		}
		statement, err := database.RenderMySQLDDL(db, string(ddl))
		if err != nil {
			t.Fatalf("render fixture %s: %v", file, err)
		}
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("install fixture %s: %v", file, err)
		}
		t.Logf("installed prerequisite %s", file)
	}
	for _, statement := range []string{
		`INSERT INTO principals(id,principal_type) VALUES (10,'user'),(11,'user'),(20,'user'),(21,'user'),(30,'user'),(31,'user')`,
		`INSERT INTO tenants(id,code,name,description,initialized_at,initialized_by_principal_id) VALUES
			(1,'first','First','',CURRENT_TIMESTAMP(6),10),(2,'second','Second','',CURRENT_TIMESTAMP(6),20),
			(3,'third','Third','',CURRENT_TIMESTAMP(6),30)`,
		`INSERT INTO tenant_memberships(id,tenant_id,principal_id,source_type,joined_at) VALUES
			(1,1,10,'bootstrap',CURRENT_TIMESTAMP(6)),(2,1,11,'bootstrap',CURRENT_TIMESTAMP(6)),
			(3,2,20,'bootstrap',CURRENT_TIMESTAMP(6)),(4,2,21,'bootstrap',CURRENT_TIMESTAMP(6)),
			(5,3,30,'bootstrap',CURRENT_TIMESTAMP(6)),(6,3,31,'bootstrap',CURRENT_TIMESTAMP(6))`,
		`INSERT INTO roles(id,role_key,name_i18n_key,description_i18n_key,role_type,allowed_scope_types,allowed_principal_types,immutable)
			VALUES (1,'tenant.administrator','test.name','test.description','tenant_builtin',JSON_ARRAY('tenant'),JSON_ARRAY('user'),1)`,
		`INSERT INTO role_assignments(id,principal_id,role_id,scope_type,tenant_id,source_type) VALUES
			(1,10,1,'tenant',1,'bootstrap'),(2,11,1,'tenant',1,'bootstrap'),(3,20,1,'tenant',2,'bootstrap'),
			(4,21,1,'tenant',2,'bootstrap'),(5,30,1,'tenant',3,'bootstrap'),(6,31,1,'tenant',3,'bootstrap')`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Log("prepared three tenants with two administrator assignments each")
}
