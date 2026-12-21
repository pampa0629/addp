package main

import (
	"slices"
	"testing"
	"time"

	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestRegistryQueryResults(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.AutoMigrate(&models.ModuleDefinition{}, &models.ModuleRuntimeInstance{}); err != nil {
		t.Fatal(err)
	}
	checkRegistryQueries(t, db)
}

// Exercise the real window and joined history queries in one transaction.
// Roll back even on failure so the subsequent bootstrap sees no probe data.
func checkRegistryQueries(t *testing.T, db *gorm.DB) {
	t.Helper()
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	repo := repository.NewModuleRegistryRepository(tx)
	now := time.Now().Truncate(time.Second).Add(-time.Minute)
	name := "probe-" + uuid.NewString()
	for _, module := range []string{name, name + "-b"} {
		def := models.ModuleDefinition{ModuleName: module, RoutePrefix: "/" + module}
		if err := tx.Create(&def).Error; err != nil {
			t.Fatal(err)
		}
		for _, row := range []struct {
			id, role string
			live     bool
		}{
			{"live-a", "backend", true}, {"live-b", "backend", true}, {"expired", "backend", false},
			{"first", "worker", false}, {"last", "worker", false},
		} {
			deadline := now
			if row.live {
				deadline = now.Add(time.Hour)
			}
			var url *string
			if row.role == models.ModuleRuntimeRoleBackend {
				endpoint := "http://" + module + ".invalid"
				url = &endpoint
			}
			if err := tx.Exec(`INSERT INTO module_runtime_instances
 (module_definition_id,instance_id,role,module_url,status,host_node_ips,last_heartbeat,lease_expires_at,registered_at,updated_at)
 VALUES (?,?,?,?,'up',?,?,?,?,?)`, def.ID, module+"-"+row.id, row.role, url, `["192.0.2.10","192.0.2.11"]`, now, deadline, now, now).Error; err != nil {
				t.Fatalf("insert %s instance %s: %v", row.role, row.id, err)
			}
		}
	}
	modules, err := repo.ListModules()
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, m := range modules {
		if m.ModuleName != name && m.ModuleName != name+"-b" {
			continue
		}
		seen++
		var got []string
		for _, r := range m.RuntimeInstances {
			got = append(got, r.InstanceID)
		}
		if !slices.Equal(got, []string{m.ModuleName + "-live-a", m.ModuleName + "-live-b", m.ModuleName + "-last"}) {
			t.Fatalf("current instances for %s: %v", m.ModuleName, got)
		}
	}
	if seen != 2 {
		t.Fatalf("module count %d", seen)
	}
	filter := models.ModuleRuntimeInstanceFilter{ModuleName: name, Status: models.ModuleRuntimeStatusDown, TimeBasis: models.ModuleRuntimeTimeOffline, TimeFrom: now, TimeTo: now.Add(time.Second), NodeIP: "192.0.2.11", PageSize: 1}
	for i, want := range []string{"last", "first", "expired"} {
		filter.Page = i + 1
		rows, total, err := repo.ListModuleRuntimeInstances(filter, now)
		if err != nil || total != 3 || len(rows) != 1 || rows[0].ModuleName != name || rows[0].InstanceID != name+"-"+want {
			t.Fatalf("history page %d: total=%d rows=%v err=%v", filter.Page, total, rows, err)
		}
	}
	filter.Page = 1
	filter.NodeIP = "192.0.2.1"
	rows, total, err := repo.ListModuleRuntimeInstances(filter, now)
	if err != nil || total != 0 || len(rows) != 0 {
		t.Fatalf("partial IP matched: %d, %v", total, err)
	}
	if err := tx.Rollback().Error; err != nil {
		t.Fatal(err)
	}
}
