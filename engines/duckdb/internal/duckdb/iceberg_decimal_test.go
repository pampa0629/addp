package duckdb

import (
	"context"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"testing"

	"github.com/addp/common/client"
)

// Native Decimal GROUP BY prototype over the pinned table. The product
// Develop entry remains closed, while the isolated lease exercises the same
// frozen field identities and Decimal capability used by both runtimes.
func testIcebergDecimalStats(t *testing.T, ctx context.Context, dir string) {
	var lease client.IcebergRuntimeRead
	raw, err := os.ReadFile(filepath.Join(dir, "decimal-lease.json"))
	if err != nil || json.Unmarshal(raw, &lease) != nil || lease.Aggregate != nil {
		t.Fatal("missing decimal detail lease")
	}
	opts := FederatedSessionOptions{MemoryLimit: "256MB", Threads: 2}
	page, err := ReadIcebergPage(ctx, &lease, 0, 6, opts)
	if err != nil || page.HasMore || len(page.Query.Rows) != 6 || page.Version != lease.Version {
		t.Fatal("decimal page", err)
	}
	for _, key := range []string{"precision", "scale"} {
		field := &lease.FieldSelection[1]
		original := field.Decimal
		if key == "precision" {
			field.Decimal.Precision++
		} else {
			field.Decimal.Scale++
		}
		if _, err := ReadIcebergPage(ctx, &lease, 0, 6, opts); err != client.ErrIcebergReadChanged {
			t.Fatal("decimal drift", key, err)
		}
		field.Decimal = original
	}
	db, conn, err := openQueryConnection(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	defer conn.Close()
	if err := configureFederatedSession(ctx, conn, opts); err != nil {
		t.Fatal(err)
	}
	if err := mountIcebergReadLease(ctx, conn, &lease); err != nil {
		t.Fatal(err)
	}
	var metadata []byte
	loc := lease.Version.MetadataLocation
	if err := conn.QueryRowContext(ctx, "SELECT content FROM read_blob(?)", loc).Scan(&metadata); err != nil {
		t.Fatal(err)
	}
	if n, err := snapshotUpper(ctx, conn, &lease, metadata); err != nil || n != 6 {
		t.Fatal("decimal bound", n, err)
	}
	const terms = `SUM(CAST(amount AS DECIMAL(38,2))) AS a, count(amount) AS na,
 SUM(CAST(whole AS DECIMAL(38,0))) AS w,count(whole) AS nw,
 SUM(CAST(tiny AS DECIMAL(38,18))) AS t,count(tiny) AS nt FROM iceberg_scan(?)`
	result, err := ExecuteQuery(ctx, conn, "SELECT kind,"+terms+" GROUP BY kind", loc)
	if err != nil || len(result.Rows) != 4 {
		t.Fatal("decimal groups", err)
	}
	empty, err := ExecuteQuery(ctx, conn, "SELECT 'empty' AS kind,"+terms+" WHERE kind='later'", loc)
	if err != nil || len(empty.Rows) != 1 {
		t.Fatal("decimal empty", err)
	}
	rows := append(result.Rows, empty.Rows...)
	for i, tc := range []struct {
		name     string
		scale    int
		sum, avg string
	}{
		{"a", 2, "2.03", "1.015000000000000000"},
		{"w", 0, "19999999999999999998", "9999999999999999999.000000000000000000"},
		{"t", 18, "0.000000000000000001", "0.000000000000000001"},
	} {
		name, scale := tc.name, tc.scale
		field := result.Fields[1+i*2]
		if field.Precision != 38 || field.Scale != scale {
			t.Fatal("lost decimal descriptor")
		}
		for _, row := range rows {
			key := row["kind"]
			n, validCount := row["n"+name].(int64)
			if !validCount {
				t.Fatal("missing count")
			}
			if key == "nulls" || key == "empty" || key == nil {
				if row[name] != nil || n != int64(0) {
					t.Fatal("expected NULL")
				}
				continue
			}
			total, ok := row[name].(exactDecimal)
			if !ok || n != int64(2) || (key != "plus" && key != "minus") {
				t.Fatal("invalid decimal accumulator")
			}
			sign := ""
			if key == "minus" {
				sign = "-"
			}
			sum := new(big.Rat).SetFrac(total.Value, new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale)), nil))
			if sum.FloatString(scale) != sign+tc.sum ||
				sum.Quo(sum, big.NewRat(n, 1)).FloatString(18) != sign+tc.avg {
				t.Fatal("decimal precision mismatch", key, name)
			}
		}
	}
	var groupLease client.IcebergRuntimeRead
	groupRaw, err := os.ReadFile(filepath.Join(dir, "decimal-group-lease.json"))
	if err != nil || json.Unmarshal(groupRaw, &groupLease) != nil || groupLease.Aggregate == nil {
		t.Fatal("missing decimal group lease")
	}
	if groupLease.Aggregate.DecimalStats != client.IcebergDecimalStatsV1 || len(groupLease.Aggregate.Keys) != 1 || groupLease.Aggregate.Keys[0].FieldID != 1 {
		t.Fatal("decimal group identity or capability")
	}
	groupPage, err := ReadIcebergPage(ctx, &groupLease, 0, groupLease.GroupLimit, opts)
	if err != nil || groupPage.HasMore || len(groupPage.Query.Rows) != 4 || !groupLease.Aggregate.MatchesApplied(groupPage.AppliedKeys, groupPage.AppliedMeasures) {
		t.Fatal("decimal group page", err)
	}
	expected := []struct {
		key         any
		total, mean any
	}{
		{"minus", "-2.03", "-1.015000000000000000"},
		{"nulls", nil, nil},
		{"plus", "2.03", "1.015000000000000000"},
		{nil, nil, nil},
	}
	for i, want := range expected {
		row := groupPage.Query.Rows[i]
		if row["kind"] != want.key || row["total"] != want.total || row["mean"] != want.mean {
			t.Fatalf("decimal group row %d: %#v", i, row)
		}
	}
}
