package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/addp/common/datatype"
	"golang.org/x/text/cases"
)

// IcebergIntegerStatsV1 requires a pinned row bound, exact decimal(38,0) sums
// and a single half-away-from-zero rounding to 18 places for averages.
const IcebergIntegerStatsV1 = "integer-stats/v1"

// IcebergDecimalStatsV1 uses the native decimal precision/scale as part of the
// read identity. Decimal aggregation is deliberately a separate capability so
// an integer-only runtime cannot accidentally receive a Decimal table.
const IcebergDecimalStatsV1 = "decimal-stats/v1"

// A non-nil aggregate replaces detail output. COUNT(*) has no source column.
type IcebergAggregate struct {
	IntegerStats string           `json:"integer_stats,omitempty"`
	DecimalStats string           `json:"decimal_stats,omitempty"`
	Keys         IcebergGroupKeys `json:"keys,omitzero"`
	Measures     []IcebergMeasure `json:"measures"`
}

// IcebergGroupKeys distinguishes omitted keys (global aggregation) from a
// malformed grouped plan. Neither [] nor null can drop the grouping scope.
type IcebergGroupKeys []datatype.IcebergReadField

func (k *IcebergGroupKeys) UnmarshalJSON(data []byte) error {
	var fields []datatype.IcebergReadField
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&fields); err != nil {
		return err
	}
	if len(fields) == 0 {
		return errors.New("expected nonempty Iceberg group keys")
	}
	*k = fields
	return nil
}

type IcebergMeasure struct {
	Op    string                     `json:"op" enums:"count_rows,count_value,min,max,sum,avg"`
	Field *datatype.IcebergReadField `json:"field,omitempty"`
	Alias string                     `json:"alias"`
}

func (m IcebergMeasure) IsIntegerStat() bool { return m.Op == "sum" || m.Op == "avg" }

func (m IcebergMeasure) IsDecimalStat(source []datatype.IcebergReadField) bool {
	if !m.IsIntegerStat() || m.Field == nil {
		return false
	}
	for _, f := range source {
		if f.FieldID == m.Field.FieldID {
			return f.Type == datatype.FieldTypeDecimal
		}
	}
	return false
}

// Valid binds each argument to the full ordered source, including hidden
// columns. No derived output may impersonate a native column.
func (a IcebergAggregate) Valid(tableUUID string, source []datatype.IcebergReadField) bool {
	if len(a.Measures) == 0 || !datatype.ValidIcebergFields(tableUUID, source, false) {
		return false
	}
	numericStats := slices.ContainsFunc(a.Measures, IcebergMeasure.IsIntegerStat)
	decimalStats := slices.ContainsFunc(a.Measures, func(m IcebergMeasure) bool { return m.IsDecimalStat(source) })
	integerStats := numericStats && !decimalStats
	if decimalStats && slices.ContainsFunc(a.Measures, func(m IcebergMeasure) bool {
		return m.IsIntegerStat() && !m.IsDecimalStat(source)
	}) ||
		decimalStats && (a.DecimalStats != IcebergDecimalStatsV1 || a.IntegerStats != "") ||
		integerStats && (a.IntegerStats != IcebergIntegerStatsV1 || a.DecimalStats != "") ||
		!numericStats && (a.IntegerStats != "" || a.DecimalStats != "") {
		return false
	}
	byID := make(map[int]datatype.IcebergReadField, len(source))
	fold := cases.Fold()
	used := make(map[string]bool, len(source))
	for _, f := range source {
		if integerStats && !decimalStats && f.Type == datatype.FieldTypeDecimal {
			return false
		}
		byID[f.FieldID] = f
		used[fold.String(f.Name)] = true
	}
	if a.Keys != nil && !datatype.ValidIcebergFields(tableUUID, a.Keys, false) {
		return false
	}
	for _, key := range a.Keys {
		if byID[key.FieldID] != key {
			return false
		}
		switch key.Type {
		case datatype.FieldTypeInt, datatype.FieldTypeBigInt, datatype.FieldTypeString, datatype.FieldTypeBool:
		default:
			return false
		}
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
			if !m.IsIntegerStat() && m.Op != "min" && m.Op != "max" && m.Op != "count_value" {
				return false
			}
		case datatype.FieldTypeString, datatype.FieldTypeBool:
			if m.Op != "count_value" {
				return false
			}
		case datatype.FieldTypeDecimal:
			d := f.Decimal
			if !m.IsIntegerStat() || d.Precision < 1 || d.Precision > 19 || d.Scale < 0 || d.Scale > 18 || d.Scale > d.Precision {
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
	IntegerStats string `json:"integer_stats,omitempty"`
	DecimalStats string `json:"decimal_stats,omitempty"`
	Op           string `json:"op"`
	FieldID      *int   `json:"field_id,omitempty"`
	Alias        string `json:"alias"`
}

func (a IcebergAggregate) MatchesApplied(keys []int, applied []IcebergAppliedMeasure) bool {
	if (a.Keys == nil) != (keys == nil) || len(keys) != len(a.Keys) || keys != nil && len(keys) == 0 {
		return false
	}
	for i, key := range a.Keys {
		if keys[i] != key.FieldID {
			return false
		}
	}
	if len(applied) == 0 || len(applied) != len(a.Measures) {
		return false
	}
	for i, m := range a.Measures {
		got := applied[i]
		if m.IsIntegerStat() {
			if m.Field != nil && m.Field.Type == datatype.FieldTypeDecimal {
				if got.DecimalStats != IcebergDecimalStatsV1 || a.DecimalStats != IcebergDecimalStatsV1 {
					return false
				}
			} else if got.IntegerStats != IcebergIntegerStatsV1 || a.IntegerStats != IcebergIntegerStatsV1 {
				return false
			}
		} else if got.IntegerStats != "" || got.DecimalStats != "" {
			return false
		}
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
	a.Keys = slices.Clone(a.Keys)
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
	if m.IsIntegerStat() {
		field.Type, field.Precision, field.Nullable = datatype.FieldTypeDecimal, 38, true
		if m.Field != nil && m.Field.Type == datatype.FieldTypeDecimal {
			field.Scale = m.Field.Decimal.Scale
		}
		if m.Op == "avg" && (m.Field == nil || m.Field.Type != datatype.FieldTypeDecimal) {
			field.Scale = 18
		}
	} else if m.Op == "min" || m.Op == "max" {
		field.Type = m.Field.Type
		field.Nullable = true
	}
	return field
}
