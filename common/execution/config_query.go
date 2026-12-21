package execution

import "gorm.io/gorm"

// WithConfigString matches only JSON strings at a module-defined dotted path.
// Check the type before extracting text: numbers, nulls and containers can
// have the same textual representation as a receipt ID or fingerprint.
func WithConfigString(db *gorm.DB, path string, values ...string) *gorm.DB {
	switch db.Dialector.Name() {
	case "postgres":
		return db.Where("jsonb_typeof(execution_config #> string_to_array(?, '.')) = 'string' AND execution_config #>> string_to_array(?, '.') IN ?", path, path, values)
	case "mysql":
		return db.Where("JSON_TYPE(JSON_EXTRACT(execution_config, ?)) = 'STRING' AND CAST(JSON_UNQUOTE(JSON_EXTRACT(execution_config, ?)) AS BINARY) IN ?", "$."+path, "$."+path, values)
	case "sqlite":
		return db.Where("json_type(execution_config, ?) = 'text' AND json_extract(execution_config, ?) IN ?", "$."+path, "$."+path, values)
	default:
		unsupported := db.Session(&gorm.Session{})
		unsupported.AddError(gorm.ErrNotImplemented)
		return unsupported
	}
}

// WithoutContinuousMetadataSQL is true only for a missing top-level marker.
// A present JSON null still identifies continuous metadata, just as in Go.
func WithoutContinuousMetadataSQL(db *gorm.DB) string {
	switch db.Dialector.Name() {
	case "postgres":
		return "NOT COALESCE(jsonb_exists(metadata, 'continuous'), false)"
	case "mysql":
		return "JSON_TYPE(JSON_EXTRACT(metadata, '$.continuous')) IS NULL"
	default:
		return "json_type(metadata, '$.continuous') IS NULL"
	}
}
