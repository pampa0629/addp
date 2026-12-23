package client

import (
	"math"
	"math/big"
	"testing"

	"github.com/addp/common/datatype"
)

func TestIntegerStatsExactText(t *testing.T) {
	for _, n := range []int64{1, 3, 524288, math.MaxInt64} {
		for _, v := range []int64{math.MinInt64, -1, 0, 1, 9007199254740993, math.MaxInt64} {
			total := big.NewInt(v)
			want := new(big.Rat).SetFrac(total, big.NewInt(n)).FloatString(18)
			if want == "-0.000000000000000000" {
				want = want[1:]
			}
			got := IcebergIntegerMean(total, n)
			coef, ok := IcebergCoefficient(got, 18)
			if got != want || !ok || !IcebergIntegerRange(datatype.FieldTypeBigInt, coef, 1e18) {
				t.Fatalf("%d/%d: %q want %q", v, n, got, want)
			}
		}
	}
	for _, text := range []string{"", "00", "-0", "-0.000000000000000000", "+1", "1.0", "1e18", "999999999999999999999999999999999999999", "0.0000000000000000000", " 1", "1."} {
		for _, scale := range []int{0, 18} {
			if _, ok := IcebergCoefficient(text, scale); ok {
				t.Fatal(text)
			}
		}
	}
	if IcebergIntegerRange(datatype.FieldTypeInt, big.NewInt(math.MaxInt32+1), 1) || IcebergIntegerRange(datatype.FieldTypeDecimal, big.NewInt(1), 1) {
		t.Fatal("invalid input range")
	}
}
