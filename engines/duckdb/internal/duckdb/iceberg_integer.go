package duckdb

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"math/big"
	"strings"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
)

func decimalMean(total *big.Int, scale int, n int64) string {
	r := new(big.Rat).SetFrac(total, new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale)), nil))
	r.Quo(r, big.NewRat(n, 1))
	return r.FloatString(18)
}

// decimalText preserves the native Decimal scale at the runtime boundary.
// DuckDB's Decimal.String trims trailing zeroes, while Iceberg result
// validation freezes precision and scale as part of the read identity.
func decimalText(value *big.Int, scale int) string {
	if scale == 0 {
		return value.String()
	}
	negative := value.Sign() < 0
	digits := new(big.Int).Abs(value).String()
	if len(digits) <= scale {
		digits = strings.Repeat("0", scale-len(digits)+1) + digits
	}
	whole := digits[:len(digits)-scale]
	fraction := digits[len(digits)-scale:]
	if negative && value.Sign() != 0 {
		return "-" + whole + "." + fraction
	}
	return whole + "." + fraction
}

func finishDecimalStats(result *QueryResult, plan *client.IcebergAggregate, bound int64) error {
	bad := client.ErrIcebergReadChanged
	if len(result.Fields) != len(plan.Keys)+len(plan.Measures) {
		return bad
	}
	for i, m := range plan.Measures {
		if m.Field == nil || m.Field.Type != datatype.FieldTypeDecimal {
			continue
		}
		index := len(plan.Keys) + i
		field := result.Fields[index]
		if field.Name != m.Alias || field.Type != datatype.FieldTypeJSON || len(field.Fields) != 2 || field.Fields[0].Name != "total" || field.Fields[1].Name != "n" {
			return bad
		}
		result.Fields[index] = m.Output()
		remaining := bound
		for _, row := range result.Rows {
			pair, ok := row[m.Alias].(map[string]any)
			if !ok || len(pair) != 2 {
				return bad
			}
			n, ok := pair["n"].(int64)
			raw, found := pair["total"]
			if !ok || !found || n < 0 || n > remaining || (n == 0) != (raw == nil) {
				return bad
			}
			remaining -= n
			if n == 0 {
				row[m.Alias] = nil
				continue
			}
			total, ok := raw.(exactDecimal)
			if !ok || total.Scale != uint8(m.Field.Decimal.Scale) {
				return bad
			}
			if m.Op == "sum" {
				row[m.Alias] = decimalText(total.Value, int(total.Scale))
			} else {
				row[m.Alias] = decimalMean(total.Value, int(total.Scale), n)
			}
		}
	}
	return nil
}

// PinnedFields has checked the schema, UUID and current snapshot in this exact file.
func snapshotUpper(ctx context.Context, conn *sql.Conn, lease *client.IcebergRuntimeRead, metadata []byte) (int64, error) {
	bad := client.ErrIcebergReadChanged
	if lease.Version.SnapshotID == -1 {
		return 0, nil
	}
	var doc struct {
		Snapshots []struct {
			ID   int64  `json:"snapshot-id"`
			List string `json:"manifest-list"`
		} `json:"snapshots"`
	}
	if json.Unmarshal(metadata, &doc) != nil {
		return 0, bad
	}
	var list string
	for _, snapshot := range doc.Snapshots {
		if snapshot.ID == lease.Version.SnapshotID {
			if list != "" || snapshot.List == "" {
				return 0, bad
			}
			list = snapshot.List
		}
	}
	if !strings.HasPrefix(list, lease.Location+"/metadata/") || strings.ContainsAny(list, "*?[%\\") || strings.Contains(list, "..") {
		return 0, bad
	}
	// Iceberg v2 data manifests count ADDED + EXISTING rows before deletes.
	rows, err := conn.QueryContext(ctx, "SELECT content, added_rows_count, existing_rows_count FROM read_avro(?)", list)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var bound int64
	var ok bool
	for rows.Next() {
		var content int
		var added, existing int64
		if rows.Scan(&content, &added, &existing) != nil || (content != 0 && content != 1) {
			return 0, bad
		}
		if content == 0 {
			for _, n := range []int64{added, existing} {
				bound, ok = addManifestRows(bound, n)
				if !ok {
					return 0, bad
				}
			}
		}
	}
	return bound, rows.Err()
}

func addManifestRows(bound, n int64) (int64, bool) {
	if n < 0 || n > math.MaxInt64-bound {
		return 0, false
	}
	return bound + n, true
}

// Collapse the private SUM/COUNT pair before any HTTP or history serialization.
func finishIntegerStats(result *QueryResult, plan *client.IcebergAggregate, bound int64) error {
	bad := client.ErrIcebergReadChanged
	if len(result.Fields) != len(plan.Keys)+len(plan.Measures) {
		return bad
	}
	for i, m := range plan.Measures {
		if !m.IsIntegerStat() {
			continue
		}
		index := len(plan.Keys) + i
		field := result.Fields[index]
		children := field.Fields
		if field.Name != m.Alias || field.Type != datatype.FieldTypeJSON || len(children) != 2 ||
			children[0].Name != "total" || children[0].Type != datatype.FieldTypeDecimal || children[0].Precision != 38 || children[0].Scale != 0 ||
			children[1].Name != "n" || children[1].Type != datatype.FieldTypeBigInt {
			return bad
		}
		result.Fields[index] = m.Output()
		remaining := bound
		for _, row := range result.Rows {
			pair, ok := row[m.Alias].(map[string]any)
			if !ok || len(pair) != 2 {
				return bad
			}
			n, ok := pair["n"].(int64)
			raw, found := pair["total"]
			if !ok || !found || n < 0 || n > remaining || (n == 0) != (raw == nil) {
				return bad
			}
			remaining -= n
			if n == 0 {
				row[m.Alias] = nil
				continue
			}
			total, ok := raw.(exactDecimal)
			if !ok || total.Scale != 0 || !client.IcebergIntegerRange(m.Field.Type, total.Value, n) {
				return bad
			}
			if m.Op == "sum" {
				row[m.Alias] = total.Value.String()
			} else {
				row[m.Alias] = client.IcebergIntegerMean(total.Value, n)
			}
		}
	}
	return nil
}
