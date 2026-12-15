package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	commonconfiguration "github.com/addp/common/configuration"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestListConfigurationManagementEntriesFiltersContextPermissionAndModuleStatus(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ModuleDefinition{}, &models.ModuleRuntimeInstance{}, &models.ModuleRegistryState{}); err != nil {
		t.Fatal(err)
	}
	seedManagementPermissions(t, db, "manager", "meta", "transfer", "quality")
	if err := db.Create(&models.ModuleRegistryState{ID: 1, Revision: 1}).Error; err != nil {
		t.Fatal(err)
	}
	registryService := NewModuleRegistryService(repository.NewModuleRegistryRepository(db))

	registrations := []models.ModuleRegistrationRequest{
		configurationRegistration("manager", commonconfiguration.ScopePlatformOnly),
		configurationRegistration("meta", commonconfiguration.ScopeTenantOnly),
		configurationRegistration("transfer", commonconfiguration.ScopePlatformDefaultWithTenantOverride),
		configurationRegistration("quality", commonconfiguration.ScopePlatformOnly),
	}
	for index := range registrations {
		owner := registrations[index].ModuleName
		scopes := []string{commonconfiguration.ScopePlatformOnly, commonconfiguration.ScopeTenantOnly, commonconfiguration.ScopePlatformDefaultWithTenantOverride, commonconfiguration.ScopePlatformOnly}
		if _, err := registryService.PublishDeclaration(owner, 0, configurationFields(owner, scopes[index])); err != nil {
			t.Fatal(err)
		}
		if err := registryService.Register(&registrations[index]); err != nil {
			t.Fatalf("register %s: %v", registrations[index].ModuleName, err)
		}
	}
	var quality models.ModuleDefinition
	if err := db.Where("module_name = ?", "quality").First(&quality).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.ModuleRuntimeInstance{}).Where("module_definition_id = ?", quality.ID).Update("status", models.ModuleRuntimeStatusDown).Error; err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name          string
		contextType   string
		permissions   []string
		wantIDs       []string
		wantAvailable []bool
	}{
		{
			name:          "platform sees platform and shared scopes",
			contextType:   "platform",
			permissions:   []string{"manager.configuration.read", "quality.configuration.read", "transfer.configuration.read"},
			wantIDs:       []string{"manager.configuration", "quality.configuration", "transfer.configuration"},
			wantAvailable: []bool{true, false, true},
		},
		{
			name:          "tenant cannot see platform only scope",
			contextType:   "tenant",
			permissions:   []string{"manager.configuration.read", "meta.configuration.read", "transfer.configuration.read"},
			wantIDs:       []string{"meta.configuration", "transfer.configuration"},
			wantAvailable: []bool{true, true},
		},
		{
			name:          "missing read permission hides entry",
			contextType:   "platform",
			permissions:   []string{},
			wantIDs:       []string{},
			wantAvailable: []bool{},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			permissions := make(map[string]struct{}, len(test.permissions))
			for _, permission := range test.permissions {
				permissions[permission] = struct{}{}
			}
			entries, err := registryService.ListConfigurationManagementEntries(test.contextType, permissions)
			if err != nil {
				t.Fatal(err)
			}
			ids := make([]string, len(entries))
			available := make([]bool, len(entries))
			for index := range entries {
				ids[index] = entries[index].ID
				available[index] = entries[index].Available
			}
			if !reflect.DeepEqual(ids, test.wantIDs) {
				t.Fatalf("entry IDs = %v, want %v", ids, test.wantIDs)
			}
			if !reflect.DeepEqual(available, test.wantAvailable) {
				t.Fatalf("entry availability = %v, want %v", available, test.wantAvailable)
			}
		})
	}
}

func TestModuleRegistrySeparatesDefinitionFromRuntimeInstanceLease(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ModuleDefinition{}, &models.ModuleRuntimeInstance{}, &models.ModuleRegistryState{}); err != nil {
		t.Fatal(err)
	}
	seedManagementPermissions(t, db, "manager")
	if err := db.Create(&models.ModuleRegistryState{ID: 1, Revision: 1}).Error; err != nil {
		t.Fatal(err)
	}
	repo := repository.NewModuleRegistryRepository(db)
	registry := NewModuleRegistryService(repo)
	for name, request := range map[string]*models.ModuleRegistrationRequest{
		"unknown role": {
			ModuleName: "manager", InstanceID: "invalid-role", Role: "api", ProcessStartedAt: time.Now(),
		},
		"backend without URL": {
			ModuleName: "manager", InstanceID: "invalid-backend", Role: models.ModuleRuntimeRoleBackend, ProcessStartedAt: time.Now(),
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := registry.Register(request); !errors.Is(err, ErrInvalidModuleRegistration) {
				t.Fatalf("Register() error = %v, want invalid registration", err)
			}
		})
	}
	backend := &models.ModuleRegistrationRequest{ProcessStartedAt: time.Now(),
		ModuleName: "manager", InstanceID: "backend-a", Role: models.ModuleRuntimeRoleBackend,
		ModuleURL: "http://manager-a:8080",
	}
	worker := &models.ModuleRegistrationRequest{ProcessStartedAt: time.Now(),
		ModuleName: "manager", InstanceID: "worker-a", Role: models.ModuleRuntimeRoleWorker,
	}
	if _, err := registry.PublishDeclaration("manager", 0, configurationFields("manager", commonconfiguration.ScopePlatformOnly)); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(backend); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(worker); err != nil {
		t.Fatal(err)
	}
	module, err := registry.GetModule("manager")
	if err != nil {
		t.Fatal(err)
	}
	if len(module.Instances) != 2 || module.ID == 0 {
		t.Fatalf("module = %#v", module)
	}
	if module.ConfigurationManagement == nil || len(module.ConfigurationManagement.Entries) != 1 {
		t.Fatalf("worker registration cleared module definition: %#v", module.ConfigurationManagement)
	}

	if err := db.Model(&models.ModuleDefinition{}).Where("id = ?", module.ID).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	backend.ModuleURL = "http://manager-b:8080"
	if err := registry.Register(backend); err != nil {
		t.Fatal(err)
	}
	if err := registry.SendHeartbeat("manager", "backend-a"); err != nil {
		t.Fatal(err)
	}
	module, err = registry.GetModule("manager")
	if err != nil {
		t.Fatal(err)
	}
	if module.Enabled {
		t.Fatal("heartbeat overwrote administrator enabled=false")
	}
	active, err := registry.ListActiveModules()
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 0 {
		t.Fatalf("disabled module appeared active: %#v", active)
	}

	if _, err := repo.MarkStaleModules(time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	module, err = registry.GetModule("manager")
	if err != nil {
		t.Fatalf("stale instances removed persistent definition: %v", err)
	}
	for _, instance := range module.Instances {
		if instance.Status != models.ModuleRuntimeStatusDown {
			t.Fatalf("instance remained up: %#v", instance)
		}
	}
	if err := registry.SendHeartbeat("manager", "missing-instance"); !errors.Is(err, commonapi.ErrNotFound) {
		t.Fatalf("missing instance heartbeat error = %v", err)
	}
}

func TestModuleRegistrySeparatesBoundedCurrentProjectionFromPaginatedHistory(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ModuleDefinition{}, &models.ModuleRuntimeInstance{}, &models.ModuleRegistryState{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.ModuleRegistryState{ID: 1, Revision: 1}).Error; err != nil {
		t.Fatal(err)
	}
	registry := NewModuleRegistryService(repository.NewModuleRegistryRepository(db))
	publishForTest(t, registry, "manager", "service")
	register := func(instanceID, role, moduleURL string) {
		t.Helper()
		if err := registry.Register(&models.ModuleRegistrationRequest{ProcessStartedAt: time.Now(),
			ModuleName: "manager", InstanceID: instanceID, Role: role,
			ModuleURL: moduleURL,
		}); err != nil {
			t.Fatalf("register %s: %v", instanceID, err)
		}
	}
	register("backend-old", models.ModuleRuntimeRoleBackend, "http://manager-old:8081")
	if err := registry.Deregister("manager", "backend-old"); err != nil {
		t.Fatal(err)
	}
	register("backend-current", models.ModuleRuntimeRoleBackend, "http://manager-current:8081")
	register("backend-current-second", models.ModuleRuntimeRoleBackend, "http://manager-current-second:8081")
	register("worker-old", models.ModuleRuntimeRoleWorker, "")
	if err := registry.Deregister("manager", "worker-old"); err != nil {
		t.Fatal(err)
	}
	register("worker-latest", models.ModuleRuntimeRoleWorker, "")
	if err := registry.Deregister("manager", "worker-latest"); err != nil {
		t.Fatal(err)
	}
	register("scheduler-current", models.ModuleRuntimeRoleScheduler, "")
	if err := registry.Register(&models.ModuleRegistrationRequest{ProcessStartedAt: time.Now(),
		ModuleName: "service", InstanceID: "service-old", Role: models.ModuleRuntimeRoleBackend,
		ModuleURL: "http://service-old:8086",
	}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Deregister("service", "service-old"); err != nil {
		t.Fatal(err)
	}

	module, err := registry.GetModule("manager")
	if err != nil {
		t.Fatal(err)
	}
	if len(module.Instances) != 4 {
		t.Fatalf("current projection instances = %#v, want every effective-up instance and one fallback for an offline-only role", module.Instances)
	}
	projection := make(map[string]map[string]struct{}, len(module.Instances))
	for _, instance := range module.Instances {
		if projection[instance.Role] == nil {
			projection[instance.Role] = make(map[string]struct{})
		}
		projection[instance.Role][instance.InstanceID] = struct{}{}
	}
	if _, ok := projection[models.ModuleRuntimeRoleBackend]["backend-current"]; !ok {
		t.Fatalf("current projection = %#v", projection)
	}
	if _, ok := projection[models.ModuleRuntimeRoleBackend]["backend-current-second"]; !ok {
		t.Fatalf("current projection = %#v", projection)
	}
	if _, ok := projection[models.ModuleRuntimeRoleWorker]["worker-latest"]; !ok {
		t.Fatalf("current projection = %#v", projection)
	}
	if _, ok := projection[models.ModuleRuntimeRoleScheduler]["scheduler-current"]; !ok {
		t.Fatalf("current projection = %#v", projection)
	}

	page, total, err := registry.ListModuleRuntimeInstances(models.ModuleRuntimeInstanceFilter{
		ModuleName: "manager", Page: 1, PageSize: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != 6 || len(page) != 2 || page[0].InstanceID != "scheduler-current" || page[1].InstanceID != "worker-latest" {
		t.Fatalf("history page = %#v, total=%d", page, total)
	}

	exact, exactTotal, exactErr := registry.ListModuleRuntimeInstances(models.ModuleRuntimeInstanceFilter{IDs: []uint{page[0].ID}, Page: 1, PageSize: 100})
	if exactErr != nil || exactTotal != 1 || len(exact) != 1 || exact[0].ID != page[0].ID {
		t.Fatalf("exact IDs include foreign records: %+v %d %v", exact, exactTotal, exactErr)
	}
	missing, missingTotal, missingErr := registry.ListModuleRuntimeInstances(models.ModuleRuntimeInstanceFilter{IDs: []uint{999999}, Page: 1, PageSize: 100})
	if missingErr != nil || missingTotal != 0 || len(missing) != 0 {
		t.Fatal("missing IDs projected fallback", missing, missingTotal, missingErr)
	}
	for _, ids := range [][]uint{{0}, {page[0].ID, page[0].ID}} {
		if _, _, err := registry.ListModuleRuntimeInstances(models.ModuleRuntimeInstanceFilter{IDs: ids, Page: 1, PageSize: 100}); !errors.Is(err, ErrInvalidModuleRuntimeInstanceQuery) {
			t.Fatal("invalid IDs accepted", ids, err)
		}
	}

	up, upTotal, err := registry.ListModuleRuntimeInstances(models.ModuleRuntimeInstanceFilter{
		ModuleName: "manager", Status: models.ModuleRuntimeStatusUp, Page: 1, PageSize: 10,
	})
	if err != nil || upTotal != 3 || len(up) != 3 {
		t.Fatalf("up history = %#v, total=%d, error=%v", up, upTotal, err)
	}
	down, downTotal, err := registry.ListModuleRuntimeInstances(models.ModuleRuntimeInstanceFilter{
		ModuleName: "manager", Status: models.ModuleRuntimeStatusDown, Page: 1, PageSize: 10,
	})
	if err != nil || downTotal != 3 || len(down) != 3 || down[0].InstanceID != "worker-latest" {
		t.Fatalf("down history = %#v, total=%d, error=%v", down, downTotal, err)
	}
	workers, workerTotal, err := registry.ListModuleRuntimeInstances(models.ModuleRuntimeInstanceFilter{
		ModuleName: "manager", Role: models.ModuleRuntimeRoleWorker, Page: 1, PageSize: 10,
	})
	if err != nil || workerTotal != 2 || len(workers) != 2 {
		t.Fatalf("worker history = %#v, total=%d, error=%v", workers, workerTotal, err)
	}
	if _, _, err := registry.ListModuleRuntimeInstances(models.ModuleRuntimeInstanceFilter{
		Role: "api", Page: 1, PageSize: 10,
	}); !errors.Is(err, ErrInvalidModuleRuntimeInstanceQuery) {
		t.Fatalf("invalid role error = %v", err)
	}
}

func TestModuleRoutingRevisionChangesOnlyWithTopologyAndWatchReturnsFreshSnapshot(t *testing.T) {
	db := newServiceTestDB(t)
	if err := db.AutoMigrate(&models.ModuleDefinition{}, &models.ModuleRuntimeInstance{}, &models.ModuleRegistryState{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.ModuleRegistryState{ID: 1, Revision: 1}).Error; err != nil {
		t.Fatal(err)
	}
	repo := repository.NewModuleRegistryRepository(db)
	registry := NewModuleRegistryService(repo)
	publishForTest(t, registry, "manager")
	registration := &models.ModuleRegistrationRequest{ProcessStartedAt: time.Now(),
		ModuleName: "manager", InstanceID: "manager-a", Role: models.ModuleRuntimeRoleBackend,
		ModuleURL: "http://manager-a:8081",
	}

	if err := registry.Register(registration); err != nil {
		t.Fatal(err)
	}
	revision, err := repo.GetRegistryRevision(t.Context())
	if err != nil || revision != 2 {
		t.Fatalf("revision after registration = %d, error=%v, want 2", revision, err)
	}
	if err := registry.Register(registration); err != nil {
		t.Fatal(err)
	}
	if err := registry.SendHeartbeat("manager", "manager-a"); err != nil {
		t.Fatal(err)
	}
	if revision, _ = repo.GetRegistryRevision(t.Context()); revision != 2 {
		t.Fatalf("idempotent registration and heartbeat changed revision to %d", revision)
	}

	snapshot, err := registry.WatchRoutingSnapshot(context.Background(), revision, 20*time.Millisecond)
	if err != nil || snapshot.Revision != revision || len(snapshot.Endpoints) != 1 {
		t.Fatalf("timeout snapshot = %#v, error=%v", snapshot, err)
	}

	watchRead := make(chan struct{})
	var readOnce sync.Once
	if err := db.Callback().Query().After("gorm:query").Register("test:watch_initial_revision", func(tx *gorm.DB) {
		if tx.Statement.Table == "module_registry_state" {
			readOnce.Do(func() { close(watchRead) })
		}
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan struct{})
	var watchErr error
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("routing watch did not finish")
		}
	})
	go func() {
		defer close(done)
		snapshot, watchErr = registry.WatchRoutingSnapshot(ctx, revision, time.Second)
	}()
	select {
	case <-watchRead:
	case <-ctx.Done():
		t.Fatal("routing watch did not read the initial revision")
	}
	registration.ModuleURL = "http://manager-b:8081"
	if err := registry.Register(registration); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("routing watch did not return after registration")
	}
	if watchErr != nil {
		t.Fatal(watchErr)
	}
	if snapshot.Revision != 3 || len(snapshot.Endpoints) != 1 || snapshot.Endpoints[0].URL != registration.ModuleURL {
		t.Fatalf("changed topology snapshot = %#v", snapshot)
	}

	if err := registry.Deregister("manager", "manager-a"); err != nil {
		t.Fatal(err)
	}
	if revision, _ = repo.GetRegistryRevision(t.Context()); revision != 4 {
		t.Fatalf("revision after deregistration = %d, want 4", revision)
	}
}

func TestModuleDefinitionAdminUpdateUsesVersionAndKeepsRegistrationIdempotent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ModuleDefinition{}, &models.ModuleRuntimeInstance{}, &models.ModuleRegistryState{}); err != nil {
		t.Fatal(err)
	}
	seedManagementPermissions(t, db, "manager")
	if err := db.Create(&models.ModuleRegistryState{ID: 1, Revision: 1}).Error; err != nil {
		t.Fatal(err)
	}
	registry := NewModuleRegistryService(repository.NewModuleRegistryRepository(db))
	fields := configurationFields("manager", commonconfiguration.ScopePlatformOnly)
	if _, err := registry.PublishDeclaration("manager", 0, fields); err != nil {
		t.Fatal(err)
	}
	registration := configurationRegistration("manager", commonconfiguration.ScopePlatformOnly)
	if err := registry.Register(&registration); err != nil {
		t.Fatal(err)
	}
	module, err := registry.GetModule("manager")
	if err != nil {
		t.Fatal(err)
	}
	if module.Version != 1 || !module.Enabled {
		t.Fatalf("initial module = %#v", module)
	}

	disabled := false
	updated, err := registry.UpdateModuleDefinition("manager", &models.ModuleDefinitionUpdateRequest{
		Enabled: &disabled, Version: module.Version,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Enabled || updated.Version != 2 {
		t.Fatalf("updated module = %#v", updated)
	}
	if _, err := registry.UpdateModuleDefinition("manager", &models.ModuleDefinitionUpdateRequest{
		Enabled: &disabled, Version: 1,
	}); !errors.Is(err, ErrModuleDefinitionVersionConflict) {
		t.Fatalf("stale update error = %v, want version conflict", err)
	}

	if err := registry.Register(&registration); err != nil {
		t.Fatal(err)
	}
	afterIdempotentRegistration, err := registry.GetModule("manager")
	if err != nil {
		t.Fatal(err)
	}
	if afterIdempotentRegistration.Version != 2 || afterIdempotentRegistration.Enabled {
		t.Fatalf("idempotent registration changed administrator state: %#v", afterIdempotentRegistration)
	}

	*fields.RoutePrefix = "/manager-v2"
	if _, err := registry.PublishDeclaration("manager", 2, fields); err != nil {
		t.Fatal(err)
	}
	afterDeclarationChange, err := registry.GetModule("manager")
	if err != nil {
		t.Fatal(err)
	}
	if afterDeclarationChange.Version != 3 || afterDeclarationChange.RoutePrefix != "/manager-v2" || afterDeclarationChange.Enabled {
		t.Fatalf("owner declaration update = %#v", afterDeclarationChange)
	}

	enabled := true
	if _, err := registry.UpdateModuleDefinition("missing", &models.ModuleDefinitionUpdateRequest{
		Enabled: &enabled, Version: 1,
	}); !errors.Is(err, commonapi.ErrNotFound) {
		t.Fatalf("missing module update error = %v, want not found", err)
	}
}

func configurationRegistration(owner, scopeType string) models.ModuleRegistrationRequest {
	return models.ModuleRegistrationRequest{ProcessStartedAt: time.Now(),
		ModuleName: owner,
		InstanceID: owner + "-backend-test",
		Role:       models.ModuleRuntimeRoleBackend,
		ModuleURL:  "http://" + owner + ":8080",
	}
}

func configurationFields(owner, scopeType string) models.ModuleDeclarationFields {
	prefix := "/" + owner
	return models.ModuleDeclarationFields{RoutePrefix: &prefix, ConfigurationManagement: &commonconfiguration.ManagementDeclaration{
		SchemaVersion: commonconfiguration.ManagementSchemaVersion,
		Entries: []commonconfiguration.ManagementEntry{{
			ID:               owner + ".configuration",
			OwnerModule:      owner,
			ScopeTypes:       []string{scopeType},
			FrontendRoute:    "/" + owner + "/settings/configuration",
			ReadPermission:   owner + ".configuration.read",
			UpdatePermission: owner + ".configuration.update",
		}},
	}}
}
func publishForTest(t *testing.T, registry *ModuleRegistryService, names ...string) {
	t.Helper()
	for _, name := range names {
		prefix := "/" + name
		if name == "gateway" {
			prefix = ""
		}
		if _, err := registry.PublishDeclaration(name, 0, models.ModuleDeclarationFields{RoutePrefix: &prefix}); err != nil {
			t.Fatal(err)
		}
	}
}
func seedManagementPermissions(t *testing.T, db *gorm.DB, owners ...string) {
	t.Helper()
	if err := db.Exec(`CREATE TABLE permissions (permission_key text PRIMARY KEY, owner_module text NOT NULL, status text NOT NULL)`).Error; err != nil {
		t.Fatal(err)
	}
	for _, owner := range owners {
		for _, action := range []string{"read", "update"} {
			if err := db.Exec(`INSERT INTO permissions (permission_key, owner_module, status) VALUES (?, ?, 'active')`,
				owner+".configuration."+action, owner).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestModuleRegistrationChecksPermissionCatalogOwnership(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ModuleDefinition{}, &models.ModuleRuntimeInstance{}, &models.ModuleRegistryState{}); err != nil {
		t.Fatal(err)
	}
	seedManagementPermissions(t, db, "manager")
	for _, action := range []string{"read", "update"} {
		if err := db.Exec(`INSERT INTO permissions (permission_key, owner_module, status) VALUES (?, 'system', 'active')`,
			"iam.security_policy."+action).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&models.ModuleRegistryState{ID: 1, Revision: 1}).Error; err != nil {
		t.Fatal(err)
	}
	registry := NewModuleRegistryService(repository.NewModuleRegistryRepository(db))
	prefix := "/system"
	fields := models.ModuleDeclarationFields{RoutePrefix: &prefix, ConfigurationManagement: &commonconfiguration.ManagementDeclaration{
		SchemaVersion: commonconfiguration.ManagementSchemaVersion,
		Entries: []commonconfiguration.ManagementEntry{{
			ID: "system.iam_security_policy", OwnerModule: "system",
			ScopeTypes: []string{commonconfiguration.ScopePlatformOnly}, FrontendRoute: "/system/iam/security",
			ReadPermission: "iam.security_policy.read", UpdatePermission: "iam.security_policy.update",
		}},
	}}
	if _, err := registry.PublishDeclaration("system", 0, fields); err != nil {
		t.Fatalf("System permission namespace differs from owner but catalog authorizes it: %v", err)
	}
	fields.ConfigurationManagement.Entries[0].UpdatePermission = "manager.configuration.update"
	if _, err := registry.PublishDeclaration("system", 1, fields); !errors.Is(err, ErrInvalidModuleRegistration) {
		t.Fatalf("cross-owner permission error = %v, want invalid registration", err)
	}
}

func TestCatalogDeploymentDeclarationDoesNotCreateRuntimeOrOverwriteIntent(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		name := "disabled"
		if enabled {
			name = "enabled"
		}
		t.Run(name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared"), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			if err := db.AutoMigrate(&models.ModuleDefinition{}, &models.ModuleRuntimeInstance{}, &models.ModuleRegistryState{}); err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&models.ModuleRegistryState{ID: 1, Revision: 1}).Error; err != nil {
				t.Fatal(err)
			}
			repo := repository.NewModuleRegistryRepository(db)
			registry := NewModuleRegistryService(repo)
			created, err := registry.CreateModuleDefinition(&models.ModuleDefinitionCreateRequest{ModuleName: "catalog", Enabled: &enabled})
			if err != nil {
				t.Fatal(err)
			}
			if created.Enabled != enabled || created.Version != 1 || len(created.Instances) != 0 || created.ModuleName != "catalog" {
				t.Fatalf("declaration = %#v", created)
			}
			revision, err := repo.GetRegistryRevision(t.Context())
			if err != nil || revision != 2 {
				t.Fatalf("revision=%d error=%v", revision, err)
			}
			opposite := !enabled
			if _, err := registry.CreateModuleDefinition(&models.ModuleDefinitionCreateRequest{ModuleName: "catalog", Enabled: &opposite}); !errors.Is(err, ErrModuleDefinitionVersionConflict) {
				t.Fatalf("duplicate declaration: %v", err)
			}
			after, _ := repo.GetRegistryRevision(t.Context())
			if after != revision {
				t.Fatal("conflict changed registry revision")
			}
			// A real owner registration may publish runtime facts but must preserve administrator intent.
			registration := models.ModuleRegistrationRequest{ModuleName: "catalog", InstanceID: "catalog-1", Role: models.ModuleRuntimeRoleBackend, ModuleURL: "http://catalog:8192", ProcessStartedAt: time.Now()}
			if err := registry.Register(&registration); !errors.Is(err, ErrModuleDeclarationNotPublished) {
				t.Fatal(err)
			}
			prefix := "/catalog"
			if _, err := registry.PublishDeclaration("catalog", 1, models.ModuleDeclarationFields{RoutePrefix: &prefix}); err != nil {
				t.Fatal(err)
			}
			if err := registry.Register(&registration); err != nil {
				t.Fatal(err)
			}
			got, err := registry.GetModule("catalog")
			if err != nil || got.Enabled != enabled || got.Version != 2 {
				t.Fatalf("registration changed intent: %#v, %v", got, err)
			}
			changed, err := registry.UpdateModuleDefinition("catalog", &models.ModuleDefinitionUpdateRequest{Enabled: &opposite, Version: got.Version})
			if err != nil || changed.Enabled != opposite || changed.Version != 3 {
				t.Fatalf("update = %#v, %v", changed, err)
			}
			if err := registry.Register(&registration); err != nil {
				t.Fatal(err)
			}
			got, err = registry.GetModule("catalog")
			if err != nil || got.Enabled != opposite || got.Version != 3 {
				t.Fatalf("reregistration changed intent: %#v, %v", got, err)
			}
		})
	}
}

func TestCatalogDeploymentDeclarationRequiresExplicitSupportedIntent(t *testing.T) {
	s := NewModuleRegistryService(nil)
	for _, input := range []*models.ModuleDefinitionCreateRequest{nil, {}, {ModuleName: "catalog"}, {ModuleName: "manager", Enabled: boolPointer(false)}} {
		if _, err := s.CreateModuleDefinition(input); !errors.Is(err, ErrInvalidModuleRegistration) {
			t.Fatalf("input %#v: %v", input, err)
		}
	}
}

func TestCatalogRoutingSourceKeepsProcessRegistrySeparate(t *testing.T) {
	db := newServiceTestDB(t)
	if err := db.AutoMigrate(&models.ModuleDefinition{}, &models.ModuleRuntimeInstance{}, &models.ModuleRegistryState{}, &models.ModuleDiscoverySnapshot{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.ModuleRegistryState{ID: 1, Revision: 1}).Error; err != nil {
		t.Fatal(err)
	}
	repo := repository.NewModuleRegistryRepository(db)
	registry := NewModuleRegistryService(repo)
	publishForTest(t, registry, "catalog")
	if err := registry.Register(&models.ModuleRegistrationRequest{ProcessStartedAt: time.Now(), ModuleName: "catalog", Role: models.ModuleRuntimeRoleBackend, InstanceID: "process", ModuleURL: "http://legacy:8192"}); err != nil {
		t.Fatal(err)
	}
	read := func(want string) {
		t.Helper()
		snap, err := registry.WatchRoutingSnapshot(context.Background(), 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if want == "" {
			if snap.Endpoints == nil || len(snap.Endpoints) != 0 {
				t.Fatalf("want empty endpoints, got %#v", snap.Endpoints)
			}
			return
		}
		if len(snap.Endpoints) != 1 || snap.Endpoints[0].EndpointID != want {
			t.Fatalf("want %s, got %+v", want, snap)
		}
	}
	read("process")
	registry.discoveryBindings = map[string]string{"catalog": "binding-a"}
	read("")
	endpoints := []commonmodels.ModuleRoutingEndpoint{{ModuleName: "catalog", EndpointID: "pod/http", URL: "http://10.42.1.7:8192", ExpiresAt: time.Now().Add(time.Minute)}}
	save := func() {
		t.Helper()
		payload, err := json.Marshal(endpoints)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Save(&models.ModuleDiscoverySnapshot{ModuleName: "catalog", BindingID: "binding-a", Endpoints: payload}).Error; err != nil {
			t.Fatal(err)
		}
	}
	save()
	// Another System process reads the same database snapshot from its first request.
	registry = NewModuleRegistryService(repository.NewModuleRegistryRepository(db))
	registry.discoveryBindings = map[string]string{"catalog": "other-binding"}
	read("")
	registry.discoveryBindings = map[string]string{"catalog": "binding-a"}
	read("pod/http")
	if err := db.Model(&models.ModuleDefinition{}).Where("module_name = ?", "catalog").Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	read("")
	if err := db.Model(&models.ModuleDefinition{}).Where("module_name = ?", "catalog").Update("enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	endpoints[0].ExpiresAt = time.Now()
	save()
	read("")
	var instances []models.ModuleRuntimeInstance
	if err := db.Find(&instances).Error; err != nil || len(instances) != 1 || instances[0].InstanceID != "process" {
		t.Fatalf("process registry: %+v, error %v", instances, err)
	}
}

func TestMetaBackgroundRegistrationCannotEnterModuleHTTPRoute(t *testing.T) {
	db := newServiceTestDB(t)
	if err := db.AutoMigrate(&models.ModuleDefinition{}, &models.ModuleRuntimeInstance{}, &models.ModuleRegistryState{}, &models.ModuleDiscoverySnapshot{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.ModuleRegistryState{ID: 1, Revision: 1}).Error; err != nil {
		t.Fatal(err)
	}
	registry := NewModuleRegistryService(repository.NewModuleRegistryRepository(db))
	registry.discoveryBindings = map[string]string{"meta": "meta-service-uid", "catalog": "catalog-service-uid"}
	for _, module := range []string{"meta", "manager"} {
		publishForTest(t, registry, module)
		if err := registry.Register(&models.ModuleRegistrationRequest{ModuleName: module, InstanceID: module + "-process", Role: models.ModuleRuntimeRoleBackend, ModuleURL: "http://" + module + ":8080", ProcessStartedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	verify := func(module, want string) {
		t.Helper()
		endpoints, err := registry.ListModuleEndpoints(context.Background(), module)
		if err != nil || (want == "" && len(endpoints) != 0) || (want != "" && (len(endpoints) != 1 || endpoints[0].EndpointID != want || endpoints[0].ModuleName != module)) {
			t.Fatalf("%s endpoints=%+v err=%v", module, endpoints, err)
		}
	}
	verify("meta", "")
	verify("manager", "manager-process")
	eps := []commonmodels.ModuleRoutingEndpoint{{ModuleName: "meta", EndpointID: "meta-pod/http", URL: "http://pod:8080", ExpiresAt: time.Now().Add(time.Minute)}}
	data, err := json.Marshal(eps)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.ModuleDiscoverySnapshot{ModuleName: "meta", BindingID: registry.discoveryBindings["meta"], Endpoints: data}).Error; err != nil {
		t.Fatal(err)
	}
	verify("meta", "meta-pod/http")
	verify("manager", "manager-process")
	verify("catalog", "")
	var instance models.ModuleRuntimeInstance
	if err := db.Where("instance_id = ? AND status = ?", "meta-process", "up").First(&instance).Error; err != nil {
		t.Fatal(err)
	}
}
