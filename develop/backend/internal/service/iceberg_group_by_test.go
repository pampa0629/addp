package service

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
)

func TestIcebergGroupingFreezesAllRolesBeforeAdmission(t *testing.T) {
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
			if restoreFederatedExecution(item, task) == nil {
				t.Fatal("restored disabled grouping")
			}
			if _, err := validateIcebergRead(sql, audience, table); !errors.Is(err, errIcebergQueryUnsupported) {
				t.Fatal("grouping enabled before engine support")
			}
			q := icebergQuery{table: table, read: func(context.Context, *plugin.IcebergReadVersion, int, int) (*client.IcebergPage, error) {
				t.Fatal("grouping reached runtime")
				return nil, nil
			}}
			if result, err := q.Execute(t.Context()); result != nil || !errors.Is(err, errIcebergQueryUnsupported) {
				t.Fatal("grouping executed as global aggregate")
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
