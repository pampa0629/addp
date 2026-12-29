package client

import (
	"testing"

	"github.com/addp/common/datatype"
	"github.com/addp/common/query/plan"
)

func TestIcebergFilterValidatesDecimalNullPredicates(t *testing.T) {
	field := datatype.IcebergReadField{TableUUID: "tbl", FieldID: 1, Name: "amount", Type: datatype.FieldTypeDecimal, Decimal: datatype.IcebergDecimal{Precision: 19, Scale: 2}}
	for _, op := range []string{"is_null", "not_null"} {
		filter := IcebergFilter{Groups: []IcebergFilterGroup{{Field: field, Terms: []IcebergTerm{{Op: op}}}}}
		if !filter.Valid("tbl") {
			t.Fatalf("Decimal %s rejected", op)
		}
	}
	filter := IcebergFilter{Groups: []IcebergFilterGroup{{Field: field, Terms: []IcebergTerm{{Op: "eq", Value: &plan.Literal{Type: datatype.FieldTypeDecimal, Text: "0"}}}}}}
	if filter.Valid("tbl") {
		t.Fatal("Decimal value comparison accepted")
	}
}
