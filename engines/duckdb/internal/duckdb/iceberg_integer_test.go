package duckdb

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/addp/common/client"
)

func TestDecimalMeanExactAndNull(t *testing.T) {
	if got := decimalMean(big.NewInt(203), 2, 2); got != "1.015000000000000000" {
		t.Fatalf("mean=%s", got)
	}
	if got := decimalMean(big.NewInt(-1), 18, 2); got != "-0.000000000000000001" {
		t.Fatalf("negative mean=%s", got)
	}
}

func TestDecimalTextPreservesScale(t *testing.T) {
	for _, tc := range []struct {
		value *big.Int
		scale int
		want  string
	}{
		{big.NewInt(0), 2, "0.00"},
		{big.NewInt(203), 2, "2.03"},
		{big.NewInt(-1), 18, "-0.000000000000000001"},
		{big.NewInt(2), 0, "2"},
	} {
		if got := decimalText(tc.value, tc.scale); got != tc.want {
			t.Fatalf("decimalText(%s, %d) = %q, want %q", tc.value, tc.scale, got, tc.want)
		}
	}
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
			var metadata []byte
			if err := conn.QueryRowContext(ctx, "SELECT content FROM read_blob(?)", lease.Version.MetadataLocation).Scan(&metadata); err != nil {
				t.Fatal(err)
			}
			if bound, err := snapshotUpper(ctx, conn, &lease, metadata); err != nil || bound != tc.upper {
				t.Fatalf("bound %d: %v", bound, err)
			}
			if tc.name == "stats" {
				overflow, err := ExecuteQuery(ctx, conn, `SELECT struct_pack(total := SUM(CAST(x AS DECIMAL(38,0))), n := COUNT(x)) AS total
					FROM (VALUES ('99999999999999999999999999999999999999'),('1')) t(x)`)
				if err != nil {
					t.Fatal(err)
				}
				plan := *lease.Aggregate
				plan.Keys = nil
				plan.Measures = plan.Measures[:1]
				if finishIntegerStats(overflow, &plan, 2) == nil {
					t.Fatal("accepted decimal overflow")
				}
			}
			page, err := ReadIcebergPage(ctx, &lease, 0, lease.GroupLimit, FederatedSessionOptions{MemoryLimit: "256MB", Threads: 2})
			if err != nil || page.Version != lease.Version || page.HasMore || !lease.Aggregate.MatchesApplied(page.AppliedKeys, page.AppliedMeasures) {
				t.Fatal("integer page", err)
			}
			for _, row := range page.Query.Rows {
				key := row["station"].(string)
				want, found := tc.want[key]
				if !found || len(row) != 3 {
					t.Fatal("unexpected group or leaked intermediate")
				}
				for i, name := range []string{"total", "mean"} {
					if want[i] == "" && row[name] != nil || want[i] != "" && row[name] != want[i] {
						t.Fatalf("wrong %s for %s", name, key)
					}
				}
				delete(tc.want, key)
			}
			if len(tc.want) != 0 {
				t.Fatal("missing groups")
			}
		})
	}

	for key, want := range map[string][][]any{
		"aggregate_and":   {{"18014398509481987", "9007199254740993.500000000000000000", int64(2)}},
		"aggregate_empty": {{nil, nil, int64(0)}}, "aggregate_null": {{nil, nil, int64(0)}},
		"group_and":   {{"low", "B", "9007199254740993", "9007199254740993.000000000000000000", int64(1)}, {nil, "C", "9007199254740994", "9007199254740994.000000000000000000", int64(1)}},
		"group_empty": {}, "group_overflow": nil,
	} {
		var lease client.IcebergRuntimeRead
		raw, err := os.ReadFile(filepath.Join(dir, "numeric_"+key+"-lease.json"))
		if err != nil || json.Unmarshal(raw, &lease) != nil || lease.Aggregate == nil {
			t.Fatal("missing mixed lease", key)
		}
		page, err := ReadIcebergPage(ctx, &lease, 0, max(lease.GroupLimit, 1), FederatedSessionOptions{MemoryLimit: "256MB", Threads: 2})
		if want == nil {
			if page != nil || !errors.Is(err, client.ErrIcebergReadChanged) {
				t.Fatal("partial numeric groups")
			}
			continue
		}
		if err != nil || page.HasMore || !lease.Aggregate.MatchesApplied(page.AppliedKeys, page.AppliedMeasures) || !lease.Filter.MatchesApplied(page.AppliedGroups) || len(page.Query.Rows) != len(want) {
			t.Fatal("mixed page", key, err)
		}
		for i, row := range page.Query.Rows {
			got := make([]any, len(page.Query.Columns))
			for j, col := range page.Query.Columns {
				got[j] = row[col]
			}
			if len(row) != len(got) || !reflect.DeepEqual(got, want[i]) {
				t.Fatal("unexpected numeric row", key, i)
			}
		}
	}
}
