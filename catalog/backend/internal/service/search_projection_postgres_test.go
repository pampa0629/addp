package service

import (
	"os"
	"testing"

	"github.com/addp/catalog/internal/repository"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func openProjectionPostgresDB(t testing.TB) *gorm.DB {
	t.Helper()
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
	t.Cleanup(func() { _ = pool.Close() })
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	t.Cleanup(func() { tx.Rollback() })
	if err := repository.Migrate(tx); err != nil {
		t.Fatal(err)
	}
	return tx
}

func TestPostgresProjectionRefreshAndLease(t *testing.T) {
	tx := openProjectionPostgresDB(t)
	t.Run("department_projection", func(t *testing.T) { exerciseDepartmentProjection(t, tx) })
	exerciseProjectionRefresh(t, tx)
	exerciseProjectionReclaim(t, tx)
	t.Run("visible_search_page", func(t *testing.T) { exerciseVisibleSearchPage(t, tx) })
	t.Run("search_audit", func(t *testing.T) { exerciseSearchAudit(t, tx) })
}
