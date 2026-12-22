package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
)

func TestIcebergGroupingFreezesAllRoles(t *testing.T) {
	for _, audience := range []string{"duckdb", "spark"} {
		t.Run(audience, func(t *testing.T) {
			sql := `SELECT "active", "a.b", COUNT(*) AS "n", MIN("reading") AS "lo", MAX("a.b") AS "hi"` + aggregateFrom + ` WHERE "a.b" >= 0 AND "station" = 'GROUP BY ''station''' GROUP BY "active","a.b";`
			if audience == "spark" {
				sql = strings.ReplaceAll(sql, `"`, "\x60")
			}
			stmt, err := parseIcebergStatement(sql, audience)
			if err != nil {
				t.Fatal(err)
			}
			table, err := stmt.freeze(icebergFilterSource(), 6)
			if err != nil {
				t.Fatal(err)
			}
			fields := table.SourceFields
			a := table.Aggregate
			if len(fields) != 5 || table.Fields != nil || a == nil || !slices.Equal(a.Keys, client.IcebergGroupKeys{fields[3], fields[2]}) ||
				len(a.Measures) != 3 || a.Measures[0].Field != nil || *a.Measures[1].Field != fields[1] || *a.Measures[2].Field != a.Keys[1] ||
				len(table.Filter.Groups) != 2 || table.Filter.Groups[0].Field != a.Keys[1] || table.Filter.Groups[1].Field != fields[0] {
				t.Fatal("lost ordered keys, aggregate arguments or hidden filter")
			}
			binding := &models.FederatedQueryBinding{SchemaVersion: federatedBindingSchema, Audience: audience, SelectedEngineID: 9, RuntimeEngineID: 9, SourceEngineIDs: []uint{11}, Iceberg: table}
			decoded, err := decodeFederatedBinding(binding, 9)
			if err != nil || !reflect.DeepEqual(decoded, binding) {
				t.Fatal("lost grouping on round trip", err)
			}
			if _, err := stmt.validateFrozen(decoded.Iceberg); err != nil {
				t.Fatal(err)
			}
			for index, mutate := range []func(*models.IcebergQueryTable){
				func(b *models.IcebergQueryTable) { b.Aggregate.Keys = nil },
				func(b *models.IcebergQueryTable) { b.Aggregate.Keys = b.Aggregate.Keys[:1] },
				func(b *models.IcebergQueryTable) { slices.Reverse(b.Aggregate.Keys) },
				func(b *models.IcebergQueryTable) { b.Aggregate.Keys[1].FieldID++ },
				func(b *models.IcebergQueryTable) { b.Aggregate.Measures[1].Field.FieldID++ },
				func(b *models.IcebergQueryTable) { b.Filter.Groups[1].Field.FieldID++ },
				func(b *models.IcebergQueryTable) { b.Filter.Groups = b.Filter.Groups[:1] },
				func(b *models.IcebergQueryTable) { b.Filter.Groups[1].Terms[0].Value.Text = "different" },
			} {
				clone := cloneFederatedBinding(binding)
				mutate(clone.Iceberg)
				if _, err := stmt.validateFrozen(clone.Iceberg); err == nil || !reflect.DeepEqual(decoded, binding) {
					t.Fatalf("mutation %d accepted or shared with original", index)
				}
			}
			item := &execution.TaskExecution{TaskType: execution.TaskTypeQuery, ExecutionConfig: commonmodels.JSONMap{"engine_id": 9, "federated_query_binding": binding, "content": commonmodels.JSONMap{"query": sql}}}
			task := &models.DevTask{ExecutionConfig: models.DevTaskContent{"engine_id": 9}, Content: models.DevTaskContent{"query": sql}}
			if history, err := frozenResultTable(item); history != nil || err == nil {
				t.Fatal("grouped result escaped historical gate")
			}
			if err := restoreFederatedExecution(item, task); err != nil {
				t.Fatal(err)
			}
			if _, err := validateIcebergRead(sql, audience, table); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestIcebergGroupingGrammar(t *testing.T) {
	for _, name := range []string{`"station"`, `"a,"" GROUP BY b"`} {
		sql := "SELECT " + name + `, COUNT(*) AS "n"` + aggregateFrom + " GROUP BY " + name
		stmt, err := parseIcebergStatement(sql, "duckdb")
		if err != nil || len(stmt.keys) != 1 {
			t.Fatal("quoted group key rejected", sql)
		}
	}
	const valid = `SELECT "station",COUNT(*) AS "n"` + aggregateFrom + ` GROUP BY "station"`
	for _, sql := range []string{
		valid + " LIMIT 1", valid + " HAVING true", valid + " ORDER BY 1", valid + " OFFSET 0", valid + `,"reading"`,
		`SELECT COUNT(*) AS "n"` + aggregateFrom + ` GROUP BY "station"`,
		`SELECT "station"` + aggregateFrom + ` GROUP BY "station"`,
		`SELECT "station",COUNT(*) AS "n"` + aggregateFrom + ` GROUP BY "n"`,
		`SELECT "station",COUNT(*) AS "n"` + aggregateFrom + " GROUP BY " + "\x60station\x60",
		`SELECT "station" AS "s",COUNT(*) AS "n"` + aggregateFrom + ` GROUP BY "station"`,
		`SELECT "station","active",COUNT(*) AS "n"` + aggregateFrom + ` GROUP BY "active","station"`,
		`SELECT "station","station",COUNT(*) AS "n"` + aggregateFrom + ` GROUP BY "station","station"`,
		`SELECT "day",COUNT(*) AS "n"` + aggregateFrom + ` GROUP BY "day"`,
		`SELECT "unknown",COUNT(*) AS "n"` + aggregateFrom + ` GROUP BY "unknown"`,
		`SELECT "station",COUNT(*) AS "station"` + aggregateFrom + ` GROUP BY "station"`,
		`SELECT "station",COUNT(*) AS "n"` + aggregateFrom + ` GROUP BY ROLLUP("station")`,
	} {
		stmt, err := parseIcebergStatement(sql, "duckdb")
		if err == nil {
			_, err = stmt.freeze(icebergFilterSource(), 6)
		}
		if !errors.Is(err, errIcebergQueryUnsupported) {
			t.Errorf("unexpected grouping acceptance: %s (%v)", sql, err)
		}
	}
}

func TestIcebergGroupPageAndHistory(t *testing.T) {
	const sql = `SELECT "station","reading",COUNT(*) AS "n",MAX("reading") AS "hi"` + aggregateFrom + ` WHERE "active" = false GROUP BY "station","reading"`
	stmt, err := parseIcebergStatement(sql, "duckdb")
	if err != nil {
		t.Fatal(err)
	}
	table, err := stmt.freeze(icebergFilterSource(), 6)
	if err != nil {
		t.Fatal(err)
	}
	id := 12
	run := func(change func(*client.IcebergPage)) (*icebergQuery, *plugin.QueryResult, error) {
		q := &icebergQuery{table: table, limit: 4}
		q.read = func(_ context.Context, _ *plugin.IcebergReadVersion, offset, limit int) (*client.IcebergPage, error) {
			if offset != 0 || limit != 4 {
				t.Fatal("wrong group cap")
			}
			page := &client.IcebergPage{TableUUID: table.TableUUID, Version: plugin.IcebergReadVersion{SnapshotID: 9, MetadataLocation: "sample"},
				AppliedKeys: []int{11, 12}, AppliedMeasures: []client.IcebergAppliedMeasure{{Op: "count_rows", Alias: "n"}, {Op: "max", FieldID: &id, Alias: "hi"}},
				AppliedGroups: []client.IcebergAppliedGroup{{FieldID: 14, Ops: []string{"eq"}}}}
			for _, k := range table.Aggregate.Keys {
				page.Query.Fields = append(page.Query.Fields, datatype.FieldInfo{Name: k.Name, Type: k.Type, Nullable: k.Nullable, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: k.TableUUID, FieldID: k.FieldID}})
			}
			for _, m := range table.Aggregate.Measures {
				page.Query.Fields = append(page.Query.Fields, m.Output())
			}
			page.Query.Columns = []string{"station", "reading", "n", "hi"}
			for _, v := range []any{"-10", "2", "9007199254740993", nil} {
				page.Query.Rows = append(page.Query.Rows, map[string]any{"station": "站", "reading": v, "n": "2", "hi": v})
			}
			change(page)
			return page, nil
		}
		result, err := q.Execute(t.Context())
		return q, result, err
	}
	for name, change := range map[string]func(*client.IcebergPage){
		"empty missing keys": func(p *client.IcebergPage) { p.AppliedKeys = nil; p.Query.Rows = []map[string]any{} },
		"wrong order":        func(p *client.IcebergPage) { slices.Reverse(p.AppliedKeys) },
		"duplicate":          func(p *client.IcebergPage) { p.AppliedKeys[1] = 11 },
		"extra":              func(p *client.IcebergPage) { p.AppliedKeys = append(p.AppliedKeys, 14) },
		"missing":            func(p *client.IcebergPage) { p.AppliedKeys = p.AppliedKeys[:1] },
		"lost filter":        func(p *client.IcebergPage) { p.AppliedGroups = nil },
		"wrong identity":     func(p *client.IcebergPage) { p.Query.Fields[1].Iceberg.FieldID++ },
		"not sorted":         func(p *client.IcebergPage) { slices.Reverse(p.Query.Rows) },
		"same tuple":         func(p *client.IcebergPage) { p.Query.Rows[1] = p.Query.Rows[0] },
		"null required":      func(p *client.IcebergPage) { p.Query.Rows[0]["station"] = nil },
		"empty group":        func(p *client.IcebergPage) { p.Query.Rows[2]["n"] = "0" },
		"float key":          func(p *client.IcebergPage) { p.Query.Rows[2]["reading"] = float64(3) },
		"partial":            func(p *client.IcebergPage) { p.HasMore = true },
		"too many": func(p *client.IcebergPage) {
			p.Query.Rows = append(p.Query.Rows, map[string]any{"station": "站点", "reading": nil, "n": "1", "hi": nil})
		},
	} {
		if q, r, err := run(change); !errors.Is(err, client.ErrIcebergReadChanged) || r != nil || q.receipt != nil {
			t.Fatal(name, err)
		}
	}
	for _, empty := range []bool{false, true} {
		q, r, err := run(func(p *client.IcebergPage) {
			if empty {
				p.Query.Rows = []map[string]any{}
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		preview, _, err := (&DevExecutor{}).queryResult(4, r.Columns, r.Fields, r.Rows, 0, SQLExecutionEffectRead, "table", nil)
		if err != nil || !validStoredAggregate(table, q.receipt, preview) {
			t.Fatal("lost grouped history", err)
		}
		q.receipt.Keys[1] = 11
		if validStoredAggregate(table, q.receipt, preview) {
			t.Fatal("replayed wrong keys")
		}
		q.receipt.Keys[1] = 12
		delete(preview, "rows_count")
		if validStoredAggregate(table, q.receipt, preview) {
			t.Fatal("missing group count")
		}
	}
}

func TestIcebergGroupKeyOrder(t *testing.T) {
	for _, tc := range []struct {
		kind   datatype.FieldType
		values []any
	}{
		{datatype.FieldTypeInt, []any{json.Number("-20"), json.Number("0"), json.Number("10"), nil}},
		{datatype.FieldTypeBool, []any{false, true, nil}},
		{datatype.FieldTypeString, []any{"", "A", "a", "站", nil}},
	} {
		field := datatype.IcebergReadField{Type: tc.kind, Nullable: true}
		for i, raw := range tc.values {
			a, ok := groupValue(field, raw)
			if !ok {
				t.Fatal(tc.kind)
			}
			for j, v := range tc.values {
				b, _ := groupValue(field, v)
				if (compareGroupKey(field, a, b) < 0) != (i < j) {
					t.Fatal(tc.kind, i, j)
				}
			}
		}
	}
}
