package client

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/addp/common/datatype"
)

func TestAggregateSourceProofIsNotAnEmptySelection(t *testing.T) {
	const id = "398c7d20-a189-4af0-b8d7-bc715c5b6b07"
	field := datatype.IcebergReadField{TableUUID: id, FieldID: 7, Name: "reading", Type: datatype.FieldTypeInt}
	count := IcebergMeasure{Op: "count_rows", Alias: "n"}
	min := IcebergMeasure{Op: "min", Alias: "low", Field: &field}
	source := []datatype.IcebergReadField{field}
	intent := IcebergReadIntent{TableUUID: id, SourceFields: source, Protection: IcebergProtection{State: IcebergUnmanaged}, Develop: &DevelopQueryReadRequest{}}
	if intent.SourceSchema() != nil {
		t.Fatal("missing aggregate became a wildcard")
	}
	for _, measures := range [][]IcebergMeasure{
		nil, {}, {{Op: "sum", Field: &field, Alias: "s"}}, {{Op: "count_rows", Field: &field, Alias: "n"}},
		{{Op: "count_value", Alias: "n"}}, {{Op: "max", Alias: "m"}}, {count, {Op: "count_rows", Alias: "N"}},
		{{Op: "count_rows", Alias: "READING"}}, {min, {Op: "count_rows", Alias: "low"}},
		{{Op: "count_rows", Alias: "n\x00x"}},
	} {
		intent.Aggregate = &IcebergAggregate{Measures: measures}
		if intent.SourceSchema() != nil {
			t.Fatalf("admitted invalid measures: %+v", measures)
		}
	}
	intent.Aggregate = &IcebergAggregate{Measures: []IcebergMeasure{count, min}}
	if len(intent.SourceSchema()) != 1 {
		t.Fatal("lost source proof")
	}
	field.Nullable = true
	if intent.SourceSchema() != nil {
		t.Fatal("changed argument admitted")
	}
}

func TestIcebergAggregatePinnedArguments(t *testing.T) {
	field := datatype.IcebergReadField{TableUUID: "tbl", FieldID: 8, Name: "current", Type: datatype.FieldTypeBigInt}
	pinned := field
	pinned.Name = "old"
	plan := IcebergAggregate{Measures: []IcebergMeasure{{Op: "count_rows", Alias: "n"}, {Op: "min", Field: &field, Alias: "low"}, {Op: "max", Field: &field, Alias: "high"}}}
	got, ok := plan.Resolve("tbl", []datatype.IcebergReadField{pinned})
	if !ok || got.Measures[2].Field.Name != "old" || plan.Measures[2].Field.Name != "current" {
		t.Fatal("lost pinned identity")
	}
	reused := field
	reused.FieldID++
	for _, schema := range [][]datatype.IcebergReadField{{pinned, reused}, {reused}, nil} {
		if _, ok := plan.Resolve("tbl", schema); ok {
			t.Fatal("admitted changed native identity")
		}
	}
	receipts := []IcebergAppliedMeasure{{Op: "count_rows", Alias: "n"}, {Op: "min", FieldID: &field.FieldID, Alias: "low"}, {Op: "max", FieldID: &field.FieldID, Alias: "high"}}
	if !plan.MatchesApplied(nil, receipts) || plan.MatchesApplied(nil, receipts[:2]) {
		t.Fatal("wrong measure coverage")
	}
	for _, bad := range []IcebergAppliedMeasure{{Op: "min", Alias: "high", FieldID: &field.FieldID}, {Op: "max", Alias: "low", FieldID: &field.FieldID}, {Op: "max", Alias: "high", FieldID: &reused.FieldID}, {Op: "max", Alias: "high"}} {
		receipts[2] = bad
		if plan.MatchesApplied(nil, receipts) {
			t.Fatal("changed measure accepted")
		}
	}
}

func TestIcebergGroupKeysCannotDowngradeToGlobal(t *testing.T) {
	for _, keys := range []string{"[]", "null", `[{"extra":1}]`} {
		var a IcebergAggregate
		if json.Unmarshal([]byte(`{"measures":[{"op":"count_rows","alias":"n"}],"keys":`+keys+`}`), &a) == nil {
			t.Fatal("accepted malformed keys", keys)
		}
	}
	const id = "398c7d20-a189-4af0-b8d7-bc715c5b6b07"
	f := datatype.IcebergReadField{TableUUID: id, FieldID: 7, Name: "station", Type: datatype.FieldTypeString}
	g := datatype.IcebergReadField{TableUUID: id, FieldID: 9, Name: "active", Type: datatype.FieldTypeBool}
	a := &IcebergAggregate{Measures: []IcebergMeasure{{Op: "count_rows", Alias: "n"}}}
	intent := IcebergReadIntent{TableUUID: id, SourceFields: []datatype.IcebergReadField{f, g}, Develop: &DevelopQueryReadRequest{}, Protection: IcebergProtection{State: IcebergUnmanaged}, Aggregate: a}
	for _, keys := range []IcebergGroupKeys{nil, {}, {g}, {g, f}, {f, f}} {
		a.Keys = keys
		data, err := json.Marshal(a)
		var decoded IcebergAggregate
		if err != nil || (json.Unmarshal(data, &decoded) == nil) != (keys == nil || len(keys) > 0) || !slices.Equal(decoded.Keys, keys) {
			t.Fatal("lost group key shape", string(data))
		}
		for _, limit := range []int{-1, 0, 1, IcebergMaxGroupRows, IcebergMaxGroupRows + 1} {
			intent.GroupLimit = limit
			want := keys == nil && limit == 0 || len(keys) > 0 && keys[0] == g && limit >= 1 && limit <= IcebergMaxGroupRows
			if (intent.SourceSchema() != nil) != want {
				t.Fatalf("invalid scope keys=%v limit=%d", keys, limit)
			}
		}
	}
	a.Keys = IcebergGroupKeys{g, f}
	if a.MatchesApplied(nil, []IcebergAppliedMeasure{{Op: "count_rows", Alias: "n"}}) {
		t.Fatal("measure receipt proved grouping")
	}
	pinned, ok := a.Resolve(id, intent.SourceFields)
	if !ok {
		t.Fatal("valid grouped scope rejected")
	}
	a.Keys[1].Alias = "site"
	if pinned.Keys[1] != f || a.Valid(id, intent.SourceFields) {
		t.Fatal("aliased or shared keys")
	}
}

func TestIntegerStatsRequireVersionAndExactSource(t *testing.T) {
	f := datatype.IcebergReadField{TableUUID: "tbl", FieldID: 1, Name: "n", Type: datatype.FieldTypeBigInt}
	source := []datatype.IcebergReadField{f}
	a := IcebergAggregate{IntegerStats: IcebergIntegerStatsV1, Measures: []IcebergMeasure{{Op: "sum", Field: &f, Alias: "s"}, {Op: "avg", Field: &f, Alias: "a"}}}
	if !a.Valid("tbl", source) {
		t.Fatal("integer stats rejected")
	}
	for i, m := range a.Measures {
		got := m.Output()
		if got.Name != m.Alias || got.Type != datatype.FieldTypeDecimal || !got.Nullable || got.Iceberg != nil || got.Precision != 38 || got.Scale != i*18 {
			t.Fatal("wrong derived schema", got)
		}
	}
	for _, typ := range []datatype.FieldType{datatype.FieldTypeDecimal, datatype.FieldTypeFloat, datatype.FieldTypeDouble, datatype.FieldTypeBool, datatype.FieldTypeString} {
		bad := f
		bad.Type = typ
		if (IcebergAggregate{IntegerStats: IcebergIntegerStatsV1, Measures: []IcebergMeasure{{Op: "avg", Field: &bad, Alias: "a"}}}).Valid("tbl", []datatype.IcebergReadField{bad}) {
			t.Fatal("accepted", typ)
		}
	}
	unknown := datatype.IcebergReadField{TableUUID: "tbl", FieldID: 2, Name: "hidden", Type: datatype.FieldTypeDecimal}
	if a.Valid("tbl", append(source, unknown)) {
		t.Fatal("unbound precision")
	}
	unknown.Decimal = datatype.IcebergDecimal{Precision: 19, Scale: 2}
	if a.Valid("tbl", append(source, unknown)) {
		t.Fatal("integer rule accepted Decimal schema")
	}
	for _, op := range []string{"sum", "avg"} {
		plan := IcebergAggregate{IntegerStats: IcebergIntegerStatsV1, Measures: []IcebergMeasure{{Op: op, Field: &unknown, Alias: "amount"}}}
		if plan.Valid("tbl", []datatype.IcebergReadField{unknown}) {
			t.Fatal("decimal aggregate enabled", op)
		}
	}
	a.IntegerStats = "unknown"
	if a.Valid("tbl", source) {
		t.Fatal("unknown numeric rule")
	}
	a.IntegerStats = IcebergIntegerStatsV1
	a.Measures = []IcebergMeasure{{Op: "count_rows", Alias: "nrows"}}
	if a.Valid("tbl", source) {
		t.Fatal("unexpected numeric rule")
	}
}

func TestDecimalAggregateAverageUsesFixedOutputScale(t *testing.T) {
	f := datatype.IcebergReadField{TableUUID: "tbl", FieldID: 2, Name: "amount", Type: datatype.FieldTypeDecimal, Decimal: datatype.IcebergDecimal{Precision: 19, Scale: 2}}
	m := IcebergMeasure{Op: "avg", Field: &f, Alias: "mean"}
	got := m.Output()
	if got.Type != datatype.FieldTypeDecimal || got.Precision != 38 || got.Scale != 18 || !got.Nullable {
		t.Fatalf("Decimal AVG must use fixed output scale 18: %+v", got)
	}
}

func TestDecimalStatsRequireNativeIdentityAndDedicatedCapability(t *testing.T) {
	f := datatype.IcebergReadField{TableUUID: "tbl", FieldID: 2, Name: "amount", Type: datatype.FieldTypeDecimal, Decimal: datatype.IcebergDecimal{Precision: 19, Scale: 2}}
	plan := IcebergAggregate{DecimalStats: IcebergDecimalStatsV1, Measures: []IcebergMeasure{{Op: "sum", Field: &f, Alias: "total"}}}
	if !plan.Valid("tbl", []datatype.IcebergReadField{f}) {
		t.Fatal("decimal capability should validate")
	}
	for name, change := range map[string]func(*IcebergAggregate, *datatype.IcebergReadField){
		"missing capability": func(a *IcebergAggregate, _ *datatype.IcebergReadField) { a.DecimalStats = "" },
		"integer capability": func(a *IcebergAggregate, _ *datatype.IcebergReadField) {
			a.DecimalStats = ""
			a.IntegerStats = IcebergIntegerStatsV1
		},
		"changed scale":              func(_ *IcebergAggregate, field *datatype.IcebergReadField) { field.Decimal.Scale = 3 },
		"too wide":                   func(_ *IcebergAggregate, field *datatype.IcebergReadField) { field.Decimal.Precision = 20 },
		"too many fractional digits": func(_ *IcebergAggregate, field *datatype.IcebergReadField) { field.Decimal.Scale = 19 },
	} {
		t.Run(name, func(t *testing.T) {
			got := plan
			got.Measures = []IcebergMeasure{{Op: "sum", Field: &f, Alias: "total"}}
			field := f
			got.Measures[0].Field = &field
			change(&got, &field)
			if got.Valid("tbl", []datatype.IcebergReadField{f}) {
				t.Fatal("invalid decimal identity was accepted")
			}
		})
	}
}

func TestDecimalGroupingKeyRemainsClosed(t *testing.T) {
	const table = "tbl"
	decimal := datatype.IcebergReadField{
		TableUUID: table, FieldID: 7, Name: "amount", Type: datatype.FieldTypeDecimal,
		Decimal: datatype.IcebergDecimal{Precision: 19, Scale: 2},
	}
	measure := IcebergMeasure{Op: "sum", Field: &decimal, Alias: "total"}
	for name, plan := range map[string]IcebergAggregate{
		"decimal stats": {
			DecimalStats: IcebergDecimalStatsV1,
			Keys:         IcebergGroupKeys{decimal},
			Measures:     []IcebergMeasure{measure},
		},
		"integer stats": {
			IntegerStats: IcebergIntegerStatsV1,
			Keys:         IcebergGroupKeys{decimal},
			Measures:     []IcebergMeasure{{Op: "count_rows", Alias: "n"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			if plan.Valid(table, []datatype.IcebergReadField{decimal}) {
				t.Fatal("Decimal grouping key was accepted")
			}
			intent := IcebergReadIntent{
				TableUUID: table, SourceFields: []datatype.IcebergReadField{decimal},
				Protection: IcebergProtection{State: IcebergUnmanaged}, Develop: &DevelopQueryReadRequest{},
				Aggregate: &plan, GroupLimit: 1,
			}
			if intent.SourceSchema() != nil {
				t.Fatal("Decimal grouping key reached the System source proof")
			}
		})
	}
}
