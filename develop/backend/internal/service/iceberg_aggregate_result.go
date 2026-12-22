package service

import (
	"bytes"
	"cmp"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/develop/backend/internal/models"
)

// Kept beside the preview, never inside the client-visible result. The full
// metadata location and the predicate literals do not belong in the receipt.
type icebergAggregateReceipt struct {
	Keys       []int                          `json:"applied_keys,omitempty"`
	TableUUID  string                         `json:"table_uuid"`
	SnapshotID int64                          `json:"snapshot_id,string"`
	Measures   []client.IcebergAppliedMeasure `json:"applied_measures"`
	Groups     []client.IcebergAppliedGroup   `json:"applied_groups,omitempty"`
}

func (r icebergAggregateReceipt) matches(table *models.IcebergQueryTable) bool {
	// Current and historical receipts cannot attest exact numeric execution yet.
	return table.Aggregate.IntegerStats == "" && r.TableUUID == table.TableUUID && (r.SnapshotID > 0 || r.SnapshotID == -1) &&
		table.Aggregate.MatchesApplied(r.Keys, r.Measures) && table.Filter.MatchesApplied(r.Groups)
}

type aggregateValue struct {
	n    int64
	null bool
}

// Both runtime transports and persisted previews use decimal strings for
// bigint. int extrema are exact JSON numbers. Never round-trip through float.
func aggregateInteger(field datatype.FieldInfo, v any) (aggregateValue, bool) {
	if v == nil {
		return aggregateValue{null: true}, field.Nullable
	}
	text, ok := v.(string)
	bits := 64
	if field.Type == datatype.FieldTypeInt {
		num, valid := v.(json.Number)
		text, ok, bits = num.String(), valid, 32
	}
	n, err := strconv.ParseInt(text, 10, bits)
	return aggregateValue{n: n}, ok && err == nil && strconv.FormatInt(n, 10) == text && (field.Nullable || n >= 0)
}

// Keys are delivered in native order, not the lexical order of their
// JSON representations. Spark and DuckDB both put NULL last.
func compareGroupKey(field datatype.IcebergReadField, left, right any) int {
	if left == nil && right == nil {
		return 0
	}
	if left == nil {
		return 1
	}
	if right == nil {
		return -1
	}
	switch field.Type {
	case datatype.FieldTypeBool:
		if left == right {
			return 0
		}
		if left.(bool) {
			return 1
		}
		return -1
	case datatype.FieldTypeString:
		return strings.Compare(left.(string), right.(string))
	default:
		return cmp.Compare(left.(int64), right.(int64))
	}
}

func groupValue(key datatype.IcebergReadField, raw any) (any, bool) {
	if raw == nil {
		return nil, key.Nullable
	}
	switch key.Type {
	case datatype.FieldTypeBool:
		value, ok := raw.(bool)
		return value, ok
	case datatype.FieldTypeString:
		value, ok := raw.(string)
		return value, ok
	case datatype.FieldTypeBigInt, datatype.FieldTypeInt:
		// Unlike counts, required integer keys can be negative.
		value, ok := aggregateInteger(datatype.FieldInfo{Type: key.Type, Nullable: true}, raw)
		return value.n, ok
	}
	return nil, false
}

func acceptsAggregate(plan *client.IcebergAggregate, result plugin.QueryResult) bool {
	width := len(plan.Keys) + len(plan.Measures)
	if result.Rows == nil || plan.Keys == nil && len(result.Rows) != 1 || len(result.Columns) != width || len(result.Fields) != width {
		return false
	}
	for i, got := range result.Fields {
		var expected datatype.FieldInfo
		if i < len(plan.Keys) {
			k := plan.Keys[i]
			expected = datatype.FieldInfo{Name: k.Name, Type: k.Type, Nullable: k.Nullable, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: k.TableUUID, FieldID: k.FieldID}}
		} else {
			expected = plan.Measures[i-len(plan.Keys)].Output()
		}
		got.NativeType = ""
		if got.OrdinalPosition == i+1 {
			got.OrdinalPosition = 0
		}
		if result.Columns[i] != expected.Name || !reflect.DeepEqual(got, expected) {
			return false
		}
	}
	var previous []any
	for _, row := range result.Rows {
		if len(row) != width {
			return false
		}
		keys := make([]any, len(plan.Keys))
		order := 0
		for i, k := range plan.Keys {
			raw, found := row[k.Name]
			value, ok := groupValue(k, raw)
			if !found || !ok {
				return false
			}
			keys[i] = value
			if previous != nil && order == 0 {
				order = compareGroupKey(k, previous[i], value)
			}
		}
		if previous != nil && order >= 0 || !validAggregateRow(plan, row) {
			return false
		}
		previous = keys
	}
	return true
}

func validAggregateRow(plan *client.IcebergAggregate, row map[string]any) bool {
	values := map[int]map[string]aggregateValue{}
	for _, m := range plan.Measures {
		field := m.Output()
		raw, found := row[field.Name]
		v, ok := aggregateInteger(field, raw)
		if !found || !ok {
			return false
		}
		id := 0
		if m.Field != nil {
			id = m.Field.FieldID
		}
		if values[id] == nil {
			values[id] = map[string]aggregateValue{}
		}
		if prev, exists := values[id][m.Op]; exists && prev != v {
			return false
		}
		values[id][m.Op] = v
	}
	rows, hasRows := values[0]["count_rows"]
	if plan.Keys != nil && hasRows && rows.n == 0 {
		return false
	}
	for _, ops := range values {
		count, hasCount := ops["count_value"]
		if hasRows && hasCount && count.n > rows.n {
			return false
		}
		lo, hasLo := ops["min"]
		hi, hasHi := ops["max"]
		if hasLo && hasHi && (lo.null != hi.null || lo.n > hi.n) {
			return false
		}
		for _, op := range []string{"min", "max"} {
			if v, ok := ops[op]; ok && (hasCount && (count.n == 0) != v.null || hasRows && rows.n == 0 && !v.null) {
				return false
			}
		}
	}
	return true
}

func validStoredAggregate(table *models.IcebergQueryTable, proof, result any) bool {
	var stored struct {
		Columns   []string             `json:"columns"`
		Fields    []datatype.FieldInfo `json:"fields"`
		RowsCount *int                 `json:"rows_count"`
		Limit     int                  `json:"result_limit"`
		Effect    SQLExecutionEffect   `json:"effect"`
		Kind      string               `json:"result_kind"`
		Truncated *bool                `json:"truncated"`
		Summary   struct {
			Columns int              `json:"column_count"`
			Rows    []map[string]any `json:"preview_rows"`
		} `json:"summary"`
	}
	var receipt icebergAggregateReceipt
	decode := func(v, dst any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			return false
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		dec.DisallowUnknownFields()
		return dec.Decode(dst) == nil
	}
	return decode(proof, &receipt) && receipt.matches(table) && decode(result, &stored) && stored.RowsCount != nil && *stored.RowsCount == len(stored.Summary.Rows) && stored.Limit > 0 && *stored.RowsCount <= min(stored.Limit, client.IcebergMaxGroupRows) &&
		stored.Effect == SQLExecutionEffectRead && stored.Kind == "table" && stored.Truncated != nil && !*stored.Truncated &&
		stored.Summary.Columns == len(stored.Columns) && acceptsAggregate(table.Aggregate, plugin.QueryResult{Columns: stored.Columns, Fields: stored.Fields, Rows: stored.Summary.Rows})
}
