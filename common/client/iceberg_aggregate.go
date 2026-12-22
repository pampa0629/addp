package client

import (
	"slices"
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

// A row count has no field. Other operations report the native argument
// actually compiled, independently of all derived output names.
type IcebergAppliedMeasure struct {
	Op      string `json:"op"`
	FieldID *int   `json:"field_id,omitempty"`
	Alias   string `json:"alias"`
}

func (a IcebergAggregate) MatchesApplied(applied []IcebergAppliedMeasure) bool {
	if len(applied) == 0 || len(applied) != len(a.Measures) {
		return false
	}
	for i, m := range a.Measures {
		got := applied[i]
		if got.Op != m.Op || got.Alias != m.Alias || (got.FieldID == nil) != (m.Field == nil) ||
			m.Field != nil && *got.FieldID != m.Field.FieldID {
			return false
		}
	}
	return true
}

// Resolve binds repeated arguments once, without coalescing operations.
// Never resolve a reused name to a different native ID.
func (a IcebergAggregate) Resolve(id string, source []datatype.IcebergReadField) (*IcebergAggregate, bool) {
	indexes := map[int]int{}
	var args []datatype.IcebergReadField
	for _, m := range a.Measures {
		if f := m.Field; f != nil {
			if f.Alias != "" {
				return nil, false
			}
			if i, ok := indexes[f.FieldID]; ok {
				if args[i] != *f {
					return nil, false
				}
				continue
			}
			indexes[f.FieldID] = len(args)
			args = append(args, *f)
		}
	}
	if len(args) > 0 {
		fields, ok := datatype.ResolveIcebergSelection(id, source, args, true)
		if !ok {
			return nil, false
		}
		a.Measures = slices.Clone(a.Measures)
		for i, m := range a.Measures {
			if m.Field != nil {
				a.Measures[i].Field = &fields[indexes[m.Field.FieldID]]
			}
		}
	}
	if !a.Valid(id, source) {
		return nil, false
	}
	return &a, true
}

func (m IcebergMeasure) Output() datatype.FieldInfo {
	field := datatype.FieldInfo{Name: m.Alias, Type: datatype.FieldTypeBigInt}
	if m.Op == "min" || m.Op == "max" {
		field.Type = m.Field.Type
		field.Nullable = true
	}
	return field
}
