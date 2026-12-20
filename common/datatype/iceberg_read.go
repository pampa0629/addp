package datatype

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// FreezeIcebergFields keeps only the native identity and read-relevant facts,
// in source order. An incomplete schema cannot prove a wildcard read.
func FreezeIcebergFields(tableUUID string, source []FieldInfo) ([]IcebergReadField, bool) {
	fields := make([]IcebergReadField, 0, len(source))
	for _, field := range source {
		if field.Iceberg == nil {
			return nil, false
		}
		fields = append(fields, IcebergReadField{TableUUID: field.Iceberg.TableUUID, FieldID: field.Iceberg.FieldID,
			Name: field.Name, Type: field.Type, Nullable: field.Nullable})
	}
	if !ValidIcebergFields(tableUUID, fields, false) {
		return nil, false
	}
	return fields, true
}

// ValidIcebergFields rejects ambiguous inputs and results. Only an explicit
// selection may change output names.
func ValidIcebergFields(tableUUID string, fields []IcebergReadField, explicit bool) bool {
	if tableUUID == "" {
		return false
	}
	ids := make(map[int]bool, len(fields))
	names := make(map[string]bool, len(fields))
	outputs := make(map[string]bool, len(fields))
	for _, field := range fields {
		if field.TableUUID != tableUUID || field.FieldID <= 0 || ids[field.FieldID] || strings.TrimSpace(field.Name) == "" || strings.ContainsRune(field.Name, 0) || names[field.Name] ||
			!IsKnownFieldType(field.Type) || field.Type == FieldTypeUnknown {
			return false
		}
		label := field.Name
		if field.Alias != "" {
			label = field.Alias
			if !explicit || label == field.Name || strings.TrimSpace(label) == "" || strings.ContainsRune(label, 0) {
				return false
			}
		}
		if outputs[label] {
			return false
		}
		ids[field.FieldID], names[field.Name], outputs[label] = true, true, true
	}
	return len(fields) > 0
}

// IcebergFieldDigest binds the exact ordered read, independently of the
// order-insensitive Security snapshot and the stable DataItem Grant.
func IcebergFieldDigest(tableUUID string, fields []IcebergReadField) string {
	if !ValidIcebergFields(tableUUID, fields, false) {
		return ""
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}
