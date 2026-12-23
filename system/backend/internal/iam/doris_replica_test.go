package iam

import (
	"testing"

	"github.com/addp/common/client"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDorisReplicaCurrentRegistration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := db.Exec(sql, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec("ATTACH DATABASE ':memory:' AS system")
	exec("CREATE TABLE system.engines(id INTEGER PRIMARY KEY, tenant_id INTEGER, engine_type TEXT, lifecycle_state TEXT, deleted_at TEXT, connection_version INTEGER, connection_info TEXT)")
	const info = `{"host":"sealed","port":9030,"user":"reader","database":"business","_doris_source_id":"12"}`
	exec("INSERT INTO system.engines VALUES(27,7,'doris','active',NULL,3,?)", info)
	r := NewRepository(db)
	rep := client.TrinoDorisReplica{EngineID: "27", Version: "3", Host: "sealed", Port: 9030, User: "reader"}
	source := client.TrinoCatalogSource{Catalog: "dor", Host: "original", Port: 9030, Database: "business", Replica: &rep}
	if drift, err := r.checkDorisReplica(t.Context(), 7, "12", source); err != nil || drift != nil {
		t.Fatal(drift, err)
	}
	for _, change := range []string{"tenant_id=8", "engine_type='mysql'", "lifecycle_state='disabled'", "deleted_at='2026-01-01'", `connection_info=replace(connection_info,'12','18')`, `connection_info=replace(connection_info,'sealed','other')`, `connection_info=replace(connection_info,'business','other')`, `connection_info=replace(connection_info,'reader','owner')`, `connection_info=replace(connection_info,'9030','9040')`} {
		exec("UPDATE system.engines SET " + change)
		if _, err := r.checkDorisReplica(t.Context(), 7, "12", source); err == nil {
			t.Fatalf("accepted %s", change)
		}
		exec("UPDATE system.engines SET tenant_id=7,engine_type='doris',lifecycle_state='active',deleted_at=NULL,connection_info=?", info)
	}
	exec("UPDATE system.engines SET connection_version=4")
	drift, err := r.checkDorisReplica(t.Context(), 7, "12", source)
	if err != nil || drift == nil || drift.engineID != 27 || drift.current != 4 || drift.approved != "3" {
		t.Fatal(drift, err)
	}
}
