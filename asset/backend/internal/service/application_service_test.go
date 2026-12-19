package service

import (
	"testing"

	"github.com/addp/asset/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openApplicationServiceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS asset").Error; err != nil {
		t.Fatalf("attach asset schema: %v", err)
	}
	for _, ddl := range []string{
		`CREATE TABLE asset.type_definitions (id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, name TEXT NOT NULL, code TEXT NOT NULL, enabled BOOLEAN NOT NULL DEFAULT TRUE, sort_order INTEGER NOT NULL DEFAULT 0, icon_url TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '', created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE asset.assets (id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', type_id INTEGER NOT NULL, category_id INTEGER, tags TEXT NOT NULL DEFAULT '[]', status TEXT NOT NULL, owner_id INTEGER NOT NULL, version INTEGER NOT NULL DEFAULT 1, published_at DATETIME, created_by INTEGER NOT NULL, updated_by INTEGER, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE asset.applications (id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, asset_id INTEGER NOT NULL, applicant_id INTEGER NOT NULL, reason TEXT NOT NULL DEFAULT '', duration_day INTEGER NOT NULL DEFAULT 30, status TEXT NOT NULL, reviewer_id INTEGER, review_note TEXT NOT NULL DEFAULT '', reviewed_at DATETIME, expires_at DATETIME, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE asset.authorizations (id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, asset_id INTEGER NOT NULL, application_id INTEGER, user_id INTEGER NOT NULL, status TEXT NOT NULL, target_module TEXT NOT NULL DEFAULT '', target_resource_type TEXT NOT NULL DEFAULT '', target_resource_id TEXT NOT NULL DEFAULT '', expires_at DATETIME, fulfillment_attempt INTEGER NOT NULL DEFAULT 0, fulfillment_last_error TEXT NOT NULL DEFAULT '', next_attempt_at DATETIME, fulfilled_at DATETIME, revoked_at DATETIME, revoked_by INTEGER, created_at DATETIME, updated_at DATETIME)`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create asset table: %v", err)
		}
	}
	return db
}

func TestApplicationServiceSerializesDuplicateChecksWithApprovalState(t *testing.T) {
	db := openApplicationServiceTestDB(t)
	typeDefinition := models.TypeDefinition{TenantID: 0, Name: "Application", Code: "application", Enabled: true}
	if err := db.Create(&typeDefinition).Error; err != nil {
		t.Fatal(err)
	}
	asset := models.Asset{TenantID: 7, Name: "Orders application", TypeID: typeDefinition.ID, Status: "published", OwnerID: 1, CreatedBy: 1}
	if err := db.Create(&asset).Error; err != nil {
		t.Fatal(err)
	}
	service := NewApplicationService(db, NewAuthorizationService(db))
	request := &CreateApplicationReq{AssetID: asset.ID, Reason: "need"}
	first, err := service.Create(7, 9, request)
	if err != nil {
		t.Fatalf("first Create() error = %v", err)
	}
	if _, err := service.Create(7, 9, request); err == nil {
		t.Fatal("duplicate pending application was accepted")
	}
	if err := service.Approve(7, 11, first.ID, &ApproveApplicationReq{}); err != nil {
		t.Fatalf("Approve() error = %v", err)
	}
	if _, err := service.Create(7, 9, request); err == nil {
		t.Fatal("application with pending authorization was accepted")
	}
}
