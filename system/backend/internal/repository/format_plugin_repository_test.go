package repository_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/format"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/migration"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// The SQLite regression uses the same table constraints and reader as PostgreSQL.
func TestTenantFormatActivationLifecycle(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(1)
	if err = db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	ddl, err := migration.EmbeddedSQL.ReadFile("sql/000337_format_plugin_activation.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range strings.Split(string(ddl), ";") {
		if strings.HasPrefix(strings.TrimSpace(stmt), "CREATE TABLE") {
			if err = db.Exec(strings.ReplaceAll(stmt, "system.", "")).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	checkFormatActivation(t, db, 1, 2)
}

func TestTenantFormatActivationAgainstPostgres(t *testing.T) {
	db, _ := moduleRegistryTestDB(t)
	a := iam.Tenant{Code: "format-test-a", Name: "Format A"}
	b := iam.Tenant{Code: "format-test-b", Name: "Format B"}
	for _, tenant := range []*iam.Tenant{&a, &b} {
		if err := db.Create(tenant).Error; err != nil {
			t.Fatal(err)
		}
	}
	var roles []string
	if err := db.Raw(`SELECT r.role_key FROM role_permissions rp JOIN roles r ON r.id=rp.role_id JOIN permissions p ON p.id=rp.permission_id WHERE p.permission_key IN ('system.format_release.update','system.format_activation.update') ORDER BY r.role_key`).Scan(&roles).Error; err != nil || strings.Join(roles, ",") != "platform.system_administrator,tenant.administrator" {
		t.Fatalf("format roles %v: %v", roles, err)
	}
	checkFormatActivation(t, db, uint(a.ID), uint(b.ID))
}

func checkFormatActivation(t *testing.T, db *gorm.DB, tenantA, tenantB uint) {
	t.Helper()
	const plugin = "geology.well-log-las"
	const fmtID = "well_log_las"
	manifest := func(version string) format.ExternalTableRelease {
		m, err := format.ParseExternalTableRelease(strings.NewReader(fmt.Sprintf(`{"protocol":"addp.format.table/v1","descriptor":{"id":"geology.well-log-las","version":%q,"format":"well_log_las","data_type":"table","layouts":["single"],"identification":{"extensions":[".las"]}}}`, version)))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	engine := models.Engine{Name: "Format fixture", EngineType: "geopython_workflow", RuntimeRegistrar: "addp-geopython", IsBuiltin: true, LifecycleState: models.EngineLifecycleActive, ConnectionStatus: models.EngineConnectionOnline, ConnectionInfo: models.ConnectionInfo{"protocol": "http", "host": "format-runtime", "port": 8099}}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Create(&engine).Error)
	deploy := func(version, digest string) {
		caps := fmt.Sprintf(`{"extensions":{"format_plugins":[{"plugin_id":%q,"version":%q,"manifest_digest":%q,"protocol":"addp.format.table/v1"}]}}`, plugin, version, digest)
		must(db.Model(&engine).Update("capabilities", caps).Error)
	}
	approve := func(version, digest string) error {
		return db.Transaction(func(tx *gorm.DB) error {
			return repository.ApproveFormatDeployment(tx, engine.ID, manifest(version), digest)
		})
	}
	lookup := func(tenant uint, want string) {
		t.Helper()
		b, err := repository.EnabledFormatPlugin(t.Context(), db, tenant, fmtID)
		if want == "" {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatalf("want unavailable: %v %v", b, err)
			}
			return
		}
		if err != nil || b.ReleaseVersion != want || b.EngineID != engine.ID {
			t.Fatalf("want %q: %v %v", want, b, err)
		}
	}
	d1, d2 := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	deploy("1.0", d1)
	if err := approve("1.0", d2); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("mismatched deployment: %v", err)
	}
	must(approve("1.0", d1))
	lookup(tenantA, "")
	for _, tenant := range []uint{tenantA, tenantB} {
		must(repository.EnableFormatPlugin(db, tenant, engine.ID, fmtID, plugin))
		lookup(tenant, "1.0")
	}
	for ext, want := range map[string]int{".las": 1, ".csv": 0} {
		rows, err := repository.FormatCandidates(t.Context(), db, tenantB, ext)
		if err != nil || len(rows) != want {
			t.Fatalf("discovery %s: %v %v", ext, rows, err)
		}
	}
	must(repository.DisableTenantFormatEngine(db, tenantB, engine.ID))
	rows, err := repository.FormatCandidates(t.Context(), db, tenantB, ".las")
	if err != nil || len(rows) != 0 {
		t.Fatalf("disabled discovery %v: %v", rows, err)
	}
	lookup(tenantB, "")
	lookup(tenantA, "1.0")
	deploy("1.0", d2)
	if err := approve("1.0", d2); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("republished version: %v", err)
	}
	deploy("2.0", d2)
	lookup(tenantA, "")
	must(approve("2.0", d2))
	lookup(tenantA, "2.0")
	lookup(tenantB, "")
	must(repository.WithdrawFormatRelease(db, plugin, "2.0"))
	lookup(tenantA, "")
	must(approve("2.0", d2))
	lookup(tenantA, "2.0")
	must(db.Model(&engine).Update("connection_status", models.EngineConnectionOffline).Error)
	lookup(tenantA, "")
	must(repository.DisableFormatPlugin(db, tenantA, fmtID))
	must(db.Model(&engine).Update("connection_status", models.EngineConnectionOnline).Error)
	lookup(tenantA, "")
}
