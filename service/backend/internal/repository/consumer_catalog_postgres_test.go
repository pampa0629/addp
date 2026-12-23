package repository

import (
	"errors"
	"os"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	"github.com/addp/service/internal/models"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestConsumerCatalogAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("SERVICE_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("SERVICE_POSTGRES_TEST_DSN is not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open PostgreSQL: %v", err)
	}
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatalf("begin transaction: %v", tx.Error)
	}
	defer tx.Rollback()
	if err := tx.Exec("DROP SCHEMA IF EXISTS service CASCADE").Error; err != nil {
		t.Fatalf("drop Service schema: %v", err)
	}
	if err := tx.Exec("CREATE SCHEMA service").Error; err != nil {
		t.Fatalf("create Service schema: %v", err)
	}
	if err := AutoMigrate(tx); err != nil {
		t.Fatalf("AutoMigrate() error = %v", err)
	}

	t.Run("map publication binding", func(t *testing.T) { checkMapPublicationBinding(t, tx) })

	t.Run("member grants are keyed by tenant, query and membership", func(t *testing.T) {
		grant := models.QueryAccessRule{TenantID: 7, QueryServiceID: 53, MembershipID: 42, OwnerID: 1, Permission: "service.data_read.execute", Effect: "allow", GrantedAt: time.Now().UTC()}
		for _, ids := range [][3]uint{{7, 53, 42}, {7, 54, 42}, {8, 53, 42}, {7, 53, 43}} {
			row := grant
			row.TenantID, row.QueryServiceID, row.MembershipID = ids[0], ids[1], ids[2]
			if err := tx.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
		}
		if result := tx.Model(&grant).Update("revoked_at", time.Now().UTC()); result.Error != nil || result.RowsAffected != 1 {
			t.Fatalf("revoke: %v rows=%d", result.Error, result.RowsAffected)
		}
		var active int64
		if err := tx.Model(&models.QueryAccessRule{}).Where("revoked_at IS NULL").Count(&active).Error; err != nil || active != 3 {
			t.Fatalf("remaining grants=%d err=%v", active, err)
		}
	})
	t.Run("managers are scoped to one service", func(t *testing.T) {
		query := models.ApplicationManager{TenantID: 7, ServiceType: "query", ServiceID: 53, MembershipID: 42}
		layer := query
		layer.ServiceType = "map"
		if err := tx.Create(&[]models.ApplicationManager{query, layer}).Error; err != nil {
			t.Fatal(err)
		}
		if result := tx.Delete(&layer); result.Error != nil || result.RowsAffected != 1 {
			t.Fatalf("remove map manager: rows=%d err=%v", result.RowsAffected, result.Error)
		}
		var remaining []models.ApplicationManager
		if err := tx.Find(&remaining).Error; err != nil || len(remaining) != 1 || remaining[0] != query {
			t.Fatalf("query manager after map removal: %v err=%v", remaining, err)
		}
	})

	checkConsumerCatalog(t, tx)
}

func TestConsumerCatalogAgainstMySQL(t *testing.T) {
	if os.Getenv("ADDP_TEST_MYSQL_SERVICE_REPOSITORY") != "1" {
		t.Skip("requires a gate-owned Service database")
	}
	driver, err := platformmysql.Dialector(database.Config{
		Host: os.Getenv("ADDP_TEST_MYSQL_HOST"), Port: os.Getenv("ADDP_TEST_MYSQL_PORT"),
		User: os.Getenv("ADDP_TEST_MYSQL_USER"), Password: os.Getenv("ADDP_TEST_MYSQL_PASSWORD"), DBName: "service",
	})
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(driver, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.Exec(`CREATE TABLE service.query_services (
		id BIGINT PRIMARY KEY AUTO_INCREMENT, tenant_id BIGINT, service_name VARCHAR(255), title VARCHAR(255),
		description TEXT, config_type VARCHAR(50), engine_id BIGINT, sql_query TEXT, status VARCHAR(50),
		data_config JSON, protocols JSON, named_parameters JSON, owner_membership_id BIGINT DEFAULT 0, public_access BOOLEAN DEFAULT false, created_by BIGINT DEFAULT 1, created_at DATETIME, updated_at DATETIME
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ServiceManager{}, &models.QueryAccessRule{}); err != nil {
		t.Fatal(err)
	}
	checkConsumerCatalog(t, db)

	if err := db.Exec(`INSERT INTO service.query_services (tenant_id, service_name, title, config_type, data_config) VALUES
		(7,'sales','Sales','analytical','{"source_snapshot":{"metric_source":{"implementation_id":9007199254740993,"revision_id":2}}}'),
		(7,'stale','Sales','analytical','{"source_snapshot":{"metric_source":{"implementation_id":9007199254740993,"revision_id":1}}}'),
		(8,'foreign','Sales','analytical','{"source_snapshot":{"metric_source":{"implementation_id":9007199254740993,"revision_id":2}}}')`).Error; err != nil {
		t.Fatal(err)
	}
	rows, total, err := NewQueryServiceRepository(db).List(7, 0, 10, models.QueryServiceListFilter{Actor: models.ServiceActor{Tenant: 7, Principal: 1, Membership: 2},
		Search: "sAlEs", MetricSource: &models.MetricSourceRequest{ImplementationID: 9007199254740993, RevisionID: 2},
	})
	if err != nil || total != 1 || len(rows) != 1 || rows[0].ServiceName != "sales" {
		t.Fatalf("metric source list=%v total=%d err=%v", rows, total, err)
	}
}

func checkConsumerCatalog(t *testing.T, tx *gorm.DB) {
	t.Helper()
	fixtures := []models.QueryService{
		consumerCatalogService("alpha", "Alpha", 7, "active", true, false),
		consumerCatalogService("beta", "Beta spatial", 7, "active", true, true),
		consumerCatalogService("inactive", "Inactive", 7, "inactive", true, false),
		consumerCatalogService("disabled", "REST disabled", 7, "active", false, false),
		consumerCatalogService("other-tenant", "Other tenant", 8, "active", true, false),
	}
	wrongType := consumerCatalogService("string", "String flag", 7, "active", true, false)
	wrongType.Protocols = models.JSONB{"rest_api": map[string]any{"enabled": "true"}}
	fixtures = append(fixtures, wrongType)
	fixtures[0].DataConfig = models.JSONB{"source_snapshot": map[string]any{"spatial": map[string]any{"primary_geometry_column": nil}}}
	for index := range fixtures {
		if err := tx.Select("TenantID", "ServiceName", "Title", "ConfigType", "EngineID", "SqlQuery", "Status", "CreatedBy",
			"DataConfig", "Protocols", "NamedParameters", "CreatedAt", "UpdatedAt").Create(&fixtures[index]).Error; err != nil {
			t.Fatalf("create fixture %s: %v", fixtures[index].ServiceName, err)
		}
	}
	repo := NewQueryServiceRepository(tx)

	// Workbench must see only the authorized service, including the total
	// and direct descriptor. A grant on a map with this ID cannot qualify.
	viewer := models.ServiceActor{Tenant: 7, Principal: 33, Membership: 26}
	check := func(want int64) {
		t.Helper()
		rows, total, err := repo.ListConsumerServices(models.ConsumerServiceListFilter{TenantID: 7, Actor: viewer, Limit: 1})
		if err != nil || total != want || int64(len(rows)) != want || (want == 1 && rows[0].ID != fixtures[1].ID) {
			t.Fatalf("scoped page total=%d rows=%v err=%v", total, rows, err)
		}
		_, err = repo.GetConsumerServiceByID(7, fixtures[1].ID, viewer)
		if (want == 0 && !errors.Is(err, commonapi.ErrNotFound)) || (want == 1 && err != nil) {
			t.Fatalf("descriptor count=%d err=%v", want, err)
		}
	}
	manager := models.ServiceManager{TenantID: 7, ServiceType: "map", ServiceID: fixtures[1].ID, MembershipID: 26}
	if err := tx.Create(&manager).Error; err != nil {
		t.Fatal(err)
	}
	check(0)
	grant := models.QueryAccessRule{TenantID: 7, QueryServiceID: fixtures[1].ID, MembershipID: 26, OwnerID: 1, Permission: "service.data_read.execute", Effect: "allow", GrantedAt: time.Now().UTC()}
	if err := tx.Create(&grant).Error; err != nil {
		t.Fatal(err)
	}
	check(1)
	if err := tx.Model(&grant).Update("revoked_at", time.Now().UTC()).Error; err != nil {
		t.Fatal(err)
	}
	check(0)
	manager.ServiceType = "query"
	if err := tx.Create(&manager).Error; err != nil {
		t.Fatal(err)
	}
	check(1)
	firstPage, total, err := repo.ListConsumerServices(models.ConsumerServiceListFilter{Actor: models.ServiceActor{Tenant: 7, Principal: 1, Membership: 2},
		TenantID: 7, Offset: 0, Limit: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(firstPage) != 1 || firstPage[0].ServiceName != "alpha" {
		t.Fatalf("first page = %#v total=%d", firstPage, total)
	}
	spatial, total, err := repo.ListConsumerServices(models.ConsumerServiceListFilter{Actor: models.ServiceActor{Tenant: 7, Principal: 1, Membership: 2},
		TenantID: 7, OutputKind: models.ConsumerOutputKindSpatialTabular, Offset: 0, Limit: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(spatial) != 1 || spatial[0].ServiceName != "beta" {
		t.Fatalf("spatial list = %#v total=%d", spatial, total)
	}
	tabular, total, err := repo.ListConsumerServices(models.ConsumerServiceListFilter{Actor: models.ServiceActor{Tenant: 7, Principal: 1, Membership: 2}, TenantID: 7, OutputKind: models.ConsumerOutputKindTabular, Limit: 20})
	if err != nil || total != 1 || len(tabular) != 1 || tabular[0].ServiceName != "alpha" {
		t.Fatalf("tabular list=%v total=%d error=%v", tabular, total, err)
	}
	searched, total, err := repo.ListConsumerServices(models.ConsumerServiceListFilter{Actor: models.ServiceActor{Tenant: 7, Principal: 1, Membership: 2},
		TenantID: 7, Search: "sPaTiAl", Offset: 0, Limit: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(searched) != 1 || searched[0].ServiceName != "beta" {
		t.Fatalf("searched list = %#v total=%d", searched, total)
	}
	if _, err := repo.GetConsumerServiceByID(7, fixtures[2].ID, models.ServiceActor{Tenant: 7, Principal: 1, Membership: 2}); !errors.Is(err, commonapi.ErrNotFound) {
		t.Fatalf("inactive detail error = %v, want not found", err)
	}
	if detail, err := repo.GetConsumerServiceByID(7, fixtures[1].ID, models.ServiceActor{Tenant: 7, Principal: 1, Membership: 2}); err != nil || detail.ServiceName != "beta" {
		t.Fatalf("consumer detail = %#v error=%v", detail, err)
	}
	for _, tc := range []struct {
		fields  []string
		spatial int64
	}{{[]string{"name"}, 0}, {[]string{"location_other"}, 0}, {[]string{"name", "location"}, 1}} {
		fixtures[1].DataConfig["allowed_fields"] = tc.fields
		if err := tx.Model(&fixtures[1]).UpdateColumn("data_config", fixtures[1].DataConfig).Error; err != nil {
			t.Fatal(err)
		}
		for kind, want := range map[string]int64{models.ConsumerOutputKindSpatialTabular: tc.spatial, models.ConsumerOutputKindTabular: 2 - tc.spatial} {
			rows, total, err := repo.ListConsumerServices(models.ConsumerServiceListFilter{Actor: models.ServiceActor{Tenant: 7, Principal: 1, Membership: 2}, TenantID: 7, OutputKind: kind, Limit: 1})
			if err != nil || total != want || len(rows) != int(min(want, 1)) {
				t.Fatalf("fields=%v kind=%s total=%d rows=%d err=%v", tc.fields, kind, total, len(rows), err)
			}
		}
	}
}

func consumerCatalogService(
	serviceName string,
	title string,
	tenantID uint,
	status string,
	restEnabled bool,
	spatial bool,
) models.QueryService {
	spatialPayload := map[string]interface{}{}
	if spatial {
		spatialPayload["primary_geometry_column"] = "location"
	}
	engine := uint(2)
	return models.QueryService{
		TenantID: tenantID, ServiceName: serviceName, Title: title, ConfigType: "sql", EngineID: &engine,
		SqlQuery: "SELECT 1", Status: status, CreatedBy: 1, MaxFeatures: 1000,
		NamedParameters: []models.QueryServiceNamedParameter{},
		DataConfig: models.JSONB{
			models.QueryServiceSourceSnapshotKey: map[string]interface{}{"spatial": spatialPayload},
		},
		Protocols: models.JSONB{
			"rest_api": map[string]interface{}{"enabled": restEnabled, "formats": []string{"json", "csv"}},
		},
	}
}

func checkMapPublicationBinding(t *testing.T, db *gorm.DB) {
	t.Helper()
	row := models.MapService{TenantID: 7, MapDefinition: models.MapDefinition{
		Name: "china-storage", Title: "China", ServingEngineID: 8, SourceItemID: 9, MapName: "China",
	}}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	row.Targets = []plugin.EngineCatalogPath{plugin.FileItemPath(12, "China.smwu"), plugin.FileItemPath(12, "China400.udb")}
	row.RemoteName = "addp-0123456789abcdef0123456789abcdef"
	row.WorkspacePath = "/readonly/China.smwu"
	row.PublisherID = 15
	if err := db.Model(&row).Select("PublisherID", "RemoteName", "WorkspacePath", "Targets").Updates(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&row).Update("published", true).Error; err != nil {
		t.Fatal(err)
	}
	var actual models.MapService
	if err := db.Where("tenant_id = ? AND name = ?", 7, row.Name).Take(&actual).Error; err != nil {
		t.Fatal(err)
	}
	if !actual.Published || actual.Offline || actual.RemoteName != row.RemoteName || actual.PublisherID != 15 || len(actual.Targets) != 2 || actual.Targets[1].StringPath() != "China400.udb" {
		t.Fatalf("map publication binding did not round trip: %+v", actual)
	}
	if err := db.Model(&row).Update("offline", true).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Take(&actual, row.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !actual.Published || !actual.Offline || actual.RemoteName != row.RemoteName {
		t.Fatalf("offline state lost the map binding: %+v", actual)
	}
	rule := models.MapAccessRule{
		TenantID: actual.TenantID, MapServiceID: actual.ID, MembershipID: 42, PublisherID: actual.PublisherID,
		Permission: "service.data_read.execute", Effect: "allow", GrantedAt: time.Now().UTC(),
	}
	if err := db.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&rule).Update("revoked_at", time.Now().UTC()).Error; err != nil {
		t.Fatal(err)
	}
	var stored models.MapAccessRule
	if err := db.Where("tenant_id = ? AND map_service_id = ? AND membership_id = ?", rule.TenantID, rule.MapServiceID, rule.MembershipID).Take(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.PublisherID != actual.PublisherID || stored.RevokedAt == nil || stored.Effect != "allow" {
		t.Fatalf("map access grant did not round trip: %+v", stored)
	}
}
