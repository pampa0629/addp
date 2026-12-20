package service

import (
	"errors"
	"testing"

	"github.com/addp/asset/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openTypeServiceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS asset").Error; err != nil {
		t.Fatalf("attach asset schema: %v", err)
	}
	if err := db.Exec(`CREATE TABLE asset.type_definitions (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		name TEXT NOT NULL,
		code TEXT NOT NULL,
		enabled BOOLEAN NOT NULL DEFAULT TRUE,
		sort_order INTEGER NOT NULL DEFAULT 0,
		icon_url TEXT NOT NULL DEFAULT '',
		description TEXT NOT NULL DEFAULT '',
		created_at DATETIME,
		updated_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create type definitions table: %v", err)
	}
	return db
}

func TestTypeServiceGetTypeEnforcesTenantBoundary(t *testing.T) {
	db := openTypeServiceTestDB(t)
	service := NewTypeService(db)
	global := models.TypeDefinition{TenantID: 0, Name: "Dataset", Code: "dataset", Enabled: true}
	tenantType := models.TypeDefinition{TenantID: 7, Name: "Private", Code: "private", Enabled: true}
	foreignType := models.TypeDefinition{TenantID: 8, Name: "Foreign", Code: "foreign", Enabled: true}
	for _, item := range []*models.TypeDefinition{&global, &tenantType, &foreignType} {
		if err := db.Create(item).Error; err != nil {
			t.Fatal(err)
		}
	}

	if got, err := service.GetType(7, global.ID); err != nil || got.ID != global.ID {
		t.Fatalf("global type = %#v, err=%v", got, err)
	}
	if got, err := service.GetType(7, tenantType.ID); err != nil || got.ID != tenantType.ID {
		t.Fatalf("tenant type = %#v, err=%v", got, err)
	}
	if _, err := service.GetType(7, foreignType.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("foreign type error = %v, want record not found", err)
	}
}
