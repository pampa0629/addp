package service

import (
	"strings"
	"testing"

	"github.com/addp/common/infra/database/databasetest"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/repository"
	"gorm.io/gorm"
)

func TestCatalogResourceSummarySnapshot(t *testing.T) {
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	reader, writer := databasetest.SQLiteSnapshotPair(t, "develop")
	must(writer.Exec("create table develop.catalog_resource_changes(id integer primary key,feed_seq integer,tenant_id integer,source_type text,source_identity integer)").Error)
	must(writer.Exec("insert into develop.catalog_resource_changes values(101,41,7,'dev_task','9')").Error)
	must(writer.Exec("create table develop.dev_tasks(id integer,tenant_id integer,display_name text,dev_type text,status text,deleted_at datetime)").Error)
	must(writer.Exec("insert into develop.dev_tasks values(9,7,'before','workflow','active',null)").Error)
	changed := false
	inject := func(q *gorm.DB) {
		if changed || !strings.Contains(q.Statement.SQL.String(), "catalog_resource_changes") {
			return
		}
		changed = true
		must(writer.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("update develop.dev_tasks set display_name='after' where id=9").Error; err != nil {
				return err
			}
			return tx.Exec("insert into develop.catalog_resource_changes values(9,42,7,'dev_task','9')").Error
		}))
	}
	must(reader.Callback().Row().Before("gorm:row").Register("test:concurrent_update", inject))
	ctx := t.Context()
	run := func(db *gorm.DB, wantName string, wantVersion int64) error {
		r := repository.NewCatalogResourceRepository(db)
		resp, e := NewCatalogResourceService(r).Resolve(ctx, 7, []models.CatalogReference{{SourceType: "dev_task", SourceIdentity: "9"}})
		if e != nil {
			return e
		}
		if len(resp.Results) != 1 || !resp.Results[0].Found || resp.Results[0].Version != wantVersion || resp.Results[0].Summary["name"] != wantName {
			t.Fatalf("unexpected %+v", resp.Results)
		}

		return nil
	}
	must(run(reader, "before", 41))
	must(run(reader, "after", 42))
}
