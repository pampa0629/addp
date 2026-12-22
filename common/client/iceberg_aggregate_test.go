package client

import (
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
	if !plan.MatchesApplied(receipts) || plan.MatchesApplied(receipts[:2]) {
		t.Fatal("wrong measure coverage")
	}
	for _, bad := range []IcebergAppliedMeasure{{Op: "min", Alias: "high", FieldID: &field.FieldID}, {Op: "max", Alias: "low", FieldID: &field.FieldID}, {Op: "max", Alias: "high", FieldID: &reused.FieldID}, {Op: "max", Alias: "high"}} {
		receipts[2] = bad
		if plan.MatchesApplied(receipts) {
			t.Fatal("changed measure accepted")
		}
	}
}
