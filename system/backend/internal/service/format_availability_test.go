package service_test

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"

	"strings"
	"sync/atomic"
	"testing"

	_ "github.com/addp/common/format/builtin"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"github.com/addp/system/internal/service"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func formatHost(t *testing.T, db *gorm.DB, name, state, connection string, names ...string) *atomic.Int32 {
	t.Helper()
	return typedFormatHost(t, db, "geopython_workflow", "addp-geopython", name, state, connection, names...)
}
func typedFormatHost(t *testing.T, db *gorm.DB, kind, registrar, name, state, connection string, names ...string) *atomic.Int32 {
	t.Helper()
	calls := new(atomic.Int32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/api/operators" || r.Method != "GET" {
			t.Errorf("unexpected discovery %s", r.URL.Path)
		}
		if names == nil {
			http.Error(w, "private diagnostic", 500)
			return
		}
		ops := []map[string]any{}
		for _, name := range names {
			mode := "direct"
			if strings.HasPrefix(name, "!") {
				mode = "workflow"
				name = name[1:]
			}
			ops = append(ops, map[string]any{
				"name": name, "id": name, "display_name": name,
				"category": "format", "category_path": []string{"format"},
				"engine_type": kind, "description": "test",
				"execution_modes": []string{mode}, "effects": []string{"read"},
				"parameters": []string{}, "output_ports": []string{},
			})
		}
		json.NewEncoder(w).Encode(map[string]any{"operators": ops})
	}))
	t.Cleanup(server.Close)
	addr := server.Listener.Addr().(*net.TCPAddr)
	caps := models.JSONString(`{"schema_version":"engine.capabilities/v1","engine_type":"geopython_workflow","engine_family":"workflow","compute":{"workflow":{"supported":true,"runtime_api":"addp.workflow/v1","dynamic_operators":true}}}`)
	caps = models.JSONString(strings.ReplaceAll(string(caps), "geopython_workflow", kind))
	if err := db.Create(&models.Engine{
		Name: name, EngineType: kind, RuntimeRegistrar: registrar,
		IsBuiltin: true, LifecycleState: state, ConnectionStatus: connection,
		ConnectionInfo: models.ConnectionInfo{"host": addr.IP.String(), "port": addr.Port, "protocol": "http"}, Capabilities: &caps,
	}).Error; err != nil {
		t.Fatal(err)
	}
	return calls
}

func TestListFormatCapabilitiesReportsBuiltinAndSystemPluginInventory(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	model := typedFormatHost(t, db, "model3d_workflow", "addp-model3d", "Model3D", "active", "online", "gim_probe", "gim_inspect", "gim_inventory")
	calls := formatHost(t, db, "GeoPython online", "active", "online", "feather.inspect", "feather.read_batch", "netcdf.inspect", "!netcdf.read_slice")
	rows, err := service.NewEngineService(repository.NewEngineRepository(db), nil, nil).ListFormatCapabilities(t.Context())
	if calls.Load() != 1 || model.Load() != 1 {
		t.Fatalf("inventory requests = %d", calls.Load())
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		t.Fatal("format capability inventory is empty")
	}
	var feather, netcdf, csv *repository.RuntimeFormatCapability
	for i := range rows {
		switch rows[i].FormatID {
		case "gim":
			g := rows[i]
			if !g.RuntimeAvailable || g.ExternalTableOverride || g.ManagementKind != "format_plugin" || g.RuntimeHosts[0].EngineName != "Model3D" ||
				g.Operations.Identify.Method != "probe" || g.Operations.Metadata.Method != "inspect" || g.Operations.Read.Method != "inventory" ||
				g.Operations.Preview.Method != "inventory" || g.Operations.Write.Method != "undeclared" {
				t.Fatalf("GIM capability: %+v", g)
			}
		case "feather":
			feather = &rows[i]
		case "netcdf":
			netcdf = &rows[i]
		case "csv":
			csv = &rows[i]
		}
	}
	if feather == nil || !feather.RuntimeAvailable || !feather.ExternalTableOverride || len(feather.RuntimeHosts) != 1 {
		t.Fatalf("feather capability = %#v", feather)
	}
	if netcdf == nil || netcdf.ExternalTableOverride || netcdf.RuntimeCapabilities == nil {
		t.Fatalf("netcdf capability = %#v", netcdf)
	}
	if feather.ManagementKind != "format_plugin" || feather.Origin != "system" || !feather.RuntimeRequired || feather.RegistrationScope != "system" {
		t.Fatalf("feather classification = %#v", feather)
	}
	if csv == nil || csv.ManagementKind != "builtin" || csv.Origin != "system" || csv.RuntimeRequired || csv.RuntimeStatus != "not_required" || !csv.RuntimeAvailable || csv.RegistrationScope != "core" {
		t.Fatalf("csv classification = %#v", csv)
	}

	if netcdf.RuntimeStatus != "partial" || netcdf.RuntimeAvailable || netcdf.Operations.Metadata.Status != "available" ||
		netcdf.Operations.Read.Status != "workflow_only" || netcdf.Operations.Preview.Status != "workflow_only" ||
		len(netcdf.Operations.Read.Hosts) != 1 || !slices.Equal(netcdf.Operations.Read.Hosts[0].WorkflowOnly, []string{"netcdf.read_slice"}) {
		t.Fatalf("netcdf: %+v", netcdf)
	}
	if len(csv.RuntimeHosts) != 0 || csv.Operations.Read.Status != "" {
		t.Fatalf("core has runtime evidence: %+v", csv)
	}
	for _, row := range rows {
		for _, op := range []repository.FormatOperation{row.Operations.Identify, row.Operations.Metadata, row.Operations.Read, row.Operations.Preview, row.Operations.Write} {
			if op.RuntimeRequired && (len(op.RequiredOperators) == 0 || len(op.Hosts) != 1) {
				t.Errorf("%s invalid dependency: %+v", row.FormatID, op)
			}
		}
	}
}

func TestFormatOperationsCannotCombineHostsOrLeakDiscoveryErrors(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	svc := service.NewEngineService(repository.NewEngineRepository(db), nil, nil)
	inventory := func() map[string]repository.RuntimeFormatCapability {
		t.Helper()
		rows, err := svc.ListFormatCapabilities(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(rows)
		if err != nil || strings.Contains(string(raw), "private diagnostic") || strings.Contains(string(raw), "127.0.0.1") || strings.Contains(string(raw), "connection_info") {
			t.Fatal("invalid public inventory")
		}
		index := map[string]repository.RuntimeFormatCapability{}
		for _, row := range rows {
			index[row.FormatID] = row
		}
		return index
	}
	if op := inventory()["kml"].Operations; op.Read.Status != "missing" || op.Write.RuntimeRequired || op.Write.Method != "rows" {
		t.Fatalf("no host: %+v", op)
	}
	offline := formatHost(t, db, "C", "active", "offline", "feather.inspect", "feather.read_batch")
	disabled := formatHost(t, db, "D", "disabled", "online", "feather.inspect", "feather.read_batch")
	failed := formatHost(t, db, "E", "active", "online")
	a := formatHost(t, db, "A", "active", "online", "feather.inspect", "vector_dataset.inspect")
	b := formatHost(t, db, "B", "active", "online", "feather.read_batch", "vector_dataset.read_open", "vector_dataset.read_batch", "vector_dataset.read_close")
	rows := inventory()
	if offline.Load() != 0 || disabled.Load() != 0 || failed.Load() != 1 || a.Load() != 1 || b.Load() != 1 {
		t.Fatal("expected one query per active online host")
	}
	f := rows["feather"]
	op := f.Operations.Read
	if f.RuntimeAvailable || f.RuntimeStatus != "unavailable" || op.Status == "available" || len(op.Hosts) != 5 ||
		!slices.Equal(op.Hosts[0].MissingOperators, []string{"feather.read_batch"}) || !slices.Equal(op.Hosts[1].MissingOperators, []string{"feather.inspect"}) ||
		op.Hosts[2].Status != "offline" || op.Hosts[3].Status != "disabled" || op.Hosts[4].Status != "discovery_failed" {
		t.Fatalf("split operators: %+v", op)
	}
	g := rows["filegdb"]
	if g.RuntimeStatus != "partial" || g.Operations.Metadata.Status != "available" || g.Operations.Read.Status != "available" || g.Operations.Preview.Status != "available" || g.Operations.Write.Status == "available" ||
		!slices.Contains(g.Operations.Write.Hosts[1].MissingOperators, "vector_dataset.write_abort") {
		t.Fatalf("filegdb %+v", g)
	}
	if k := rows["kml"]; !k.RuntimeAvailable || k.Operations.Write.RuntimeRequired {
		t.Fatalf("kml %+v", k)
	}
}

func TestGIMAvailabilityRequiresManagedModel3D(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	svc := service.NewEngineService(repository.NewEngineRepository(db), nil, nil)
	gim := func() repository.RuntimeFormatCapability {
		t.Helper()
		rows, err := svc.ListFormatCapabilities(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.FormatID == "gim" {
				return row
			}
		}
		t.Fatal("missing GIM")
		return repository.RuntimeFormatCapability{}
	}
	formatHost(t, db, "GeoPython", "active", "online", "gim_probe", "gim_inspect", "gim_inventory")
	foreign := typedFormatHost(t, db, "model3d_workflow", "addp-geopython", "Foreign", "active", "online", "gim_probe", "gim_inspect", "gim_inventory")
	if g := gim(); g.RuntimeStatus != "missing" || len(g.RuntimeHosts) != 0 || foreign.Load() != 0 {
		t.Fatalf("wrong host: %+v", g)
	}
	add := func(name, state, connection string, names ...string) *atomic.Int32 {
		return typedFormatHost(t, db, "model3d_workflow", "addp-model3d", name, state, connection, names...)
	}
	offline := add("A", "active", "offline", "gim_probe", "gim_inspect", "gim_inventory")
	disabled := add("B", "disabled", "online", "gim_probe", "gim_inspect", "gim_inventory")
	add("C", "active", "online", "gim_probe", "!gim_inspect")
	g := gim()
	if g.RuntimeStatus != "partial" || g.RuntimeAvailable || g.Operations.Identify.Status != "available" || len(g.Operations.Metadata.Hosts) != 3 ||
		g.Operations.Metadata.Hosts[0].Status != "offline" || g.Operations.Metadata.Hosts[1].Status != "disabled" || g.Operations.Metadata.Hosts[2].Status != "workflow_only" ||
		offline.Load() != 0 || disabled.Load() != 0 {
		t.Fatalf("partial: %+v", g)
	}
	add("D", "active", "online", "gim_inspect")
	if g := gim(); g.RuntimeAvailable || g.RuntimeStatus != "partial" || g.Operations.Metadata.Status != "available" || g.Operations.Identify.Hosts[3].Status != "missing_operators" {
		t.Fatalf("split: %+v", g)
	}
	add("E", "active", "online", "gim_probe", "gim_inspect")
	if g := gim(); g.RuntimeAvailable || g.RuntimeStatus != "partial" || g.Operations.Read.Status == "available" || g.Operations.Preview.Status == "available" {
		t.Fatalf("summary only host: %+v", g)
	}
	add("F", "active", "online", "gim_probe", "gim_inspect", "gim_inventory")
	if g := gim(); !g.RuntimeAvailable || g.RuntimeStatus != "available" {
		t.Fatalf("complete: %+v", g)
	}
}
