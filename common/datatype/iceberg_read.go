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
		decimal, ok := field.IcebergDecimal()
		if !ok {
			return nil, false
		}
		fields = append(fields, IcebergReadField{TableUUID: field.Iceberg.TableUUID, FieldID: field.Iceberg.FieldID,
			Decimal: decimal, Name: field.Name, Type: field.Type, Nullable: field.Nullable})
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
		if field.TableUUID != tableUUID || field.FieldID <= 0 || ids[field.FieldID] || strings.TrimSpace(field.Name) == "" || strings.ContainsRune(field.Name, 0) || names[strings.ToLower(field.Name)] ||
			!field.Decimal.validFor(field.Type) || !IsKnownFieldType(field.Type) || field.Type == FieldTypeUnknown {
			return false
		}
		label := field.Name
		if field.Alias != "" {
			label = field.Alias
			if !explicit || label == field.Name || strings.TrimSpace(label) == "" || strings.ContainsRune(label, 0) {
				return false
			}
		}
		if outputs[strings.ToLower(label)] {
			return false
		}
		ids[field.FieldID], names[strings.ToLower(field.Name)], outputs[strings.ToLower(label)] = true, true, true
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

// ResolveIcebergSelection maps an ordered selection onto a trusted schema.
// Only an unambiguous rename may follow the original ID. Reuse of the old
// name for a different field is never a rename.
func ResolveIcebergSelection(tableUUID string, source, selection []IcebergReadField, explicit bool) ([]IcebergReadField, bool) {
	if !ValidIcebergFields(tableUUID, source, false) || !ValidIcebergFields(tableUUID, selection, explicit) || (!explicit && len(source) != len(selection)) {
		return nil, false
	}
	byID := make(map[int]IcebergReadField, len(source))
	byName := make(map[string]int, len(source))
	for _, f := range source {
		byID[f.FieldID] = f
		byName[strings.ToLower(f.Name)] = f.FieldID
	}
	resolved := make([]IcebergReadField, len(selection))
	for i, want := range selection {
		f, ok := byID[want.FieldID]
		if !ok || (!explicit && source[i].FieldID != want.FieldID) || f.Type != want.Type || f.Decimal != want.Decimal || f.Nullable != want.Nullable {
			return nil, false
		}
		if id, exists := byName[strings.ToLower(want.Name)]; exists && id != want.FieldID {
			return nil, false
		}
		if want.Alias != f.Name {
			f.Alias = want.Alias
		}
		resolved[i] = f
	}
	if !ValidIcebergFields(tableUUID, resolved, explicit) {
		return nil, false
	}
	return resolved, true
}
