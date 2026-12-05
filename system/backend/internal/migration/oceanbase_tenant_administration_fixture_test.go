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
	install := func(files ...string) {
		t.Helper()
		for _, file := range files {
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
		}
	}
	install("001_principals.sql", "005_tenants.sql", "006_tenant_memberships.sql", "017_roles.sql",
		"018_role_assignments.sql", "010_tenant_memberships_after_update.sql",
		"028_role_assignments_before_update.sql", "030_role_assignments_after_update.sql",
		"032_service_principals.sql", "007_tenants_updated_at.sql", "112_iam_bootstrap_state.sql")
	principalTriggers, err := prepareOceanBaseIAMPrincipalLocks(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, trigger := range principalTriggers {
		if err := db.Exec(trigger).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, statement := range []string{
		`INSERT INTO principals(id,principal_type) VALUES (10,'user'),(11,'user'),(20,'user'),(21,'user'),(30,'user'),(31,'user'),
			(40,'user'),(41,'user'),(50,'user'),(51,'user'),(60,'user'),(61,'user'),(70,'service_principal')`,
		`INSERT INTO tenants(id,code,name,description,initialized_at,initialized_by_principal_id) VALUES
			(1,'first','First','',CURRENT_TIMESTAMP(6),10),(2,'second','Second','',CURRENT_TIMESTAMP(6),20),
			(3,'third','Third','',CURRENT_TIMESTAMP(6),30),
			(4,'fourth','Fourth','',CURRENT_TIMESTAMP(6),40),(5,'fifth','Fifth','',CURRENT_TIMESTAMP(6),50),
			(6,'sixth','Sixth','',CURRENT_TIMESTAMP(6),60),(7,'seventh','Seventh','',CURRENT_TIMESTAMP(6),60)`,
		`INSERT INTO tenant_memberships(id,tenant_id,principal_id,source_type,joined_at) VALUES
			(1,1,10,'bootstrap',CURRENT_TIMESTAMP(6)),(2,1,11,'bootstrap',CURRENT_TIMESTAMP(6)),
			(3,2,20,'bootstrap',CURRENT_TIMESTAMP(6)),(4,2,21,'bootstrap',CURRENT_TIMESTAMP(6)),
			(5,3,30,'bootstrap',CURRENT_TIMESTAMP(6)),(6,3,31,'bootstrap',CURRENT_TIMESTAMP(6)),
			(7,4,40,'bootstrap',CURRENT_TIMESTAMP(6)),(8,4,41,'bootstrap',CURRENT_TIMESTAMP(6)),
			(9,5,50,'bootstrap',CURRENT_TIMESTAMP(6)),(10,5,51,'bootstrap',CURRENT_TIMESTAMP(6)),
			(11,6,60,'bootstrap',CURRENT_TIMESTAMP(6)),(12,6,61,'bootstrap',CURRENT_TIMESTAMP(6)),
			(13,7,60,'bootstrap',CURRENT_TIMESTAMP(6)),(14,7,61,'bootstrap',CURRENT_TIMESTAMP(6)),
			(15,1,70,'bootstrap',CURRENT_TIMESTAMP(6))`,
		`INSERT INTO roles(id,role_key,name_i18n_key,description_i18n_key,role_type,allowed_scope_types,allowed_principal_types,immutable)
			VALUES (1,'tenant.administrator','test.name','test.description','tenant_builtin',JSON_ARRAY('tenant'),JSON_ARRAY('user'),1)`,
		`INSERT INTO role_assignments(id,principal_id,role_id,scope_type,tenant_id,source_type) VALUES
			(1,10,1,'tenant',1,'bootstrap'),(2,11,1,'tenant',1,'bootstrap'),(3,20,1,'tenant',2,'bootstrap'),
			(4,21,1,'tenant',2,'bootstrap'),(5,30,1,'tenant',3,'bootstrap'),(6,31,1,'tenant',3,'bootstrap'),
			(7,40,1,'tenant',4,'bootstrap'),(8,41,1,'tenant',4,'bootstrap'),
			(9,50,1,'tenant',5,'bootstrap'),(10,51,1,'tenant',5,'bootstrap'),
			(11,60,1,'tenant',6,'bootstrap'),(12,61,1,'tenant',6,'bootstrap'),
			(13,60,1,'tenant',7,'bootstrap'),(14,61,1,'tenant',7,'bootstrap')`,
		`UPDATE tenant_memberships SET status='suspended' WHERE id=14`,
		`INSERT INTO service_principals(id,name,description,owner_scope,owner_tenant_id,created_by_principal_id)
			VALUES (70,'OAuth Fixture','','tenant',1,10)`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	install("019_require_tenant_administrator.sql", "020_tenants_require_administrator_after_insert.sql",
		"021_tenants_require_administrator_after_update.sql", "026_roles_require_tenant_administrator.sql",
		"037_validate_oauth_service_client.sql")
	t.Log("prepared tenant administrator and OAuth validation fixtures")
}
