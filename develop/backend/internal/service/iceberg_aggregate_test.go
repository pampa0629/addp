package service

import (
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

func TestIcebergAggregateFrozenButNotExecutable(t *testing.T) {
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
			if restoreFederatedExecution(item, task) == nil || task.FederatedBinding != nil {
				t.Fatal("aggregate replay enabled")
			}
			if history, err := frozenResultTable(item); err == nil || history != nil {
				t.Fatal("aggregate delivered")
			}
			if prepared, err := prepareIcebergQuery(sql, 10, binding, &federatedquery.ExecutionBinding{Audience: audience}); err == nil || prepared != nil {
				t.Fatal("aggregate prepared")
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
		`MIN("reading"+1) AS "low"`, `MAX(MIN("reading")) AS "value"`, `SUM("reading") AS "s"`, `COUNT(*) AS "n",`,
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
