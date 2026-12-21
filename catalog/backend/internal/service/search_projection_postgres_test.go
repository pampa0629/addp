package service

import (
	"os"
	"testing"

	"github.com/addp/catalog/internal/repository"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestPostgresProjectionRefreshAndLease(t *testing.T) {
	dsn := os.Getenv("CATALOG_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("CATALOG_POSTGRES_TEST_DSN is not set")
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
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	if err := repository.Migrate(tx); err != nil {
		t.Fatal(err)
	}
	exerciseProjectionRefresh(t, tx)
	exerciseProjectionReclaim(t, tx)
	t.Run("visible_search_page", func(t *testing.T) { exerciseVisibleSearchPage(t, tx) })
}
