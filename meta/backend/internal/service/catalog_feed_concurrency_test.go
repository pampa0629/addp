package service

import (
	"errors"
	"os"
	"testing"

	"github.com/addp/meta/internal/config"
	"github.com/addp/meta/internal/repository"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

// Isolate the actual log trigger from the separate authorization-basis lock.
// Distinct item IDs must serialize only on the tenant's position, even on
// concurrent first use. Run with the existing disposable runtime account.
func TestCatalogFeedConcurrentAppend(t *testing.T) {
	if os.Getenv("ADDP_TEST_CATALOG_FEED") != "1" {
		t.Skip("requires an isolated Meta installation")
	}
	db, err := repository.OpenRuntimeDatabase(config.LoadConfig())
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	timeout := "SET lock_timeout = '1s'"
	if db.Dialector.Name() == "mysql" {
		timeout = "SET SESSION innodb_lock_wait_timeout=1"
	}
	insert := func(tx *gorm.DB, tenant, item int) error {
		return tx.Exec("INSERT INTO meta.data_item_changes (tenant_id,item_id,source_identity,operation,snapshot) VALUES (?,?,?,'upsert','{}')", tenant, item, "gate").Error
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const tenant = 71818
	for _, commit := range []bool{false, true} {
		held := db.Begin()
		must(held.Error)
		defer held.Rollback()
		must(insert(held, tenant, 1))
		must(db.Connection(func(conn *gorm.DB) error {
			tx := conn.Session(&gorm.Session{NewDB: true})
			if err := tx.Exec(timeout).Error; err != nil {
				return err
			}
			err := insert(tx, tenant, 2)
			var my *mysqlDriver.MySQLError
			var pg interface{ SQLState() string }
			if !(errors.As(err, &my) && my.Number == 1205 || errors.As(err, &pg) && pg.SQLState() == "55P03") {
				t.Fatalf("expected tenant position lock, got %v", err)
			}
			foreign := tx.Begin()
			if foreign.Error != nil {
				return foreign.Error
			}
			defer foreign.Rollback()
			if err := insert(foreign, tenant+1, 3); err != nil {
				return err
			}
			var count int
			if err := foreign.Raw("SELECT COUNT(*) FROM meta.data_item_changes WHERE tenant_id=?", tenant).Row().Scan(&count); err != nil {
				return err
			}
			if count != 0 {
				t.Fatalf("uncommitted rows visible: %d", count)
			}
			return nil
		}))
		if commit {
			must(held.Commit().Error)
		} else {
			must(held.Rollback().Error)
		}
	}
	must(insert(db, tenant, 2))
	var positions []int64
	must(db.Raw("SELECT feed_seq FROM meta.data_item_changes WHERE tenant_id=? ORDER BY item_id", tenant).Scan(&positions).Error)
	if len(positions) != 2 || positions[0] != 1 || positions[1] != 2 {
		t.Fatalf("after rollback and commit: %v", positions)
	}
}
