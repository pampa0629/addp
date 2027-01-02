package execution

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/addp/common/dataprotection"
	"github.com/addp/common/engine/plugin"
	commonquery "github.com/addp/common/query"
)

const FailureDiagnosticSchemaVersion = "addp.execution-failure/v3"

// FailureDiagnostic contains only controlled vocabulary, never runtime text.
// Owners choose the reason at the failing boundary. The shared UI owns the
// corresponding localized explanation and action. Optional SQL facts contain
// only provider-confirmed identifiers and an original-source location.
type FailureDiagnostic struct {
	SchemaVersion        string                          `json:"schema_version"`
	Stage                string                          `json:"stage"`
	Reason               string                          `json:"reason"`
	Operator             *plugin.WorkflowOperatorFailure `json:"operator,omitempty"`
	SQL                  *commonquery.ErrorContext       `json:"sql,omitempty"`
	Write                *plugin.TableWriteField         `json:"write,omitempty"`
	DelimitedHeader      *DelimitedHeaderFailure         `json:"delimited_header,omitempty"`
	TargetChangePossible *bool                           `json:"target_change_possible,omitempty"`
}

type DelimitedHeaderFailure struct {
	Column      int  `json:"column"`
	FirstColumn *int `json:"first_column,omitempty"`
}

var failureStages = map[string]bool{
	"validation": true, "authorization": true, "preparation": true,
	"execution": true, "result": true,
}

var failureReasons = map[string]bool{
	"configuration_missing": true, "configuration_invalid": true,
	"timeout_invalid": true, "result_limit_invalid": true,
	"source_reference_unavailable": true, "query_preparation_timeout": true,
	"query_template_invalid": true, "relation_binding_invalid": true,
	"trino_source_binding_stale": true,
	"trino_source_read_denied":   true, "trino_source_connection_failed": true, "trino_source_relation_unsupported": true,
	"authorization_invalid": true, "engine_unavailable": true, "engine_mismatch": true,
	"query_syntax_invalid": true, "column_not_found": true, "table_not_found": true,
	"type_mismatch": true, "permission_denied": true, "connection_failed": true,
	"ambiguous_column": true, "function_or_operator_not_found": true, "division_by_zero": true,
	"timeout": true, "cancelled": true, "resource_exhausted": true,
	"connection_acquisition_timeout": true, "sql_execution_timeout": true, "execution_budget_invalid": true,
	"query_failed": true, "result_invalid": true, "iceberg_query_unsupported": true, "iceberg_metadata_incomplete": true,
	"local_read_unsupported": true, "database_required": true, "data_protection_required": true,
	"protection_computed_output_unsupported": true, "protection_lineage_unverified": true,
	"protection_role_choice_unavailable": true, "protection_not_ready": true, "protection_expired": true, "protection_not_yet_valid": true,
	"protection_schema_mismatch": true, "protection_operation_unsupported": true,
	"json_invalid": true, "array_invalid": true, "bytes_invalid": true,
	"delimited_header_empty": true, "delimited_header_duplicate": true,
	"table_write_failed": true, "execution_failed": true, "scan_index_unconfirmed": true,
	"target_exists":                 true,
	"operator_match_fields_invalid": true, "operator_output_fields_invalid": true, "operator_group_fields_invalid": true, "operator_dissolve_fields_conflict": true, "operator_wkt_properties_invalid": true,
	"operator_input_overlap": true, "operator_reference_overlap": true,
	"operator_overlay_fields_conflict": true, "operator_endpoint_network_invalid": true, "operator_distance_limit_invalid": true, "operator_source_topology_invalid": true, "operator_trim_conflict": true,
	"operator_input_invalid": true, "operator_mask_invalid": true, "operator_reference_invalid": true, "operator_field_conflict": true,
	"operator_geometry_field_conflict": true, "operator_geometry_invalid": true, "operator_nonnegative_number_required": true, "operator_boolean_required": true, "operator_number_invalid": true, "operator_number_array_invalid": true,
	"operator_positive_integer_required": true, "operator_positive_number_required": true, "operator_enum_invalid": true,
	"operator_projected_crs_required": true, "operator_crs_mismatch": true, "operator_crs_invalid": true,
	"operator_raster_sample_band":                   true,
	"operator_raster_sample_geometry":               true,
	"operator_raster_sample_columns":                true,
	"operator_raster_sample_crs":                    true,
	"operator_raster_sample_grid":                   true,
	"operator_raster_sample_alpha":                  true,
	"operator_raster_sample_numeric":                true,
	"operator_raster_sample_method":                 true,
	"operator_raster_line_sample_method":            true,
	"operator_raster_line_sample_spacing":           true,
	"operator_raster_line_sample_gdf":               true,
	"operator_raster_line_sample_geometry":          true,
	"operator_raster_line_sample_columns":           true,
	"operator_raster_line_sample_id":                true,
	"operator_raster_line_sample_crs":               true,
	"operator_raster_line_sample_numeric":           true,
	"operator_raster_profile_unit":                  true,
	"operator_raster_profile_unit_conflict":         true,
	"operator_raster_profile_scale":                 true,
	"operator_raster_profile_complex":               true,
	"operator_raster_profile_numeric":               true,
	"operator_raster_idw_power":                     true,
	"operator_raster_idw_max_points":                true,
	"operator_raster_idw_point_counts":              true,
	"operator_raster_idw_min_points":                true,
	"operator_raster_idw_radius":                    true,
	"operator_raster_idw_gdf":                       true,
	"operator_raster_idw_field":                     true,
	"operator_raster_idw_geometry":                  true,
	"operator_raster_idw_duplicate":                 true,
	"operator_raster_idw_value":                     true,
	"operator_raster_idw_crs":                       true,
	"operator_raster_d8_length_code":                true,
	"operator_raster_d8_length_terminal":            true,
	"operator_raster_d8_length_outside":             true,
	"operator_raster_d8_length_invalid":             true,
	"operator_raster_d8_length_cycle":               true,
	"operator_raster_d8_length_band":                true,
	"operator_raster_d8_length_grid":                true,
	"operator_raster_idw_grid":                      true,
	"operator_raster_point_density_weight_field":    true,
	"operator_raster_point_density_weight":          true,
	"operator_raster_point_density_method":          true,
	"operator_raster_point_density_radius":          true,
	"operator_raster_point_density_gdf":             true,
	"operator_raster_point_density_geometry":        true,
	"operator_raster_point_density_crs":             true,
	"operator_raster_point_density_grid":            true,
	"operator_raster_line_density_weight_field":     true,
	"operator_raster_line_density_weight":           true,
	"operator_raster_line_density_method":           true,
	"operator_raster_line_density_radius":           true,
	"operator_raster_line_density_gdf":              true,
	"operator_raster_line_density_geometry":         true,
	"operator_raster_line_density_crs":              true,
	"operator_raster_line_density_grid":             true,
	"operator_vector_zonal_summary_crs_missing":     true,
	"operator_vector_zonal_summary_crs_invalid":     true,
	"operator_vector_zonal_summary_grid_missing":    true,
	"operator_vector_zonal_summary_grid":            true,
	"operator_vector_zonal_summary_gdf":             true,
	"operator_vector_zonal_summary_active_geometry": true,
	"operator_vector_zonal_summary_geometry":        true,
	"operator_vector_zonal_summary_band":            true,
	"operator_vector_zonal_summary_complex":         true,
	"operator_vector_zonal_summary_coverage":        true,
	"operator_vector_zonal_summary_prefix":          true,
	"operator_vector_zonal_summary_columns":         true,
	"operator_vector_zonal_summary_crs":             true,
	"operator_vector_zonal_summary_alpha":           true,
	"operator_vector_zonal_summary_percentiles":     true,
	"operator_vector_zonal_frequency_method":        true,
	"operator_vector_zonal_frequency_conflict":      true,
	"operator_vector_zonal_frequency_summary_id":    true,
	"operator_vector_zonal_frequency_id":            true,
	"operator_vector_zonal_frequency_geometry":      true,
	"operator_vector_zonal_frequency_coverage":      true,
	"operator_vector_zonal_frequency_prefix":        true,
	"operator_vector_zonal_frequency_columns":       true,
	"operator_vector_zonal_frequency_crs":           true,
	"operator_vector_zonal_frequency_grid":          true,
	"operator_vector_zonal_frequency_band":          true,
	"operator_vector_zonal_frequency_alpha":         true,
	"operator_vector_zonal_frequency_complex":       true,
	"operator_vector_zonal_frequency_classes":       true,
	"operator_vector_zonal_area_flag":               true,
	"operator_vector_zonal_area_stddev_flag":        true,
	"operator_vector_zonal_area_stddev_area":        true,
	"operator_vector_zonal_area_conflict":           true,
	"operator_vector_zonal_area_units":              true,
	"operator_vector_zonal_weight_pair":             true,
	"operator_vector_zonal_weight_percentile":       true,
	"operator_vector_zonal_weight_grid":             true,
	"operator_vector_zonal_weight_band":             true,
	"operator_vector_zonal_weight_complex":          true,
	"operator_vector_zonal_weight_alpha":            true,
	"operator_vector_zonal_weight_coverage":         true,
	"operator_vector_zonal_weight_negative":         true,
	"operator_vector_zonal_weight_stddev_flag":      true,
	"operator_vector_zonal_weight_stddev_weights":   true,
}

// ProtectionFailureReason is called only at a known protection boundary.
// Generic denial and untyped errors retain the generic protection reason.
func ProtectionFailureReason(cause error) string {
	for _, item := range []struct {
		cause  error
		reason string
	}{
		{dataprotection.ErrRoleOptionUnavailable, "protection_role_choice_unavailable"},
		{dataprotection.ErrRoleOptionIneligible, "protection_role_choice_unavailable"},
		{dataprotection.ErrComputedOutputUnsupported, "protection_computed_output_unsupported"},
		{dataprotection.ErrExpired, "protection_expired"},
		{dataprotection.ErrNotYetValid, "protection_not_yet_valid"},
		{dataprotection.ErrNotReady, "protection_not_ready"},
		{dataprotection.ErrSchemaMismatch, "protection_schema_mismatch"},
		{dataprotection.ErrLineageUnverified, "protection_lineage_unverified"},
		{plugin.ErrQueryReadSetUnresolved, "protection_lineage_unverified"},
		{plugin.ErrQueryOutputLineageUnresolved, "protection_lineage_unverified"},
		{dataprotection.ErrOperationUnsupported, "protection_operation_unsupported"},
		{plugin.ErrQueryOutputTransformUnsupported, "protection_operation_unsupported"},
	} {
		if errors.Is(cause, item.cause) {
			return item.reason
		}
	}
	return "data_protection_required"
}

func NewFailureDiagnostic(stage, reason string) *FailureDiagnostic {
	if !failureStages[stage] || !failureReasons[reason] {
		return nil
	}
	return &FailureDiagnostic{SchemaVersion: FailureDiagnosticSchemaVersion, Stage: stage, Reason: reason}
}

func WithSQLFailureContext(diagnostic *FailureDiagnostic, context *commonquery.ErrorContext) *FailureDiagnostic {
	if diagnostic == nil || context == nil {
		return diagnostic
	}
	copy := *diagnostic
	copy.SQL = context.Clone()
	copy.SQL.SourceDigest, copy.SQL.Offset = "", nil
	if !validSQLFailureContext(&copy) {
		return diagnostic
	}
	return &copy
}

func validSQLFailureContext(diagnostic *FailureDiagnostic) bool {
	context := diagnostic.SQL
	if context == nil {
		return true
	}
	if !context.Valid() {
		return false
	}
	allowed := map[string]string{"table_not_found": "table", "column_not_found": "column", "ambiguous_column": "column", "function_or_operator_not_found": "function|operator", "query_syntax_invalid": "", "type_mismatch": "", "division_by_zero": ""}
	kind, ok := allowed[diagnostic.Reason]
	if !ok {
		return false
	}
	if context.Object != nil && context.Object.Kind != kind && !(kind == "function|operator" && (context.Object.Kind == "function" || context.Object.Kind == "operator")) {
		return false
	}
	return true
}

func validWriteFailureContext(diagnostic *FailureDiagnostic) bool {
	if diagnostic.TargetChangePossible != nil && (!*diagnostic.TargetChangePossible ||
		(diagnostic.Stage != "preparation" && diagnostic.Stage != "execution" && diagnostic.Stage != "result")) {
		return false
	}
	return diagnostic.Write == nil || diagnostic.SQL == nil && diagnostic.Stage == "execution" &&
		diagnostic.Write.Valid(plugin.TableWriteErrorCode(diagnostic.Reason))
}

func validDelimitedHeaderFailure(diagnostic *FailureDiagnostic) bool {
	header := diagnostic.DelimitedHeader
	switch diagnostic.Reason {
	case "delimited_header_empty":
		return diagnostic.Stage == "execution" && header != nil && header.Column > 0 && header.FirstColumn == nil
	case "delimited_header_duplicate":
		return diagnostic.Stage == "execution" && header != nil && header.FirstColumn != nil &&
			*header.FirstColumn > 0 && *header.FirstColumn < header.Column
	default:
		return header == nil
	}
}

func projectFailureDiagnostic(value interface{}) *FailureDiagnostic {
	payload, err := json.Marshal(value)
	if err != nil || len(payload) > 2048 {
		return nil
	}
	var diagnostic FailureDiagnostic
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&diagnostic) != nil || diagnostic.SchemaVersion != FailureDiagnosticSchemaVersion {
		return nil
	}
	if NewFailureDiagnostic(diagnostic.Stage, diagnostic.Reason) == nil || !validSQLFailureContext(&diagnostic) || !validWriteFailureContext(&diagnostic) || !validOperatorFailureContext(&diagnostic) || !validDelimitedHeaderFailure(&diagnostic) {
		return nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(payload, &fields) != nil {
		return nil
	}
	if diagnostic.Operator != nil && plugin.ParseWorkflowInputDiagnostic(map[string]interface{}{
		"schema_version": diagnostic.SchemaVersion, "stage": diagnostic.Stage, "reason": diagnostic.Reason, "operator": fields["operator"],
	}) == nil {
		return nil
	}
	for _, name := range []string{"sql", "write", "target_change_possible", "operator", "delimited_header"} {
		if value, ok := fields[name]; ok && bytes.Equal(value, []byte("null")) {
			return nil
		}
	}
	if diagnostic.DelimitedHeader != nil && diagnostic.DelimitedHeader.FirstColumn == nil {
		var headerFields map[string]json.RawMessage
		if json.Unmarshal(fields["delimited_header"], &headerFields) != nil || headerFields["first_column"] != nil {
			return nil
		}
	}
	return &diagnostic
}

func validOperatorFailureContext(d *FailureDiagnostic) bool {
	if len(d.Reason) >= 9 && d.Reason[:9] == "operator_" {
		return d.Stage == "execution" && d.SQL == nil && d.Write == nil && d.Operator.Valid(d.Reason)
	}
	return d.Operator == nil
}
