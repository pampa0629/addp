package service

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func periodicFixture(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { pool.Close() })
	for _, q := range []string{
		"ATTACH DATABASE ':memory:' AS service",
		"CREATE TABLE service.maintenance_progress(job text primary key,slot integer,last_id integer,upper_id integer)",
		"CREATE TABLE service.registered_services(id integer primary key,tenant_id integer,status text,service_type text,endpoint_url text,auth_type text,auth_config json,health_check_url text,updated_at datetime,last_checked_at datetime,metadata json,created_at datetime,error_message text,service_name text)",
		"CREATE TABLE service.registered_service_layers(id integer primary key,service_id integer,layer_name text,display_name text,description text,geometry_type text,crs text,b_box json,metadata json,enabled boolean,created_at datetime,updated_at datetime,unique(service_id,layer_name))",
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func periodicForTest(db *gorm.DB, name string) periodicJob {
	return periodicJob{name: name, cron: "0 2 * * *", location: time.FixedZone("CST", 8*3600), registered: func() bool { return true }, service: NewRegisteredServiceService(repository.NewRegisteredServiceRepository(db), ""), db: db}
}

func TestPeriodicTwoReplicas(t *testing.T) {
	var health, refresh atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/collections" {
			refresh.Add(1)
			fmt.Fprint(w, "{}")
		} else {
			health.Add(1)
		}
	}))
	defer upstream.Close()
	db := periodicFixture(t)
	for i, row := range []struct{ kind, status string }{{"ogc_api", "active"}, {"rest", "active"}, {"wms", "inactive"}, {"wfs", "error"}} {
		if err := db.Exec("INSERT INTO service.registered_services(id,tenant_id,status,service_type,endpoint_url,auth_type) VALUES(?,?,?,?,?,?)", i+1, i+7, row.status, row.kind, upstream.URL, "none").Error; err != nil {
			t.Fatal(err)
		}
	}
	slot := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	for _, at := range []time.Time{slot.Add(-time.Minute), slot, slot.Add(50 * time.Second), slot.Add(-24 * time.Hour)} {
		for _, job := range []string{healthJob, metadataJob} {
			if err := periodicForTest(db, job).resume(t.Context(), db, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	if health.Load() != 2 || refresh.Load() != 1 {
		t.Fatalf("health=%d refresh=%d", health.Load(), refresh.Load())
	}
	var item models.RegisteredService
	if err := db.First(&item, 1).Error; err != nil || item.LastCheckedAt == nil || item.Metadata["collections"] == nil {
		t.Fatalf("missing results: %v", err)
	}
	if err := periodicForTest(db, healthJob).resume(t.Context(), db, slot.Add(24*time.Hour)); err != nil || health.Load() != 4 {
		t.Fatalf("next cycle: %d %v", health.Load(), err)
	}
}

func TestPeriodicAbortAndResume(t *testing.T) {
	db := periodicFixture(t)
	var calls atomic.Int32
	var active atomic.Bool
	active.Store(true)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 2 {
			active.Store(false)
			w.WriteHeader(503)
		}
	}))
	defer upstream.Close()
	for i := 1; i <= 3; i++ {
		if err := db.Exec("INSERT INTO service.registered_services(id,tenant_id,status,service_type,endpoint_url) VALUES(?,?,'active','rest',?)", i, i, upstream.URL).Error; err != nil {
			t.Fatal(err)
		}
	}
	slot := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	j := periodicForTest(db, healthJob)
	j.registered = active.Load
	if err := j.resume(t.Context(), db, slot); err != nil {
		t.Fatal(err)
	}
	var p models.MaintenanceProgress
	if err := db.First(&p).Error; err != nil || p.LastID != 1 || p.UpperID != 3 {
		t.Fatalf("progress %+v err=%v", p, err)
	}
	if err := db.Exec("INSERT INTO service.registered_services(id,tenant_id,status,service_type,endpoint_url) VALUES(4,4,'active','rest',?)", upstream.URL).Error; err != nil {
		t.Fatal(err)
	}
	if err := periodicForTest(db, healthJob).resume(t.Context(), db, slot.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := db.Model(&models.RegisteredService{}).Where("status='active' AND last_checked_at IS NOT NULL").Count(&n).Error; err != nil || n != 3 || calls.Load() != 4 {
		t.Fatalf("done=%d calls=%d err=%v", n, calls.Load(), err)
	}
}

// Both databases use the isolated install gate and its non-DDL runtime account.
func TestInstalledPeriodicTakeover(t *testing.T) {
	if os.Getenv("ADDP_TEST_SERVICE_DEPLOYMENT") != "1" {
		t.Skip("requires isolated Service deployment")
	}
	db, err := bootstrap.OpenPlatformRuntime(database.Config{Host: os.Getenv("POSTGRES_HOST"), Port: os.Getenv("POSTGRES_PORT"), DBName: os.Getenv("POSTGRES_DB"), Schema: "service"}, "service", &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	a := projectionstore.NewReadRegistry(db, models.ProtectionRead{}, "service-a")
	b := projectionstore.NewReadRegistry(db, models.ProtectionRead{}, "service-b")
	end, err := a.Begin(t.Context(), 7)
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	if b.RequireDrained(t.Context(), 7) == nil || b.RequireDrained(t.Context(), 8) != nil {
		t.Fatal("incorrect peer read visibility")
	}
	end()
	if err := b.RequireDrained(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	exercisePeriodicTakeover(t, db)
}

func exercisePeriodicTakeover(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var first, second atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/first/collections" {
			first.Add(1)
		} else if second.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
			}
			w.WriteHeader(503)
			return
		}
		fmt.Fprint(w, `{"collections":[]}`)
	}))
	defer upstream.Close()
	for i, name := range []string{"first", "second"} {
		item := models.RegisteredService{TenantID: uint(701 + i), ServiceName: "periodic_" + name, Title: name, ServiceType: "ogc_api", EndpointURL: upstream.URL + "/" + name, Status: "active", CreatedBy: 7}
		if err := db.Create(&item).Error; err != nil {
			t.Fatal(err)
		}
	}
	a, b := periodicForTest(db, metadataJob), periodicForTest(db, metadataJob)
	a.cron = "* * * * *"
	// Capture the actual lock-owning connection without guessing a pooled session ID.
	var writer atomic.Pointer[sql.Conn]
	if err := db.Callback().Query().After("gorm:query").Register("test:capture_periodic_writer", func(tx *gorm.DB) {
		if tx.Statement.Table == "maintenance_progress" {
			if c, ok := tx.Statement.ConnPool.(*sql.Conn); ok {
				writer.CompareAndSwap(nil, c)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { defer close(done); done <- a.run(ctx, a.name) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("first replica did not stop")
		}
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("writer exited early: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := b.run(ctx, b.name); err != nil || first.Load() != 1 || second.Load() != 1 {
		t.Fatalf("concurrent duplicate: %v", err)
	}
	if writer.Load() == nil {
		t.Fatal("no pinned writer")
	}
	if err := writer.Load().Raw(func(any) error { return driver.ErrBadConn }); !errors.Is(err, driver.ErrBadConn) {
		t.Fatalf("disconnect writer: %v", err)
	}
	// The server may not have observed the socket close yet.
	for second.Load() == 1 {
		if err := b.run(ctx, b.name); err != nil {
			t.Fatal(err)
		}
		if second.Load() != 1 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	close(release)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("stale writer succeeded")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var items []models.RegisteredService
	if err := db.Select("status", "metadata").Where("tenant_id IN ?", []int{701, 702}).Find(&items).Error; err != nil || len(items) != 2 || first.Load() != 1 || second.Load() != 2 {
		t.Fatalf("done=%d first=%d second=%d err=%v", len(items), first.Load(), second.Load(), err)
	}
	for _, item := range items {
		if item.Status != "active" || item.Metadata["collections"] == nil {
			t.Fatal("missing or overwritten refresh result")
		}
	}
	var progress models.MaintenanceProgress
	if err := db.Where("job = ?", metadataJob).First(&progress).Error; err != nil || progress.LastID == 0 || progress.LastID != progress.UpperID {
		t.Fatalf("unfinished: %+v %v", progress, err)
	}
}

func TestPeriodicLayerRollback(t *testing.T) {
	db := periodicFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<Layer><Name>roads</Name></Layer>")
	}))
	defer upstream.Close()
	if err := db.Exec("INSERT INTO service.registered_services(id,tenant_id,status,service_type,endpoint_url) VALUES(1,7,'active','wms',?)", upstream.URL).Error; err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO service.registered_service_layers(service_id,layer_name) VALUES(1,'old')",
		"CREATE TRIGGER service.fail BEFORE INSERT ON registered_service_layers BEGIN SELECT RAISE(ABORT,'injected failure'); END",
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	slot := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	check := func(name string, last int64) {
		t.Helper()
		var p models.MaintenanceProgress
		if err := db.First(&p).Error; err != nil || p.LastID != last || p.UpperID != 1 {
			t.Fatalf("progress=%+v err=%v", p, err)
		}
		var layers []models.RegisteredServiceLayer
		if err := db.Find(&layers).Error; err != nil || len(layers) != 1 || layers[0].LayerName != name {
			t.Fatalf("expected %s, got %+v err=%v", name, layers, err)
		}
		var item models.RegisteredService
		if err := db.First(&item).Error; err != nil || (item.Metadata["capabilities_xml"] == nil) != (last == 0) {
			t.Fatalf("metadata inconsistent with progress: %v", err)
		}
	}
	if err := periodicForTest(db, metadataJob).resume(t.Context(), db, slot); err == nil {
		t.Fatal("ignored layer write error")
	}
	check("old", 0)
	if err := db.Exec("DROP TRIGGER service.fail").Error; err != nil {
		t.Fatal(err)
	}
	if err := periodicForTest(db, metadataJob).resume(t.Context(), db, slot.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	check("roads", 1)
}

func TestPeriodicDiscardChangedTargetAndIsolateBadDocument(t *testing.T) {
	db := periodicFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/edited":
			if err := db.Exec("UPDATE service.registered_services SET endpoint_url='new' WHERE id=1").Error; err != nil {
				t.Error(err)
			}
		case "/disabled":
			if err := db.Exec("UPDATE service.registered_services SET status='inactive' WHERE id=2").Error; err != nil {
				t.Error(err)
			}
		case "/duplicate":
			fmt.Fprint(w, "<Layer><Name>roads</Name></Layer>")
		}
		fmt.Fprint(w, "<Layer><Name>roads</Name></Layer>")
	}))
	defer upstream.Close()
	for i, path := range []string{"edited", "disabled", "duplicate", "valid"} {
		if err := db.Exec("INSERT INTO service.registered_services(id,tenant_id,status,service_type,endpoint_url) VALUES(?,7,'active','wms',?)", i+1, upstream.URL+"/"+path).Error; err != nil {
			t.Fatal(err)
		}
	}
	slot := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	if err := periodicForTest(db, metadataJob).resume(t.Context(), db, slot); err != nil {
		t.Fatal(err)
	}
	var items []models.RegisteredService
	if err := db.Order("id").Find(&items).Error; err != nil || len(items) != 4 {
		t.Fatalf("load services: %v", err)
	}
	for i, expected := range []string{"active", "inactive", "error", "active"} {
		if items[i].Status != expected || (items[i].Metadata["capabilities_xml"] != nil) != (i == 3) {
			t.Errorf("item %d status=%s metadata=%v", i+1, items[i].Status, items[i].Metadata)
		}
	}
}
