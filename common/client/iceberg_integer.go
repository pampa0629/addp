package client

import (
	"fmt"
	"math"
	"math/big"
	"strings"

	"github.com/addp/common/datatype"
)

// IcebergIntegerRange checks the exact signed sum for n non-null inputs.
// A snapshot bound of MaxInt64 guarantees even partial sums fit decimal(38,0).
func IcebergIntegerRange(kind datatype.FieldType, total *big.Int, n int64) bool {
	if n <= 0 || total == nil {
		return false
	}
	lo, hi := int64(math.MinInt64), int64(math.MaxInt64)
	switch kind {
	case datatype.FieldTypeInt:
		lo, hi = math.MinInt32, math.MaxInt32
	case datatype.FieldTypeBigInt:
	default:
		return false
	}
	count := big.NewInt(n)
	return total.Cmp(new(big.Int).Mul(count, big.NewInt(lo))) >= 0 && total.Cmp(new(big.Int).Mul(count, big.NewInt(hi))) <= 0
}

// IcebergIntegerMean rounds once, with ties away from zero.
func IcebergIntegerMean(total *big.Int, n int64) string {
	unit, count := big.NewInt(1e18), big.NewInt(n)
	q, r := new(big.Int), new(big.Int)
	q.QuoRem(q.Mul(q.Abs(total), unit), count, r)
	if r.Lsh(r, 1).Cmp(count) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	sign := ""
	if total.Sign() < 0 && q.Sign() != 0 {
		sign = "-"
	}
	q.QuoRem(q, unit, r)
	return fmt.Sprintf("%s%s.%018d", sign, q, r.Int64())
}

// IcebergCoefficient accepts only canonical decimal text, never JSON floats.
func IcebergCoefficient(text string, scale int) (*big.Int, bool) {
	if len(text) == 0 || len(text) > 40 || (scale != 0 && scale != 18) {
		return nil, false
	}
	magnitude := strings.TrimPrefix(text, "-")
	whole, fraction, dot := strings.Cut(magnitude, ".")
	if whole == "" || len(whole) > 1 && whole[0] == '0' || dot != (scale != 0) || len(fraction) != scale || len(whole)+scale > 38 {
		return nil, false
	}
	digits := whole + fraction
	for _, d := range digits {
		if d < '0' || d > '9' {
			return nil, false
		}
	}
	v, ok := new(big.Int).SetString(digits, 10)
	if !ok {
		return nil, false
	}
	if text[0] == '-' {
		if v.Sign() == 0 {
			return nil, false
		}
		v.Neg(v)
	}
	return v, true
}
