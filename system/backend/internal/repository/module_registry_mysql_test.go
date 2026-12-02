package repository_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/system/internal/migration"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestModuleRegistryAgainstMySQL(t *testing.T) {
	if os.Getenv("ADDP_TEST_MYSQL_SYSTEM_REGISTRY") != "1" {
		t.Skip("requires the disposable System module registry gate")
	}
	driver, err := platformmysql.Dialector(database.Config{
		Host: "127.0.0.1", Port: os.Getenv("ADDP_TEST_MYSQL_PORT"), DBName: "system",
		User: os.Getenv("ADDP_TEST_MYSQL_USER"), Password: os.Getenv("ADDP_TEST_MYSQL_PASSWORD"),
	})
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(driver, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	if err := migration.MigrateMySQLModuleRegistry(db); err != nil {
		t.Fatal(err)
	}
	var triggers int
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.triggers
		WHERE trigger_schema = DATABASE() AND definer = CURRENT_USER()
		  AND trigger_name IN ('module_node_declaration_immutable', 'process_metrics_declaration_immutable')`).Row().Scan(&triggers); err != nil {
		t.Fatal(err)
	}
	if triggers != 2 {
		t.Fatalf("expected both registry triggers to be installed, got %d", triggers)
	}
	if err := migration.MigrateMySQLModuleRegistry(db); err != nil {
		t.Fatal(err)
	}

	t.Run("upgrade registry and report log sources", func(t *testing.T) {
		// Recreate the v2 catalog with an existing routing revision.
		for _, stmt := range []string{
			"DROP TABLE module_log_sources, module_log_source_nodes, module_log_source_boots",
			"UPDATE startup_schema_revision SET version=2 WHERE owner='system_module_registry'",
			"UPDATE module_registry_state SET revision=17 WHERE id=1",
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := migration.MigrateMySQLModuleRegistry(db); err != nil {
			t.Fatal(err)
		}
		var revision int64
		if err := db.Raw("SELECT revision FROM module_registry_state WHERE id=1").Scan(&revision).Error; err != nil || revision != 17 {
			t.Fatalf("routing revision after upgrade: %d, %v", revision, err)
		}
		exerciseLogSourceCatalog(t, db)
	})

	ctx := context.Background()
	repo := repository.NewModuleRegistryRepository(db)
	route := "/meta"
	fields := models.ModuleDeclarationFields{RoutePrefix: &route}
	if _, err := repo.PublishDeclaration("meta", 0, fields); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.PublishDeclaration("meta", 0, fields); !errors.Is(err, repository.ErrModuleDefinitionVersionConflict) {
		t.Fatalf("duplicate declaration: %v", err)
	}
	if _, err := repo.CreateCatalogDefinition(false); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateCatalogDefinition(true); !errors.Is(err, repository.ErrModuleDefinitionVersionConflict) {
		t.Fatalf("duplicate administrator intent: %v", err)
	}

	nodes := repository.NewHostNodeRepository(db)
	node := models.HostNode{
		NodeID: "12345678-1234-1234-1234-123456789abc", DisplayName: "registry fixture", NodeKind: "virtual", Enabled: true,
		Addresses: []string{"192.0.2.1"}, AllowedModuleBindings: []models.HostNodeModuleBinding{{ClientID: "addp-meta", ModuleName: "meta"}},
	}
	if err := nodes.Save(ctx, &node, 0, func(*gorm.DB, *models.HostNode, models.HostNode) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, count, err := nodes.List(ctx, 1, 10, models.HostNodeFilter{Search: "192.0.2.1"}); err != nil || count != 1 {
		t.Fatalf("search nodes: count=%d err=%v", count, err)
	}
	req := models.ModuleRegistrationRequest{
		ModuleName: "meta", InstanceID: "meta-1", Role: "backend", ModuleURL: "http://meta.example:8080", ProcessStartedAt: time.Now().UTC().Truncate(time.Microsecond),
		NodeID: node.NodeID, RegistrationClientID: "addp-meta", HostNodeIPs: node.Addresses,
		ProcessMetrics: &commonmodels.ProcessMetricsDeclaration{SchemaVersion: commonmodels.ProcessMetricsSchema, Endpoint: "http://meta.example:8080/metrics"},
	}
	if changed, err := repo.Register(&req, time.Minute); err != nil || !changed {
		t.Fatalf("register: changed=%v err=%v", changed, err)
	}
	if changed, err := repo.Register(&req, time.Minute); err != nil || changed {
		t.Fatalf("renew: changed=%v err=%v", changed, err)
	}
	rows, count, err := repo.ListModuleRuntimeInstances(models.ModuleRuntimeInstanceFilter{NodeIP: "192.0.2.1", Page: 1, PageSize: 10}, time.Now())
	if err != nil || count != 1 || len(rows) != 1 || rows[0].NodeBindingState != "bound" || rows[0].InstanceID != req.InstanceID {
		t.Fatalf("node projection: count=%d rows=%v err=%v", count, rows, err)
	}
	for _, stmt := range []string{"SET declared_node_id=''", "SET process_metrics=NULL", "SET role='worker'"} {
		if err := db.Exec("UPDATE module_runtime_instances " + stmt + " WHERE instance_id='meta-1'").Error; err == nil {
			t.Fatalf("accepted immutable change: %s", stmt)
		}
	}
	live, err := repo.RoutingSnapshot(ctx, nil, "meta")
	if err != nil || len(live.Endpoints) != 1 || live.Endpoints[0].URL != req.ModuleURL {
		t.Fatalf("lease routing: %+v %v", live, err)
	}
	endpoints := []commonmodels.ModuleRoutingEndpoint{{ModuleName: "meta", EndpointID: "external", URL: "http://external.example", ExpiresAt: req.ProcessStartedAt.Add(time.Minute)}}
	bindings := map[string]string{"meta": "bound"}
	var disconnected func([]commonmodels.ModuleRoutingEndpoint) error
	err = repo.WithDiscoveryWriter(ctx, "meta", "bound", func(publish func([]commonmodels.ModuleRoutingEndpoint) error) error {
		if err := repo.WithDiscoveryWriter(ctx, "meta", "bound", func(func([]commonmodels.ModuleRoutingEndpoint) error) error {
			return errors.New("simultaneous writer")
		}); err != nil {
			return err
		}
		for range 2 {
			if err := publish(endpoints); err != nil {
				return err
			}
		}
		// Target just this writer's named lock in the gate-owned MySQL instance.
		var id uint64
		if err := db.Raw("SELECT IS_USED_LOCK(SHA2(CONCAT(DATABASE(), '/system.module_discovery/meta'),256))").Row().Scan(&id); err != nil {
			return err
		}
		if err := db.Exec(fmt.Sprintf("KILL CONNECTION %d", id)).Error; err != nil {
			return err
		}
		disconnected = publish
		if publish(endpoints) == nil {
			return errors.New("disconnected writer published")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	found, err := repo.RoutingSnapshot(ctx, bindings, "meta")
	if err != nil || found.Revision != live.Revision+1 || len(found.Endpoints) != 1 || found.Endpoints[0].EndpointID != "external" {
		t.Fatalf("published routing: %+v %v", found, err)
	}
	err = repo.WithDiscoveryWriter(ctx, "meta", "bound", func(publish func([]commonmodels.ModuleRoutingEndpoint) error) error {
		if err := publish([]commonmodels.ModuleRoutingEndpoint{}); err != nil {
			return err
		}
		if disconnected(endpoints) == nil {
			return errors.New("previous writer restored endpoints after takeover")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	empty, err := repo.RoutingSnapshot(ctx, bindings, "meta")
	if err != nil || empty.Revision != found.Revision+1 || len(empty.Endpoints) != 0 {
		t.Fatalf("withdrawn routing: %+v %v", empty, err)
	}

	t.Run("heartbeat during expiry scan", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		heartbeat := db.WithContext(ctx).Begin()
		if heartbeat.Error != nil {
			t.Fatal(heartbeat.Error)
		}
		defer heartbeat.Rollback()
		var blocker int64
		if err := heartbeat.Raw("SELECT CONNECTION_ID()").Row().Scan(&blocker); err != nil {
			t.Fatal(err)
		}
		var id uint
		if err := heartbeat.Raw("SELECT id FROM module_runtime_instances WHERE id=? FOR UPDATE", rows[0].ID).Row().Scan(&id); err != nil {
			t.Fatal(err)
		}
		cutoff := time.Now().Add(2 * time.Minute)
		type outcome struct {
			changed bool
			err     error
		}
		done := make(chan outcome, 1)
		go func() {
			changed, err := repository.NewModuleRegistryRepository(db.WithContext(ctx)).MarkStaleModules(cutoff)
			done <- outcome{changed, err}
		}()
		// The observer uses the disposable gate account. Neither runtime needs diagnostic grants.
		for {
			var waiting bool
			if err := db.WithContext(ctx).Raw(`SELECT EXISTS(SELECT 1 FROM performance_schema.data_lock_waits w
				JOIN performance_schema.threads b ON b.thread_id=w.blocking_thread_id WHERE b.processlist_id=?)`, blocker).Row().Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if waiting {
				break
			}
			select {
			case result := <-done:
				t.Fatalf("expiry scan finished before heartbeat: %+v", result)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(10 * time.Millisecond):
			}
		}
		if changed, err := repository.NewModuleRegistryRepository(heartbeat).UpdateHeartbeat("meta", "meta-1", 3*time.Minute); err != nil || changed {
			t.Fatalf("renew while sweep waits: changed=%v err=%v", changed, err)
		}
		if err := heartbeat.Commit().Error; err != nil {
			t.Fatal(err)
		}
		result := <-done
		if result.err != nil || result.changed {
			t.Fatalf("sweep invalidated a renewed lease: changed=%v err=%v", result.changed, result.err)
		}
		current, err := repo.RoutingSnapshot(ctx, nil, "meta")
		if err != nil || current.Revision != empty.Revision || len(current.Endpoints) != 1 || !current.Endpoints[0].ExpiresAt.After(cutoff) {
			t.Fatalf("renewal lost or changed topology: %+v err=%v", current, err)
		}
		expiry := cutoff.Add(2 * time.Minute)
		if changed, err := repo.MarkStaleModules(expiry); err != nil || !changed {
			t.Fatalf("expiry: changed=%v err=%v", changed, err)
		}
		if changed, err := repo.MarkStaleModules(expiry); err != nil || changed {
			t.Fatalf("repeat expiry: changed=%v err=%v", changed, err)
		}
		after, err := repo.RoutingSnapshot(ctx, nil, "meta")
		if err != nil || after.Revision != current.Revision+1 || len(after.Endpoints) != 0 {
			t.Fatalf("expired topology: %+v err=%v", after, err)
		}
	})
}
