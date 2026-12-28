package repository

import (
	"errors"
	"testing"

	commonapi "github.com/addp/common/api"
	"github.com/addp/service/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestConsumerTileServicesRespectOwnerManagerAndLifecycle(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS service").Error; err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE service.tile_services (id INTEGER PRIMARY KEY, tenant_id INTEGER NOT NULL, serving_engine_id INTEGER, service_name TEXT NOT NULL, title TEXT NOT NULL, description TEXT, keywords JSON, default_srid INTEGER, extent JSON, protocols JSON, status TEXT, error_message TEXT, created_by INTEGER, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE service.tile_service_layers (id INTEGER PRIMARY KEY, service_id INTEGER NOT NULL, layer_name TEXT NOT NULL, title TEXT NOT NULL, description TEXT, layer_type TEXT, layer_config JSON, display_order INTEGER, enabled BOOLEAN, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE service.service_managers (tenant_id INTEGER NOT NULL, service_type TEXT NOT NULL, service_id INTEGER NOT NULL, membership_id INTEGER NOT NULL)`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	services := []models.TileService{
		{ID: 1, TenantID: 7, ServiceName: "owned", Title: "Owned", DefaultSRID: 3857, Status: "active", CreatedBy: 11, Protocols: models.JSONB{"xyz": map[string]interface{}{"enabled": true}}},
		{ID: 2, TenantID: 7, ServiceName: "inactive", Title: "Inactive", DefaultSRID: 3857, Status: "inactive", CreatedBy: 11, Protocols: models.JSONB{"xyz": map[string]interface{}{"enabled": true}}},
		{ID: 3, TenantID: 8, ServiceName: "foreign", Title: "Foreign", DefaultSRID: 3857, Status: "active", CreatedBy: 11, Protocols: models.JSONB{"xyz": map[string]interface{}{"enabled": true}}},
	}
	if err := db.Create(&services).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&[]models.TileServiceLayer{
		{ID: 1, ServiceID: 1, LayerName: "roads", Title: "Roads", LayerType: "dynamic", Enabled: true},
		{ID: 2, ServiceID: 2, LayerName: "roads", Title: "Roads", LayerType: "dynamic", Enabled: true},
		{ID: 3, ServiceID: 3, LayerName: "roads", Title: "Roads", LayerType: "dynamic", Enabled: true},
	}).Error; err != nil {
		t.Fatal(err)
	}
	repo := NewTileServiceRepository(db)
	viewer := models.ServiceActor{Tenant: 7, Principal: 22, Membership: 42}
	rows, total, err := repo.ListConsumerTileServices(models.ConsumerServiceListFilter{TenantID: 7, Actor: viewer, Limit: 20})
	if err != nil || total != 0 || len(rows) != 0 {
		t.Fatalf("same-tenant non-owner rows=%v total=%d err=%v", rows, total, err)
	}
	if _, err := repo.GetConsumerTileServiceByID(7, 1, viewer); !errors.Is(err, commonapi.ErrNotFound) {
		t.Fatalf("same-tenant non-owner detail error=%v", err)
	}

	manager := models.ServiceManager{TenantID: 7, ServiceType: "tile", ServiceID: 1, MembershipID: 42}
	if err := db.Create(&manager).Error; err != nil {
		t.Fatal(err)
	}
	rows, total, err = repo.ListConsumerTileServices(models.ConsumerServiceListFilter{TenantID: 7, Actor: viewer, Limit: 20})
	if err != nil || total != 1 || len(rows) != 1 || rows[0].ServiceName != "owned" {
		t.Fatalf("managed tile rows=%v total=%d err=%v", rows, total, err)
	}
	if _, err := repo.GetConsumerTileServiceByID(7, 1, viewer); err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&manager).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetConsumerTileServiceByID(7, 1, viewer); !errors.Is(err, commonapi.ErrNotFound) {
		t.Fatalf("revoked manager detail error=%v", err)
	}

	owner := models.ServiceActor{Tenant: 7, Principal: 11, Membership: 9}
	if _, err := repo.GetConsumerTileServiceByID(7, 2, owner); !errors.Is(err, commonapi.ErrNotFound) {
		t.Fatalf("inactive detail error=%v", err)
	}
	if _, err := repo.GetConsumerTileServiceByID(8, 1, owner); !errors.Is(err, commonapi.ErrNotFound) {
		t.Fatalf("foreign tenant detail error=%v", err)
	}

}
