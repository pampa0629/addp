package service

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func closedAssetTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestApplicationListPropagatesCountError(t *testing.T) {
	service := NewApplicationService(closedAssetTestDB(t), nil)
	_, total, err := service.List(7, ApplicationListParams{})
	if err == nil || total != 0 {
		t.Fatalf("List() total=%d error=%v, want count error", total, err)
	}
}

func TestAuthorizationListPropagatesCountError(t *testing.T) {
	service := NewAuthorizationService(closedAssetTestDB(t))
	_, total, err := service.List(7, AuthorizationListParams{})
	if err == nil || total != 0 {
		t.Fatalf("List() total=%d error=%v, want count error", total, err)
	}
}
