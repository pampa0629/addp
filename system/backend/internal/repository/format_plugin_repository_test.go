package repository_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/format"
	_ "github.com/addp/common/format/builtin"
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
	checkIndependentFormat(t, db, 1, 2)
}

func TestListFormatPluginHostsKeepsOnlyActiveBuiltinGeopythonRuntimes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err = db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	tenant := uint(9)
	engines := []models.Engine{
		{Name: "zeta", EngineType: "geopython_workflow", RuntimeRegistrar: "addp-geopython", IsBuiltin: true, LifecycleState: models.EngineLifecycleActive, ConnectionStatus: models.EngineConnectionOffline, ConnectionInfo: models.ConnectionInfo{"protocol": "http", "host": "zeta", "port": 8099}},
		{Name: "alpha", EngineType: "geopython_workflow", RuntimeRegistrar: "addp-geopython", IsBuiltin: true, LifecycleState: models.EngineLifecycleActive, ConnectionStatus: models.EngineConnectionOnline, ConnectionInfo: models.ConnectionInfo{"protocol": "http", "host": "alpha", "port": 8099}},
		{Name: "tenant runtime", TenantID: &tenant, EngineType: "geopython_workflow", RuntimeRegistrar: "addp-geopython", IsBuiltin: true, LifecycleState: models.EngineLifecycleActive, ConnectionInfo: models.ConnectionInfo{"protocol": "http", "host": "tenant", "port": 8099}},
		{Name: "ordinary runtime", EngineType: "geopython_workflow", RuntimeRegistrar: "addp-geopython", IsBuiltin: false, LifecycleState: models.EngineLifecycleActive, ConnectionInfo: models.ConnectionInfo{"protocol": "http", "host": "ordinary", "port": 8099}},
		{Name: "disabled runtime", EngineType: "geopython_workflow", RuntimeRegistrar: "addp-geopython", IsBuiltin: true, LifecycleState: models.EngineLifecycleDisabled, ConnectionInfo: models.ConnectionInfo{"protocol": "http", "host": "disabled", "port": 8099}},
		{Name: "other runtime", EngineType: "math_workflow", RuntimeRegistrar: "addp-geopython", IsBuiltin: true, LifecycleState: models.EngineLifecycleActive, ConnectionInfo: models.ConnectionInfo{"protocol": "http", "host": "other", "port": 8099}},
	}
	if err := db.Create(&engines).Error; err != nil {
		t.Fatal(err)
	}
	hosts, err := repository.ListFormatPluginHosts(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 2 || hosts[0].Name != "alpha" || hosts[1].Name != "zeta" || hosts[0].ConnectionStatus != models.EngineConnectionOnline || hosts[1].ConnectionStatus != models.EngineConnectionOffline {
		t.Fatalf("unexpected hosts: %+v", hosts)
	}
}

func TestFormatOperationsFollowRegisteredInterfacesWithoutAHost(t *testing.T) {
	rows := repository.RegisteredFormatCapabilities()
	// Prefix runtime-dependent methods so every operation is checked independently.
	want := map[string]string{
		"csv":       "candidate inspect rows sample rows",
		"max":       "candidate undeclared undeclared undeclared undeclared",
		"las":       "candidate inspect undeclared undeclared undeclared",
		"excel":     "candidate inspect child_sample child_sample undeclared",
		"shapefile": "candidate inspect rows sample rows",
		"json":      "candidate inspect rows_text sample_text rows",
		"docx":      "candidate inspect text text undeclared",
		"unknown":   "undeclared undeclared bytes bytes undeclared",
		"access":    "runtime:probe undeclared undeclared undeclared undeclared",
		"feather":   "candidate runtime:inspect runtime:rows runtime:sample undeclared",
		"orc":       "candidate runtime:inspect runtime:rows runtime:sample undeclared",
		"netcdf":    "candidate runtime:inspect runtime:slice runtime:slice undeclared",
		"kml":       "candidate runtime:inspect runtime:child_rows runtime:child_sample rows",
		"filegdb":   "candidate runtime:inspect runtime:child_rows runtime:child_sample runtime:child_rows",
	}
	for _, row := range rows {
		ops := row.Operations
		methods := []string{}
		for _, op := range []repository.FormatOperation{ops.Identify, ops.Metadata, ops.Read, ops.Preview, ops.Write} {
			if op.Method == "" || op.RuntimeRequired && (!row.RuntimeRequired || row.RuntimeAvailable) {
				t.Fatalf("%s: inconsistent operation %+v", row.FormatID, op)
			}
			method := op.Method
			if op.RuntimeRequired {
				method = "runtime:" + method
			}
			methods = append(methods, method)
		}
		if expected, ok := want[row.FormatID]; ok {
			if got := strings.Join(methods, " "); got != expected {
				t.Errorf("%s: got %q, want %q", row.FormatID, got, expected)
			}
			delete(want, row.FormatID)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing formats: %v", want)
	}
}

func assertExternalTableOperations(t *testing.T, ops *repository.FormatOperations, status string) {
	t.Helper()
	want := repository.FormatOperations{
		Identify: repository.FormatOperation{Method: "probe", RuntimeRequired: true, Status: status},
		Metadata: repository.FormatOperation{Method: "inspect", RuntimeRequired: true, Status: status},
		Read:     repository.FormatOperation{Method: "rows", RuntimeRequired: true, Status: status},
		Preview:  repository.FormatOperation{Method: "sample", RuntimeRequired: true, Status: status},
		Write:    repository.FormatOperation{Method: "unsupported"},
	}
	if !reflect.DeepEqual(ops, &want) {
		t.Fatalf("external operations: %+v, want %+v", ops, want)
	}
}

func TestApproveRuntimeBoundTableFormatAllowsExternalOverride(t *testing.T) {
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
	const pluginID = "vendor.orc-runtime"
	const version = "1.0.0"
	digest := "sha256:" + strings.Repeat("c", 64)
	engine := models.Engine{
		Name:             "Runtime table host",
		EngineType:       "geopython_workflow",
		RuntimeRegistrar: "addp-geopython",
		IsBuiltin:        true,
		LifecycleState:   models.EngineLifecycleActive,
		ConnectionStatus: models.EngineConnectionOnline,
	}
	capabilities := fmt.Sprintf(`{"extensions":{"format_plugins":[{"plugin_id":%q,"version":%q,"manifest_digest":%q,"protocol":"%s"}]}}`, pluginID, version, digest, format.ExternalTableProtocol)
	capabilityValue := models.JSONString(capabilities)
	engine.Capabilities = &capabilityValue
	if err := db.Create(&engine).Error; err != nil {
		t.Fatal(err)
	}
	manifest, err := format.ParseExternalTableRelease(strings.NewReader(fmt.Sprintf(`{"protocol":"%s","descriptor":{"id":%q,"version":%q,"format":"orc","data_type":"table","layouts":["single"],"identification":{"extensions":[".orc"]}}}`, format.ExternalTableProtocol, pluginID, version)))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		return repository.ApproveFormatDeployment(tx, engine.ID, manifest, digest)
	}); err != nil {
		t.Fatalf("runtime-bound table approval = %v", err)
	}
	var count int64
	if err := db.Table("format_plugin_deployments").Where("engine_id = ? AND format_id = ?", engine.ID, "orc").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("orc deployments = %d, want 1", count)
	}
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
	var grants []string
	if err := db.Raw(`
		SELECT p.permission_key || ':' || r.role_key
		FROM role_permissions rp
		JOIN roles r ON r.id = rp.role_id
		JOIN permissions p ON p.id = rp.permission_id
		WHERE p.permission_key IN ('system.format_release.update', 'system.format_activation.update')
		ORDER BY p.permission_key, r.role_key
	`).Scan(&grants).Error; err != nil {
		t.Fatal(err)
	}
	wantGrants := []string{
		"system.format_activation.update:tenant.administrator",
		"system.format_release.update:platform.simple_administrator",
		"system.format_release.update:platform.system_administrator",
	}
	if !slices.Equal(grants, wantGrants) {
		t.Fatalf("format grants = %v, want %v", grants, wantGrants)
	}
	checkFormatActivation(t, db, uint(a.ID), uint(b.ID))
	checkIndependentFormat(t, db, uint(a.ID), uint(b.ID))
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
	builtInManifest, err := format.ParseExternalTableRelease(strings.NewReader(`{"protocol":"addp.format.table/v1","descriptor":{"id":"geology.well-log-las","version":"1.0","format":"csv","data_type":"table","layouts":["single"],"identification":{"extensions":[".las"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		return repository.ApproveFormatDeployment(tx, engine.ID, builtInManifest, d1)
	}); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("built-in format collision = %v, want conflict", err)
	}
	if err := approve("1.0", d2); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("mismatched deployment: %v", err)
	}
	choice := func(tenant uint, selected, available bool, version string) {
		t.Helper()
		rows, total, err := repository.ListTenantFormatChoices(t.Context(), db, tenant, 1, 20, "")
		if err != nil || total != 1 || len(rows) != 1 {
			t.Fatalf("choices %v total %d: %v", rows, total, err)
		}
		row := rows[0]
		status := "enabled"
		switch {
		case !selected:
			status = "not_enabled"
		case !available && row.RuntimeAvailable:
			status = "withdrawn"
		case !available:
			status = row.RuntimeStatus
		}
		assertExternalTableOperations(t, row.Operations, status)
		if row.Selected != selected || row.Available != available || row.ReleaseVersion != version || row.EngineName != engine.Name || row.EngineID != engine.ID || row.PluginID != plugin || row.FormatID != fmtID || !slices.Equal(row.Extensions, []string{".las"}) {
			t.Fatalf("unexpected choice %+v", row)
		}
	}
	must(approve("1.0", d1))
	lookup(tenantA, "")
	choice(tenantA, false, true, "1.0")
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
	must(repository.DisableFormatPlugin(db, tenantB, fmtID))
	choice(tenantB, false, true, "1.0")
	lookup(tenantB, "")
	if candidates, err := repository.FormatCandidates(t.Context(), db, tenantB, ".las"); err != nil || len(candidates) != 0 {
		t.Fatalf("paused plugin still a candidate: %v, %v", candidates, err)
	}
	lookup(tenantA, "1.0")
	must(repository.EnableFormatPlugin(db, tenantB, engine.ID, fmtID, plugin))
	lookup(tenantB, "1.0")
	must(repository.DisableTenantFormatEngine(db, tenantB, engine.ID))
	rows, err := repository.FormatCandidates(t.Context(), db, tenantB, ".las")
	if err != nil || len(rows) != 0 {
		t.Fatalf("disabled discovery %v: %v", rows, err)
	}
	lookup(tenantB, "")
	lookup(tenantA, "1.0")
	choice(tenantA, true, true, "1.0")
	choice(tenantB, false, true, "1.0")
	deploy("1.0", d2)
	choice(tenantA, true, false, "1.0")
	choiceRows, _, err := repository.ListTenantFormatChoices(t.Context(), db, tenantA, 1, 20, "")
	if err != nil || len(choiceRows) != 1 || choiceRows[0].RuntimeStatus != "not_reported" || choiceRows[0].RuntimeAvailable {
		t.Fatalf("digest mismatch runtime status = %+v, err = %v", choiceRows, err)
	}
	if err := approve("1.0", d2); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("republished version: %v", err)
	}
	deploy("2.0", d2)
	lookup(tenantA, "")
	must(approve("2.0", d2))
	lookup(tenantA, "2.0")
	if choices, total, err := repository.ListTenantFormatChoices(t.Context(), db, tenantA, 1, 20, "Format fixture"); err != nil || total != 1 || len(choices) != 1 {
		t.Fatalf("host search = %v total %d: %v", choices, total, err)
	}
	if choices, total, err := repository.ListTenantFormatChoices(t.Context(), db, tenantA, 1, 20, "missing"); err != nil || total != 0 || len(choices) != 0 {
		t.Fatalf("empty host search = %v total %d: %v", choices, total, err)
	}
	lookup(tenantB, "")
	must(repository.WithdrawFormatRelease(db, plugin, "2.0"))
	lookup(tenantA, "")
	choice(tenantA, true, false, "2.0")
	if offered, total, err := repository.ListTenantFormatChoices(t.Context(), db, tenantB, 1, 20, ""); err != nil || total != 0 || len(offered) != 0 {
		t.Fatalf("withdrawn release visible as foreign tenant selection: %v, %d, %v", offered, total, err)
	}
	releases, total, err := repository.ListFormatReleases(t.Context(), db, 2, 1, "")
	if err != nil || total != 2 || len(releases) != 1 || releases[0].ReleaseVersion != "2.0" || releases[0].Approved || releases[0].ManifestDigest != d2 || !slices.Equal(releases[0].Extensions, []string{".las"}) {
		t.Fatalf("release page %v total %d: %v", releases, total, err)
	}
	assertExternalTableOperations(t, releases[0].Operations, "withdrawn")
	must(approve("2.0", d2))
	lookup(tenantA, "2.0")
	if err := repository.WithdrawFormatRelease(db, plugin, "missing"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("missing release withdrawal = %v, want record not found", err)
	}
	must(db.Model(&engine).Update("connection_status", models.EngineConnectionOffline).Error)
	lookup(tenantA, "")
	choice(tenantA, true, false, "2.0")
	choiceRows, _, err = repository.ListTenantFormatChoices(t.Context(), db, tenantA, 1, 20, "")
	if err != nil || len(choiceRows) != 1 || choiceRows[0].RuntimeStatus != "offline" || choiceRows[0].RuntimeAvailable {
		t.Fatalf("offline runtime status = %+v, err = %v", choiceRows, err)
	}
	// A new plugin can replace the deployment for this format and engine.
	// The previous selection remains, but no longer has a matching release.
	replacement := manifest("2.0")
	replacement.Descriptor.ID = "geology.replacement"
	caps := fmt.Sprintf(`{"extensions":{"format_plugins":[{"plugin_id":%q,"version":"2.0","manifest_digest":%q,"protocol":"addp.format.table/v1"}]}}`, replacement.Descriptor.ID, d2)
	must(db.Model(&engine).Updates(map[string]any{"capabilities": caps, "connection_status": models.EngineConnectionOnline}).Error)
	must(db.Transaction(func(tx *gorm.DB) error {
		return repository.ApproveFormatDeployment(tx, engine.ID, replacement, d2)
	}))
	choiceRows, _, err = repository.ListTenantFormatChoices(t.Context(), db, tenantA, 1, 20, plugin)
	if err != nil || len(choiceRows) != 1 || !choiceRows[0].Selected || choiceRows[0].Operations != nil || choiceRows[0].Available {
		t.Fatalf("saved choice without a deployment: %+v, err = %v", choiceRows, err)
	}
	must(repository.DisableFormatPlugin(db, tenantA, fmtID))
	must(db.Model(&engine).Update("connection_status", models.EngineConnectionOnline).Error)
	lookup(tenantA, "")
}

func checkIndependentFormat(t *testing.T, db *gorm.DB, tenant, other uint) {
	t.Helper()
	digest := "sha256:" + strings.Repeat("d", 64)
	manifest := `{"protocol":"addp.format.table/v1","descriptor":{"id":"field.sample","version":"1","format":"field_sample","data_type":"table","layouts":["single"],"identification":{"extensions":[".field"]}}}`
	entry := fmt.Sprintf(`{"plugin_id":"field.sample","version":"1","protocol":"addp.format.table/v1","manifest_digest":%q,"manifest":%s}`, digest, manifest)
	payload := func(items string) []byte { return []byte(`{"format_plugins":[` + items + `]}`) }
	for _, invalid := range []string{"", entry + "," + entry, strings.Replace(entry, ".field", ".FIELD", 1),
		strings.Replace(entry, "field.sample", "another", 1), strings.Replace(entry, manifest, "null", 1),
		strings.Replace(entry, "field_sample", "csv", 1), strings.Replace(entry, "/v1", "/v2", 1)} {
		if _, err := repository.DiscoverFormatReleases(payload(invalid)); err == nil {
			t.Fatalf("invalid inventory accepted: %s", invalid)
		}
	}
	releases, err := repository.DiscoverFormatReleases(payload(entry))
	if err != nil || len(releases) != 1 {
		t.Fatal(err, releases)
	}
	caps := models.JSONString(`{"extensions":` + string(payload(entry)) + `,"secret":"hidden"}`)
	engine := models.Engine{Name: "Field", EngineType: "format_runtime", EngineOrigin: "extension", RuntimeRegistrar: repository.FormatRuntimeRegistrar, IdentityKey: models.JSONString(`{"host":"field.example"}`), ConnectionInfo: models.ConnectionInfo{"host": "field.example", "protocol": "https", "port": 443}, Capabilities: &caps, LifecycleState: "active", ConnectionStatus: "online"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Create(&engine).Error)
	repo := repository.NewEngineRepository(db)
	hosts, err := repository.ListFormatPluginHosts(t.Context(), db)
	must(err)
	found := false
	for _, h := range hosts {
		if h.ID == engine.ID {
			found = reflect.DeepEqual(h.Releases, releases) && h.Origin == "https://field.example:443"
		}
	}
	raw, err := json.Marshal(hosts)
	must(err)
	if !found || strings.Contains(string(raw), "hidden") || strings.Contains(string(raw), "connection_info") {
		t.Fatal("unsafe or missing discovery", string(raw))
	}
	operators, err := repo.ListFormatRuntimeEngines(t.Context())
	must(err)
	for _, h := range operators {
		if h.ID == engine.ID {
			t.Fatal("appeared in system operators")
		}
	}
	check := func(id uint, want bool) {
		t.Helper()
		ok, err := repo.HasActiveFormatRuntime(id, engine.ID)
		must(err)
		rows, err := repository.FormatCandidates(t.Context(), db, id, ".field")
		must(err)
		_, err = repository.EnabledFormatPlugin(t.Context(), db, id, "field_sample")
		if ok != want || (len(rows) == 1) != want || (err == nil) != want {
			t.Fatal(id, want, ok, rows, err)
		}
	}
	approve := func(m format.ExternalTableRelease) error {
		return db.Transaction(func(tx *gorm.DB) error { return repository.ApproveFormatDeployment(tx, engine.ID, m, digest) })
	}
	m := *releases[0].Manifest
	changed := m
	changed.Descriptor.Identification.Extensions = []string{".other"}
	if !errors.Is(approve(changed), commonapi.ErrConflict) {
		t.Fatal("accepted changed manifest")
	}
	check(tenant, false)
	must(approve(m))
	check(tenant, false)
	must(repository.EnableFormatPlugin(db, tenant, engine.ID, "field_sample", "field.sample"))
	check(tenant, true)
	check(other, false)
	for field, value := range map[string]string{"capabilities": strings.Replace(string(caps), ".field", ".other", 1), "connection_status": "offline", "runtime_registrar": "other", "lifecycle_state": "disabled"} {
		must(db.Model(&models.Engine{}).Where("id = ?", engine.ID).Update(field, value).Error)
		check(tenant, false)
		must(db.Model(&models.Engine{}).Where("id = ?", engine.ID).Update(field, map[string]string{"capabilities": string(caps), "connection_status": "online", "runtime_registrar": repository.FormatRuntimeRegistrar, "lifecycle_state": "active"}[field]).Error)
		check(tenant, true)
	}
	must(repository.WithdrawFormatRelease(db, "field.sample", "1"))
	check(tenant, false)
}
