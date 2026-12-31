package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/federatedquery"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
	"github.com/google/uuid"
)

func icebergResult(uuid, label string, size int) plugin.QueryResult {
	rows := make([]map[string]any, size)
	for i := range rows {
		rows[i] = map[string]any{label: i}
	}
	return plugin.QueryResult{Columns: []string{label}, Fields: []datatype.FieldInfo{{Name: label, Type: datatype.FieldTypeBigInt, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: uuid, FieldID: 1}}}, Rows: rows}
}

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
	plan := p
	version := plugin.IcebergReadVersion{SnapshotID: 9007199254740993, MetadataLocation: "s3://fixture/table/metadata/v1"}
	calls := 0
	plan.read = func(_ context.Context, pin *plugin.IcebergReadVersion, offset, size int) (*client.IcebergPage, error) {
		if (calls == 0 && (pin != nil || size != 2000 || offset != 0)) || (calls == 1 && (pin == nil || *pin != version || offset != 2000 || size != 1)) {
			t.Fatal("incorrect fixed snapshot or limits")
		}
		calls++
		return &client.IcebergPage{Version: version, TableUUID: frozen.Iceberg.TableUUID, HasMore: calls == 1, Query: icebergResult(tableUUID, "id", size)}, nil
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

func TestIcebergANDRequiresEveryGroupOnEveryPage(t *testing.T) {
	stmt, err := parseIcebergStatement(filterSQL+`"reading">=10 AND "active" IS NOT NULL AND "reading"<20 AND "day" IS NULL`, "duckdb")
	if err != nil {
		t.Fatal(err)
	}
	table, err := stmt.freeze(icebergFilterSource(), 6)
	if err != nil {
		t.Fatal(err)
	}
	bounds := client.IcebergAppliedGroup{FieldID: 12, Ops: []string{"ge", "lt"}}
	active := client.IcebergAppliedGroup{FieldID: 14, Ops: []string{"not_null"}}
	day := client.IcebergAppliedGroup{FieldID: 15, Ops: []string{"is_null"}}
	correct := []client.IcebergAppliedGroup{bounds, active, day}
	for name, last := range map[string][]client.IcebergAppliedGroup{
		"valid": correct, "missing": nil, "first only": {bounds}, "reordered": {active, bounds},
		"duplicate": {bounds, bounds}, "wrong ID": {bounds, {FieldID: 13, Ops: active.Ops}},
		"missing upper bound":    {{FieldID: 12, Ops: []string{"ge"}}, active, day},
		"wrong comparison":       {bounds, {FieldID: 14, Ops: []string{"is_null"}}},
		"missing null predicate": {bounds, active},
	} {
		t.Run(name, func(t *testing.T) {
			version := plugin.IcebergReadVersion{SnapshotID: 88, MetadataLocation: "s3://fixture/table/metadata/v1"}
			q := &icebergQuery{table: table, limit: 2001}
			calls := 0
			q.read = func(_ context.Context, pin *plugin.IcebergReadVersion, offset, size int) (*client.IcebergPage, error) {
				calls++
				result := plugin.QueryResult{Columns: []string{"site"}, Fields: []datatype.FieldInfo{{Name: "site", Type: datatype.FieldTypeString, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: table.TableUUID, FieldID: 11}}}}
				applied := correct
				if calls == 1 {
					for range size {
						result.Rows = append(result.Rows, map[string]any{"site": "A"})
					}
				} else {
					if offset != 2000 || pin == nil || *pin != version {
						t.Fatal("lost page or snapshot")
					}
					applied = last
				}
				return &client.IcebergPage{AppliedGroups: applied, TableUUID: table.TableUUID, Version: version, HasMore: calls == 1, Query: result}, nil
			}
			got, err := q.Execute(t.Context())
			if calls != 2 || name == "valid" && (err != nil || got == nil || len(got.Rows) != 2000) || name != "valid" && (got != nil || !errors.Is(err, client.ErrIcebergReadChanged)) {
				t.Fatalf("unexpected delivery calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestIcebergQueryRejectsUnsupportedProjectionWithStableCode(t *testing.T) {
	for _, query := range []string{
		`SELECT length(phone) AS digits FROM "lake"."a.b"."events"`,
		`SELECT * FROM "lake"."a.b"."events" WHERE phone IS NOT NULL`,
		`SELECT * FROM "lake"."a.b"."events" OFFSET 1`,
		`SELECT phone + 1 FROM "lake"."a.b"."events"`,
		`SELECT "phone" + 1 FROM "lake"."a.b"."events"`,
		`SELECT "phone" FROM "lake"."a.b"."events" WHERE 1=1`,
		`SELECT "phone" FROM "lake"."a.b"."events" JOIN "lake"."a.b"."other" ON true`,
		`SELECT "phone", FROM "lake"."a.b"."events"`,
		`SELECT "phone FROM "lake"."a.b"."events"`,
		`SELECT *, "phone" FROM "lake"."a.b"."events"`,
	} {
		_, err := parseIcebergStatement(query, "duckdb")
		if plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeIcebergQueryUnsupported {
			t.Fatalf("query %q returned %v", query, err)
		}
	}
}

func TestIcebergDirectProjectionParserAcceptsFieldsAndAliases(t *testing.T) {
	stmt, err := parseIcebergStatement(`SELECT "phone" AS "contact", "id" FROM "lake"."a.b"."events" LIMIT 8`, "duckdb")
	if err != nil {
		t.Fatal(err)
	}
	names, projections, limit := stmt.names, stmt.projections, stmt.limit
	if limit != 8 || len(names) != 3 || len(projections) != 2 || projections[0] != (icebergProjection{Name: "phone", Alias: "contact"}) || projections[1].Name != "id" {
		t.Fatalf("direct projection parse = names=%#v projections=%#v limit=%d err=%v", names, projections, limit, err)
	}
}

func TestIcebergProjectionCannotReachWildcardReader(t *testing.T) {
	for _, audience := range []string{"spark", "duckdb"} {
		quote := "\""
		if audience == "spark" {
			quote = "`"
		}
		query := func(projection string) string {
			return strings.ReplaceAll(`SELECT `+projection+` FROM "lake"."a.b"."events" LIMIT 8`, `"`, quote)
		}
		stmt, err := parseIcebergStatement(query(`"a,b" AS "c""d", "id"`), audience)
		if err != nil {
			t.Fatal(err)
		}
		parts := stmt.projections
		if len(parts) != 2 || parts[0] != (icebergProjection{Name: "a,b", Alias: "c" + quote + "d"}) || parts[1].Name != "id" {
			t.Fatalf("%s lost identifier boundaries: %v %v", audience, parts, err)
		}
		for _, column := range []string{`"id"`, `"id" AS "key"`, `"id", "phone"`, `length("phone")`} {
			if _, err := validateIcebergRead(query(column), audience, &models.IcebergQueryTable{}); !errors.Is(err, errIcebergQueryUnsupported) {
				t.Fatalf("%s admitted %s: %v", audience, column, err)
			}
		}
	}
}

func TestIcebergDirectProjectionFreezesNativeFieldIdentity(t *testing.T) {
	table := &federatedquery.TableRef{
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
	for _, projection := range [][]icebergProjection{
		{{Name: "missing"}}, {{Name: "phone", Alias: "phone"}},
		{{Name: "id"}, {Name: "phone", Alias: "id"}},
		{{Name: "phone", Alias: "first"}, {Name: "phone", Alias: "second"}},
		{{Name: "phone", Alias: "same"}, {Name: "id", Alias: "same"}},
	} {
		if _, err := freezeIcebergFields(table, projection); plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeIcebergQueryUnsupported {
			t.Fatalf("invalid projection admitted: %#v %v", projection, err)
		}
	}
	for _, change := range []func(*datatype.FieldInfo){
		func(f *datatype.FieldInfo) { f.Iceberg = nil },
		func(f *datatype.FieldInfo) { f.Iceberg.FieldID = 0 },
		func(f *datatype.FieldInfo) { f.Iceberg.FieldID = 1 },
		func(f *datatype.FieldInfo) { f.Iceberg.TableUUID = uuid.NewString() },
		func(f *datatype.FieldInfo) { f.Name = "id" },
		func(f *datatype.FieldInfo) { f.Type = datatype.FieldTypeUnknown },
	} {
		bad := *table
		bad.IcebergFields = datatype.CloneFieldInfos(table.IcebergFields)
		change(&bad.IcebergFields[1])
		if _, err := freezeIcebergFields(&bad, nil); plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeIcebergMetadataIncomplete {
			t.Fatalf("invalid schema admitted: %+v", bad.IcebergFields)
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
	wantGroups, ack := 0, false
	var unexpectedReceipt string
	aggregate, grouped := false, false
	stopAt := 0
	alias := "key"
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
			if aggregate {
				if len(req.SourceSchema()) != 2 || req.Aggregate == nil || len(req.Aggregate.Measures) != 1 || req.Aggregate.Measures[0].Op != "min" || req.Aggregate.Measures[0].Field.FieldID != 1 || req.FieldSelection != nil || req.Protection.State != client.IcebergUnmanaged {
					t.Error("invalid aggregate delegation")
				}
				if grouped && (req.GroupLimit != 10 || len(req.Aggregate.Keys) != 1 || req.Aggregate.Keys[0].FieldID != 1) {
					t.Error("missing group scope")
				}
			} else if req.ExplicitProjection != (alias != "") || len(req.SourceSchema()) != max(1, wantGroups) || len(req.FieldSelection) != 1 || req.FieldSelection[0] != (datatype.IcebergReadField{TableUUID: tableUUID, FieldID: 1, Name: "id", Type: datatype.FieldTypeBigInt, Alias: alias}) || req.Protection != (client.IcebergProtection{ItemFingerprint: commonmodels.GenerateItemFingerprint(11, item.FullName), State: client.IcebergUnmanaged}) {
				t.Error("missing frozen fields or owner proof")
			}
			if (req.Filter != nil) != (wantGroups > 0) || wantGroups > 0 && (len(req.Filter.Groups) != wantGroups || req.Filter.Groups[0].Field.FieldID != 1 || req.Filter.Groups[0].Terms[0].Value.Text != "0") {
				t.Error("missing or altered predicate")
			} else if wantGroups == 2 && (req.Filter.Groups[1].Field.FieldID != 2 || req.Filter.Groups[1].Terms[0].Op != "is_null") {
				t.Error("missing hidden group")
			}
			issues++
			write(client.IcebergReadReference{ExecutionID: execution.String(), Reference: "execution-bound-ref"})
		case "/api/v1/iceberg/pages":
			var req client.IcebergPageRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.Reference != "execution-bound-ref" {
				t.Error("wrong runtime request")
			}
			pages++
			label := alias
			if label == "" {
				label = "id"
			}
			var applied []client.IcebergAppliedGroup
			if ack || wantGroups == 2 {
				applied = []client.IcebergAppliedGroup{{FieldID: 1, Ops: []string{"ge"}}}
				if ack && wantGroups == 2 {
					applied = append(applied, client.IcebergAppliedGroup{FieldID: 2, Ops: []string{"is_null"}})
				}
			}
			page := client.IcebergPage{AppliedGroups: applied, TableUUID: tableUUID, Version: plugin.IcebergReadVersion{MetadataLocation: "s3://fixture/table/metadata/v1", SnapshotID: 77}, Query: icebergResult(tableUUID, label, 1)}
			if aggregate {
				if grouped && req.Limit != 10 || !grouped && req.Limit != 1 || req.Offset != 0 {
					t.Error("aggregate must be unpaged")
				}
				id := 1
				page.AppliedMeasures = []client.IcebergAppliedMeasure{{Op: "min", FieldID: &id, Alias: "low"}}
				page.Query = plugin.QueryResult{Fields: []datatype.FieldInfo{{Name: "low", Type: datatype.FieldTypeBigInt, Nullable: true, OrdinalPosition: 1, NativeType: "BIGINT"}}, Columns: []string{"low"}, Rows: []map[string]any{{"low": "9007199254740993"}}}
				if grouped {
					page.AppliedKeys = []int{1}
					page.Query.Fields[0].OrdinalPosition = 2
					page.Query.Fields = append([]datatype.FieldInfo{{Name: "id", Type: datatype.FieldTypeBigInt, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: tableUUID, FieldID: 1}}}, page.Query.Fields...)
					page.Query.Columns = []string{"id", "low"}
					page.Query.Rows[0]["id"] = "9007199254740993"
				}
			}
			if unexpectedReceipt != "" {
				raw, _ := json.Marshal(page)
				w.Write([]byte(unexpectedReceipt + string(raw[1:])))
				return
			}
			write(page)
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
	schema := item.Attributes["type_info"].(map[string]any)["table"].(map[string]any)
	saved := schema["fields"]
	t.Run("decimal identity on restore and delivery", func(t *testing.T) {
		defer func() { schema["fields"] = saved }()
		f := datatype.IcebergReadField{TableUUID: tableUUID, FieldID: 1, Name: "amount", Type: datatype.FieldTypeDecimal, Decimal: datatype.IcebergDecimal{Precision: 19}}
		schema["fields"] = datatype.FieldInfoPayload([]datatype.FieldInfo{f.SourceInfo()})
		// Global Decimal SUM/AVG is supported through decimal-stats/v1. Decimal GROUP BY remains closed separately.
		for _, op := range []string{"SUM", "AVG"} {
			sql := `SELECT ` + op + `("amount") AS "total" FROM "lake"."a.b"."events"`
			binding, err := service.FreezeBinding(t.Context(), 7, 9, sql)
			if err != nil || binding == nil || binding.Iceberg == nil || binding.Iceberg.Aggregate == nil || binding.Iceberg.Aggregate.DecimalStats != client.IcebergDecimalStatsV1 || binding.Iceberg.Aggregate.IntegerStats != "" {
				t.Fatalf("Decimal %s aggregation was not frozen with its dedicated capability: binding=%v err=%v", op, binding, err)
			}
		}
		for _, selectList := range []string{`"amount" AS "value"`, `COUNT(*) AS "n"`, "*"} {
			schema["fields"] = datatype.FieldInfoPayload([]datatype.FieldInfo{f.SourceInfo()})
			binding, err := service.FreezeBinding(t.Context(), 7, 9, `SELECT `+selectList+` FROM "lake"."a.b"."events"`)
			if err != nil {
				t.Fatal(err)
			}
			restored, err := decodeFederatedBinding(binding, 9)
			if err != nil {
				t.Fatal(err)
			}
			resolve := func() error {
				_, err := currentIcebergSelection(t.Context(), 7, service.systemClient, service.catalog, restored.Iceberg)
				return err
			}
			if err := resolve(); err != nil {
				t.Fatal(err)
			}
			for _, d := range []datatype.IcebergDecimal{{Precision: 20}, {Precision: 19, Scale: 1}} {
				changed := f
				changed.Decimal = d
				schema["fields"] = datatype.FieldInfoPayload([]datatype.FieldInfo{changed.SourceInfo()})
				if !errors.Is(resolve(), client.ErrIcebergReadChanged) {
					t.Fatal("restored against different decimal", selectList, d)
				}
			}
			if selectList == "*" {
				restored.Iceberg.Fields = nil
				if !errors.Is(resolve(), client.ErrIcebergReadChanged) {
					t.Fatal("unbound historical Decimal")
				}
			}
		}
	})

	schema["fields"] = datatype.FieldInfoPayload([]datatype.FieldInfo{
		{Name: "id", Type: datatype.FieldTypeBigInt, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: tableUUID, FieldID: 1}},
		{Name: "hidden", Type: datatype.FieldTypeString, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: tableUUID, FieldID: 2}},
	})
	for _, sql := range []string{`SELECT COUNT(*) AS "n" FROM "lake"."a.b"."events"`, `SELECT MIN("id") AS "lo", MAX("id") AS "hi" FROM "lake"."a.b"."events" WHERE "hidden" IS NULL`} {
		if f, err := service.FreezeBinding(t.Context(), 7, 9, sql); err != nil || f == nil || f.Iceberg.Aggregate == nil || checks+issues+pages != 0 {
			t.Fatalf("aggregate did not freeze without reads: binding=%v err=%v", f, err)
		}
	}
	for _, sql := range []string{
		`SELECT "id", COUNT(*) AS "n" FROM "lake"."a.b"."events" GROUP BY "id"`,
		`SELECT "id","hidden",MAX("id") AS "hi" FROM "lake"."a.b"."events" WHERE "id">0 GROUP BY "id","hidden"`,
	} {
		if f, err := service.FreezeBinding(t.Context(), 7, 9, sql); err != nil || f == nil || len(f.Iceberg.Aggregate.Keys) == 0 || checks+issues+pages != 0 {
			t.Fatalf("grouping did not freeze: binding=%v err=%v", f, err)
		}
	}
	for _, condition := range []string{`"id" > 0 AND "hidden" IS NULL AND "id" > 1`, `"id" > 0 OR true`, `"unknown" = 'secret'`} {
		sql := `SELECT * FROM "lake"."a.b"."events" WHERE ` + condition
		if f, err := service.FreezeBinding(t.Context(), 7, 9, sql); f != nil || !errors.Is(err, errIcebergQueryUnsupported) || checks+issues+pages != 0 {
			t.Fatalf("filter escaped admission: binding=%v err=%v", f, err)
		}
	}
	service.SetProtectionGate(preparedServiceGateFixture{})
	projectedSQL := `SELECT "id" AS "key" FROM "lake"."a.b"."events" LIMIT 10`
	multiSQL := strings.Replace(projectedSQL, " LIMIT", ` WHERE "id" >= 0 AND "hidden" IS NULL LIMIT`, 1)
	multi, err := service.FreezeBinding(t.Context(), 7, 9, multiSQL)
	if err != nil {
		t.Fatal(err)
	}
	wantGroups = 2
	for _, complete := range []bool{false, true} {
		ack = complete
		got, err := service.ExecuteQuery(t.Context(), 7, multi, execution, 41, multiSQL, 30, 10, "addp_at_iceberg_fixture")
		if (err == nil) != complete || (got != nil) != complete || complete && (len(got.Columns) != 1 || got.Columns[0] != "key") {
			t.Fatalf("AND result with complete receipt=%t: %v", complete, err)
		}
	}
	checks, issues, pages = 0, 0, 0
	aggregate = true
	aggSQL := `SELECT MIN("id") AS "low" FROM "lake"."a.b"."events" WHERE "id" >= 0 AND "hidden" IS NULL`
	agg, err := service.FreezeBinding(t.Context(), 7, 9, aggSQL)
	if err != nil {
		t.Fatal(err)
	}
	for _, when := range []int{0, 1, 2} {
		checks, issues, pages, stopAt = 0, 0, 0, when
		got, err := service.ExecuteQuery(t.Context(), 7, agg, execution, 41, aggSQL, 30, 10, "addp_at_iceberg_fixture")
		if when == 0 {
			if err != nil || got == nil || got.receipt == nil || got.Rows[0]["low"] != "9007199254740993" || checks != 2 || issues != 1 || pages != 1 {
				t.Fatalf("aggregate: %v %d %d %d", err, checks, issues, pages)
			}
		} else if err == nil || got != nil || checks != when || issues != when-1 || pages != when-1 {
			t.Fatal("delivered aggregate despite revocation")
		}
	}
	stopAt = 0
	unexpectedReceipt = `{"has_more":false,`
	if got, err := service.ExecuteQuery(t.Context(), 7, agg, execution, 41, aggSQL, 30, 10, "addp_at_iceberg_fixture"); err == nil || got != nil {
		t.Fatal("ambiguous aggregate page")
	}
	grouped, unexpectedReceipt = true, ""
	groupSQL := strings.Replace(aggSQL, "SELECT ", `SELECT "id", `, 1) + ` GROUP BY "id"`
	binding, err := service.FreezeBinding(t.Context(), 7, 9, groupSQL)
	if err != nil {
		t.Fatal(err)
	}
	for _, when := range []int{0, 1, 2} {
		checks, issues, pages, stopAt = 0, 0, 0, when
		got, err := service.ExecuteQuery(t.Context(), 7, binding, execution, 41, groupSQL, 30, 10, "addp_at_iceberg_fixture")
		if when == 0 {
			if err != nil || got == nil || got.receipt == nil || got.Rows[0]["id"] != "9007199254740993" || checks != 2 || issues != 1 || pages != 1 {
				t.Fatal("incomplete grouping", err)
			}
		} else if err == nil || got != nil || checks != when || issues != when-1 || pages != when-1 {
			t.Fatal("delivered groups after revocation")
		}
	}
	aggregate, grouped, stopAt = false, false, 0
	checks, issues, pages = 0, 0, 0
	wantGroups, ack = 0, false
	delete(schema, "fields")
	for _, sql := range []string{projectedSQL, strings.Replace(projectedSQL, "\"id\" AS \"key\"", "*", 1)} {
		if binding, err := service.FreezeBinding(t.Context(), 7, 9, sql); binding != nil || plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeIcebergMetadataIncomplete || checks+issues+pages != 0 {
			t.Fatalf("missing scan: binding=%v err=%v checks=%d leases=%d pages=%d", binding, err, checks, issues, pages)
		}
	}
	schema["fields"] = saved
	projected, err := service.FreezeBinding(t.Context(), 7, 9, projectedSQL)
	if err != nil {
		t.Fatal(err)
	}
	task := &models.DevTask{DevType: "query", Content: models.DevTaskContent{"query_type": "sql", "query": projectedSQL}, ExecutionConfig: models.DevTaskContent{"engine_id": 9}, Timeout: 30, QueryResultLimit: 10}
	executor := &DevExecutor{federatedQuery: service}
	if err := executor.freezeFederatedExecution(t.Context(), task, 7); err != nil || task.FederatedBinding == nil {
		t.Fatalf("freeze projected execution: %v", err)
	}
	if ids, err := federatedAuthorizationEngineIDs(task.FederatedBinding); err != nil || len(ids) != 1 || ids[0] != 11 {
		t.Fatalf("projection authorized unrelated source: %v %v", ids, err)
	}
	task.FederatedBinding = projected
	config := devTaskExecutionRecordConfig(task, nil)
	projected.Iceberg.Fields[0].Alias = "changed"
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	var durable commonmodels.JSONMap
	if err = json.Unmarshal(raw, &durable); err != nil {
		t.Fatal(err)
	}
	projected, err = decodeFederatedBinding(durable["federated_query_binding"], 9)
	if err != nil || !projected.Iceberg.ExplicitProjection || len(projected.Iceberg.Fields) != 1 || projected.Iceberg.Fields[0].Alias != "key" || projected.Iceberg.Fields[0].FieldID != 1 {
		t.Fatalf("projection changed after serialization: %+v %v", projected, err)
	}
	if _, err := devQueryTaskFromExecution(&commonExecution.TaskExecution{TenantID: 7, ExecutionConfig: durable}); err != nil {
		t.Fatalf("restore projected execution: %v", err)
	}
	if _, err := prepareIcebergQuery(`SELECT * FROM "lake"."a.b"."events"`, 10, projected, &federatedquery.ExecutionBinding{Audience: "duckdb"}); !errors.Is(err, errIcebergQueryUnsupported) {
		t.Fatalf("substituted wildcard for frozen projection: %v", err)
	}
	if result, err := service.ExecuteQuery(t.Context(), 7, projected, execution, 41, projectedSQL, 30, 10, "addp_at_iceberg_fixture"); err != nil || result == nil || result.Columns[0] != "key" || checks != 2 || issues != 1 || pages != 1 {
		t.Fatalf("projected execution: checks=%d issues=%d pages=%d result=%t err=%v", checks, issues, pages, result != nil, err)
	}
	wantGroups = 1
	filteredSQL := strings.Replace(projectedSQL, " LIMIT", ` WHERE "id" >= 0 LIMIT`, 1)
	withFilter, err := service.FreezeBinding(t.Context(), 7, 9, filteredSQL)
	if err != nil {
		t.Fatal(err)
	}
	for _, claimed := range []bool{false, true} {
		ack = claimed
		checks, issues, pages = 0, 0, 0
		got, err := service.ExecuteQuery(t.Context(), 7, withFilter, execution, 41, filteredSQL, 30, 10, "addp_at_iceberg_fixture")
		if !claimed && (got != nil || !errors.Is(err, client.ErrIcebergReadChanged)) || claimed && (err != nil || got == nil || checks != 2) || issues != 1 || pages != 1 {
			t.Fatalf("filter delivery ack=%t: %v", claimed, err)
		}
	}
	for _, prefix := range []string{`{"filtered":true,`, `{"value":"secret",`} {
		unexpectedReceipt = prefix
		if got, err := service.ExecuteQuery(t.Context(), 7, withFilter, execution, 41, filteredSQL, 30, 10, "addp_at_iceberg_fixture"); got != nil || !errors.Is(err, client.ErrManagerPreviewReadUnavailable) {
			t.Fatalf("unexpected receipt accepted: %v", err)
		}
	}
	unexpectedReceipt = ""
	wantGroups, ack = 0, false
	alias = ""
	checks, issues, pages = 0, 0, 0
	sql := `SELECT * FROM "lake"."a.b"."events" LIMIT 10`
	frozen, err := service.FreezeBinding(t.Context(), 7, 9, sql)
	if err != nil {
		t.Fatal(err)
	}
	if frozen.Iceberg == nil || frozen.Iceberg.TableUUID != tableUUID {
		t.Fatal("source identity missing")
	}
	task.FederatedBinding = frozen
	task.Content["query"] = sql
	raw, err = json.Marshal(devTaskExecutionRecordConfig(task, nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &durable); err != nil {
		t.Fatal(err)
	}
	restored, err := devQueryTaskFromExecution(&commonExecution.TaskExecution{TenantID: 7, ExecutionConfig: durable})
	if err != nil {
		t.Fatal(err)
	}
	frozen = restored.FederatedBinding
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

func TestProjectedIcebergPageRejectsAnyOutputDrift(t *testing.T) {
	id := uuid.NewString()
	table := &models.IcebergQueryTable{ExplicitProjection: true, TableUUID: id, Fields: []datatype.IcebergReadField{{TableUUID: id, FieldID: 1, Name: "id", Alias: "key", Type: datatype.FieldTypeBigInt}}}
	for name, mutate := range map[string]func(*plugin.QueryResult){
		"extra value":          func(r *plugin.QueryResult) { r.Rows[0]["secret"] = 1 },
		"missing value":        func(r *plugin.QueryResult) { delete(r.Rows[0], "key") },
		"source name":          func(r *plugin.QueryResult) { r.Columns[0] = "id" },
		"wrong ID":             func(r *plugin.QueryResult) { r.Fields[0].Iceberg.FieldID++ },
		"wrong UUID":           func(r *plugin.QueryResult) { r.Fields[0].Iceberg.TableUUID = uuid.NewString() },
		"wrong type":           func(r *plugin.QueryResult) { r.Fields[0].Type = datatype.FieldTypeString },
		"wrong nullable":       func(r *plugin.QueryResult) { r.Fields[0].Nullable = true },
		"empty without fields": func(r *plugin.QueryResult) { *r = plugin.QueryResult{} },
	} {
		t.Run(name, func(t *testing.T) {
			plan := &icebergQuery{table: table, limit: 0}
			plan.read = func(context.Context, *plugin.IcebergReadVersion, int, int) (*client.IcebergPage, error) {
				r := icebergResult(id, "key", 1)
				mutate(&r)
				return &client.IcebergPage{TableUUID: id, Query: r}, nil
			}
			if result, err := plan.Execute(t.Context()); result != nil || !errors.Is(err, client.ErrIcebergReadChanged) {
				t.Fatalf("invalid output reached caller: %v", err)
			}
		})
	}
}

func TestIcebergDecimalPageIdentity(t *testing.T) {
	f := datatype.IcebergReadField{TableUUID: "t", FieldID: 1, Name: "amount", Type: datatype.FieldTypeDecimal, Decimal: datatype.IcebergDecimal{Precision: 19}}
	q := icebergQuery{table: &models.IcebergQueryTable{TableUUID: "t", Fields: []datatype.IcebergReadField{f}}}
	page := plugin.QueryResult{Columns: []string{"amount"}, Fields: []datatype.FieldInfo{f.SourceInfo()}}
	if !q.accepts(page) {
		t.Fatal("scale zero rejected")
	}
	for _, d := range []datatype.IcebergDecimal{{Precision: 20}, {Precision: 19, Scale: 1}, {}} {
		f.Decimal = d
		page.Fields[0] = f.SourceInfo()
		if q.accepts(page) {
			t.Fatal("changed empty Decimal page", d)
		}
	}
}
