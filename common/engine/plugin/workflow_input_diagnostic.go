package plugin

import (
	"bytes"
	"encoding/json"
)

// WorkflowOperatorFailure contains only fixed contract names and a definition
// position. It never carries user-defined node IDs, column names or values.
type WorkflowOperatorFailure struct {
	NodeIndex  int    `json:"node_index"`
	OperatorID string `json:"operator_id"`
	Parameter  string `json:"parameter,omitempty"`
	Field      string `json:"field,omitempty"`
}

type WorkflowInputDiagnostic struct {
	SchemaVersion string                   `json:"schema_version"`
	Stage         string                   `json:"stage"`
	Reason        string                   `json:"reason"`
	Operator      *WorkflowOperatorFailure `json:"operator"`
}

func (o *WorkflowOperatorFailure) Valid(reason string) bool {
	if o == nil || o.NodeIndex < 1 || o.NodeIndex > 65535 {
		return false
	}
	parameter, field, ok := "", "", false
	switch o.OperatorID {
	case "merge_line_chains":
		switch reason {
		case "operator_input_invalid", "operator_endpoint_network_invalid":
			parameter, ok = "input_gdf", true
		case "operator_crs_invalid":
			ok = true
		case "operator_match_fields_invalid":
			parameter, ok = "match_fields", true
		case "operator_field_conflict":
			switch o.Field {
			case "chain_id", "member_count", "member_no", "source_part_no", "is_reversed":
				parameter, field, ok = "input_gdf", o.Field, true
			}
		}

	case "group_polygon_components", "group_line_components", "normalize_line_network":
		switch reason {
		case "operator_input_overlap":
			parameter, ok = "input_gdf", o.OperatorID == "group_polygon_components"
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_crs_invalid":
			ok = true
		case "operator_field_conflict":
			switch o.Field {
			case "source_id":
				parameter, field, ok = "input_gdf", o.Field, true
			case "part_no", "component_id":
				parameter, field, ok = "input_gdf", o.Field, (o.OperatorID == "group_line_components" || o.OperatorID == "group_polygon_components")
			case "edge_id", "occurrence_count", "source_part_no", "source_segment_no", "piece_no", "is_reversed":
				parameter, field, ok = "input_gdf", o.Field, o.OperatorID == "normalize_line_network"
			}
		}

	case "split_line_intersections":
		switch reason {
		case "operator_input_invalid", "operator_input_overlap", "operator_source_topology_invalid":
			parameter, ok = "input_gdf", true
		case "operator_crs_invalid":
			ok = true
		case "operator_enum_invalid":
			parameter, ok = "scope", true
		case "operator_field_conflict":
			switch o.Field {
			case "source_id", "part_no", "segment_no":
				parameter, field, ok = "input_gdf", o.Field, true
			}
		}

	case "check_line_overlap", "check_line_self_overlap", "check_line_intersection", "check_line_self_intersection", "check_dangling_points", "check_polygon_overlap", "check_polygon_gap", "check_polygon_adjacency":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_input_overlap":
			parameter, ok = "input_gdf", o.OperatorID == "check_polygon_adjacency"
		case "operator_mask_invalid":
			parameter, ok = "coverage_gdf", o.OperatorID == "check_polygon_gap"
		case "operator_crs_invalid":
			ok = true
		}

	case "snap_line_endpoints", "extend_line_endpoints":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_reference_invalid":
			parameter, ok = "reference_gdf", true
		case "operator_crs_invalid":
			ok = true
		case "operator_positive_number_required":
			parameter, ok = "tolerance", o.OperatorID == "snap_line_endpoints"
		case "operator_distance_limit_invalid":
			parameter, ok = "max_distance", o.OperatorID == "extend_line_endpoints"
		}

	case "polygonize":
		parameter, ok = "input_gdf", reason == "operator_input_invalid"

	case "snap_geometry":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_reference_invalid":
			parameter, ok = "reference_gdf", true
		case "operator_crs_invalid":
			ok = true
		case "operator_nonnegative_number_required":
			parameter, ok = "tolerance", true
		}

	case "check_geometry", "repair_geometry":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_output_fields_invalid":
			ok = o.OperatorID == "check_geometry"
		}

	case "extract_vertices":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_crs_invalid":
			ok = true
		case "operator_field_conflict":
			switch o.Field {
			case "source_id", "part_no", "ring_no", "vertex_no", "vertex_id":
				parameter, field, ok = "input_gdf", o.Field, true
			}
		}

	case "split_multipart":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_crs_invalid":
			ok = true
		case "operator_field_conflict":
			switch o.Field {
			case "source_id", "part_no":
				parameter, field, ok = "input_gdf", o.Field, true
			}
		}

	case "get_bounds":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_crs_invalid":
			ok = true
		case "operator_geometry_field_conflict":
			switch o.Field {
			case "minx", "miny", "maxx", "maxy":
				parameter, field, ok = "input_gdf", o.Field, true
			}
		}

	case "get_area", "get_length", "split_by_area":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_crs_invalid":
			ok = true
		case "operator_geometry_field_conflict":
			parameter, field, ok = "input_gdf", "area", true
			if o.OperatorID == "get_length" {
				field = "length"
			}
		case "operator_nonnegative_number_required":
			if o.OperatorID == "split_by_area" {
				parameter, ok = "threshold", true
			}
		}

	case "envelope", "representative_point", "centroid", "convex_hull", "minimum_rotated_rectangle":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_crs_invalid":
			ok = true
		}

	case "simplify":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_crs_invalid":
			ok = true
		case "operator_nonnegative_number_required":
			parameter, ok = "tolerance", true
		case "operator_boolean_required":
			parameter, ok = "preserve_topology", true
		}

	case "buffer":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_crs_invalid":
			ok = true
		case "operator_number_invalid":
			parameter, ok = "distance", true
		case "operator_positive_integer_required":
			parameter, ok = "resolution", true
		}
	case "contains", "intersects":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_reference_invalid":
			parameter, ok = "gdf_b", true
		case "operator_crs_invalid":
			ok = true
		}
	case "dissolve":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_group_fields_invalid":
			parameter, ok = "group_fields", true
		case "operator_crs_invalid", "operator_dissolve_fields_conflict":
			ok = true
		}
	case "union":
		switch reason {
		case "operator_input_invalid", "operator_input_overlap":
			parameter, ok = "input_gdf", true
		case "operator_reference_invalid", "operator_reference_overlap":
			parameter, ok = "gdf_b", true
		case "operator_crs_invalid", "operator_overlay_fields_conflict":
			ok = true
		}
	case "clip", "voronoi":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_mask_invalid":
			parameter, ok = "mask_gdf", true
		case "operator_crs_invalid":
			ok = true
		}
	case "difference":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_mask_invalid":
			parameter, ok = "gdf_b", true
		case "operator_crs_invalid":
			ok = true
		}
	case "intersection":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_reference_invalid":
			parameter, ok = "gdf_b", true
		case "operator_crs_invalid", "operator_overlay_fields_conflict":
			ok = true
		}
	case "extract_line_nodes":
		switch reason {
		case "operator_input_invalid", "operator_endpoint_network_invalid":
			parameter, ok = "input_gdf", true
		case "operator_projected_crs_required":
			ok = true
		case "operator_field_conflict":
			parameter = "input_gdf"
			switch o.Field {
			case "node_id", "degree", "source_id", "source_part_no", "end":
				field, ok = o.Field, true
			}
		}
	case "trim_line_endpoints":
		switch reason {
		case "operator_distance_limit_invalid":
			parameter, ok = "max_distance", true
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_reference_invalid":
			parameter, ok = "reference_gdf", true
		case "operator_crs_invalid":
			parameter, ok = "", true
		case "operator_source_topology_invalid":
			parameter, ok = "input_gdf", true
		case "operator_trim_conflict":
			parameter, ok = "", true
		}

	case "load_from_wkt":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "wkt_list", true
		case "operator_wkt_properties_invalid":
			parameter, ok = "properties", true
		case "operator_field_conflict":
			parameter, field, ok = "properties", "geometry", true
		case "operator_crs_invalid":
			parameter, ok = "crs", true
		}

	case "export_to_wkt":
		if reason == "operator_input_invalid" {
			parameter, ok = "input_gdf", true
		}

	case "filter_by_geometry_type", "drop_null_geometry":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_enum_invalid":
			parameter, ok = "geom_type", o.OperatorID == "filter_by_geometry_type"
		}

	case "vector_reproject":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_crs_invalid", "operator_crs_mismatch":
			ok = true
		}

	case "raster_sample_points":
		switch reason {
		case "operator_raster_sample_band":
			parameter, ok = "band", true
		case "operator_raster_sample_geometry":
			parameter, ok = "input_gdf", true
		case "operator_raster_sample_columns":
			parameter, ok = "input_gdf", true
		case "operator_raster_sample_crs":
			parameter, ok = "", true
		case "operator_raster_sample_grid":
			parameter, ok = "input_raster", true
		case "operator_raster_sample_alpha":
			parameter, ok = "band", true
		case "operator_raster_sample_numeric":
			parameter, ok = "input_raster", true
		case "operator_raster_sample_method":
			parameter, ok = "method", true
		}

	case "raster_sample_lines", "raster_elevation_profile":
		switch reason {
		case "operator_raster_profile_unit", "operator_raster_profile_unit_conflict":
			parameter, ok = "elevation_unit", o.OperatorID == "raster_elevation_profile"
		case "operator_raster_profile_scale", "operator_raster_profile_complex", "operator_raster_profile_numeric":
			parameter, ok = "input_raster", o.OperatorID == "raster_elevation_profile"
		case "operator_raster_sample_band", "operator_raster_sample_alpha":
			parameter, ok = "band", true
		case "operator_raster_sample_grid", "operator_raster_sample_numeric":
			parameter, ok = "input_raster", true
		case "operator_raster_line_sample_method":
			parameter, ok = "method", true
		case "operator_raster_line_sample_spacing":
			parameter, ok = "spacing_metres", true
		case "operator_raster_line_sample_gdf", "operator_raster_line_sample_geometry", "operator_raster_line_sample_columns":
			parameter, ok = "input_gdf", true
		case "operator_raster_line_sample_id":
			parameter, ok = "id_field", true
		case "operator_raster_line_sample_crs", "operator_raster_line_sample_numeric":
			ok = true
		}

	case "raster_flow_length_d8":
		switch reason {
		case "operator_raster_d8_length_band":
			parameter, ok = "band", true
		case "operator_raster_d8_length_code", "operator_raster_d8_length_terminal",
			"operator_raster_d8_length_outside", "operator_raster_d8_length_invalid",
			"operator_raster_d8_length_cycle", "operator_raster_d8_length_grid":
			parameter, ok = "input_raster", true
		}

	case "raster_interpolate_idw":
		switch reason {
		case "operator_raster_idw_power":
			parameter, ok = "power", true
		case "operator_raster_idw_max_points":
			parameter, ok = "max_points", true
		case "operator_raster_idw_point_counts",
			"operator_raster_idw_crs":
			ok = true
		case "operator_raster_idw_min_points":
			parameter, ok = "min_points", true
		case "operator_raster_idw_radius":
			parameter, ok = "radius_metres", true
		case "operator_raster_idw_gdf",
			"operator_raster_idw_geometry",
			"operator_raster_idw_duplicate",
			"operator_raster_idw_value":
			parameter, ok = "input_gdf", true
		case "operator_raster_idw_field":
			parameter, ok = "field", true
		case "operator_raster_idw_grid":
			parameter, ok = "reference_raster", true
		}

	case "raster_point_density":
		switch reason {
		case "operator_raster_point_density_weight_field":
			parameter, ok = "weight_field", true
		case "operator_raster_point_density_weight",
			"operator_raster_point_density_gdf",
			"operator_raster_point_density_geometry":
			parameter, ok = "input_gdf", true
		case "operator_raster_point_density_method":
			parameter, ok = "method", true
		case "operator_raster_point_density_radius":
			parameter, ok = "radius_metres", true
		case "operator_raster_point_density_crs":
			ok = true
		case "operator_raster_point_density_grid":
			parameter, ok = "reference_raster", true
		}

	case "raster_line_density":
		switch reason {
		case "operator_raster_line_density_weight_field":
			parameter, ok = "weight_field", true
		case "operator_raster_line_density_weight",
			"operator_raster_line_density_gdf",
			"operator_raster_line_density_geometry":
			parameter, ok = "input_gdf", true
		case "operator_raster_line_density_method":
			parameter, ok = "method", true
		case "operator_raster_line_density_radius":
			parameter, ok = "radius_metres", true
		case "operator_raster_line_density_crs":
			ok = true
		case "operator_raster_line_density_grid":
			parameter, ok = "reference_raster", true
		}

	case "raster_vector_zonal_statistics":
		switch reason {
		case "operator_vector_zonal_summary_crs_missing",
			"operator_vector_zonal_summary_grid_missing",
			"operator_vector_zonal_summary_grid",
			"operator_vector_zonal_frequency_grid",
			"operator_vector_zonal_frequency_classes",
			"operator_vector_zonal_area_units":
			parameter, ok = "input_raster", true
		case "operator_vector_zonal_summary_crs_invalid",
			"operator_vector_zonal_summary_crs",
			"operator_vector_zonal_frequency_conflict",
			"operator_vector_zonal_frequency_crs",
			"operator_vector_zonal_area_conflict",
			"operator_vector_zonal_weight_pair",
			"operator_vector_zonal_weight_percentile":
			ok = true
		case "operator_vector_zonal_summary_gdf",
			"operator_vector_zonal_summary_active_geometry",
			"operator_vector_zonal_summary_geometry",
			"operator_vector_zonal_summary_columns",
			"operator_vector_zonal_frequency_geometry",
			"operator_vector_zonal_frequency_columns":
			parameter, ok = "input_gdf", true
		case "operator_vector_zonal_summary_band",
			"operator_vector_zonal_summary_complex",
			"operator_vector_zonal_summary_alpha",
			"operator_vector_zonal_frequency_band",
			"operator_vector_zonal_frequency_alpha",
			"operator_vector_zonal_frequency_complex":
			parameter, ok = "band", true
		case "operator_vector_zonal_summary_coverage",
			"operator_vector_zonal_frequency_coverage":
			parameter, ok = "all_touched", true
		case "operator_vector_zonal_summary_prefix",
			"operator_vector_zonal_frequency_prefix":
			parameter, ok = "field_prefix", true
		case "operator_vector_zonal_summary_percentiles":
			parameter, ok = "percentiles", true
		case "operator_vector_zonal_frequency_method":
			parameter, ok = "method", true
		case "operator_vector_zonal_frequency_summary_id",
			"operator_vector_zonal_frequency_id":
			parameter, ok = "id_field", true
		case "operator_vector_zonal_area_flag":
			parameter, ok = "include_area_weighted", true
		case "operator_vector_zonal_area_stddev_flag",
			"operator_vector_zonal_area_stddev_area":
			parameter, ok = "include_area_weighted_stddev", true
		case "operator_vector_zonal_weight_grid",
			"operator_vector_zonal_weight_coverage",
			"operator_vector_zonal_weight_negative":
			parameter, ok = "weights_raster", true
		case "operator_vector_zonal_weight_band",
			"operator_vector_zonal_weight_complex",
			"operator_vector_zonal_weight_alpha":
			parameter, ok = "weights_band", true
		case "operator_vector_zonal_weight_stddev_flag",
			"operator_vector_zonal_weight_stddev_weights":
			parameter, ok = "include_weighted_stddev", true
		}

	case "extract_polygon_rings":
		parameter = "input_gdf"
		switch reason {
		case "operator_input_invalid", "operator_geometry_invalid":
			ok = true
		case "operator_field_conflict":
			switch o.Field {
			case "source_id", "part_no", "ring_no", "ring_id", "is_hole":
				field, ok = o.Field, true
			}
		}
	case "batch_buffer":
		switch reason {
		case "operator_crs_invalid":
			ok = true
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_field_conflict":
			parameter, field, ok = "input_gdf", "distance", true
		case "operator_number_array_invalid":
			parameter, ok = "distances", true
		case "operator_positive_integer_required":
			parameter, ok = "resolution", true
		}
	case "distance_to":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_reference_invalid":
			parameter, ok = "target_geom", true
		case "operator_geometry_field_conflict":
			parameter, field, ok = "input_gdf", "distance", true
		case "operator_projected_crs_required", "operator_crs_mismatch":
			ok = true
		}
	case "check_line_proximity":
		switch reason {
		case "operator_input_invalid":
			parameter, ok = "input_gdf", true
		case "operator_reference_invalid":
			parameter, ok = "reference_gdf", true
		case "operator_positive_number_required":
			parameter, ok = "tolerance", true
		case "operator_crs_invalid":
			ok = true
		}
	}
	return ok && o.Parameter == parameter && o.Field == field
}

func ParseWorkflowInputDiagnostic(value interface{}) *WorkflowInputDiagnostic {
	payload, err := json.Marshal(value)
	if err != nil || len(payload) > 2048 {
		return nil
	}
	var d WorkflowInputDiagnostic
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&d) != nil || d.SchemaVersion != "addp.execution-failure/v3" || d.Stage != "execution" || !d.Operator.Valid(d.Reason) {
		return nil
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(payload, &raw) != nil {
		return nil
	}
	var context map[string]json.RawMessage
	if json.Unmarshal(raw["operator"], &context) != nil {
		return nil
	}
	for _, key := range []string{"parameter", "field"} {
		if v, ok := context[key]; ok && (bytes.Equal(v, []byte("null")) || bytes.Equal(v, []byte(`""`))) {
			return nil
		}
	}
	return &d
}
