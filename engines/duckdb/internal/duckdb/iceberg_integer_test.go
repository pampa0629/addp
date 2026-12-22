package duckdb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugins/icebergrest"
)

// Prototype only. The deployed driver never advertises integer_stats.
func snapshotUpper(ctx context.Context, conn *sql.Conn, lease *client.IcebergRuntimeRead) (int64, error) {
	bad := errors.New("unproven integer aggregate input")
	var metadata []byte
	location := lease.Version.MetadataLocation
	if strings.ContainsAny(location, "*?[") || conn.QueryRowContext(ctx, "SELECT content FROM read_blob(?)", location).Scan(&metadata) != nil {
		return 0, bad
	}
	fields, err := icebergrest.PinnedFields(metadata, lease.TableUUID, lease.Version.SnapshotID)
	if err != nil {
		return 0, bad
	}
	source, ok := datatype.FreezeIcebergFields(lease.TableUUID, fields)
	if !ok || len(source) != 4 || source[0].Name != "station" || source[3].Name != "reading" ||
		source[3].Type != datatype.FieldTypeBigInt || lease.Filter != nil || !lease.Aggregate.Valid(lease.TableUUID, source) ||
		!slices.Equal(lease.Aggregate.Keys, source[:1]) || len(lease.Aggregate.Measures) != 2 {
		return 0, bad
	}
	for i, op := range []string{"sum", "avg"} {
		m := lease.Aggregate.Measures[i]
		if m.Op != op || *m.Field != source[3] {
			return 0, bad
		}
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
	if !strings.HasPrefix(list, lease.Location+"/metadata/") || strings.ContainsAny(list, "*?[") || strings.Contains(list, "..") {
		return 0, bad
	}
	// Iceberg v2 data manifests count ADDED + EXISTING rows before deletes.
	rows, err := conn.QueryContext(ctx, "SELECT content, added_rows_count, existing_rows_count FROM read_avro(?)", list)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var bound int64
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

func integerMean(sum sql.NullString, n, bound int64) (string, bool) {
	if n < 0 || n > bound || (n > 0) != sum.Valid {
		return "", false
	}
	if n == 0 {
		return "", true
	}
	s, ok := new(big.Int).SetString(sum.String, 10)
	count := big.NewInt(n)
	if !ok || s.String() != sum.String || s.Cmp(new(big.Int).Mul(count, big.NewInt(math.MinInt64))) < 0 ||
		s.Cmp(new(big.Int).Mul(count, big.NewInt(math.MaxInt64))) > 0 {
		return "", false
	}
	unit := big.NewInt(1e18)
	q, r := new(big.Int), new(big.Int)
	q.QuoRem(q.Mul(q.Abs(s), unit), count, r)
	if r.Lsh(r, 1).Cmp(count) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	sign := ""
	if s.Sign() < 0 && q.Sign() != 0 {
		sign = "-"
	}
	q.QuoRem(q, unit, r)
	return fmt.Sprintf("%s%s.%018d", sign, q, r.Int64()), true
}

func testIcebergIntegerStats(t *testing.T, ctx context.Context, dir string) {
	if n, ok := addManifestRows(math.MaxInt64-1, 1); !ok || n != math.MaxInt64 {
		t.Fatal("lost exact upper bound")
	}
	for _, n := range []int64{-1, 1} {
		if _, ok := addManifestRows(math.MaxInt64, n); ok {
			t.Fatal("accepted invalid manifest count")
		}
	}
	for _, bad := range []struct {
		sum sql.NullString
		n   int64
	}{
		{sql.NullString{}, 1}, {sql.NullString{String: "1", Valid: true}, 0},
		{sql.NullString{String: "9223372036854775808", Valid: true}, 1},
		{sql.NullString{String: "-9223372036854775809", Valid: true}, 1},
		{sql.NullString{String: "100000000000000000000000000000000000000", Valid: true}, math.MaxInt64},
	} {
		if _, ok := integerMean(bad.sum, bad.n, math.MaxInt64); ok {
			t.Fatal("accepted invalid accumulator")
		}
	}
	for _, tc := range []struct {
		name  string
		upper int64
		want  map[string][2]string
	}{
		{"stats_large", 10001, map[string][2]string{"large": {"50005000", "5000.000000000000000000"}}},
		{"stats", 1048587, map[string][2]string{
			"positive": {"1", "0.000001907348632813"}, "negative": {"-1", "-0.000001907348632813"},
			"wide":   {"9223372036854775808", "4611686018427387904.000000000000000000"},
			"low":    {"-9223372036854775809", "-4611686018427387904.500000000000000000"},
			"cancel": {"0", "0.000000000000000000"}, "third": {"-1", "-0.333333333333333333"}, "missing": {},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lease client.IcebergRuntimeRead
			raw, err := os.ReadFile(filepath.Join(dir, tc.name+"-lease.json"))
			if err != nil || json.Unmarshal(raw, &lease) != nil || lease.Aggregate == nil {
				t.Fatal("missing stats lease")
			}
			db, conn, err := openQueryConnection(ctx, false)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			defer conn.Close()
			if err := configureFederatedSession(ctx, conn, FederatedSessionOptions{MemoryLimit: "256MB", Threads: 2}); err != nil {
				t.Fatal(err)
			}
			if err := mountIcebergReadLease(ctx, conn, &lease); err != nil {
				t.Fatal(err)
			}
			// Force a 39-digit coefficient separately from the integer fixture.
			// DuckDB 1.4.5 can return this even for a DECIMAL(38,0) sum.
			if tc.name == "stats" {
				var overflow sql.NullString
				err := conn.QueryRowContext(ctx, `SELECT CAST(SUM(CAST(x AS DECIMAL(38,0))) AS VARCHAR)
					FROM (VALUES ('99999999999999999999999999999999999999'),('1')) t(x)`).Scan(&overflow)
				if err != nil {
					t.Fatal(err)
				}
				if _, ok := integerMean(overflow, 2, 2); ok {
					t.Fatal("accepted decimal overflow")
				}
			}
			bound, err := snapshotUpper(ctx, conn, &lease)
			if err != nil || bound != tc.upper {
				t.Fatalf("snapshot upper %d: %v", bound, err)
			}
			rows, err := conn.QueryContext(ctx, `SELECT station, CAST(SUM(CAST(reading AS DECIMAL(38,0))) AS VARCHAR), COUNT(reading)
				FROM iceberg_scan(?) GROUP BY station`, lease.Version.MetadataLocation)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			for rows.Next() {
				var key string
				var total sql.NullString
				var n int64
				if err := rows.Scan(&key, &total, &n); err != nil {
					t.Fatal(err)
				}
				mean, valid := integerMean(total, n, bound)
				want, found := tc.want[key]
				if !valid || !found || [2]string{total.String, mean} != want {
					t.Fatalf("unexpected stats for %q", key)
				}
				bound -= n
				delete(tc.want, key)
			}
			if rows.Err() != nil || len(tc.want) != 0 {
				t.Fatal("incomplete aggregate", rows.Err())
			}
		})
	}
}
