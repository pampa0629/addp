package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/federatedquery"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/common/query/plan"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/protection"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func icebergFilterSource() *federatedquery.TableRef {
	const id = "398c7d20-a189-4af0-b8d7-bc715c5b6b07"
	fields := []datatype.FieldInfo{
		{Name: "station", Type: datatype.FieldTypeString},
		{Name: "reading", Type: datatype.FieldTypeBigInt, Nullable: true},
		{Name: "a.b", Type: datatype.FieldTypeInt},
		{Name: "active", Type: datatype.FieldTypeBool},
		{Name: "day", Type: datatype.FieldTypeDate},
	}
	for i := range fields {
		fields[i].Iceberg = &datatype.IcebergFieldIdentity{TableUUID: id, FieldID: i + 11}
	}
	return &federatedquery.TableRef{TableUUID: id, IcebergFields: fields,
		NativeTarget: plugin.EngineCatalogPath{Version: plugin.EngineCatalogPathVersion, EngineID: 11, Segments: []plugin.EngineCatalogSegment{
			{Term: "server", Kind: "server"}, {Term: "namespace", Kind: "namespace", Name: "a.b"}, {Term: "table", Kind: "table", Name: "events"},
		}},
	}
}

const filterSQL = `SELECT "station" AS "site" FROM "lake"."a.b"."events" WHERE `

func TestIcebergFilterFreezesSourceSeparately(t *testing.T) {
	for _, engine := range []string{"spark", "duckdb"} {
		source := icebergFilterSource()
		sql := filterSQL + `"reading" >= -9223372036854775808 AND "reading" < 9007199254740993 LIMIT 0;`
		if engine == "spark" {
			sql = strings.ReplaceAll(sql, `"`, "`")
		}
		stmt, err := parseIcebergStatement(sql, engine)
		if err != nil || stmt.limit != 0 {
			t.Fatalf("%s parse: %v", engine, err)
		}
		read, err := stmt.freeze(source, 6)
		if err != nil {
			t.Fatal(err)
		}
		expected := datatype.IcebergReadField{TableUUID: source.TableUUID, FieldID: 12, Name: "reading", Type: datatype.FieldTypeBigInt, Nullable: true}
		want := []client.IcebergTerm{{Op: "ge", Value: &plan.Literal{Type: expected.Type, Text: "-9223372036854775808"}}, {Op: "lt", Value: &plan.Literal{Type: expected.Type, Text: "9007199254740993"}}}
		if len(read.Fields) != 1 || read.Fields[0].Alias != "site" || read.Fields[0].FieldID != 11 || read.Filter.Groups[0].Field != expected || !reflect.DeepEqual(read.Filter.Groups[0].Terms, want) {
			t.Fatalf("%s mixed row dependency into output or lost bounds", engine)
		}
		if _, err := validateIcebergRead(sql, engine, read); err != nil {
			t.Fatal(err)
		}
		source.NativeTarget.Segments[2].Name = "unrelated"
		source.IcebergFields[1].Iceberg.FieldID = 999
		if read.Target.Segments[2].Name != "events" || read.Filter.Groups[0].Field != expected {
			t.Fatal("source mutation changed frozen identity")
		}
		for _, change := range []func(*datatype.FieldInfo){
			func(f *datatype.FieldInfo) { f.Iceberg.FieldID = 99 },
			func(f *datatype.FieldInfo) { f.Iceberg.TableUUID = "398c7d20-a189-4af0-b8d7-bc715c5b6b08" },
			func(f *datatype.FieldInfo) { f.Type = datatype.FieldTypeInt },
			func(f *datatype.FieldInfo) { f.Nullable = false },
			func(f *datatype.FieldInfo) { f.Iceberg = nil },
		} {
			changed := icebergFilterSource()
			change(&changed.IcebergFields[1])
			fields, ok := datatype.FreezeIcebergFields(source.TableUUID, changed.IcebergFields)
			if ok {
				if _, ok := datatype.ResolveIcebergSelection(source.TableUUID, fields, []datatype.IcebergReadField{read.Filter.Groups[0].Field}, true); ok {
					t.Fatal("changed filter identity accepted")
				}
			}
		}
	}
}

func TestIcebergFilterSourceRename(t *testing.T) {
	stmt, err := parseIcebergStatement(filterSQL+`"reading" = 3`, "duckdb")
	if err != nil {
		t.Fatal(err)
	}
	source := icebergFilterSource()
	frozen, err := stmt.freeze(source, 6)
	if err != nil {
		t.Fatal(err)
	}
	source.IcebergFields[1].Name = "new_reading"
	for _, reuse := range []bool{false, true} {
		if reuse {
			source.IcebergFields[2].Name = "reading"
		}
		fields, ok := datatype.FreezeIcebergFields(source.TableUUID, source.IcebergFields)
		if !ok {
			t.Fatal("invalid fixture")
		}
		resolved, ok := datatype.ResolveIcebergSelection(source.TableUUID, fields, []datatype.IcebergReadField{frozen.Filter.Groups[0].Field}, true)
		if ok == reuse || ok && (resolved[0].FieldID != 12 || resolved[0].Name != "new_reading") {
			t.Fatal("unsafe rename resolution")
		}
	}
}

func TestIcebergFilterTypedLiterals(t *testing.T) {
	for _, tc := range []struct{ sql, op, text string }{
		{`"a.b" <= -2147483648`, "le", "-2147483648"},
		{`"reading" > -0`, "gt", "0"},
		{`"reading" < 10 AND "reading" >= 1`, "lt", "10"},
		{`"active" = TRUE`, "eq", "true"},
		{`"station" <> ' 汉''字 AND WHERE LIMIT 5; '`, "ne", " 汉'字 AND WHERE LIMIT 5; "},
		{`"station" = ''`, "eq", ""},
		{`"reading" is null`, "is_null", ""},
		{`"active" IS NOT NULL`, "not_null", ""},
		{`"day" IS NULL`, "is_null", ""},
	} {
		stmt, err := parseIcebergStatement(filterSQL+tc.sql, "duckdb")
		if err != nil || stmt.limit != -1 {
			t.Fatalf("parse %s: %v", tc.sql, err)
		}
		read, err := stmt.freeze(icebergFilterSource(), 6)
		if err != nil || read.Filter.Groups[0].Terms[0].Op != tc.op || (read.Filter.Groups[0].Terms[0].Value == nil && tc.text != "") || (read.Filter.Groups[0].Terms[0].Value != nil && read.Filter.Groups[0].Terms[0].Value.Text != tc.text) || read.Filter.Groups[0].Field.Alias != "" {
			t.Fatalf("bind %s: %v", tc.sql, err)
		}
	}
	for _, cond := range []string{
		`"site"='x'`, `"reading"=NULL`, `"reading" > '1'`, `"reading" = "a.b"`, `"reading" != 2`, `"reading" = 2.0`,
		`"a.b"=2147483648`, `"reading"=9223372036854775808`, `"reading" < 2e1`, `"active"=1`,
		`"reading" > 0 AND "a.b" < 9 AND "reading" = 2`, `"reading">0 AND "reading">2`, `"reading">0 AND "reading"<2 AND "reading"<1`,
		`"active" IS NULL OR TRUE`, `"active" > false`, `"station" = true`, `"station" < 'x'`, `"station" = 'a\b'`,
		`"station" LIKE '%'`, `"station" IN ('x')`, `"reading" = ?`, `lower("station")='a'`, `"reading" = (SELECT 1)`,
		`"reading"=1 -- x`, `"reading"=1; SELECT 1`, `"reading"=1 LIMIT 1 OFFSET 2`, "`reading`=1", "reading=1", "",
	} {
		stmt, err := parseIcebergStatement(filterSQL+cond, "duckdb")
		if err == nil {
			_, err = stmt.freeze(icebergFilterSource(), 6)
		}
		if !errors.Is(err, errIcebergQueryUnsupported) {
			t.Errorf("expected controlled rejection: %s: %v", cond, err)
		}
	}
	stmt, err := parseIcebergStatement(strings.Replace(filterSQL, `"site"`, `"reading"`, 1)+`"reading"=1`, "duckdb")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stmt.freeze(icebergFilterSource(), 6); err == nil {
		t.Fatal("alias shadowed source")
	}
}

func TestIcebergFilterCannotReplayAsProjection(t *testing.T) {
	sql := `SELECT * FROM "lake"."a.b"."events"`
	stmt, err := parseIcebergStatement(sql+` WHERE "reading" = 1`, "duckdb")
	if err != nil {
		t.Fatal(err)
	}
	read, err := stmt.freeze(icebergFilterSource(), 6)
	if err != nil {
		t.Fatal(err)
	}
	binding := &models.FederatedQueryBinding{SchemaVersion: federatedBindingSchema, Audience: "duckdb", SelectedEngineID: 9, RuntimeEngineID: 9, SourceEngineIDs: []uint{11}, Iceberg: read}
	item := &execution.TaskExecution{TaskType: execution.TaskTypeQuery, ExecutionConfig: commonmodels.JSONMap{"engine_id": 9, "federated_query_binding": binding}}
	for _, suffix := range []string{"", ` WHERE "reading" = 1`, ` WHERE "reading" = 2`} {
		query := sql + suffix
		item.ExecutionConfig["content"] = commonmodels.JSONMap{"query": query}
		task := &models.DevTask{ExecutionConfig: models.DevTaskContent{"engine_id": 9}, Content: models.DevTaskContent{"query": query}}
		restoreErr := restoreFederatedExecution(item, task)
		_, historyErr := frozenResultTable(item)
		_, prepareErr := prepareIcebergQuery(query, 10, binding, &federatedquery.ExecutionBinding{Audience: "duckdb"})
		for _, err := range []error{restoreErr, historyErr, prepareErr} {
			if (suffix == ` WHERE "reading" = 1`) != (err == nil) {
				t.Fatalf("unexpected replay for %q: %v", suffix, err)
			}
		}
	}
	clone := cloneFederatedBinding(binding)
	clone.Iceberg.Filter.Groups[0].Terms[0].Value.Text = "2"
	if _, err := validateIcebergRead(sql+` WHERE "reading" = 1`, "duckdb", clone.Iceberg); err == nil || binding.Iceberg.Filter.Groups[0].Terms[0].Value.Text != "1" {
		t.Fatal("mutated or shared filter")
	}
	clone.Iceberg.Filter = nil
	if _, err := validateIcebergRead(sql+` WHERE "reading" = 1`, "duckdb", clone.Iceberg); err == nil {
		t.Fatal("missing filter accepted")
	}
	clone = cloneFederatedBinding(binding)
	clone.Iceberg.Filter.Groups[0].Field.FieldID++
	if _, err := decodeFederatedBinding(clone, 9); err == nil {
		t.Fatal("substituted native ID")
	}
	data, err := json.Marshal(binding)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err = json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["iceberg"].(map[string]any)["filter"] = map[string]any{"op": "eq"}
	if _, err = decodeFederatedBinding(raw, 9); err == nil {
		t.Fatal("accepted unrecognized filter in projection snapshot")
	}
}

func TestIcebergAggregateManagedTableDeniedEvenWithPersonalException(t *testing.T) {
	for _, sql := range []string{
		`SELECT SUM("reading") AS "s",AVG("reading") AS "m"` + aggregateFrom,
		`SELECT "reading",SUM("a.b") AS "s"` + aggregateFrom + ` GROUP BY "reading"`,
		`SELECT "station",AVG("a.b") AS "m"` + aggregateFrom + ` WHERE "active" = false AND "reading" IS NULL GROUP BY "station"`,
		`SELECT AVG("a.b") AS "m"` + aggregateFrom,
		`SELECT "station","reading",COUNT(*) AS "n"` + aggregateFrom + ` GROUP BY "station","reading"`,
		`SELECT "station",MIN("reading") AS "lo"` + aggregateFrom + ` GROUP BY "station"`,
		`SELECT "station",COUNT(*) AS "n"` + aggregateFrom + ` WHERE "active" = false AND "reading" IS NULL GROUP BY "station"`,
		`SELECT "station",COUNT(*) AS "n"` + aggregateFrom + ` GROUP BY "station"`,
		`SELECT COUNT(*) AS "n" FROM "lake"."a.b"."events"`,
		`SELECT COUNT("reading") AS "n", MIN("reading") AS "lo", MAX("reading") AS "hi" FROM "lake"."a.b"."events"`,
		`SELECT COUNT("station") AS "n" FROM "lake"."a.b"."events" WHERE "active" = false AND "reading" IS NULL`,
	} {
		t.Run(sql, func(t *testing.T) { testProtectedIcebergRead(t, sql, true) })
	}
}

// Exercise the real projection gate independently of SQL admission. Only
// reading is protected, and it is not an output column.
func TestIcebergFilterProtectedSourceDeniedBeforeRead(t *testing.T) {
	for _, where := range []string{`"reading" >= 1`, `"active" = false AND "reading" >= 1`, `"active" = false AND "day" IS NULL`} {
		t.Run(where, func(t *testing.T) { testProtectedIcebergRead(t, filterSQL+where+" LIMIT 0", false) })
	}
}

func testProtectedIcebergRead(t *testing.T, query string, aggregate bool) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { pool.Close() })
	if err = db.Exec("ATTACH DATABASE ':memory:' AS develop").Error; err != nil {
		t.Fatal(err)
	}
	store, err := projectionstore.Migrate(db, "develop", "develop", nil)
	if err != nil {
		t.Fatal(err)
	}
	gate := protection.NewGate(store)
	source := icebergFilterSource()
	stmt, err := parseIcebergStatement(query, "duckdb")
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := stmt.freeze(source, 6)
	if err != nil || aggregate != (frozen.Aggregate != nil) {
		t.Fatal("unexpected frozen read", err)
	}
	if !aggregate && (len(frozen.Fields) != 1 || frozen.Fields[0].FieldID == frozen.Filter.Groups[0].Field.FieldID) {
		t.Fatal("missing hidden dependency")
	}
	target, err := dataprotection.DataItemTargetFromCatalogPath(plugin.IcebergCatalogModel(), source.NativeTarget)
	if err != nil {
		t.Fatal(err)
	}
	fields, ok := datatype.FreezeIcebergFields(source.TableUUID, source.IcebergFields)
	if !ok {
		t.Fatal("missing native fields")
	}
	field := fields[1]
	if frozen.Filter != nil {
		field = frozen.Filter.Groups[len(frozen.Filter.Groups)-1].Field
	}
	wantName, wantID := "reading", 12
	if strings.Contains(query, `"day"`) {
		wantName, wantID = "day", 15
	}
	if field.Name != wantName || field.FieldID != wantID || !aggregate && frozen.Fields[0].FieldID == field.FieldID {
		t.Fatal("expected the last hidden field to be protected")
	}
	component := dataprotection.Component{Key: field.Name, Path: []dataprotection.PathSegment{{Name: field.Name, Container: "scalar"}}, ValueType: string(field.Type)}
	component.SchemaFingerprint, err = dataprotection.ComponentSchemaFingerprint(source.IcebergFields, component)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := dataprotection.TableSchemaSnapshotHash(source.IcebergFields)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	projection := dataprotection.Projection{
		TargetEngineID: 11, SchemaVersion: dataprotection.ProjectionSchemaV5, ProjectionID: "iceberg-filter",
		Revision: "00000000000000000001", ConsumerOwner: "develop", State: dataprotection.ProjectionStateActive,
		Target: target, SourceSnapshotHash: hash, ValidFrom: now.Add(-time.Minute),
		Rules: []dataprotection.Rule{{Action: "query", Component: component, Decision: dataprotection.Decision{Effect: dataprotection.EffectDeny, InvalidValueEffect: dataprotection.EffectDeny}}},
	}
	if aggregate {
		subject := dataprotection.SubjectReference{Type: "user", ID: "41"}
		projection.Rules[0].Authorizations = []dataprotection.TemporaryAuthorization{{Subject: subject, Effect: dataprotection.EffectAllow, ValidFrom: now, ValidUntil: now.Add(time.Hour)}}
		if projection.Rules[0].EffectiveDecision(subject, now).Effect != dataprotection.EffectAllow {
			t.Fatal("inactive personal exception")
		}
	}
	if err = projection.Seal(); err != nil {
		t.Fatal(err)
	}
	if err = store.ApplyBatch(t.Context(), 7, "", &dataprotection.ProjectionChangesResponse{
		SchemaVersion: dataprotection.ProjectionChangesSchemaV1, Changes: []dataprotection.ProjectionChange{{ChangeID: "change-filter", Operation: dataprotection.ChangeOperationUpsert, Projection: &projection}}, NextCursor: "after-filter",
	}, now); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"events", "neighbor"} {
		table := *frozen
		table.Target.Segments = slices.Clone(table.Target.Segments)
		table.Target.Segments[2].Name = name
		q := &icebergQuery{table: &table, limit: stmt.limit, read: func(context.Context, *plugin.IcebergReadVersion, int, int) (*client.IcebergPage, error) {
			t.Fatal("protection probe triggered a lease")
			return nil, nil
		}}
		prepared, finish, err := gate.BeginFederatedQuery(t.Context(), 7, func(context.Context) (plugin.PreparedFederatedQuery, error) { return q, nil })
		if name == "events" {
			if !errors.Is(err, protection.ErrRequired) || !errors.Is(err, dataprotection.ErrOperationUnsupported) || prepared != nil || finish != nil {
				t.Fatalf("expected managed-table denial: %v", err)
			}
		} else {
			if err != nil {
				t.Fatal("neighbor control", err)
			}
			finish()
		}
		if q.read != nil || gate.HasActiveExecutionsForTenant(7) {
			t.Fatal("read barrier or driver leaked")
		}
	}
}

func TestIcebergANDGroupIdentityAndAdmission(t *testing.T) {
	for _, audience := range []string{"duckdb", "spark"} {
		t.Run(audience, func(t *testing.T) {
			source := icebergFilterSource()
			sql := filterSQL + `"reading" >= 9007199254740993 AND "active" = false AND "reading" < 9007199254740995 AND "station" <> 'a''b AND c' LIMIT 0`
			if audience == "spark" {
				sql = strings.ReplaceAll(sql, `"`, "`")
			}
			stmt, err := parseIcebergStatement(sql, audience)
			if err != nil {
				t.Fatal(err)
			}
			table, err := stmt.freeze(source, 6)
			if err != nil {
				t.Fatal(err)
			}
			groups := table.Filter.Groups
			if len(groups) != 3 || len(table.Fields) != 1 || table.Fields[0].FieldID != 11 ||
				groups[0].Field.FieldID != 12 || groups[1].Field.FieldID != 14 || groups[2].Field.FieldID != 11 ||
				len(groups[0].Terms) != 2 || groups[0].Terms[0].Value.Text != "9007199254740993" ||
				groups[0].Terms[1].Op != "lt" || groups[1].Terms[0].Value.Text != "false" ||
				groups[2].Terms[0].Value.Text != "a'b AND c" || !stmt.matchesFilter(table) {
				t.Fatal("lost ordered groups or mixed output and hidden source identities")
			}
			frozen := &models.FederatedQueryBinding{SchemaVersion: federatedBindingSchema, SelectedEngineID: 9, RuntimeEngineID: 9, Audience: audience, SourceEngineIDs: []uint{11}, Iceberg: table}
			if err := validateFederatedBinding(frozen, 9); err != nil {
				t.Fatal(err)
			}
			checkReplay := func(binding *models.FederatedQueryBinding, ok bool) {
				t.Helper()
				item := &execution.TaskExecution{TaskType: execution.TaskTypeQuery, ExecutionConfig: commonmodels.JSONMap{"engine_id": 9, "federated_query_binding": binding, "content": commonmodels.JSONMap{"query": sql}}}
				task := &models.DevTask{ExecutionConfig: models.DevTaskContent{"engine_id": 9}, Content: models.DevTaskContent{"query": sql}}
				restore := restoreFederatedExecution(item, task)
				_, history := frozenResultTable(item)
				q, prepare := prepareIcebergQuery(sql, 10, binding, &federatedquery.ExecutionBinding{Audience: audience})
				if (restore == nil) != ok || (history == nil) != ok || (prepare == nil) != ok || (q != nil) != ok {
					t.Fatalf("expected admitted=%t, restore=%v history=%v prepare=%v", ok, restore, history, prepare)
				}
			}
			checkReplay(frozen, true)
			for _, mutate := range []func(*client.IcebergFilter){
				func(f *client.IcebergFilter) { f.Groups = f.Groups[:1] },
				func(f *client.IcebergFilter) { f.Groups[1].Terms[0].Value.Text = "true" },
				func(f *client.IcebergFilter) { f.Groups[0].Terms[1].Op = "le" },
				func(f *client.IcebergFilter) { slices.Reverse(f.Groups) },
			} {
				clone := cloneFederatedBinding(frozen)
				mutate(clone.Iceberg.Filter)
				checkReplay(clone, false)
				if stmt.matchesFilter(clone.Iceberg) || !stmt.matchesFilter(table) {
					t.Fatal("accepted changed filter or shared frozen conditions")
				}
			}
			for _, change := range []func(*datatype.FieldInfo){
				func(f *datatype.FieldInfo) { f.Iceberg.FieldID++ },
				func(f *datatype.FieldInfo) { f.Nullable = true },
				func(f *datatype.FieldInfo) { f.Type = datatype.FieldTypeString },
				func(f *datatype.FieldInfo) { f.Iceberg.TableUUID = "other" },
			} {
				other := icebergFilterSource()
				change(&other.IcebergFields[3])
				current, _ := datatype.FreezeIcebergFields(source.TableUUID, other.IcebergFields)
				if _, ok := table.Filter.Resolve(source.TableUUID, current); ok {
					t.Fatal("second group lost identity")
				}
			}
		})
	}
}

func TestIcebergANDRejectsAmbiguousGroups(t *testing.T) {
	stmt, err := parseIcebergStatement(filterSQL+`"reading" > 0 AND "a.b" < 9`, "duckdb")
	if err != nil {
		t.Fatal(err)
	}
	if table, err := stmt.freeze(icebergFilterSource(), 6); err != nil || len(table.Filter.Groups) != 2 {
		t.Fatal("two distinct fields must be admitted", err)
	}
	for _, where := range []string{
		`"reading">1 AND "active"=true AND "reading">2`,
		`"active"=true AND "reading">1 AND "active" IS NULL`,
		`"reading">1 AND "active"='false'`,
		`"reading">1 AND "site" IS NULL`,
		`"reading">1 AND ("active"=true)`,
		`"reading">1 AND "active"=true OR "a.b"=1`,
		`"reading">1 AND "active"=true AND `,
	} {
		stmt, err := parseIcebergStatement(filterSQL+where, "duckdb")
		if err == nil {
			_, err = stmt.freeze(icebergFilterSource(), 6)
		}
		if !errors.Is(err, errIcebergQueryUnsupported) {
			t.Errorf("accepted %q", where)
		}
	}
}

func TestIcebergLegacySingleGroupRequiresOriginalEvidence(t *testing.T) {
	for _, condition := range []string{`"reading" >= 2 AND "reading" < 5`, `"station" = ''`} {
		t.Run(condition, func(t *testing.T) { testStoredIcebergFilter(t, filterSQL+condition) })
	}
}

func testStoredIcebergFilter(t *testing.T, query string) {
	stmt, err := parseIcebergStatement(query, "duckdb")
	if err != nil {
		t.Fatal(err)
	}
	table, err := stmt.freeze(icebergFilterSource(), 6)
	if err != nil {
		t.Fatal(err)
	}
	frozen := models.FederatedQueryBinding{SchemaVersion: federatedBindingSchema, SelectedEngineID: 9, RuntimeEngineID: 9, Audience: "duckdb", SourceEngineIDs: []uint{11}, Iceberg: table}
	data, err := json.Marshal(frozen)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err = json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	ice := raw["iceberg"].(map[string]any)
	old := ice["filter"].(map[string]any)["groups"].([]any)[0].(map[string]any)
	check := func(sql string, ok bool) {
		t.Helper()
		item := &execution.TaskExecution{TaskType: execution.TaskTypeQuery, ExecutionConfig: commonmodels.JSONMap{"engine_id": 9, "federated_query_binding": raw, "content": commonmodels.JSONMap{"query": sql}}}
		task := &models.DevTask{ExecutionConfig: models.DevTaskContent{"engine_id": 9}, Content: models.DevTaskContent{"query": sql}}
		restored := restoreFederatedExecution(item, task)
		history, read := frozenResultTable(item)
		if (restored == nil) != ok || (read == nil) != ok {
			t.Fatalf("restore %v, history %v", restored, read)
		}
		if ok && (!reflect.DeepEqual(history, table) || !reflect.DeepEqual(task.FederatedBinding.Iceberg, table)) {
			t.Fatal("not an exact one-group conversion")
		}
	}
	grouped := ice["filter"]
	for _, form := range []any{grouped, old} {
		ice["filter"] = form
		check(query, true)
		literal := old["terms"].([]any)[0].(map[string]any)["value"].(map[string]any)
		text := literal["text"]
		delete(literal, "text")
		check(query, false)
		literal["text"] = text
	}
	check("", false)
	check(query+` AND "active"=true`, false)
	check(filterSQL+`"reading" >= 3 AND "reading" < 5`, false)
	if _, ok := ice["filter"].(map[string]any)["field"]; !ok {
		t.Fatal("rewrote stored audit facts")
	}
	old["groups"] = []any{}
	check(query, false)
	delete(old, "groups")
	delete(old["field"].(map[string]any), "nullable")
	check(query, false)
	delete(ice, "filter")
	check(query, false)
}

func TestIcebergFilterAllowsNullPredicatesOnDecimal(t *testing.T) {
	id := "398c7d20-a189-4af0-b8d7-bc715c5b6b07"
	source := &federatedquery.TableRef{TableUUID: id, IcebergFields: []datatype.FieldInfo{{Name: "amount", Type: datatype.FieldTypeDecimal, Precision: 19, Scale: 2, NativeType: "decimal(19,2)", Iceberg: &datatype.IcebergFieldIdentity{TableUUID: id, FieldID: 1}}}, NativeTarget: plugin.EngineCatalogPath{Version: plugin.EngineCatalogPathVersion, EngineID: 11, Segments: []plugin.EngineCatalogSegment{{Kind: "server", Name: "x"}, {Kind: "namespace", Name: "science"}, {Kind: "table", Name: "decimal_stats"}}}}
	for _, where := range []string{`"amount" IS NULL`, `"amount" IS NOT NULL`} {
		stmt, err := parseIcebergStatement(`SELECT SUM("amount") AS "total" FROM "lake"."science"."decimal_stats" WHERE `+where, "duckdb")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = stmt.freeze(source, 1); err != nil {
			t.Fatalf("%s: %v", where, err)
		}
	}
	for _, where := range []string{`"amount" > 0`, `"amount" = 0`} {
		stmt, err := parseIcebergStatement(`SELECT SUM("amount") AS "total" FROM "lake"."science"."decimal_stats" WHERE `+where, "duckdb")
		if err == nil {
			_, err = stmt.freeze(source, 1)
		}
		if plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeIcebergQueryUnsupported {
			t.Fatalf("Decimal value comparison accepted: %s, %v", where, err)
		}
	}
}
