package service

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/infra/database/mysql"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestInstalledCatalogSharingDecision(t *testing.T) {
	if os.Getenv("ADDP_TEST_CATALOG_DEPLOYMENT") != "1" {
		t.Skip("requires isolated Catalog deployment")
	}
	db, err := bootstrap.OpenPlatformRuntime(database.Config{Host: os.Getenv("POSTGRES_HOST"), Port: os.Getenv("POSTGRES_PORT"), DBName: os.Getenv("POSTGRES_DB"), Schema: "catalog"}, "catalog", &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	metadata := exerciseSharingDecisionActions(t, db)
	if db.Dialector.Name() == "mysql" {
		t.Run("exact_engine_id", func(t *testing.T) {
			invalid := metadata.SharingDecision
			invalid.ID = uuid.New()
			var version int64
			if err := db.Raw("SELECT version FROM catalog.entries WHERE id = ?", invalid.CatalogEntryID).Row().Scan(&version); err != nil {
				t.Fatal(err)
			}
			invalid.EntryVersion = version + 1
			// The real path belongs to engine 12. Whitespace must not be ignored.
			invalid.CatalogPath = json.RawMessage(`{"version":"catalog.path/v1","engine_id":"12 ","segments":[{},{},{}]}`)
			tx := db.Begin()
			if tx.Error != nil {
				t.Fatal(tx.Error)
			}
			defer tx.Rollback()
			err := tx.Create(&invalid).Error
			if rejected := mysql.Diagnostic(err); rejected == nil || rejected.Number != 3819 {
				t.Fatalf("expected sharing path CHECK rejection, got %v", err)
			}
		})
	}
	t.Run("concurrent_recovery_after_lost_receipt", func(t *testing.T) { exerciseConcurrentReceiptRecovery(t, db) })
}
