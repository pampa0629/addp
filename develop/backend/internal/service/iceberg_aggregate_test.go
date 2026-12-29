package service

import (
	"context"
	"encoding/json"
	"github.com/addp/common/datatype"
	"reflect"
	"strings"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/federatedquery"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
)

const aggregateFrom = ` FROM "lake"."a.b"."events"`

func TestIcebergAggregateFrozenAndRestored(t *testing.T) {
	for _, audience := range []string{"duckdb", "spark"} {
		t.Run(audience, func(t *testing.T) {
			sql := `SELECT count(*) AS "n", COUNT("reading") AS "observed", mIn("reading") AS "low", MAX("reading") AS "high", count("station") AS "sites", count("active") AS "flags", min("a.b") AS "a,b"` + aggregateFrom + ` WHERE "reading" >= 0 AND "active" = false AND "reading" < 30;`
			if audience == "spark" {
				sql = strings.ReplaceAll(sql, "\"", "\x60")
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
			if len(fields) != 5 || table.Fields != nil || table.ExplicitProjection || table.Aggregate == nil ||
				!stmt.matchesFilter(table) || len(table.Filter.Groups) != 2 || table.Filter.Groups[0].Field != fields[1] || table.Filter.Groups[1].Field != fields[3] {
				t.Fatal("aggregate confused with detail output or lost predicate")
			}
			want := []client.IcebergMeasure{
				{Op: "count_rows", Alias: "n"}, {Op: "count_value", Alias: "observed", Field: &fields[1]},
				{Op: "min", Alias: "low", Field: &fields[1]}, {Op: "max", Alias: "high", Field: &fields[1]},
				{Op: "count_value", Alias: "sites", Field: &fields[0]}, {Op: "count_value", Alias: "flags", Field: &fields[3]},
				{Op: "min", Alias: "a,b", Field: &fields[2]},
			}
			if !reflect.DeepEqual(table.Aggregate.Measures, want) {
				t.Fatal("lost measure identity, order or alias")
			}
			binding := &models.FederatedQueryBinding{SchemaVersion: federatedBindingSchema, Audience: audience, SelectedEngineID: 9, RuntimeEngineID: 9, SourceEngineIDs: []uint{11}, Iceberg: table}
			decoded, err := decodeFederatedBinding(binding, 9)
			if err != nil || !reflect.DeepEqual(decoded, binding) {
				t.Fatal("lost aggregate proof", err)
			}
			for _, mutate := range []func(*models.IcebergQueryTable){
				func(b *models.IcebergQueryTable) { b.Fields = b.SourceFields },
				func(b *models.IcebergQueryTable) { b.ExplicitProjection = true },
				func(b *models.IcebergQueryTable) { b.Aggregate = nil },
				func(b *models.IcebergQueryTable) { b.Aggregate.Measures = nil },
				func(b *models.IcebergQueryTable) { b.Aggregate.Measures[2].Field.FieldID++ },
				func(b *models.IcebergQueryTable) { b.SourceFields[1].Nullable = false },
				func(b *models.IcebergQueryTable) { b.Filter.Groups[1].Field.FieldID++ },
			} {
				clone := cloneFederatedBinding(binding)
				mutate(clone.Iceberg)
				if validateFederatedBinding(clone, 9) == nil || !reflect.DeepEqual(decoded, binding) {
					t.Fatal("invalid or shared aggregate binding")
				}
			}
			item := &execution.TaskExecution{TaskType: execution.TaskTypeQuery, ExecutionConfig: commonmodels.JSONMap{"engine_id": 9, "federated_query_binding": binding, "content": commonmodels.JSONMap{"query": sql}}}
			task := &models.DevTask{ExecutionConfig: models.DevTaskContent{"engine_id": 9}, Content: models.DevTaskContent{"query": sql}}
			if restoreFederatedExecution(item, task) != nil || task.FederatedBinding == nil {
				t.Fatal("valid aggregate could not be restored")
			}
			if history, err := frozenResultTable(item); err == nil || history != nil {
				t.Fatal("aggregate delivered")
			}
			if prepared, err := prepareIcebergQuery(sql, 10, binding, &federatedquery.ExecutionBinding{Audience: audience}); err != nil || prepared == nil {
				t.Fatal("valid aggregate could not prepare")
			}
			if _, err := validateIcebergRead("SELECT *"+aggregateFrom, "duckdb", table); err == nil {
				t.Fatal("aggregate became wildcard")
			}
		})
	}
}

func TestIcebergAggregateRejectsUnsafeShapes(t *testing.T) {
	for _, list := range []string{
		`COUNT(*)`, `COUNT(*) n`, `COUNT(*) AS n`, `COUNT() AS "n"`, `COUNT(1) AS "n"`, `MAX(*) AS "hi"`,
		`COUNT(DISTINCT "station") AS "n"`, `COUNT("day") AS "d"`, `MIN("station") AS "name"`, `MAX("active") AS "ok"`,
		`MIN("reading"+1) AS "low"`, `MAX(MIN("reading")) AS "value"`, `SUM("station") AS "s"`, `COUNT(*) AS "n",`,
		`AVG(*) AS "a"`, `SUM(*) AS "s"`, `AVG("active") AS "a"`, `AVG("reading")`,
		`AVG(DISTINCT "reading") AS "a"`, `SUM("reading"+1) AS "s"`, `AVG("reading") AS "station"`,
		`COUNT(*) AS "n", "station"`, `"station", COUNT(*) AS "n"`, `COUNT(*) AS "n", COUNT(*) AS "N"`,
		`COUNT(*) AS "Station"`, `COUNT(*) AS " "`, `MIN("missing") AS "lo"`, "MAX(\x60reading\x60) AS \"n\"",
	} {
		stmt, err := parseIcebergStatement("SELECT "+list+aggregateFrom, "duckdb")
		if err == nil {
			_, err = stmt.freeze(icebergFilterSource(), 6)
		}
		if plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeIcebergQueryUnsupported {
			t.Errorf("%s: %v", list, err)
		}
	}
	sql := `SELECT COUNT(*) AS "n"` + aggregateFrom
	for _, suffix := range []string{" LIMIT 0", " LIMIT 1", " GROUP BY 1", " HAVING true", " ORDER BY 1", " OFFSET 0", "; SELECT 1", ` WHERE "n" > 0`} {
		stmt, err := parseIcebergStatement(sql+suffix, "duckdb")
		if err == nil {
			_, err = stmt.freeze(icebergFilterSource(), 6)
		}
		if err == nil {
			t.Errorf("accepted %s", suffix)
		}
	}
	stmt, err := parseIcebergStatement(sql, "duckdb")
	if err != nil {
		t.Fatal(err)
	}
	source := icebergFilterSource()
	source.IcebergFields = nil
	if _, err = stmt.freeze(source, 6); plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeIcebergMetadataIncomplete {
		t.Fatalf("COUNT(*) without full schema: %v", err)
	}
}

func TestAggregateSinglePageAndHistory(t *testing.T) {
	const sql = `SELECT COUNT(*) AS "n", COUNT("reading") AS "valid", MIN("reading") AS "lo", MAX("reading") AS "hi", SUM("reading") AS "s", AVG("reading") AS "a" FROM "lake"."a.b"."events" WHERE "active" = false`
	stmt, err := parseIcebergStatement(sql, "duckdb")
	if err != nil {
		t.Fatal(err)
	}
	table, err := stmt.freeze(icebergFilterSource(), 6)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(sql, "MIN", "MAX", 1), strings.Replace(sql, "false", "true", 1), strings.Replace(sql, "valid", "other", 1), strings.Split(sql, " WHERE")[0]} {
		if _, err := validateIcebergRead(bad, "duckdb", table); err == nil {
			t.Fatal("replayed changed SQL")
		}
	}
	id := 12
	run := func(mutate func(*client.IcebergPage)) (*icebergQuery, *plugin.QueryResult, error) {
		q := &icebergQuery{table: table, limit: 50}
		q.read = func(_ context.Context, version *plugin.IcebergReadVersion, offset, limit int) (*client.IcebergPage, error) {
			if offset != 0 || limit != 1 || version != nil {
				t.Fatal("paginated aggregate")
			}
			row := map[string]any{"n": "7", "valid": "5", "lo": "-9223372036854775808", "hi": "9007199254740995", "s": "-9223372036854775808", "a": "-1844674407370955161.600000000000000000"}
			page := &client.IcebergPage{TableUUID: table.TableUUID, Version: plugin.IcebergReadVersion{SnapshotID: 777, MetadataLocation: "s3://test/metadata"},
				AppliedGroups:   []client.IcebergAppliedGroup{{FieldID: 14, Ops: []string{"eq"}}},
				AppliedMeasures: []client.IcebergAppliedMeasure{{Op: "count_rows", Alias: "n"}, {Op: "count_value", FieldID: &id, Alias: "valid"}, {Op: "min", FieldID: &id, Alias: "lo"}, {Op: "max", FieldID: &id, Alias: "hi"}, {Op: "sum", FieldID: &id, Alias: "s", IntegerStats: client.IcebergIntegerStatsV1}, {Op: "avg", FieldID: &id, Alias: "a", IntegerStats: client.IcebergIntegerStatsV1}},
				Query:           plugin.QueryResult{Columns: []string{"n", "valid", "lo", "hi", "s", "a"}, Rows: []map[string]any{row}}}
			for _, m := range table.Aggregate.Measures {
				page.Query.Fields = append(page.Query.Fields, m.Output())
			}
			mutate(page)
			return page, nil
		}
		result, err := q.Execute(t.Context())
		return q, result, err
	}
	for name, change := range map[string]func(*client.IcebergPage){
		"missing version":   func(p *client.IcebergPage) { p.AppliedMeasures[4].IntegerStats = "" },
		"wrong version":     func(p *client.IcebergPage) { p.AppliedMeasures[5].IntegerStats = "integer-stats/v2" },
		"extra version":     func(p *client.IcebergPage) { p.AppliedMeasures[0].IntegerStats = client.IcebergIntegerStatsV1 },
		"scale":             func(p *client.IcebergPage) { p.Query.Fields[5].Scale = 17 },
		"precision":         func(p *client.IcebergPage) { p.Query.Fields[4].Precision = 37 },
		"bad mean":          func(p *client.IcebergPage) { p.Query.Rows[0]["a"] = "-1844674407370955161.600000000000000001" },
		"inconsistent null": func(p *client.IcebergPage) { p.Query.Rows[0]["a"] = nil },
		"sum float":         func(p *client.IcebergPage) { p.Query.Rows[0]["s"] = 1.0 },
		"exponent":          func(p *client.IcebergPage) { p.Query.Rows[0]["s"] = "1e5" },
		"negative zero":     func(p *client.IcebergPage) { p.Query.Rows[0]["s"] = "-0" },
		"extra page":        func(p *client.IcebergPage) { p.HasMore = true },
		"extra value":       func(p *client.IcebergPage) { p.Query.Rows[0]["private"] = "hidden" },
		"missing receipt":   func(p *client.IcebergPage) { p.AppliedMeasures = nil },
		"missing filter":    func(p *client.IcebergPage) { p.AppliedGroups = nil },
		"reordered": func(p *client.IcebergPage) {
			p.AppliedMeasures[0], p.AppliedMeasures[1] = p.AppliedMeasures[1], p.AppliedMeasures[0]
		},
		"missing row":        func(p *client.IcebergPage) { p.Query.Rows = nil },
		"invalid snapshot":   func(p *client.IcebergPage) { p.Version.SnapshotID = 0 },
		"wrong uuid":         func(p *client.IcebergPage) { p.TableUUID = "changed" },
		"nullable count":     func(p *client.IcebergPage) { p.Query.Fields[0].Nullable = true },
		"native":             func(p *client.IcebergPage) { p.Query.Fields[1].Iceberg = &datatype.IcebergFieldIdentity{FieldID: 12} },
		"overflow":           func(p *client.IcebergPage) { p.Query.Rows[0]["hi"] = "9223372036854775808" },
		"float":              func(p *client.IcebergPage) { p.Query.Rows[0]["hi"] = float64(7) },
		"negative":           func(p *client.IcebergPage) { p.Query.Rows[0]["valid"] = "-1" },
		"more values":        func(p *client.IcebergPage) { p.Query.Rows[0]["valid"] = "8" },
		"empty with extrema": func(p *client.IcebergPage) { p.Query.Rows[0]["valid"] = "0" },
		"reversed":           func(p *client.IcebergPage) { p.Query.Rows[0]["lo"] = "9007199254740996" },
	} {
		if q, result, err := run(change); err == nil || result != nil || q.receipt != nil {
			t.Errorf("accepted %s", name)
		}
	}
	for _, empty := range []bool{false, true} {
		q, result, err := run(func(p *client.IcebergPage) {
			if empty {
				p.Query.Rows[0] = map[string]any{"n": "0", "valid": "0", "lo": nil, "hi": nil, "s": nil, "a": nil}
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		preview, _, err := (&DevExecutor{}).queryResult(20, result.Columns, result.Fields, result.Rows, 1, SQLExecutionEffectRead, "table", nil)
		if err != nil {
			t.Fatal(err)
		}
		preview["iceberg_receipt"] = q.receipt
		metadata := queryExecutionMetadata(preview)
		if _, ok := preview["iceberg_receipt"]; ok {
			t.Fatal("receipt exposed")
		}
		encoded, err := json.Marshal(metadata)
		var stored commonmodels.JSONMap
		if err != nil || json.Unmarshal(encoded, &stored) != nil || !validStoredAggregate(table, stored["iceberg_receipt"], stored["result"]) {
			t.Fatal("lost aggregate history")
		}
		binding := &models.FederatedQueryBinding{SchemaVersion: federatedBindingSchema, Audience: "duckdb", SelectedEngineID: 9, RuntimeEngineID: 9, SourceEngineIDs: []uint{11}, Iceberg: table}
		item := &execution.TaskExecution{TaskType: execution.TaskTypeQuery, Metadata: stored, ExecutionConfig: commonmodels.JSONMap{"engine_id": 9, "federated_query_binding": binding, "content": commonmodels.JSONMap{"query": sql}}}
		if _, err := frozenResultTable(item); err != nil {
			t.Fatal(err)
		}
		storedRow := stored["result"].(map[string]any)["summary"].(map[string]any)["preview_rows"].([]any)[0].(map[string]any)
		original := storedRow["a"]
		storedRow["a"] = "0.000000000000000000"
		if _, err := frozenResultTable(item); err == nil {
			t.Fatal("accepted corrupt history")
		}
		storedRow["a"] = original
		q.receipt.Measures[1].FieldID = nil
		if validStoredAggregate(table, q.receipt, preview) {
			t.Fatal("stale receipt")
		}
		delete(stored, "iceberg_receipt")
		if _, err := frozenResultTable(item); err == nil {
			t.Fatal("missing stored receipt")
		}
	}
}

func TestIntegerStatsFreezeRestoreAndRequireReceipt(t *testing.T) {
	for _, audience := range []string{"duckdb", "spark"} {
		t.Run(audience, func(t *testing.T) {
			sql := `SELECT "active","a.b", COUNT(*) AS "n", sUm("reading") AS "total", AVG("reading") AS "mean", AVG("a.b") AS "m"` + aggregateFrom + ` WHERE "a.b" >= 0 AND "station" = 'A' GROUP BY "active","a.b"`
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
			f := table.SourceFields
			want := client.IcebergAggregate{IntegerStats: client.IcebergIntegerStatsV1, Keys: client.IcebergGroupKeys{f[3], f[2]}, Measures: []client.IcebergMeasure{
				{Op: "count_rows", Alias: "n"}, {Op: "sum", Field: &f[1], Alias: "total"}, {Op: "avg", Field: &f[1], Alias: "mean"}, {Op: "avg", Field: &f[2], Alias: "m"},
			}}
			if !reflect.DeepEqual(table.Aggregate, &want) || len(table.Filter.Groups) != 2 || table.Filter.Groups[0].Field != f[2] || table.Filter.Groups[1].Field != f[0] {
				t.Fatal("lost ordered dependencies")
			}
			binding := &models.FederatedQueryBinding{SchemaVersion: federatedBindingSchema, Audience: audience, SelectedEngineID: 9, RuntimeEngineID: 9, SourceEngineIDs: []uint{11}, Iceberg: table}
			decoded, err := decodeFederatedBinding(binding, 9)
			if err != nil || !reflect.DeepEqual(binding, decoded) {
				t.Fatal("lost numeric rule", err)
			}
			if _, err := stmt.validateFrozen(decoded.Iceberg); err != nil {
				t.Fatal(err)
			}
			for i, mutate := range []func(*models.IcebergQueryTable){
				func(q *models.IcebergQueryTable) { q.Aggregate.IntegerStats = "" },
				func(q *models.IcebergQueryTable) { q.Aggregate.Measures[1].Field.FieldID++ },
				func(q *models.IcebergQueryTable) { q.Aggregate.Measures[2].Field.Nullable = false },
				func(q *models.IcebergQueryTable) { q.Aggregate.Measures[2].Op = "sum" },
				func(q *models.IcebergQueryTable) { q.Aggregate.Keys[0].FieldID++ },
				func(q *models.IcebergQueryTable) { q.Filter.Groups[1].Field.FieldID++ },
				func(q *models.IcebergQueryTable) { q.TableUUID = "changed" },
			} {
				clone := cloneFederatedBinding(binding)
				mutate(clone.Iceberg)
				if _, err := stmt.validateFrozen(clone.Iceberg); err == nil {
					t.Fatalf("accepted changed binding %d", i)
				}
			}
			if _, err := validateIcebergRead(sql, audience, table); err != nil {
				t.Fatal(err)
			}
			item := &execution.TaskExecution{TaskType: execution.TaskTypeQuery, ExecutionConfig: commonmodels.JSONMap{"engine_id": 9, "federated_query_binding": binding, "content": commonmodels.JSONMap{"query": sql}}}
			task := &models.DevTask{ExecutionConfig: models.DevTaskContent{"engine_id": 9}, Content: models.DevTaskContent{"query": sql}}
			if err := restoreFederatedExecution(item, task); err != nil {
				t.Fatal(err)
			}
			if history, err := frozenResultTable(item); history != nil || err == nil {
				t.Fatal("numeric result escaped history gate")
			}
		})
	}
}

func TestIcebergDecimalAggregateSelectsDecimalCapability(t *testing.T) {
	fields := []datatype.IcebergReadField{
		{TableUUID: "tbl", FieldID: 1, Name: "amount", Type: datatype.FieldTypeDecimal, Decimal: datatype.IcebergDecimal{Precision: 19, Scale: 2}},
	}
	stmt := &icebergStatement{measures: []icebergMeasure{{op: "sum", name: "amount", alias: "total"}, {op: "avg", name: "amount", alias: "mean"}}}
	got, err := stmt.bindAggregate("tbl", fields)
	if err != nil || got.DecimalStats != client.IcebergDecimalStatsV1 || got.IntegerStats != "" {
		t.Fatalf("Decimal capability not selected: got=%+v err=%v", got, err)
	}
}

func TestIcebergAggregateRejectsMixedNumericCapabilities(t *testing.T) {
	fields := []datatype.IcebergReadField{
		{TableUUID: "tbl", FieldID: 1, Name: "amount", Type: datatype.FieldTypeDecimal, Decimal: datatype.IcebergDecimal{Precision: 19, Scale: 2}},
		{TableUUID: "tbl", FieldID: 2, Name: "count", Type: datatype.FieldTypeBigInt},
	}
	stmt := &icebergStatement{measures: []icebergMeasure{{op: "sum", name: "amount", alias: "total"}, {op: "sum", name: "count", alias: "count_total"}}}
	if got, err := stmt.bindAggregate("tbl", fields); got != nil || err == nil {
		t.Fatalf("mixed Decimal/integer capabilities accepted: got=%+v err=%v", got, err)
	}
}

func TestDecimalAggregateDoesNotUseOutputRowsAsSourceCount(t *testing.T) {
	ops := map[string]aggregateValue{
		"sum": {text: "2.03", scale: 2, kind: datatype.FieldTypeDecimal},
		"avg": {text: "1.015000000000000000", scale: 18, kind: datatype.FieldTypeDecimal},
	}
	if !validDecimalStats(ops, aggregateValue{n: 1}, true) {
		t.Fatal("aggregate output row count was treated as source count")
	}
	ops["sum"] = aggregateValue{text: "2.030", scale: 2, kind: datatype.FieldTypeDecimal}
	if validDecimalStats(ops, aggregateValue{n: 1}, true) {
		t.Fatal("non-canonical Decimal SUM accepted")
	}
}
