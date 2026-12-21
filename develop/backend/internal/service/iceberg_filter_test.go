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
		if len(read.Fields) != 1 || read.Fields[0].Alias != "site" || read.Fields[0].FieldID != 11 || read.Filter.Field != expected || !reflect.DeepEqual(read.Filter.Terms, want) {
			t.Fatalf("%s mixed row dependency into output or lost bounds", engine)
		}
		if _, err := validateIcebergRead(sql, engine, read); err != nil {
			t.Fatal(err)
		}
		source.NativeTarget.Segments[2].Name = "unrelated"
		source.IcebergFields[1].Iceberg.FieldID = 999
		if read.Target.Segments[2].Name != "events" || read.Filter.Field != expected {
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
				if _, ok := datatype.ResolveIcebergSelection(source.TableUUID, fields, []datatype.IcebergReadField{read.Filter.Field}, true); ok {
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
		resolved, ok := datatype.ResolveIcebergSelection(source.TableUUID, fields, []datatype.IcebergReadField{frozen.Filter.Field}, true)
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
	} {
		stmt, err := parseIcebergStatement(filterSQL+tc.sql, "duckdb")
		if err != nil || stmt.limit != -1 {
			t.Fatalf("parse %s: %v", tc.sql, err)
		}
		read, err := stmt.freeze(icebergFilterSource(), 6)
		if err != nil || read.Filter.Terms[0].Op != tc.op || (read.Filter.Terms[0].Value == nil && tc.text != "") || (read.Filter.Terms[0].Value != nil && read.Filter.Terms[0].Value.Text != tc.text) || read.Filter.Field.Alias != "" {
			t.Fatalf("bind %s: %v", tc.sql, err)
		}
	}
	for _, cond := range []string{
		`"site"='x'`, `"reading"=NULL`, `"reading" > '1'`, `"reading" = "a.b"`, `"reading" != 2`, `"reading" = 2.0`,
		`"a.b"=2147483648`, `"reading"=9223372036854775808`, `"reading" < 2e1`, `"active"=1`, `"day" IS NULL`,
		`"reading" > 0 AND "a.b" < 9`, `"reading">0 AND "reading">2`, `"reading">0 AND "reading"<2 AND "reading"<1`,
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
	clone.Iceberg.Filter.Terms[0].Value.Text = "2"
	if _, err := validateIcebergRead(sql+` WHERE "reading" = 1`, "duckdb", clone.Iceberg); err == nil || binding.Iceberg.Filter.Terms[0].Value.Text != "1" {
		t.Fatal("mutated or shared filter")
	}
	clone.Iceberg.Filter = nil
	if _, err := validateIcebergRead(sql+` WHERE "reading" = 1`, "duckdb", clone.Iceberg); err == nil {
		t.Fatal("missing filter accepted")
	}
	clone = cloneFederatedBinding(binding)
	clone.Iceberg.Filter.Field.FieldID++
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

// Exercise the real projection gate independently of SQL admission. Only
// reading is protected, and it is not an output column.
func TestIcebergFilterProtectedSourceDeniedBeforeRead(t *testing.T) {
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
	stmt, err := parseIcebergStatement(filterSQL+`"reading" >= 1 LIMIT 0`, "duckdb")
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := stmt.freeze(source, 6)
	if err != nil || len(frozen.Fields) != 1 || frozen.Fields[0].FieldID == frozen.Filter.Field.FieldID {
		t.Fatal("missing hidden dependency", err)
	}
	target, err := dataprotection.DataItemTargetFromCatalogPath(plugin.IcebergCatalogModel(), source.NativeTarget)
	if err != nil {
		t.Fatal(err)
	}
	field := frozen.Filter.Field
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
