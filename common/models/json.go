package models

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// JSONMap is a custom JSON type for GORM that stores map[string]interface{} as JSONB in PostgreSQL
// This type is shared across all modules to ensure consistent JSON handling
type JSONMap map[string]interface{}

// Value implements driver.Valuer interface for database serialization
func (m JSONMap) Value() (driver.Value, error) {
	if m == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(m)
}

// Scan replaces the entire value, including when a destination is reused.
func (m *JSONMap) Scan(value any) error {
	if value == nil {
		*m = JSONMap{}
		return nil
	}
	data, err := scanJSONObject(value)
	if err == nil {
		*m = data
	}
	return err
}

func scanJSONObject(value any) (map[string]any, error) {
	var r io.Reader
	switch v := value.(type) {
	case []byte:
		r = bytes.NewReader(v)
	case string:
		r = strings.NewReader(v)
	default:
		return nil, fmt.Errorf("cannot scan JSON object from %T", value)
	}
	decoder := json.NewDecoder(r)
	decoder.UseNumber()
	var data map[string]any
	if err := decoder.Decode(&data); err != nil {
		return nil, fmt.Errorf("cannot decode stored JSON object: %w", err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("trailing content after stored JSON object")
	}
	storedJSONValue(data)
	return data, nil
}

// Untyped consumers expect float64. Keep a JSON number when conversion would
// change the value on a read/write cycle, including inside arrays and objects.
func storedJSONValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			v[key] = storedJSONValue(item)
		}
	case []any:
		for i, item := range v {
			v[i] = storedJSONValue(item)
		}
	case json.Number:
		n, err := v.Float64()
		if err != nil || math.Abs(n) >= 1<<53 {
			return v
		}
		text := strconv.FormatFloat(n, 'g', -1, 64)
		if text == v.String() {
			return n
		}
		// Exponent notation and insignificant trailing zeros may differ.
		original, ok := new(big.Rat).SetString(v.String())
		canonical, valid := new(big.Rat).SetString(text)
		if ok && valid && original.Cmp(canonical) == 0 {
			return n
		}
	}
	return value
}

// Get retrieves a value by key with optional default
func (m JSONMap) Get(key string, defaultValue interface{}) interface{} {
	if val, ok := m[key]; ok {
		return val
	}
	return defaultValue
}

// GetString retrieves a string value by key
func (m JSONMap) GetString(key string) (string, bool) {
	if val, ok := m[key]; ok {
		if str, ok := val.(string); ok {
			return str, true
		}
	}
	return "", false
}

// GetInt retrieves an int value by key
func (m JSONMap) GetInt(key string) (int, bool) {
	if val, ok := m[key]; ok {
		switch v := val.(type) {
		case int:
			return v, true
		case json.Number:
			n, err := strconv.ParseInt(v.String(), 10, strconv.IntSize)
			if err != nil {
				return 0, false
			}
			return int(n), true
		case float64:
			if math.Trunc(v) != v || math.Abs(v) >= 1<<53 || float64(int(v)) != v {
				return 0, false
			}
			return int(v), true
		case int64:
			return int(v), true
		}
	}
	return 0, false
}

// GetBool retrieves a bool value by key
func (m JSONMap) GetBool(key string) (bool, bool) {
	if val, ok := m[key]; ok {
		if b, ok := val.(bool); ok {
			return b, true
		}
	}
	return false, false
}

// Set sets a value by key
func (m JSONMap) Set(key string, value interface{}) {
	m[key] = value
}

// Delete removes a key from the map
func (m JSONMap) Delete(key string) {
	delete(m, key)
}

// Clone creates a deep copy of the JSONMap
func (m JSONMap) Clone() JSONMap {
	if m == nil {
		return nil
	}
	clone := make(JSONMap, len(m))
	for k, v := range m {
		clone[k] = cloneValue(v)
	}
	return clone
}

// cloneValue recursively clones nested map/slice values
func cloneValue(value interface{}) interface{} {
	switch v := value.(type) {
	case map[string]interface{}:
		clone := make(map[string]interface{}, len(v))
		for k, val := range v {
			clone[k] = cloneValue(val)
		}
		return clone
	case []interface{}:
		clone := make([]interface{}, len(v))
		for i, val := range v {
			clone[i] = cloneValue(val)
		}
		return clone
	default:
		return v
	}
}

// MergeWith merges another JSONMap into this one (overwrites existing keys)
func (m JSONMap) MergeWith(other JSONMap) {
	for k, v := range other {
		m[k] = v
	}
}

// MergePreserving merges another JSONMap but preserves existing keys
func (m JSONMap) MergePreserving(other JSONMap, sensitiveKeys []string) {
	for k, v := range other {
		// Skip if key exists and is in sensitive keys list
		if _, exists := m[k]; exists {
			skip := false
			for _, sensitive := range sensitiveKeys {
				if k == sensitive {
					skip = true
					break
				}
			}
			if skip {
				continue
			}
		}
		m[k] = v
	}
}
