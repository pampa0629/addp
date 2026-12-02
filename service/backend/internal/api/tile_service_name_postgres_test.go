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
		h := NewTileServiceHandler(service.NewTileServiceService(repository.NewTileServiceRepository(requestDB), nil, ""))
		r := gin.New()
		r.POST("/tile", func(c *gin.Context) {
			if err := authmiddleware.SetAuthContextForGin(c, testTenantUserAuthContext(t, 8)); err != nil {
				t.Fatal(err)
			}
			h.CreateTileService(c)
		})
		req := httptest.NewRequest(http.MethodPost, "/tile", strings.NewReader(`{"service_name":"roads","title":"New","first_layer":{"layer_name":"new","title":"New","layer_type":"dynamic","layer_config":{"source":{"engine_id":1,"schema":"s","table":"t","geometry_column":"geom","srid":3857}}}}`))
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
}
