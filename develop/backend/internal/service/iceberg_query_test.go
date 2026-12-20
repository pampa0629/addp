package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/federatedquery"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
	"github.com/google/uuid"
)

func TestIcebergTableQueryExecutesOnlyItsFrozenReadSet(t *testing.T) {
	target := plugin.EngineCatalogPath{Version: plugin.EngineCatalogPathVersion, EngineID: 11, Segments: []plugin.EngineCatalogSegment{{Term: "server", Kind: "server"}, {Term: "namespace", Kind: "namespace", Name: "a.b"}, {Term: "namespace", Kind: "namespace", Name: "华/北"}, {Term: "table", Kind: "table", Name: "测\"站"}}}
	tableUUID := "398c7d20-a189-4af0-b8d7-bc715c5b6b07"
	frozen := &models.FederatedQueryBinding{SourceEngineIDs: []uint{11}, Iceberg: &models.IcebergQueryTable{Target: target, Alias: "lake", TableUUID: tableUUID, EngineVersion: 6, Fields: []datatype.IcebergReadField{{TableUUID: tableUUID, FieldID: 1, Name: "id", Type: datatype.FieldTypeBigInt}}}}
	binding := &federatedquery.ExecutionBinding{Audience: "duckdb"}
	query := `SELECT *
        FROM "lake"."a.b"."华/北"."测""站" LIMIT 2001`
	p, err := prepareIcebergQuery(query, 3000, frozen, binding)
	if err != nil {
		t.Fatal(err)
	}
	plan := p.(*icebergQuery)
	version := plugin.IcebergReadVersion{SnapshotID: 9007199254740993, MetadataLocation: "s3://fixture/table/metadata/v1"}
	calls := 0
	plan.read = func(_ context.Context, pin *plugin.IcebergReadVersion, offset, size int) (*client.IcebergPage, error) {
		if (calls == 0 && (pin != nil || size != 2000 || offset != 0)) || (calls == 1 && (pin == nil || *pin != version || offset != 2000 || size != 1)) {
			t.Fatal("incorrect fixed snapshot or limits")
		}
		calls++
		return &client.IcebergPage{Version: version, TableUUID: frozen.Iceberg.TableUUID, HasMore: calls == 1, Query: plugin.QueryResult{Rows: make([]map[string]any, size)}}, nil
	}
	result, err := p.Execute(t.Context())
	if err != nil || len(result.Rows) != 2001 || calls != 2 {
		t.Fatalf("rows not collected: %v", err)
	}
	if _, err := p.Execute(t.Context()); !errors.Is(err, plugin.ErrPreparedQueryConsumed) {
		t.Fatal("query reused")
	}
	for _, q := range []string{query + "; SELECT 1", query + " OFFSET 1", `SELECT * FROM "lake"."a"."b"."华/北"."测""站"`, `SELECT * FROM "lake"."a.b"."华/北"."new"`, `SELECT * FROM "lake"."a.b"."华/北"."测""站" WHERE x = 3`} {
		if _, err := prepareIcebergQuery(q, 10, frozen, binding); err == nil {
			t.Fatal("different query admitted", q)
		}
	}
	if _, err := prepareIcebergQuery("SELECT * FROM `lake`.`a.b`.`华/北`.`测\"站` LIMIT 10", 10, frozen, &federatedquery.ExecutionBinding{Audience: "spark"}); err != nil {
		t.Fatal(err)
	}
}

func TestIcebergQueryRejectsUnsupportedProjectionWithStableCode(t *testing.T) {
	for _, query := range []string{
		`SELECT length(phone) AS digits FROM "lake"."a.b"."events"`,
		`SELECT * FROM "lake"."a.b"."events" WHERE phone IS NOT NULL`,
		`SELECT * FROM "lake"."a.b"."events" OFFSET 1`,
		`SELECT phone + 1 FROM "lake"."a.b"."events"`,
	} {
		_, _, err := icebergQueryParts(query, "duckdb")
		if plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeIcebergQueryUnsupported {
			t.Fatalf("query %q returned %v", query, err)
		}
	}
}

func TestIcebergDirectProjectionParserAcceptsFieldsAndAliases(t *testing.T) {
	names, projections, limit, err := icebergQuerySelection(`SELECT "phone" AS "contact", "id" FROM "lake"."a.b"."events" LIMIT 8`, "duckdb")
	if err != nil || limit != 8 || len(names) != 3 || len(projections) != 2 || projections[0] != (icebergProjection{Name: "phone", Alias: "contact"}) || projections[1].Name != "id" {
		t.Fatalf("direct projection parse = names=%#v projections=%#v limit=%d err=%v", names, projections, limit, err)
	}
}

func TestIcebergDirectProjectionFreezesNativeFieldIdentity(t *testing.T) {
	table := &models.IcebergQueryTable{
		TableUUID: "398c7d20-a189-4af0-b8d7-bc715c5b6b07",
		IcebergFields: []datatype.FieldInfo{
			{Name: "id", Type: datatype.FieldTypeBigInt, Nullable: false, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: "398c7d20-a189-4af0-b8d7-bc715c5b6b07", FieldID: 1}},
			{Name: "phone", Type: datatype.FieldTypeString, Nullable: true, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: "398c7d20-a189-4af0-b8d7-bc715c5b6b07", FieldID: 7}},
		},
	}
	fields, err := freezeIcebergFields(table, []icebergProjection{{Name: "phone", Alias: "contact"}})
	if err != nil || len(fields) != 1 {
		t.Fatalf("projection was not frozen: %#v %v", fields, err)
	}
	if fields[0].TableUUID != table.TableUUID || fields[0].FieldID != 7 || fields[0].Name != "phone" || fields[0].Alias != "contact" || fields[0].Type != datatype.FieldTypeString || !fields[0].Nullable {
		t.Fatalf("native field identity changed: %#v", fields[0])
	}
	for _, projection := range []icebergProjection{{Name: "missing"}, {Name: "phone", Alias: "phone"}} {
		if _, err := freezeIcebergFields(table, []icebergProjection{projection}); plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeIcebergQueryUnsupported {
			t.Fatalf("invalid projection admitted: %#v %v", projection, err)
		}
	}
}

func TestDevelopIcebergExecutionRechecksBeforeDelivery(t *testing.T) {
	registered, _ := plugin.Get("duckdb")
	capBytes, _ := json.Marshal(registered.Capabilities())
	caps := commonmodels.JSONString(capBytes)
	storageCaps, err := dbbridge.GenerateCapabilities("iceberg_rest")
	if err != nil {
		t.Fatal(err)
	}
	sc := commonmodels.JSONString(storageCaps)
	runtime := commonmodels.EngineRuntimeDescriptor{ID: 9, Name: "DuckDB", EngineType: "duckdb", IsBuiltin: true, LifecycleState: "active", ConnectionStatus: "online", Capabilities: &caps}
	lake := commonmodels.EngineRuntimeDescriptor{ID: 11, EngineType: "iceberg_rest", Name: "lake", LifecycleState: "active", ConnectionStatus: "online", Version: 6, Capabilities: &sc}
	execution := uuid.New()
	tableUUID := uuid.NewString()
	item := commonmodels.MetaItem{ID: 17, EngineID: 11, TenantID: 7, NodeID: 15, ItemType: "table", Name: "events", FullName: "a.b/events", Attributes: map[string]any{"type_info": map[string]any{"table": map[string]any{
		"native": map[string]any{"table_uuid": tableUUID},
		"fields": datatype.FieldInfoPayload([]datatype.FieldInfo{{Name: "id", Type: datatype.FieldTypeBigInt, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: tableUUID, FieldID: 1}}}),
	}}}}
	facts := commonmodels.MetaItemAncestors{Item: item, Ancestors: []commonmodels.MetaNode{{ID: 15, EngineID: 11, TenantID: 7, Name: "a.b", FullName: "a.b", NodeType: "namespace"}}}
	checks, issues, pages := 0, 0, 0
	stopAt := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := json.NewEncoder(w).Encode
		switch r.URL.Path {
		case "/api/v1/system/runtime/engine-descriptors/9":
			write(runtime)
		case "/api/v1/system/runtime/engine-descriptors/11":
			write(lake)
		case "/api/v1/system/runtime/engine-descriptors":
			write(map[string]any{"page": 1, "page_size": 100, "data": []commonmodels.EngineRuntimeDescriptor{runtime, lake}, "total": 2})
		case "/api/v1/meta/items/by-catalog-path":
			if r.URL.Query().Get("catalog_path") != item.FullName {
				t.Error("lost canonical name")
			}
			write(item)
		case "/api/v1/meta/items/17/ancestors":
			write(facts)
		case "/api/v1/system/engine-access/read-observations/develop-query":
			checks++
			if checks == stopAt {
				w.WriteHeader(403)
				return
			}
			write(client.DevelopQueryReadObservation{ObservedAt: time.Now(), ExpiresAt: time.Now().Add(time.Minute)})
		case "/api/v1/system/engine-access/iceberg-reads/issue":
			var req client.IcebergReadIntent
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.TableUUID != tableUUID || req.RuntimeEngineID != 9 || req.Target.EngineID != 11 || req.Develop == nil || req.Develop.SampleCredential != "addp_at_iceberg_fixture" || req.Develop.SourceVersions["11"] != "6" || req.ExecutionID != execution.String() {
				t.Error("wrong operation proof")
			}
			issues++
			write(client.IcebergReadReference{ExecutionID: execution.String(), Reference: "execution-bound-ref"})
		case "/api/v1/iceberg/pages":
			var req client.IcebergPageRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.Reference != "execution-bound-ref" {
				t.Error("wrong runtime request")
			}
			pages++
			write(client.IcebergPage{TableUUID: tableUUID, Version: plugin.IcebergReadVersion{MetadataLocation: "s3://fixture/table/metadata/v1", SnapshotID: 77}, Query: plugin.QueryResult{Rows: []map[string]any{{}}}})
		default:
			t.Error("unexpected operation", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	endpoint, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(endpoint.Port())
	runtime.RuntimeEndpoint = &commonmodels.EngineRuntimeEndpoint{Protocol: "http", Host: endpoint.Hostname(), Port: port}
	tokens := staticServiceTokenSource("service")
	service := NewFederatedQueryService(client.NewSystemServiceClient(server.URL, tokens, server.Client()), client.NewMetaClient(server.URL, tokens))
	service.SetProtectionGate(preparedServiceGateFixture{})
	sql := `SELECT * FROM "lake"."a.b"."events" LIMIT 10`
	frozen, err := service.FreezeBinding(t.Context(), 7, 9, sql)
	if err != nil {
		t.Fatal(err)
	}
	if frozen.Iceberg == nil || frozen.Iceberg.TableUUID != tableUUID {
		t.Fatal("source identity missing")
	}
	run := func() (*FederatedQueryResult, error) {
		return service.ExecuteQuery(t.Context(), 7, frozen, execution, 41, sql, 30, 10, "addp_at_iceberg_fixture")
	}
	result, err := run()
	if err != nil || result.RowCount != 1 || checks != 2 || issues != 1 || pages != 1 {
		t.Fatalf("user query failed: checks %d issues %d pages %d err %v", checks, issues, pages, err)
	}
	stopAt = 4
	if result, err = run(); err == nil || result != nil || pages != 2 {
		t.Fatalf("delivered revoked result: %v", err)
	}
}
