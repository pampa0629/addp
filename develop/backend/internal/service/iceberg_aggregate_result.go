package service

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/develop/backend/internal/models"
)

// Kept beside the preview, never inside the client-visible result. The full
// metadata location and the predicate literals do not belong in the receipt.
type icebergAggregateReceipt struct {
	TableUUID  string                         `json:"table_uuid"`
	SnapshotID int64                          `json:"snapshot_id,string"`
	Measures   []client.IcebergAppliedMeasure `json:"applied_measures"`
	Groups     []client.IcebergAppliedGroup   `json:"applied_groups,omitempty"`
}

func (r icebergAggregateReceipt) matches(table *models.IcebergQueryTable) bool {
	return r.TableUUID == table.TableUUID && (r.SnapshotID > 0 || r.SnapshotID == -1) &&
		table.Aggregate.MatchesApplied(r.Measures) && table.Filter.MatchesApplied(r.Groups)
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

func acceptsAggregate(plan *client.IcebergAggregate, result plugin.QueryResult) bool {
	if len(result.Rows) != 1 || len(result.Columns) != len(plan.Measures) || len(result.Fields) != len(plan.Measures) || len(result.Rows[0]) != len(plan.Measures) {
		return false
	}
	values := map[int]map[string]aggregateValue{}
	for i, m := range plan.Measures {
		field := m.Output()
		got := result.Fields[i]
		got.NativeType = ""
		if got.OrdinalPosition == i+1 {
			got.OrdinalPosition = 0
		}
		if result.Columns[i] != field.Name || !reflect.DeepEqual(got, field) {
			return false
		}
		raw, found := result.Rows[0][field.Name]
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
		RowsCount int                  `json:"rows_count"`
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
	return decode(proof, &receipt) && receipt.matches(table) && decode(result, &stored) && stored.RowsCount == 1 && stored.Limit > 0 &&
		stored.Effect == SQLExecutionEffectRead && stored.Kind == "table" && stored.Truncated != nil && !*stored.Truncated &&
		stored.Summary.Columns == len(stored.Columns) && acceptsAggregate(table.Aggregate, plugin.QueryResult{Columns: stored.Columns, Fields: stored.Fields, Rows: stored.Summary.Rows})
}
