package format

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/addp/common/datatype"
)

// ParseRecordInteger leaves fractional and exponential notation to the format's numeric parser.
func ParseRecordInteger(s string) (any, bool) {
	if s == "" {
		return nil, false
	}
	digits := s
	if s[0] == '-' || s[0] == '+' {
		digits = s[1:]
	}
	if digits == "" || digits[0] < '0' || digits[0] > '9' {
		return nil, false
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, true
	}
	for i := range len(digits) {
		if digits[i] < '0' || digits[i] > '9' {
			return nil, false
		}
	}
	digits = strings.TrimLeft(digits, "0")
	if digits == "" {
		return int64(0), true
	}
	if s[0] == '-' {
		digits = "-" + digits
	}
	return json.Number(digits), true
}

// RecordIntegerColumn tracks the facts that sample-based inference cannot safely establish.
type RecordIntegerColumn struct {
	precision int
	bigint    bool
	other     bool
}

func (c *RecordIntegerColumn) Observe(value any) error {
	switch v := value.(type) {
	case nil:
	case int64:
		if v < math.MinInt32 || v > math.MaxInt32 {
			c.bigint = true
		}
	case json.Number:
		digits := len(strings.TrimPrefix(string(v), "-"))
		if digits > 38 {
			return NewDefinitiveParseError(errors.New("integer exceeds the 38-digit decimal precision limit"))
		}
		c.precision = max(c.precision, digits)
	default:
		c.other = true
	}
	if c.precision != 0 && c.other {
		return NewDefinitiveParseError(errors.New("exact integer column contains a non-integer value"))
	}
	return nil
}

func (c RecordIntegerColumn) Apply(field *datatype.FieldInfo) {
	if c.precision > 0 {
		field.Type = datatype.FieldTypeDecimal
		field.Precision = c.precision
		field.Scale = 0
	} else if c.bigint && (!c.other || field.Type == datatype.FieldTypeInt) {
		field.Type = datatype.FieldTypeBigInt
	}
}

// IntegerMetadataNeedsRefresh reports when scanned metadata would narrow an observed integer.
func IntegerMetadataNeedsRefresh(observed, declared datatype.FieldInfo) bool {
	switch observed.Type {
	case datatype.FieldTypeDecimal:
		return observed.Scale == 0 && (declared.Type != datatype.FieldTypeDecimal || declared.Scale != 0 || declared.Precision < observed.Precision)
	case datatype.FieldTypeBigInt:
		return declared.Type == datatype.FieldTypeInt
	}
	return false
}

func UsesTextIntegerInference(ft FormatType) bool {
	return ft == FormatCSV || ft == FormatTSV || ft == FormatJSON || ft == FormatGeoJSON
}
