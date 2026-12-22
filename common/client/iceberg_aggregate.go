package client

import (
	"strings"

	"github.com/addp/common/datatype"
	"golang.org/x/text/cases"
)

// A non-nil aggregate replaces detail output. COUNT(*) has no source column.
type IcebergAggregate struct {
	Measures []IcebergMeasure `json:"measures"`
}

type IcebergMeasure struct {
	Op    string                     `json:"op" enums:"count_rows,count_value,min,max"`
	Field *datatype.IcebergReadField `json:"field,omitempty"`
	Alias string                     `json:"alias"`
}

// Valid binds each argument to the full ordered source, including hidden
// columns. No derived output may impersonate a native column.
func (a IcebergAggregate) Valid(tableUUID string, source []datatype.IcebergReadField) bool {
	if len(a.Measures) == 0 || !datatype.ValidIcebergFields(tableUUID, source, false) {
		return false
	}
	byID := make(map[int]datatype.IcebergReadField, len(source))
	fold := cases.Fold()
	used := make(map[string]bool, len(source))
	for _, f := range source {
		byID[f.FieldID] = f
		used[fold.String(f.Name)] = true
	}
	for _, m := range a.Measures {
		name := fold.String(m.Alias)
		if strings.TrimSpace(name) == "" || strings.ContainsRune(name, 0) || used[name] {
			return false
		}
		used[name] = true
		if m.Op == "count_rows" {
			if m.Field != nil {
				return false
			}
			continue
		}
		if m.Field == nil {
			return false
		}
		f, ok := byID[m.Field.FieldID]
		if !ok || f != *m.Field {
			return false
		}
		switch f.Type {
		case datatype.FieldTypeInt, datatype.FieldTypeBigInt:
			if m.Op != "min" && m.Op != "max" && m.Op != "count_value" {
				return false
			}
		case datatype.FieldTypeString, datatype.FieldTypeBool:
			if m.Op != "count_value" {
				return false
			}
		default:
			return false
		}
	}
	return true
}
