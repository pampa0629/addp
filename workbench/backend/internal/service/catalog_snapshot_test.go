package service

import (
	"strings"
	"testing"

	"github.com/addp/common/infra/database/databasetest"
	"github.com/addp/workbench/internal/models"
	"github.com/addp/workbench/internal/repository"
	"gorm.io/gorm"
)

func TestCatalogResourceSummarySnapshot(t *testing.T) {
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	reader, writer := databasetest.SQLiteSnapshotPair(t, "workbench")
	must(writer.Exec("create table workbench.catalog_resource_changes(id integer primary key,feed_seq integer,tenant_id integer,source_type text,source_identity text)").Error)
	must(writer.Exec("insert into workbench.catalog_resource_changes values(101,41,7,'data_application','d6c30859-15c8-4b88-964b-f2dd315fb923')").Error)
	must(writer.Exec("create table workbench.data_applications(id text,tenant_id integer,publication_status text,current_revision_number integer)").Error)
	must(writer.Exec("create table workbench.data_application_revisions(application_id text,tenant_id integer,revision_number integer,name text,description text,published_at datetime)").Error)
	must(writer.Exec("insert into workbench.data_applications values('d6c30859-15c8-4b88-964b-f2dd315fb923',7,'published',1)").Error)
	must(writer.Exec("insert into workbench.data_application_revisions values ('d6c30859-15c8-4b88-964b-f2dd315fb923',7,1,'before','first','2026-01-01 00:00:00'),('d6c30859-15c8-4b88-964b-f2dd315fb923',7,2,'after','second','2026-01-02 00:00:00')").Error)
	changed := false
	inject := func(q *gorm.DB) {
		if changed || !strings.Contains(q.Statement.SQL.String(), "catalog_resource_changes") {
			return
		}
		changed = true
		must(writer.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("update workbench.data_applications set current_revision_number=2 where tenant_id=7").Error; err != nil {
				return err
			}
			return tx.Exec("insert into workbench.catalog_resource_changes values(9,42,7,'data_application','d6c30859-15c8-4b88-964b-f2dd315fb923')").Error
		}))
	}
	must(reader.Callback().Row().Before("gorm:row").Register("test:concurrent_publish", inject))
	ctx := t.Context()
	run := func(db *gorm.DB, wantName string, wantVersion int64) error {
		r := repository.NewCatalogResourceRepository(db)
		resp, e := NewCatalogResourceService(r).Resolve(ctx, 7, []models.CatalogReference{{SourceType: "data_application", SourceIdentity: "d6c30859-15c8-4b88-964b-f2dd315fb923"}})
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
