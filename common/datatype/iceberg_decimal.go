package datatype

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
)

// IcebergDecimal is part of the native source identity. Scale zero is explicit.
type IcebergDecimal struct {
	Precision int `json:"precision"`
	Scale     int `json:"scale"`
}

func (d IcebergDecimal) validFor(t FieldType) bool {
	if t != FieldTypeDecimal {
		return d == (IcebergDecimal{})
	}
	return d.Precision >= 1 && d.Precision <= 38 && d.Scale >= 0 && d.Scale <= d.Precision
}

func (d *IcebergDecimal) UnmarshalJSON(data []byte) error {
	var pair struct {
		Precision int  `json:"precision"`
		Scale     *int `json:"scale"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&pair) != nil || pair.Scale == nil {
		return errors.New("incomplete Iceberg decimal")
	}
	value := IcebergDecimal{pair.Precision, *pair.Scale}
	if !value.validFor(FieldTypeDecimal) {
		return errors.New("invalid Iceberg decimal")
	}
	*d = value
	return nil
}

var icebergDecimalType = regexp.MustCompile(`(?i)^decimal\(([1-9][0-9]?), *(0|[1-9][0-9]?)\)$`)

func ParseIcebergDecimal(native string) (IcebergDecimal, bool) {
	m := icebergDecimalType.FindStringSubmatch(native)
	if m == nil {
		return IcebergDecimal{}, false
	}
	p, _ := strconv.Atoi(m[1])
	s, _ := strconv.Atoi(m[2])
	d := IcebergDecimal{p, s}
	return d, d.validFor(FieldTypeDecimal)
}

// FieldInfo omits a zero scale on the wire. Require the native declaration
// as well, so a legacy schema with no numeric facts cannot attest scale zero.
func (f FieldInfo) IcebergDecimal() (IcebergDecimal, bool) {
	if f.Type != FieldTypeDecimal {
		return IcebergDecimal{}, true
	}
	d, ok := ParseIcebergDecimal(f.NativeType)
	return d, ok && d.Precision == f.Precision && d.Scale == f.Scale
}

func (f IcebergReadField) SourceInfo() FieldInfo {
	info := FieldInfo{Name: f.Name, Type: f.Type, Nullable: f.Nullable, Iceberg: &IcebergFieldIdentity{TableUUID: f.TableUUID, FieldID: f.FieldID}}
	if f.Type == FieldTypeDecimal {
		info.Precision, info.Scale = f.Decimal.Precision, f.Decimal.Scale
		info.NativeType = fmt.Sprintf("decimal(%d,%d)", info.Precision, info.Scale)
	}
	return info
}
