package service

import "testing"

func TestWorkflowConflictRequiresFailedTypedRuntimeEvidence(t *testing.T) {
	for _, tc := range []struct{ taskType, suffix, status, code string }{
		{"workflow", "execution_failed", "failed", "EXECUTION_FAILED"},
		{"workflow", "execution_failed", "success", "TARGET_ALREADY_EXISTS"},
		{"workflow", "execution_failed", "running", "TARGET_ALREADY_EXISTS"},
		{"workflow", "execution_timeout", "failed", "TARGET_ALREADY_EXISTS"},
		{"query", "execution_failed", "failed", "TARGET_ALREADY_EXISTS"},
	} {
		details := executionFailureDetails(tc.taskType, tc.suffix, "target already exists: private-path", map[string]interface{}{
			"runtime_status": map[string]interface{}{"status": tc.status, "error_code": tc.code},
		}, nil)
		if details["diagnostic"] != nil || details["code"] != "develop."+tc.taskType+"."+tc.suffix {
			t.Fatalf("fabricated conflict for %+v: %+v", tc, details)
		}
	}
	if executionFailureDetails("workflow", "execution_failed", "target already exists", nil, nil)["diagnostic"] != nil {
		t.Fatal("missing runtime evidence fabricated a conflict")
	}
}

func TestWorkflowParameterDiagnosticRequiresMatchingFrozenDefinition(t *testing.T) {
	definition := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "source", "operator": "load"}, map[string]interface{}{"id": "private", "operator": "batch_buffer"}}}
	raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": map[string]interface{}{
		"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": "operator_field_conflict", "operator": map[string]interface{}{
			"node_index": 2, "operator_id": "batch_buffer", "parameter": "input_gdf", "field": "distance"}}}}
	result := executionFailureDetails("workflow", "execution_failed", "password=secret", raw, definition)
	if result["code"] != "develop.workflow.invalid_params" || result["diagnostic"] == nil {
		t.Fatalf("lost validated diagnostic %+v", result)
	}
	for _, frozen := range []map[string]interface{}{nil, {"tasks": []interface{}{}}, {"tasks": []interface{}{map[string]interface{}{"operator": "batch_buffer"}, map[string]interface{}{"operator": "load"}}}} {
		details := executionFailureDetails("workflow", "execution_failed", "distance conflicts", raw, frozen)
		if details["diagnostic"] != nil || details["code"] != "develop.workflow.execution_failed" {
			t.Fatal("unbound Runtime input trusted")
		}
	}
}

func TestPreparationDiagnosticsBindFrozenDefinition(t *testing.T) {
	for _, test := range []struct{ operator, reason, parameter string }{
		{"vector_reproject", "operator_input_invalid", "input_gdf"},
		{"vector_reproject", "operator_crs_invalid", ""},
		{"vector_reproject", "operator_crs_mismatch", ""},
		{"filter_by_geometry_type", "operator_input_invalid", "input_gdf"},
		{"filter_by_geometry_type", "operator_enum_invalid", "geom_type"},
		{"drop_null_geometry", "operator_input_invalid", "input_gdf"},
		{"load_from_wkt", "operator_input_invalid", "wkt_list"},
		{"load_from_wkt", "operator_wkt_properties_invalid", "properties"},
		{"load_from_wkt", "operator_crs_invalid", "crs"},
		{"export_to_wkt", "operator_input_invalid", "input_gdf"},
		{"raster_sample_points", "operator_raster_sample_method", "method"},
		{"raster_sample_lines", "operator_raster_sample_band", "band"},
		{"raster_sample_lines", "operator_raster_line_sample_spacing", "spacing_metres"},
		{"raster_sample_lines", "operator_raster_line_sample_id", "id_field"},
		{"raster_sample_lines", "operator_raster_line_sample_crs", ""},
		{"raster_elevation_profile", "operator_raster_line_sample_spacing", "spacing_metres"},
		{"raster_elevation_profile", "operator_raster_profile_unit", "elevation_unit"},
		{"raster_elevation_profile", "operator_raster_profile_unit_conflict", "elevation_unit"},
		{"raster_elevation_profile", "operator_raster_profile_scale", "input_raster"},
		{"raster_elevation_profile", "operator_raster_profile_complex", "input_raster"},
		{"raster_elevation_profile", "operator_raster_profile_numeric", "input_raster"},
		{"raster_interpolate_idw", "operator_raster_idw_point_counts", ""},
		{"raster_interpolate_idw", "operator_raster_idw_power", "power"},
		{"raster_point_density", "operator_raster_point_density_weight", "input_gdf"},
		{"raster_line_density", "operator_raster_line_density_weight_field", "weight_field"},
		{"raster_vector_zonal_statistics", "operator_vector_zonal_summary_percentiles", "percentiles"},
		{"raster_vector_zonal_statistics", "operator_vector_zonal_frequency_id", "id_field"},
		{"raster_vector_zonal_statistics", "operator_vector_zonal_area_conflict", ""},
		{"raster_vector_zonal_statistics", "operator_vector_zonal_weight_grid", "weights_raster"},
	} {
		context := map[string]interface{}{"node_index": 2, "operator_id": test.operator}
		if test.parameter != "" {
			context["parameter"] = test.parameter
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": test.reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"operator": "load"}, map[string]interface{}{"operator": test.operator}}}
		if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["code"] != "develop.workflow.invalid_params" || got["diagnostic"] == nil {
			t.Fatalf("lost preparation diagnostic: %+v", got)
		}
		context["node_index"] = 1
		if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] != nil {
			t.Fatalf("accepted wrong definition node: %+v", got)
		}
	}
}

func TestPolygonRingDiagnosticBindsFrozenDefinitionAndRejectsForgedContext(t *testing.T) {
	for _, reason := range []string{"operator_field_conflict", "operator_geometry_invalid", "operator_input_invalid"} {
		operator := map[string]interface{}{"node_index": 2, "operator_id": "extract_polygon_rings", "parameter": "input_gdf"}
		if reason == "operator_field_conflict" {
			operator["field"] = "ring_id"
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": operator}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		definition := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"operator": "load"}, map[string]interface{}{"operator": "extract_polygon_rings"}}}
		result := executionFailureDetails("workflow", "execution_failed", "private GEOS password", raw, definition)
		if result["code"] != "develop.workflow.invalid_params" || result["diagnostic"] == nil {
			t.Fatalf("lost ring binding: %+v", result)
		}
		for _, invalid := range []map[string]interface{}{
			{"node_index": 1, "operator_id": "extract_polygon_rings", "parameter": "input_gdf", "field": "ring_id"},
			{"node_index": 2, "operator_id": "extract_polygon_rings", "parameter": "input_gdf", "field": "private"},
			{"node_index": 2, "operator_id": "extract_polygon_rings", "parameter": "reference_gdf", "field": "ring_id"},
			{"node_index": 2, "operator_id": "distance_to", "parameter": "input_gdf", "field": "ring_id"},
		} {
			diagnostic["operator"] = invalid
			rejected := executionFailureDetails("workflow", "execution_failed", "private GEOS", raw, definition)
			if rejected["diagnostic"] != nil || rejected["code"] != "develop.workflow.execution_failed" {
				t.Fatal("trusted forged ring context")
			}
		}
	}
}

func TestLineTrimDiagnosticMatchesDefinitionPositionAndRejectsForgedParameter(t *testing.T) {
	for reason, parameter := range map[string]string{
		"operator_distance_limit_invalid": "max_distance", "operator_input_invalid": "input_gdf",
		"operator_reference_invalid": "reference_gdf", "operator_crs_invalid": "",
		"operator_source_topology_invalid": "input_gdf", "operator_trim_conflict": "",
	} {
		context := map[string]interface{}{"node_index": 1, "operator_id": "trim_line_endpoints"}
		if parameter != "" {
			context["parameter"] = parameter
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE", "operator": "trim_line_endpoints", "depends_on": []string{"load"}}, map[string]interface{}{"operator": "load"}}}
		got := executionFailureDetails("workflow", "execution_failed", "PRIVATE GEOS /source.gpkg", raw, frozen)
		if got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
			t.Fatalf("lost trim context: %+v", got)
		}
		context["node_index"] = 2
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted scheduling position instead of definition position")
		}
		context["node_index"] = 1
		context["parameter"] = "tolerance"
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted foreign parameter")
		}
	}
}

func TestIntersectionDiagnosticBindsOnlyExactFrozenOperatorAndInput(t *testing.T) {
	for reason, parameter := range map[string]string{
		"operator_input_invalid": "input_gdf", "operator_reference_invalid": "gdf_b",
		"operator_crs_invalid": "", "operator_overlay_fields_conflict": "",
	} {
		context := map[string]interface{}{"node_index": 1, "operator_id": "intersection"}
		if parameter != "" {
			context["parameter"] = parameter
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE_NODE", "operator": "intersection", "depends_on": []string{"load"}}, map[string]interface{}{"operator": "load"}}}
		got := executionFailureDetails("workflow", "execution_failed", "PRIVATE source geometry", raw, frozen)
		if got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
			t.Fatalf("lost intersection context %s: %+v", reason, got)
		}
		context["node_index"] = 2
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted scheduling order")
		}
		context["node_index"] = 1
		context["parameter"] = "reference_gdf"
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted foreign source parameter")
		}
	}
}

func TestLineNodeDiagnosticRequiresExactFrozenOperatorPosition(t *testing.T) {
	for _, field := range []string{"", "node_id", "degree", "source_id", "source_part_no", "end"} {
		reasons := []string{"operator_field_conflict"}
		if field == "" {
			reasons = []string{"operator_input_invalid", "operator_projected_crs_required", "operator_endpoint_network_invalid"}
		}
		for _, reason := range reasons {
			context := map[string]interface{}{"node_index": 1, "operator_id": "extract_line_nodes"}
			if reason != "operator_projected_crs_required" {
				context["parameter"] = "input_gdf"
			}
			if field != "" {
				context["field"] = field
			}
			diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": context}
			raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
			frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE_NODE", "operator": "extract_line_nodes", "depends_on": []string{"load"}}, map[string]interface{}{"operator": "load"}}}
			got := executionFailureDetails("workflow", "execution_failed", "PRIVATE GEOS /source/path", raw, frozen)
			if got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
				t.Fatalf("lost nodes %s/%s: %+v", reason, field, got)
			}
			context["node_index"] = 2
			if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
				t.Fatal("trusted scheduling index")
			}
			context["node_index"] = 1
			context["parameter"] = "id_field"
			if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
				t.Fatal("trusted foreign parameter")
			}
		}
	}
}

func TestDifferenceDiagnosticBindsOnlyExactFrozenOperatorAndInput(t *testing.T) {
	for reason, parameter := range map[string]string{
		"operator_input_invalid": "input_gdf", "operator_mask_invalid": "gdf_b",
		"operator_crs_invalid": "",
	} {
		context := map[string]interface{}{"node_index": 1, "operator_id": "difference"}
		if parameter != "" {
			context["parameter"] = parameter
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE_NODE", "operator": "difference", "depends_on": []string{"load"}}, map[string]interface{}{"operator": "load"}}}
		got := executionFailureDetails("workflow", "execution_failed", "PRIVATE source geometry", raw, frozen)
		if got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
			t.Fatalf("lost difference context %s: %+v", reason, got)
		}
		context["node_index"] = 2
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted scheduling order")
		}
		context["node_index"] = 1
		context["parameter"] = "reference_gdf"
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted foreign source parameter")
		}
	}
}

func TestClipDiagnosticBindsOnlyExactFrozenOperatorAndInput(t *testing.T) {
	for reason, parameter := range map[string]string{
		"operator_input_invalid": "input_gdf", "operator_mask_invalid": "mask_gdf",
		"operator_crs_invalid": "",
	} {
		context := map[string]interface{}{"node_index": 1, "operator_id": "clip"}
		if parameter != "" {
			context["parameter"] = parameter
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE_NODE", "operator": "clip", "depends_on": []string{"load"}}, map[string]interface{}{"operator": "load"}}}
		got := executionFailureDetails("workflow", "execution_failed", "PRIVATE source geometry", raw, frozen)
		if got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
			t.Fatalf("lost difference context %s: %+v", reason, got)
		}
		context["node_index"] = 2
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted scheduling order")
		}
		context["node_index"] = 1
		context["parameter"] = "reference_gdf"
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted foreign source parameter")
		}
	}
}

func TestUnionDiagnosticBindsOnlyExactFrozenOperatorAndInput(t *testing.T) {
	for reason, parameter := range map[string]string{"operator_input_invalid": "input_gdf", "operator_reference_invalid": "gdf_b", "operator_crs_invalid": "", "operator_overlay_fields_conflict": "", "operator_input_overlap": "input_gdf", "operator_reference_overlap": "gdf_b"} {
		context := map[string]interface{}{"node_index": 1, "operator_id": "union"}
		if parameter != "" {
			context["parameter"] = parameter
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE_NODE", "operator": "union", "depends_on": []string{"load"}}, map[string]interface{}{"operator": "load"}}}
		got := executionFailureDetails("workflow", "execution_failed", "PRIVATE source geometry", raw, frozen)
		if got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
			t.Fatalf("lost difference context %s: %+v", reason, got)
		}
		context["node_index"] = 2
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted scheduling order")
		}
		context["node_index"] = 1
		context["parameter"] = "reference_gdf"
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted foreign source parameter")
		}
	}
}

func TestDissolveDiagnosticBindsOnlyExactFrozenOperatorAndInput(t *testing.T) {
	for reason, parameter := range map[string]string{"operator_input_invalid": "input_gdf", "operator_crs_invalid": "", "operator_group_fields_invalid": "group_fields", "operator_dissolve_fields_conflict": ""} {
		context := map[string]interface{}{"node_index": 1, "operator_id": "dissolve"}
		if parameter != "" {
			context["parameter"] = parameter
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE_NODE", "operator": "dissolve", "depends_on": []string{"load"}}, map[string]interface{}{"operator": "load"}}}
		got := executionFailureDetails("workflow", "execution_failed", "PRIVATE source geometry", raw, frozen)
		if got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
			t.Fatalf("lost difference context %s: %+v", reason, got)
		}
		context["node_index"] = 2
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted scheduling order")
		}
		context["node_index"] = 1
		context["parameter"] = "reference_gdf"
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted foreign source parameter")
		}
	}
}

func TestRelationFilterDiagnosticBindsExactFrozenOperatorAndNoBusinessFields(t *testing.T) {
	for _, operator := range []string{"contains", "intersects"} {
		for reason, parameter := range map[string]string{"operator_input_invalid": "input_gdf", "operator_reference_invalid": "gdf_b", "operator_crs_invalid": ""} {
			context := map[string]interface{}{"node_index": 1, "operator_id": operator}
			if parameter != "" {
				context["parameter"] = parameter
			}
			diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": context}
			raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
			frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE_NODE", "operator": operator}, map[string]interface{}{"operator": "load"}}}
			got := executionFailureDetails("workflow", "execution_failed", "PRIVATE source data", raw, frozen)
			if got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
				t.Fatalf("lost relation admission %s/%s: %+v", operator, reason, got)
			}
			context["node_index"] = 2
			if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
				t.Fatal("trusted scheduling order")
			}
			context["node_index"] = 1
			context["field"] = "source_id"
			if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
				t.Fatal("trusted business fields")
			}
			delete(context, "field")
			context["parameter"] = "reference_gdf"
			if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
				t.Fatal("trusted unrelated parameter")
			}
		}
	}
}

func TestVoronoiDiagnosticBindsOnlyExactFrozenOperatorAndInput(t *testing.T) {
	for reason, parameter := range map[string]string{
		"operator_input_invalid": "input_gdf", "operator_mask_invalid": "mask_gdf",
		"operator_crs_invalid": "",
	} {
		context := map[string]interface{}{"node_index": 1, "operator_id": "voronoi"}
		if parameter != "" {
			context["parameter"] = parameter
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE_NODE", "operator": "voronoi", "depends_on": []string{"load"}}, map[string]interface{}{"operator": "load"}}}
		got := executionFailureDetails("workflow", "execution_failed", "PRIVATE source geometry", raw, frozen)
		if got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
			t.Fatalf("lost voronoi context %s: %+v", reason, got)
		}
		context["node_index"] = 2
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted scheduling order")
		}
		context["node_index"] = 1
		context["parameter"] = "reference_gdf"
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted foreign source parameter")
		}
	}
}

func TestBufferDiagnosticsBindClosedScalarArrayDomainsAndFrozenDefinitionPosition(t *testing.T) {
	for _, tc := range []struct{ operator, reason, parameter, field string }{
		{"buffer", "operator_input_invalid", "input_gdf", ""},
		{"buffer", "operator_crs_invalid", "", ""},
		{"buffer", "operator_number_invalid", "distance", ""},
		{"buffer", "operator_positive_integer_required", "resolution", ""},
		{"batch_buffer", "operator_input_invalid", "input_gdf", ""},
		{"batch_buffer", "operator_crs_invalid", "", ""},
		{"batch_buffer", "operator_field_conflict", "input_gdf", "distance"},
		{"batch_buffer", "operator_number_array_invalid", "distances", ""},
		{"batch_buffer", "operator_positive_integer_required", "resolution", ""},
	} {
		t.Run(tc.operator+"/"+tc.reason, func(t *testing.T) {
			context := map[string]interface{}{"node_index": 1, "operator_id": tc.operator}
			if tc.parameter != "" {
				context["parameter"] = tc.parameter
			}
			if tc.field != "" {
				context["field"] = tc.field
			}
			diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": tc.reason, "operator": context}
			raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
			frozen := map[string]interface{}{"tasks": []interface{}{
				map[string]interface{}{"id": "PRIVATE_BUFFER", "operator": tc.operator, "depends_on": []string{"load"}},
				map[string]interface{}{"id": "load", "operator": "load"},
			}}
			got := executionFailureDetails("workflow", "execution_failed", "PRIVATE distance=-3", raw, frozen)
			if got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
				t.Fatalf("lost buffer admission: %+v", got)
			}
			wrongParameter := "distances"
			if tc.parameter == wrongParameter {
				wrongParameter = "distance"
			}
			invalid := []map[string]interface{}{
				{"node_index": 2}, {"node_index": 0}, {"node_index": true}, {"node_index": 1.5},
				{"operator_id": "unknown_buffer"}, {"parameter": wrongParameter}, {"parameter": ""},
				{"field": "PRIVATE"}, {"field": ""}, {"node_id": "PRIVATE_BUFFER"},
			}
			if tc.field == "" {
				invalid = append(invalid, map[string]interface{}{"field": "distance"})
			}
			for _, patch := range invalid {
				forged := map[string]interface{}{}
				for key, value := range context {
					forged[key] = value
				}
				for key, value := range patch {
					forged[key] = value
				}
				diagnostic["operator"] = forged
				got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)
				if got["diagnostic"] != nil || got["code"] != "develop.workflow.execution_failed" {
					t.Fatalf("trusted forged buffer context %+v: %+v", patch, got)
				}
			}
		})
	}
}

func TestBufferDiagnosticsRejectForeignDistanceReasonsEvenWithMatchingFrozenOperator(t *testing.T) {
	for _, tc := range []struct{ operator, reason, parameter string }{
		{"buffer", "operator_positive_number_required", "distance"},
		{"buffer", "operator_number_array_invalid", "distance"},
		{"batch_buffer", "operator_number_invalid", "distances"},
		{"batch_buffer", "operator_positive_number_required", "distances"},
		{"unknown_buffer", "operator_input_invalid", "input_gdf"},
	} {
		context := map[string]interface{}{"node_index": 1, "operator_id": tc.operator, "parameter": tc.parameter}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": tc.reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"operator": tc.operator}}}
		got := executionFailureDetails("workflow", "execution_failed", "PRIVATE distance=-3", raw, frozen)
		if got["diagnostic"] != nil || got["code"] != "develop.workflow.execution_failed" {
			t.Fatalf("trusted foreign distance reason %+v: %+v", tc, got)
		}
	}
}

func TestSimplifyDiagnosticsRequireClosedTupleAndFrozenDefinition(t *testing.T) {
	for reason, parameter := range map[string]string{
		"operator_input_invalid": "input_gdf", "operator_crs_invalid": "",
		"operator_nonnegative_number_required": "tolerance", "operator_boolean_required": "preserve_topology",
	} {
		t.Run(reason, func(t *testing.T) {
			context := map[string]interface{}{"node_index": 1, "operator_id": "simplify"}
			if parameter != "" {
				context["parameter"] = parameter
			}
			diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": context}
			raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
			frozen := map[string]interface{}{"tasks": []interface{}{
				map[string]interface{}{"id": "PRIVATE", "operator": "simplify", "depends_on": []string{"load"}},
				map[string]interface{}{"id": "load", "operator": "load"},
			}}
			if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
				t.Fatalf("lost simplify input fact: %+v", got)
			}
			for _, patch := range []map[string]interface{}{
				{"node_index": 2}, {"node_index": 0}, {"node_index": true}, {"node_index": 1.5},
				{"operator_id": "unknown_simplify"}, {"parameter": "distance"}, {"parameter": ""},
				{"field": "tolerance"}, {"field": ""}, {"node_id": "PRIVATE"},
			} {
				forged := map[string]interface{}{}
				for key, value := range context {
					forged[key] = value
				}
				for key, value := range patch {
					forged[key] = value
				}
				diagnostic["operator"] = forged
				if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] != nil || got["code"] != "develop.workflow.execution_failed" {
					t.Fatalf("trusted forged simplify context %+v: %+v", patch, got)
				}
			}
			diagnostic["operator"] = context
			for _, foreignReason := range []string{"operator_positive_number_required", "operator_number_invalid", "operator_number_array_invalid"} {
				diagnostic["reason"] = foreignReason
				if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] != nil {
					t.Fatalf("trusted foreign simplify reason %s: %+v", foreignReason, got)
				}
			}
		})
	}
}

func TestEnclosingConstructionDiagnosticsRequireClosedTupleAndFrozenDefinition(t *testing.T) {
	for _, operator := range []string{"envelope", "representative_point", "centroid", "convex_hull", "minimum_rotated_rectangle"} {
		for reason, parameter := range map[string]string{"operator_input_invalid": "input_gdf", "operator_crs_invalid": ""} {
			t.Run(operator+"/"+reason, func(t *testing.T) {
				context := map[string]interface{}{"node_index": 1, "operator_id": operator}
				if parameter != "" {
					context["parameter"] = parameter
				}
				diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": context}
				raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
				frozen := map[string]interface{}{"tasks": []interface{}{
					map[string]interface{}{"id": "PRIVATE", "operator": operator, "depends_on": []string{"load"}},
					map[string]interface{}{"id": "load", "operator": "load"},
				}}
				if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
					t.Fatalf("lost enclosing source admission: %+v", got)
				}
				for _, patch := range []map[string]interface{}{
					{"node_index": 2}, {"node_index": 0}, {"node_index": true}, {"node_index": 1.5},
					{"operator_id": "foreign"}, {"parameter": "distance"}, {"parameter": "reference_gdf"}, {"parameter": ""},
					{"field": "geometry"}, {"field": ""}, {"node_id": "PRIVATE"},
				} {
					forged := map[string]interface{}{}
					for key, value := range context {
						forged[key] = value
					}
					for key, value := range patch {
						forged[key] = value
					}
					diagnostic["operator"] = forged
					if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] != nil || got["code"] != "develop.workflow.execution_failed" {
						t.Fatalf("trusted forged enclosing context %+v: %+v", patch, got)
					}
				}
				diagnostic["operator"] = context
				for _, foreignReason := range []string{"operator_reference_invalid", "operator_number_invalid", "operator_nonnegative_number_required", "operator_boolean_required"} {
					diagnostic["reason"] = foreignReason
					if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] != nil {
						t.Fatalf("trusted foreign enclosing reason %s: %+v", foreignReason, got)
					}
				}
			})
		}
	}
}

func TestMeasurementDiagnosticsRequireClosedFieldsAndFrozenDefinition(t *testing.T) {
	rows := []struct{ operator, reason, parameter, field string }{
		{"get_area", "operator_input_invalid", "input_gdf", ""},
		{"get_area", "operator_crs_invalid", "", ""},
		{"get_area", "operator_geometry_field_conflict", "input_gdf", "area"},
		{"get_length", "operator_input_invalid", "input_gdf", ""},
		{"get_length", "operator_crs_invalid", "", ""},
		{"get_length", "operator_geometry_field_conflict", "input_gdf", "length"},
		{"split_by_area", "operator_input_invalid", "input_gdf", ""},
		{"split_by_area", "operator_crs_invalid", "", ""},
		{"split_by_area", "operator_geometry_field_conflict", "input_gdf", "area"},
		{"split_by_area", "operator_nonnegative_number_required", "threshold", ""},
	}
	for _, row := range rows {
		context := map[string]interface{}{"node_index": 1, "operator_id": row.operator}
		if row.parameter != "" {
			context["parameter"] = row.parameter
		}
		if row.field != "" {
			context["field"] = row.field
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": row.reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE", "operator": row.operator, "depends_on": []string{"load"}}, map[string]interface{}{"id": "load", "operator": "load"}}}
		if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
			t.Fatalf("lost measurement: %+v", got)
		}
		for _, patch := range []map[string]interface{}{{"field": "PRIVATE"}, {"parameter": "reference_gdf"}, {"node_index": 2}, {"node_index": true}, {"node_id": "PRIVATE"}, {"operator_id": "unknown_measurement"}} {
			forged := map[string]interface{}{}
			for k, v := range context {
				forged[k] = v
			}
			for k, v := range patch {
				forged[k] = v
			}
			diagnostic["operator"] = forged
			if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] != nil {
				t.Fatalf("trusted forged measurement %+v", got)
			}
		}
	}
}

func TestDistanceAdmissionDiagnosticsBindSourceTargetAndOriginalDefinition(t *testing.T) {
	rows := []struct{ reason, parameter, field string }{
		{"operator_input_invalid", "input_gdf", ""},
		{"operator_reference_invalid", "target_geom", ""},
		{"operator_geometry_field_conflict", "input_gdf", "distance"},
		{"operator_projected_crs_required", "", ""},
		{"operator_crs_mismatch", "", ""},
	}
	for _, row := range rows {
		context := map[string]interface{}{"node_index": 1, "operator_id": "distance_to"}
		if row.parameter != "" {
			context["parameter"] = row.parameter
		}
		if row.field != "" {
			context["field"] = row.field
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": row.reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE", "operator": "distance_to", "depends_on": []string{"load"}}, map[string]interface{}{"id": "load", "operator": "load"}}}
		if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
			t.Fatalf("lost distance context %+v", got)
		}
		for _, patch := range []map[string]interface{}{{"field": "PRIVATE_FIELD"}, {"parameter": "reference_gdf"}, {"node_index": 2}, {"node_index": true}, {"node_id": "PRIVATE"}, {"operator_id": "unknown_distance"}} {
			forged := map[string]interface{}{}
			for k, v := range context {
				forged[k] = v
			}
			for k, v := range patch {
				forged[k] = v
			}
			diagnostic["operator"] = forged
			if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] != nil {
				t.Fatalf("trusted wrong distance context %+v", got)
			}
		}
	}
}

func TestBoundsAdmissionDiagnosticsBindFieldsAndOriginalDefinition(t *testing.T) {
	rows := []struct{ reason, parameter, field string }{
		{"operator_input_invalid", "input_gdf", ""},
		{"operator_crs_invalid", "", ""},
		{"operator_geometry_field_conflict", "input_gdf", "minx"},
		{"operator_geometry_field_conflict", "input_gdf", "miny"},
		{"operator_geometry_field_conflict", "input_gdf", "maxx"},
		{"operator_geometry_field_conflict", "input_gdf", "maxy"},
	}
	for _, row := range rows {
		context := map[string]interface{}{"node_index": 1, "operator_id": "get_bounds"}
		if row.parameter != "" {
			context["parameter"] = row.parameter
		}
		if row.field != "" {
			context["field"] = row.field
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": row.reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE", "operator": "get_bounds", "depends_on": []string{"load"}}, map[string]interface{}{"id": "load", "operator": "load"}}}
		if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
			t.Fatalf("lost bounds context %+v", got)
		}
		for _, patch := range []map[string]interface{}{{"field": "PRIVATE_FIELD"}, {"parameter": "reference_gdf"}, {"node_index": 2}, {"node_index": true}, {"node_id": "PRIVATE"}, {"operator_id": "unknown_bounds"}} {
			forged := map[string]interface{}{}
			for k, v := range context {
				forged[k] = v
			}
			for k, v := range patch {
				forged[k] = v
			}
			diagnostic["operator"] = forged
			if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] != nil {
				t.Fatalf("trusted wrong bounds context %+v", got)
			}
		}
	}
}

func TestMultipartSplitDiagnosticsBindFieldsAndOriginalDefinition(t *testing.T) {
	rows := []struct{ reason, parameter, field string }{
		{"operator_input_invalid", "input_gdf", ""},
		{"operator_crs_invalid", "", ""},
		{"operator_field_conflict", "input_gdf", "source_id"},
		{"operator_field_conflict", "input_gdf", "part_no"},
	}
	for _, row := range rows {
		context := map[string]interface{}{"node_index": 1, "operator_id": "split_multipart"}
		if row.parameter != "" {
			context["parameter"] = row.parameter
		}
		if row.field != "" {
			context["field"] = row.field
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": row.reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE", "operator": "split_multipart", "depends_on": []string{"load"}}, map[string]interface{}{"id": "load", "operator": "load"}}}
		if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
			t.Fatalf("lost multipart context %+v", got)
		}
		for _, patch := range []map[string]interface{}{{"field": "PRIVATE_FIELD"}, {"parameter": "reference_gdf"}, {"node_index": 2}, {"node_index": true}, {"node_id": "PRIVATE"}, {"operator_id": "unknown_parts"}} {
			forged := map[string]interface{}{}
			for k, v := range context {
				forged[k] = v
			}
			for k, v := range patch {
				forged[k] = v
			}
			diagnostic["operator"] = forged
			if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] != nil {
				t.Fatalf("trusted wrong multipart context %+v", got)
			}
		}
	}
}

func TestVertexExtractionDiagnosticsBindOriginalDefinitionAndFiveFields(t *testing.T) {
	rows := []struct{ reason, parameter, field string }{
		{"operator_input_invalid", "input_gdf", ""},
		{"operator_crs_invalid", "", ""},
		{"operator_field_conflict", "input_gdf", "source_id"},
		{"operator_field_conflict", "input_gdf", "part_no"},
		{"operator_field_conflict", "input_gdf", "ring_no"},
		{"operator_field_conflict", "input_gdf", "vertex_no"},
		{"operator_field_conflict", "input_gdf", "vertex_id"},
	}
	for _, row := range rows {
		context := map[string]interface{}{"node_index": 1, "operator_id": "extract_vertices"}
		if row.parameter != "" {
			context["parameter"] = row.parameter
		}
		if row.field != "" {
			context["field"] = row.field
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": row.reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE", "operator": "extract_vertices", "depends_on": []string{"load"}}, map[string]interface{}{"id": "load", "operator": "load"}}}
		if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] == nil || got["code"] != "develop.workflow.invalid_params" {
			t.Fatalf("lost vertex context %+v", got)
		}
		for _, patch := range []map[string]interface{}{{"field": "PRIVATE_FIELD"}, {"parameter": "reference_gdf"}, {"node_index": 2}, {"node_index": true}, {"node_id": "PRIVATE"}, {"operator_id": "unknown_vertices"}} {
			forged := map[string]interface{}{}
			for k, v := range context {
				forged[k] = v
			}
			for k, v := range patch {
				forged[k] = v
			}
			diagnostic["operator"] = forged
			if got := executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen); got["diagnostic"] != nil {
				t.Fatalf("trusted wrong vertex context %+v", got)
			}
		}
	}
}

func TestGeometryValidityDiagnosticBindsFrozenDefinitionAndHidesOutputNames(t *testing.T) {
	for _, tc := range []struct{ op, reason, param string }{
		{"check_geometry", "operator_input_invalid", "input_gdf"},
		{"check_geometry", "operator_output_fields_invalid", ""},
		{"repair_geometry", "operator_input_invalid", "input_gdf"},
	} {
		context := map[string]interface{}{"node_index": 1, "operator_id": tc.op}
		if tc.param != "" {
			context["parameter"] = tc.param
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": tc.reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE_NODE", "operator": tc.op, "depends_on": []string{"load"}}, map[string]interface{}{"operator": "load"}}}
		details := executionFailureDetails("workflow", "execution_failed", "PRIVATE_FIELD GEOS password=value", raw, frozen)
		if details["diagnostic"] == nil || details["code"] != "develop.workflow.invalid_params" {
			t.Fatalf("lost controlled validity diagnostic: %+v", details)
		}
		context["node_index"] = 2
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted scheduling index")
		}
		context["node_index"] = 1
		context["field"] = "PRIVATE_FIELD"
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted custom field value")
		}
	}
}

func TestTopologyChecksAndReferenceSnapDiagnosticsBindFrozenDefinitionAndHideValues(t *testing.T) {
	for _, tc := range []struct{ op, reason, param string }{
		{"merge_line_chains", "operator_input_invalid", "input_gdf"},
		{"merge_line_chains", "operator_crs_invalid", ""},
		{"merge_line_chains", "operator_endpoint_network_invalid", "input_gdf"},
		{"merge_line_chains", "operator_match_fields_invalid", "match_fields"},
		{"normalize_line_network", "operator_input_invalid", "input_gdf"},
		{"normalize_line_network", "operator_crs_invalid", ""},
		{"group_line_components", "operator_input_invalid", "input_gdf"},
		{"group_line_components", "operator_crs_invalid", ""},
		{"split_line_intersections", "operator_input_invalid", "input_gdf"},
		{"split_line_intersections", "operator_crs_invalid", ""},
		{"split_line_intersections", "operator_enum_invalid", "scope"},
		{"split_line_intersections", "operator_input_overlap", "input_gdf"},
		{"split_line_intersections", "operator_source_topology_invalid", "input_gdf"},
		{"check_line_overlap", "operator_input_invalid", "input_gdf"},
		{"check_line_overlap", "operator_crs_invalid", ""},
		{"check_line_self_overlap", "operator_input_invalid", "input_gdf"},
		{"check_line_self_overlap", "operator_crs_invalid", ""},
		{"check_line_intersection", "operator_input_invalid", "input_gdf"},
		{"check_line_intersection", "operator_crs_invalid", ""},
		{"check_line_self_intersection", "operator_input_invalid", "input_gdf"},
		{"check_line_self_intersection", "operator_crs_invalid", ""},
		{"check_dangling_points", "operator_input_invalid", "input_gdf"},
		{"check_dangling_points", "operator_crs_invalid", ""},
		{"check_polygon_adjacency", "operator_input_invalid", "input_gdf"},
		{"check_polygon_adjacency", "operator_crs_invalid", ""},
		{"check_polygon_adjacency", "operator_input_overlap", "input_gdf"},
		{"check_polygon_overlap", "operator_input_invalid", "input_gdf"},
		{"check_polygon_overlap", "operator_crs_invalid", ""},
		{"check_polygon_gap", "operator_input_invalid", "input_gdf"},
		{"check_polygon_gap", "operator_mask_invalid", "coverage_gdf"},
		{"check_polygon_gap", "operator_crs_invalid", ""},
		{"snap_geometry", "operator_input_invalid", "input_gdf"},
		{"snap_geometry", "operator_reference_invalid", "reference_gdf"},
		{"snap_geometry", "operator_crs_invalid", ""},
		{"snap_geometry", "operator_nonnegative_number_required", "tolerance"},
	} {
		context := map[string]interface{}{"node_index": 1, "operator_id": tc.op}
		if tc.param != "" {
			context["parameter"] = tc.param
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": tc.reason, "operator": context}
		raw := map[string]interface{}{"runtime_status": map[string]interface{}{"status": "failed", "error_code": "INVALID_PARAMS", "diagnostic": diagnostic}}
		frozen := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "PRIVATE_NODE", "operator": tc.op, "depends_on": []string{"load"}}, map[string]interface{}{"operator": "load"}}}
		details := executionFailureDetails("workflow", "execution_failed", "PRIVATE_FIELD GEOS password=value", raw, frozen)
		if details["diagnostic"] == nil || details["code"] != "develop.workflow.invalid_params" {
			t.Fatalf("lost controlled validity diagnostic: %+v", details)
		}
		context["node_index"] = 2
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted scheduling index")
		}
		context["node_index"] = 1
		context["field"] = "PRIVATE_FIELD"
		if executionFailureDetails("workflow", "execution_failed", "PRIVATE", raw, frozen)["diagnostic"] != nil {
			t.Fatal("trusted custom field value")
		}
	}
}
