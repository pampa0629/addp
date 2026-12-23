package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/develop/backend/internal/trino"
)

func TestFederatedQueryServiceResolvesOnlyReferencedSupportedSources(t *testing.T) {
	capabilitiesFor := func(engineType string) *commonModels.JSONString {
		t.Helper()
		value, err := dbbridge.GenerateCapabilities(engineType)
		if err != nil {
			t.Fatal(err)
		}
		encoded := commonModels.JSONString(value)
		return &encoded
	}
	duckDBCapabilities := capabilitiesFor("duckdb")
	postgresCapabilities := capabilitiesFor("postgresql")
	mysqlCapabilities := capabilitiesFor("mysql")
	icebergCapabilities := capabilitiesFor("iceberg_rest")
	minioCapabilities := capabilitiesFor("minio")
	neo4jCapabilities := capabilitiesFor("neo4j")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer addp_at_service" {
			t.Fatalf("unexpected authorization: %s", request.Header.Get("Authorization"))
		}
		switch request.URL.Path {
		case "/api/v1/system/runtime/engine-descriptors/90":
			_ = json.NewEncoder(w).Encode(commonModels.EngineRuntimeDescriptor{
				ID: 90, Name: "DuckDB", EngineType: "duckdb", LifecycleState: commonModels.EngineLifecycleActive,
				ConnectionStatus: commonModels.EngineConnectionOnline, Capabilities: duckDBCapabilities,
				RuntimeEndpoint: &commonModels.EngineRuntimeEndpoint{Protocol: "http", Host: "duckdb", Port: 8096},
			})
		case "/api/v1/system/runtime/engine-descriptors":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"data": []commonModels.EngineRuntimeDescriptor{
					{ID: 12, Name: "Business PostgreSQL", EngineType: "postgresql", LifecycleState: commonModels.EngineLifecycleActive, ConnectionStatus: commonModels.EngineConnectionOnline, Capabilities: postgresCapabilities},
					{ID: 13, Name: "Business MySQL", EngineType: "mysql", LifecycleState: commonModels.EngineLifecycleActive, ConnectionStatus: commonModels.EngineConnectionOnline, Capabilities: mysqlCapabilities},
					{ID: 45, Name: "Iceberg Local Polaris", EngineType: "iceberg_rest", LifecycleState: commonModels.EngineLifecycleActive, ConnectionStatus: commonModels.EngineConnectionOnline, Capabilities: icebergCapabilities},
					{ID: 14, Name: "Business MinIO", EngineType: "minio", LifecycleState: "disabled", ConnectionStatus: commonModels.EngineConnectionOnline, Capabilities: minioCapabilities},
					{ID: 15, Name: "Business Neo4j", EngineType: "neo4j", LifecycleState: commonModels.EngineLifecycleActive, ConnectionStatus: commonModels.EngineConnectionOnline, Capabilities: neo4jCapabilities},
				},
				"total": 5, "page": 1, "page_size": 100,
			})
		default:
			http.NotFound(w, request)
		}
	}))
	defer server.Close()
	systemClient := commonClient.NewSystemServiceClient(server.URL, staticServiceTokenSource("addp_at_service"), server.Client())
	svc := NewFederatedQueryService(systemClient, nil)

	sqlEngine := &SQLEngineService{systemService: systemClient}
	mixed := `SELECT * FROM "Iceberg_Local_Polaris"."science"."t" JOIN Business_MySQL.db.people p ON true`
	if _, err := sqlEngine.AnalyzePreparedQuery(t.Context(), 7, 90, "sql", mixed, "", nil, nil, true); plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeIcebergQueryUnsupported {
		t.Fatalf("mixed Iceberg read must not become a service outage: %v", err)
	}
	for _, query := range []string{`SELECT * FROM "Iceberg Local Polaris"."science"."t"`, `SELECT * FROM "unknown"."t" /* Business_MySQL.t */`} {
		_, preflight := sqlEngine.AnalyzePreparedQuery(t.Context(), 7, 90, "sql", query, "", nil, nil, true)
		_, submit := svc.FreezeBinding(t.Context(), 7, 90, query)
		for _, err := range []error{preflight, submit} {
			if plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeSourceReferenceUnavailable {
				t.Errorf("expected unavailable reference for %s, got %v", query, err)
			}
		}
	}
	if _, err := sqlEngine.AnalyzePreparedQuery(t.Context(), 7, 90, "sql", `SELECT * FROM "Iceberg_Local_Polaris"."science"."t"`, "", nil, nil, true); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.SampleQuery(t.Context(), 7, 90, nil, &TrinoSampleJoin{}); !errors.Is(err, ErrSampleQueryResourceInvalid) {
		t.Fatalf("non-Trino join error = %v", err)
	}
	ids, err := svc.ReferencedEngineIDs(
		context.Background(), 7, 90,
		"SELECT t.id FROM Business_PostgreSQL.public.cities AS t JOIN Business_MySQL.sales.orders AS o ON o.id = t.id",
	)
	if err != nil {
		t.Fatalf("ReferencedEngineIDs() error = %v", err)
	}
	if !reflect.DeepEqual(ids, []uint{12, 13}) {
		t.Fatalf("engine IDs = %#v, want [12 13]", ids)
	}
	if _, err := svc.FreezeBinding(t.Context(), 7, 90, `SELECT COUNT(*) AS "n" FROM "Business_PostgreSQL"."public"."cities"`); err != nil {
		t.Fatal("ordinary federation must retain aggregate support", err)
	}
	frozen, err := svc.FreezeBinding(context.Background(), 7, 90, "SELECT t.id FROM Business_PostgreSQL.public.cities AS t JOIN Business_MySQL.sales.orders AS o ON o.id = t.id")
	if err != nil || frozen.SelectedEngineID != 90 || frozen.RuntimeEngineID != 90 || frozen.Audience != "duckdb" || !reflect.DeepEqual(frozen.SourceEngineIDs, []uint{12, 13}) {
		t.Fatalf("admission binding=%+v error=%v", frozen, err)
	}
	candidates, err := svc.CandidateQueries(context.Background(), 7, 90, []DataSource{{
		EngineName: "Business MinIO", CatalogName: "Business_MinIO", EngineID: 12, EngineType: "minio",
		Tables: []TableRef{{Table: "orders", PhysicalPath: "manager/orders"}},
	}})
	if err != nil || len(candidates) != 1 || candidates[0].EngineID != 12 ||
		candidates[0].Query != "SELECT *\nFROM \"Business_MinIO\".\"orders\"\nLIMIT 10" {
		t.Fatalf("candidates = %#v", candidates)
	}
}

func TestTrinoSourceSelectorUsesApprovedAliasesAndCurrentSourceVersions(t *testing.T) {
	// Only the coordinator registration is deployed. Discovery never contacts the SQL endpoint.
	var requests atomic.Int32
	received := make(chan struct{}, 1)
	coordinator := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			received <- struct{}{}
		}
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	defer coordinator.Close()
	approval := t.TempDir()
	dir := filepath.Join(approval, "coordinators", "7", "21", "1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string][]byte{
		filepath.Join(approval, "client-ca.crt"): pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: coordinator.Certificate().Raw}),
		filepath.Join(dir, "coordinator.json"):   fmt.Appendf(nil, `{"endpoint":%q,"certificate_sha256":"%x"}`, coordinator.URL, sha256.Sum256(coordinator.Certificate().Raw)),
		filepath.Join(dir, "sources.json"): []byte(`[
			{"catalog":"orders_pg","engine_id":11,"version":2,"engine_type":"postgresql","host":"localhost","port":5432,"database":"db","user":"reader","jdbc_host":"host.docker.internal","jdbc_user":"trino_reader"},
			{"catalog":"dor","engine_id":41,"version":1,"engine_type":"doris","host":"origin","port":9030,"database":"business","user":"owner","jdbc_host":"sealed","jdbc_user":"reader","server_certificate_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","replica":{"engine_id":42,"version":2,"host":"sealed","port":9030,"user":"reader","fe":"fe_1","cluster_id":10,"table":"customers","partitions":"1:2","sealed":true}},
            {"catalog":"metrics_ch","engine_id":14,"version":5,"engine_type":"clickhouse","host":"ch","port":9000,"database":"db","user":"default","jdbc_host":"ch","jdbc_user":"reader","jdbc_port":8123,"server_uuid":"a4e36c91-0d1c-4ecc-babb-69c8b2c3aadb"},
			{"catalog":"customers_mysql","engine_id":12,"version":3,"engine_type":"mysql","host":"mysql","port":3306,"database":"db","user":"reader","jdbc_host":"mysql","jdbc_user":"trino_reader"}
		]`),
	} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	makeDescriptor := func(id uint, kind, name string, version int64) commonModels.EngineRuntimeDescriptor {
		t.Helper()
		raw, err := dbbridge.GenerateCapabilities(kind)
		if err != nil {
			t.Fatal(err)
		}
		caps := commonModels.JSONString(raw)
		return commonModels.EngineRuntimeDescriptor{
			ID: id, Version: version, ConnectionVersion: version, EngineType: kind, Name: name,
			LifecycleState: "active", ConnectionStatus: "online", Capabilities: &caps,
		}
	}
	pg := makeDescriptor(11, "postgresql", "Business PostgreSQL", 2)
	pg.Version += 10 // A capabilities refresh does not change the approved connection.
	mysql := makeDescriptor(12, "mysql", "Business MySQL", 4)
	primary := makeDescriptor(41, "doris", "Doris", 1)
	replica := makeDescriptor(42, "doris", "Doris replica", 2)
	target := makeDescriptor(21, "trino", "Business Trino", 1)
	target.Version++ // Refreshed coordinator capabilities, original deployment.
	host, port, err := net.SplitHostPort(coordinator.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	target.RuntimeEndpoint = &commonModels.EngineRuntimeEndpoint{Host: host, Port: portNumber, Protocol: "https"}
	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/meta/items/7/ancestors", "/api/v1/meta/items/8/ancestors":
			item, engine, kind, schema, name := uint(7), uint(11), "schema", "public", "railway"
			if r.URL.Path == "/api/v1/meta/items/8/ancestors" {
				item, engine, kind, schema, name = 8, 12, "database", "business", "farmland"
			}
			_ = json.NewEncoder(w).Encode(commonModels.MetaItemAncestors{
				Item:      commonModels.MetaItem{ID: item, EngineID: engine, TenantID: 7, NodeID: 3, ItemType: "table", Name: name},
				Ancestors: []commonModels.MetaNode{{ID: 3, EngineID: engine, TenantID: 7, NodeType: kind, Name: schema, FullName: schema}},
			})
		case "/api/v1/system/runtime/engine-descriptors/41":
			_ = json.NewEncoder(w).Encode(primary)
		case "/api/v1/system/runtime/engine-descriptors/42":
			_ = json.NewEncoder(w).Encode(replica)
		case "/api/v1/meta/items/9/ancestors", "/api/v1/meta/items/10/ancestors":
			id, name := uint(9), "unpublished"
			if r.URL.Path == "/api/v1/meta/items/10/ancestors" {
				id, name = 10, "customers"
			}
			_ = json.NewEncoder(w).Encode(commonModels.MetaItemAncestors{
				Item:      commonModels.MetaItem{ID: id, EngineID: 41, TenantID: 7, NodeID: 3, ItemType: "table", Name: name},
				Ancestors: []commonModels.MetaNode{{ID: 3, EngineID: 41, TenantID: 7, NodeType: "database", Name: "business", FullName: "business"}},
			})
		case "/api/v1/system/runtime/engine-descriptors/21":
			_ = json.NewEncoder(w).Encode(target)
		case "/api/v1/system/runtime/engine-descriptors/11":
			_ = json.NewEncoder(w).Encode(pg)
		case "/api/v1/system/runtime/engine-descriptors/12":
			_ = json.NewEncoder(w).Encode(mysql)
		default:
			t.Errorf("unexpected descriptor lookup: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer system.Close()
	svc := NewFederatedQueryService(commonClient.NewSystemServiceClient(system.URL, staticServiceTokenSource("isolated"), system.Client()), commonClient.NewMetaClient(system.URL, staticServiceTokenSource("isolated")))
	if svc.IsApprovedQueryTarget(t.Context(), 7, &target) {
		t.Fatal("Trino was discoverable without deployment configuration")
	}
	svc.SetTrinoCoordinator(&trino.Callbacks{}, approval)
	if !svc.IsApprovedQueryTarget(t.Context(), 7, &target) || svc.IsApprovedQueryTarget(t.Context(), 8, &target) {
		t.Fatal("coordinator visibility ignored matching tenant deployment approval")
	}
	for _, versions := range [][2]int64{{0, 1}, {2, 0}, {2, 2}} {
		target.Version, target.ConnectionVersion = versions[0], versions[1]
		if svc.IsApprovedQueryTarget(t.Context(), 7, &target) {
			t.Fatalf("accepted unapproved coordinator version=%d connection=%d", target.Version, target.ConnectionVersion)
		}
	}
	target.Version, target.ConnectionVersion = 2, 1
	selectSource, warm, err := svc.SourceSelector(t.Context(), 7, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if warm == nil {
		t.Fatal("missing optional Trino warmup")
	}
	if name, ok := selectSource(&primary); !ok || name != "dor" {
		t.Fatalf("Doris source = %q, %t", name, ok)
	}
	if _, ok := selectSource(&replica); ok {
		t.Fatal("replica appeared as an independent source")
	}
	unpublished, _ := resourcetree.ParseURI("addp://engine/41/path/fake?type=table&item_id=9")
	published, _ := resourcetree.ParseURI("addp://engine/41/path/fake?type=table&item_id=10")
	if sql, err := svc.SampleQuery(t.Context(), 7, target.ID, published, nil); err != nil || !strings.Contains(sql, `"dor"."business"."customers"`) {
		t.Fatalf("published: %q %v", sql, err)
	}
	if sql, err := svc.SampleQuery(t.Context(), 7, target.ID, unpublished, nil); sql != "" || !errors.Is(err, ErrSampleQueryResourceInvalid) {
		t.Fatalf("unpublished: %q %v", sql, err)
	}
	replica.ConnectionVersion++
	if _, ok := selectSource(&primary); ok {
		t.Fatal("stale replica accepted")
	}
	ch := makeDescriptor(14, "clickhouse", "Business ClickHouse", 5)
	if name, ok := selectSource(&ch); !ok || name != "metrics_ch" {
		t.Fatalf("ClickHouse alias: %q, %t", name, ok)
	}
	unversioned := pg
	unversioned.Version, unversioned.ConnectionVersion = 0, 0
	if name, ok := selectSource(&unversioned); !ok || name != "orders_pg" {
		t.Fatalf("approved source alias = %q, eligible = %t", name, ok)
	}
	unversioned = mysql
	unversioned.Version, unversioned.ConnectionVersion = 0, 0
	if _, ok := selectSource(&unversioned); ok {
		t.Fatal("a newer MySQL registration inherited the previous catalog binding")
	}
	unknown := pg
	unknown.ID = 13
	if _, ok := selectSource(&unknown); ok {
		t.Fatal("an unbound PostgreSQL engine was included")
	}
	if _, _, err := svc.SourceSelector(t.Context(), 8, target.ID); err == nil {
		t.Fatal("another tenant could discover the approved sources")
	}
	left, _ := resourcetree.ParseURI("addp://engine/11/path/fake?type=table&item_id=7")
	right, _ := resourcetree.ParseURI("addp://engine/12/path/fake?type=table&item_id=8")
	join := &TrinoSampleJoin{Right: right, Kind: "intersects", LeftField: "geom", RightField: "geometry", LeftResult: "SmID", RightResult: "SmID"}
	if sql, err := svc.SampleQuery(t.Context(), 7, target.ID, left, join); !errors.Is(err, ErrSampleQueryResourceInvalid) || sql != "" {
		t.Fatalf("stale right binding: %q %v", sql, err)
	}
	mysql.ConnectionVersion = 3
	sql, err := svc.SampleQuery(t.Context(), 7, target.ID, left, join)
	const want = `SELECT a."SmID" AS left_value, b."SmID" AS right_value
FROM "orders_pg"."public"."railway" AS a
JOIN "customers_mysql"."business"."farmland" AS b
  ON ST_Intersects(a."geom", b."geometry")
LIMIT 100`
	if err != nil || sql != want {
		t.Fatalf("join = %q, error = %v", sql, err)
	}
	if requests.Load() != 0 {
		t.Fatal("source discovery or template generation submitted a statement")
	}
	for range 10 {
		warm()
	}
	select {
	case <-received:
	case <-time.After(3 * time.Second):
		t.Fatal("missing warmup")
	}
	_, other, err := svc.SourceSelector(t.Context(), 7, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	other()
	coordinator.Close()
	if requests.Load() != 1 {
		t.Fatalf("warmup requests: %d", requests.Load())
	}
}

func TestTrinoSampleJoinQuotesFieldsAndPreservesDirection(t *testing.T) {
	source := DataSource{CatalogName: "cat", Tables: []TableRef{{Schema: "s", Table: `a"b`}}}
	for kind, condition := range map[string]string{
		"equal":    `a."a""b" = b."index"`,
		"contains": `ST_Contains(a."a""b", b."index")`,
		"distance": `ST_Distance(a."a""b", b."index") <= 0.25`,
	} {
		j := TrinoSampleJoin{Kind: kind, LeftField: `a"b`, RightField: "index", LeftResult: `x" FROM y --`, RightResult: "id", Distance: 0.25}
		sql := j.sql(source, source)
		if !strings.HasPrefix(sql, `SELECT a."x"" FROM y --" AS left_value`) || !strings.Contains(sql, `"cat"."s"."a""b"`) || !strings.Contains(sql, "ON "+condition+"\n") {
			t.Fatal(sql)
		}
	}
}

func TestTrinoDorisOnlyOriginalInReadScope(t *testing.T) {
	source := trino.Source{Catalog: "dor", EngineType: "doris", EngineID: 41, Version: 1, Host: "origin", Port: 9030, Database: "business", User: "owner",
		Replica: &trino.DorisReplica{EngineID: 42, Version: 2, Host: "sealed", Port: 9030, User: "reader", Table: "customers"}}
	tables := []trino.BoundTable{{Table: trino.Table{Catalog: "dor", Schema: "business", Name: "customers"}, Source: source}}
	q, err := bindTrinoTables(tables, 21, 3, []uint{41})
	if err != nil {
		t.Fatal(err)
	}
	expected := plugin.TabularItemPath(41, "database", "business", "customers")
	if !reflect.DeepEqual(q.scope.EngineIDs, []uint{41}) || !reflect.DeepEqual(q.readSet.Paths, []plugin.EngineCatalogPath{expected}) ||
		!reflect.DeepEqual(q.versions, map[uint]string{21: "3", 41: "1"}) {
		t.Fatal("replica changed authority path or version")
	}
	request := commonClient.DevelopQueryReadRequest{EngineID: "21", EngineVersion: "3", SourceVersions: map[string]string{"41": "1"}, ReadSet: q.readSet,
		TrinoSources: q.sourceBindings, AuthorizationID: "99", ExecutionID: "a4e36c91-0d1c-4ecc-babb-69c8b2c3aadb", SampleCredential: "addp_at_fixture"}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := request.TrinoSources["41"].Replica; got == nil || got.EngineID != "42" || got.Version != "2" || got.Host != "sealed" || got.User != "reader" {
		t.Fatal("wrong physical binding")
	}
	if _, err := bindTrinoTables(tables, 21, 3, []uint{42}); !errors.Is(err, plugin.ErrQueryReadSetUnresolved) {
		t.Fatal("accepted replica as a grant target")
	}
}
