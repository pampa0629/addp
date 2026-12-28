package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	authmiddleware "github.com/addp/common/middleware/auth"
	"github.com/addp/common/schema"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
	"github.com/addp/service/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestTileServiceGlobalNameAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("SERVICE_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("requires Service PostgreSQL gate")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx := db.Begin()
	defer tx.Rollback()
	if err := schema.InitializeCommon(tx); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"DROP SCHEMA IF EXISTS service CASCADE", "CREATE SCHEMA service",
		"CREATE TABLE service.startup_schema_revision(singleton boolean PRIMARY KEY, version bigint NOT NULL)",
		"INSERT INTO service.startup_schema_revision VALUES (true, 1)",
	} {
		if err := tx.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.AutoMigrate(&models.TileService{}, &models.TileServiceLayer{}); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"ALTER TABLE service.tile_services ADD COLUMN public_access boolean NOT NULL DEFAULT true",
		"DROP INDEX service.unique_tile_service_name",
		"ALTER TABLE service.tile_services ADD CONSTRAINT unique_tile_service_name UNIQUE (tenant_id, service_name)",
		`INSERT INTO service.tile_services(tenant_id,service_name,title,protocols,created_by) VALUES
         (7,'roads','Original','{}',1),(8,'roads','Duplicate','{}',2)`,
	} {
		if err := tx.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	prepare := func() error { return repository.PrepareDatabase(tx, service.ValidateQueryConsumerContract) }
	if err := prepare(); err == nil {
		t.Fatal("upgrade accepted duplicate names")
	}
	if err := schema.Require(tx, "service", 1); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := tx.Model(&models.TileService{}).Where("service_name = ?", "roads").Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("old rows = %d, err=%v", count, err)
	}
	if err := tx.Exec("DELETE FROM service.tile_services WHERE tenant_id = 8").Error; err != nil {
		t.Fatal(err)
	}
	if err := prepare(); err != nil {
		t.Fatal(err)
	}
	if err := tx.Raw("SELECT count(*) FROM information_schema.columns WHERE table_schema = 'service' AND table_name = 'tile_services' AND column_name = 'public_access'").Scan(&count).Error; err != nil || count != 0 {
		t.Fatalf("legacy tile access column count = %d, err=%v", count, err)
	}
	// A rejected INSERT aborts its enclosing PostgreSQL transaction. Roll that
	// request back to a savepoint to inspect the winner in the test transaction.
	rollback := errors.New("roll back request")
	err = tx.Transaction(func(requestDB *gorm.DB) error {
		svc, _ := nativeTileTestService(t, requestDB)
		h := NewTileServiceHandler(svc)
		r := gin.New()
		r.POST("/tile", func(c *gin.Context) {
			if err := authmiddleware.SetAuthContextForGin(c, testTenantUserAuthContext(t, 8)); err != nil {
				t.Fatal(err)
			}
			h.CreateTileService(c)
		})
		req := httptest.NewRequest(http.MethodPost, "/tile", strings.NewReader(`{"serving_engine_id":72,"service_name":"roads","title":"New","first_layer":{"layer_name":"new","title":"New","layer_type":"dynamic","layer_config":{"source":{"engine_id":1,"schema":"s","table":"t","geometry_column":"geom","srid":3857}}}}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusConflict {
			t.Fatalf("duplicate create = %d, body=%s", w.Code, w.Body.String())
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	winner, err := repository.NewTileServiceRepository(tx).GetServiceForConsumption("roads")
	if err != nil || winner.TenantID != 7 || winner.Title != "Original" || len(winner.Layers) != 0 {
		t.Fatalf("original service changed: %+v, err=%v", winner, err)
	}

	t.Run("maintenance-ownership-and-reads", func(t *testing.T) {
		// Reconstruct the three previous installations inside the disposable
		// schema transaction. Each upgrade must preserve the prior owner's data.
		exec := func(stmt string) {
			t.Helper()
			if err := tx.Exec(stmt).Error; err != nil {
				t.Fatal(err)
			}
		}
		exec("DROP SCHEMA service CASCADE")
		check := func() {
			t.Helper()
			if err := prepare(); err != nil {
				t.Fatal(err)
			}
			if err := schema.Require(tx, "service", repository.SchemaVersion); err != nil {
				t.Fatal(err)
			}
			var n int64
			if err := tx.Model(&models.ProtectionRead{}).Count(&n).Error; err != nil || n != 0 {
				t.Fatalf("read registry %d: %v", n, err)
			}
			if !tx.Migrator().HasTable(&models.QueryDraft{}) {
				t.Fatal("missing query drafts")
			}
			if !tx.Migrator().HasColumn(&models.QueryService{}, "owner_membership_id") {
				t.Fatal("missing query ownership")
			}
		}
		check()
		exec("INSERT INTO service.maintenance_progress (job,slot,last_id,upper_id) VALUES ('health-check',100,3,9)")
		exec("INSERT INTO service.map_services (id,tenant_id,name,title,serving_engine_id,source_item_id,map_name,publisher_id) VALUES (11,7,'legacy','Legacy',14,21,'Example',42)")
		exec("INSERT INTO service.map_access_rules (tenant_id,map_service_id,membership_id,publisher_id,permission,effect,granted_at,revoked_at) VALUES (7,11,42,42,'wms','allow',now(),now())")
		exec("DROP TABLE service.service_managers")
		exec("ALTER TABLE service.query_services DROP COLUMN owner_membership_id")
		exec("ALTER TABLE service.map_services DROP COLUMN created_by,DROP COLUMN owner_membership_id")
		for _, previous := range []int64{12, 13, 14, 15, 16} {
			exec("DROP TABLE service.query_service_drafts")
			if previous == 13 {
				exec("UPDATE service.map_services SET owner_membership_id=55, created_by=43 WHERE id=11")
				exec("INSERT INTO service.service_managers (tenant_id,service_type,service_id,membership_id) VALUES (7,'map',11,56)")
			}
			if previous < 14 {
				exec("DROP TABLE service.protection_reads")
			}
			if previous < 16 {
				exec("ALTER TABLE service.map_services DROP COLUMN version")
			}
			if previous < 15 {
				exec("ALTER TABLE service.query_services DROP COLUMN source_revision")
				exec("ALTER TABLE service.map_services DROP COLUMN source_revision")
			} else {
				exec("UPDATE service.map_services SET published=true,offline=true,remote_name='addp-existing',source_revision='c452d434-3143-4ddd-8f62-c01f406b1253' WHERE id=11")
			}
			if err := tx.Exec("UPDATE service.startup_schema_revision SET version=?", previous).Error; err != nil {
				t.Fatal(err)
			}
			if schema.Require(tx, "service", 17) == nil {
				t.Fatal("runtime accepted old schema")
			}
			check()
			var n int64
			binding := "source_revision=''"
			if previous >= 15 {
				binding = "published AND offline AND remote_name='addp-existing' AND source_revision='c452d434-3143-4ddd-8f62-c01f406b1253'"
			}
			for _, q := range []string{
				"SELECT COUNT(*) FROM service.map_services WHERE id=11 AND version=1 AND " + binding,
				"SELECT COUNT(*) FROM service.maintenance_progress WHERE job='health-check' AND slot=100 AND last_id=3 AND upper_id=9",
				"SELECT COUNT(*) FROM service.map_access_rules WHERE tenant_id=7 AND map_service_id=11 AND membership_id=42 AND revoked_at IS NOT NULL",
				"SELECT COUNT(*) FROM service.map_services WHERE id=11 AND tenant_id=7 AND publisher_id=42",
			} {
				if err := tx.Raw(q).Scan(&n).Error; err != nil || n != 1 {
					t.Fatalf("upgrade %d, lost data: %s %v", previous, q, err)
				}
			}
			if previous == 12 {
				if err := tx.Model(&models.ServiceManager{}).Count(&n).Error; err != nil || n != 0 {
					t.Fatalf("invented manager: %d %v", n, err)
				}
			} else if err := tx.Raw("SELECT COUNT(*) FROM service.service_managers m JOIN service.map_services s ON m.tenant_id=s.tenant_id AND m.service_id=s.id WHERE m.tenant_id=7 AND m.service_type='map' AND m.membership_id=56 AND s.id=11 AND s.created_by=43 AND s.owner_membership_id=55").Scan(&n).Error; err != nil || n != 1 {
				t.Fatalf("lost manager: %d %v", n, err)
			}
			t.Logf("PostgreSQL Service upgrade %d→17 retained progress and authorization", previous)
		}
	})
}
