package service

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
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
	return r.TableUUID == table.TableUUID && (r.SnapshotID > 0 || r.SnapshotID == -1) &&
		table.Aggregate.MatchesApplied(r.Keys, r.Measures) && table.Filter.MatchesApplied(r.Groups)
}

type aggregateValue struct {
	n     int64
	text  string
	kind  datatype.FieldType
	scale int
	null  bool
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

func decimalCoefficient(text string, scale int) (*big.Int, bool) {
	if len(text) == 0 || scale < 0 || scale > 18 || len(text) > 40 {
		return nil, false
	}
	negative := strings.HasPrefix(text, "-")
	magnitude := text
	if negative {
		magnitude = text[1:]
	}
	whole, fraction, dot := strings.Cut(magnitude, ".")
	if whole == "" || (len(whole) > 1 && whole[0] == '0') || dot != (scale > 0) || len(fraction) != scale {
		return nil, false
	}
	digits := whole + fraction
	for _, ch := range digits {
		if ch < '0' || ch > '9' {
			return nil, false
		}
	}
	v, ok := new(big.Int).SetString(digits, 10)
	if !ok || len(digits) > 38 {
		return nil, false
	}
	if negative {
		if v.Sign() == 0 {
			return nil, false
		}
		v.Neg(v)
	}
	return v, true
}

func decimalMeanCoefficient(total *big.Int, sourceScale int, n int64) string {
	factor := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(18-sourceScale)), nil)
	q, r := new(big.Int), new(big.Int)
	q.QuoRem(new(big.Int).Mul(new(big.Int).Abs(total), factor), big.NewInt(n), r)
	if new(big.Int).Lsh(new(big.Int).Set(r), 1).Cmp(big.NewInt(n)) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	whole, fraction := new(big.Int), new(big.Int)
	whole.QuoRem(q, big.NewInt(1e18), fraction)
	text := whole.String() + "." + fmt.Sprintf("%018d", fraction.Int64())
	if total.Sign() < 0 && q.Sign() != 0 {
		text = "-" + text
	}
	return text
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
		var v aggregateValue
		var ok bool
		if m.IsIntegerStat() {
			v.kind, v.null, v.scale = m.Field.Type, raw == nil, m.Field.Decimal.Scale
			v.text, ok = raw.(string)
			if m.Field.Type == datatype.FieldTypeDecimal && !v.null {
				scale := m.Field.Decimal.Scale
				if m.Op == "avg" {
					scale = 18
				}
				_, ok = decimalCoefficient(v.text, scale)
			}
			ok = ok || v.null
		} else {
			v, ok = aggregateInteger(field, raw)
		}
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
		var seen, null bool
		for _, op := range []string{"min", "max", "sum", "avg"} {
			if v, ok := ops[op]; ok {
				if seen && null != v.null || hasCount && (count.n == 0) != v.null || hasRows && rows.n == 0 && !v.null {
					return false
				}
				seen, null = true, v.null
			}
		}
		if !null {
			if decimal, ok := ops["sum"]; ok && decimal.kind == datatype.FieldTypeDecimal {
				if !validDecimalStats(ops, rows, hasRows) {
					return false
				}
			} else if !validIntegerStats(ops, rows, hasRows) {
				return false
			}
		}
	}
	return true
}

func validDecimalStats(ops map[string]aggregateValue, rows aggregateValue, hasRows bool) bool {
	count, counted := ops["count_value"]
	sum, hasSum := ops["sum"]
	avg, hasAvg := ops["avg"]
	if !hasSum && !hasAvg {
		return true
	}
	// rows is the number of aggregate output rows. It is not the number of
	// source rows, so it cannot be used to prove SUM/AVG when the query did not
	// request COUNT. Keep the canonical representation checks below, and only
	// cross-check the mean when the selected COUNT value supplies the divisor.
	if !counted || count.n <= 0 {
		if hasSum {
			if _, ok := decimalCoefficient(sum.text, sum.scale); !ok {
				return false
			}
		}
		if hasAvg {
			if _, ok := decimalCoefficient(avg.text, 18); !ok {
				return false
			}
		}
		return true
	}
	if hasSum {
		total, ok := decimalCoefficient(sum.text, sum.scale)
		if !ok {
			return false
		}
		if hasAvg {
			if _, ok := decimalCoefficient(avg.text, 18); !ok || decimalMeanCoefficient(total, sum.scale, count.n) != avg.text {
				return false
			}
		}
	} else if hasAvg {
		if _, ok := decimalCoefficient(avg.text, 18); !ok {
			return false
		}
	}
	return true
}

// Only cross-check statistics the user selected. Never request extra
// statistics for verification or persist the runtime's intermediate values.
func validIntegerStats(ops map[string]aggregateValue, rows aggregateValue, hasRows bool) bool {
	count, counted := ops["count_value"]
	limit := int64(math.MaxInt64)
	if counted {
		limit = count.n
	} else if hasRows {
		limit = rows.n
	}
	within := func(value *big.Int, factor int64) bool {
		if lo, ok := ops["min"]; ok && value.Cmp(new(big.Int).Mul(big.NewInt(lo.n), big.NewInt(factor))) < 0 {
			return false
		}
		if hi, ok := ops["max"]; ok && value.Cmp(new(big.Int).Mul(big.NewInt(hi.n), big.NewInt(factor))) > 0 {
			return false
		}
		return true
	}
	var total *big.Int
	if sum, ok := ops["sum"]; ok {
		total, ok = client.IcebergCoefficient(sum.text, 0)
		if !ok || !client.IcebergIntegerRange(sum.kind, total, limit) || counted && !within(total, count.n) {
			return false
		}
	}
	if avg, ok := ops["avg"]; ok {
		scaled, ok := client.IcebergCoefficient(avg.text, 18)
		if !ok || !client.IcebergIntegerRange(avg.kind, scaled, 1e18) || !within(scaled, 1e18) {
			return false
		}
		if counted && total != nil && client.IcebergIntegerMean(total, count.n) != avg.text {
			return false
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
