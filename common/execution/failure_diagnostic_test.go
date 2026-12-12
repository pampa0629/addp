package execution_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/models"
	commonquery "github.com/addp/common/query"
)

func TestSQLFailureContextSurvivesPersistenceWithoutInternalEvidence(t *testing.T) {
	diagnostic := execution.WithSQLFailureContext(execution.NewFailureDiagnostic("preparation", "table_not_found"), commonquery.NewErrorContext("SELECT * FROM public.farmla1nd", "table", "public.farmla1nd", 14))
	payload, _ := json.Marshal(diagnostic)
	var value interface{}
	if err := json.Unmarshal(payload, &value); err != nil {
		t.Fatal(err)
	}
	observation := execution.Observe(&execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"diagnostic": value, "message": "private runtime body"}})
	encoded, _ := json.Marshal(observation.ErrorDetails)
	for _, required := range []string{"public.farmla1nd", `"line":1`, `"column":15`} {
		if !strings.Contains(string(encoded), required) {
			t.Fatalf("missing SQL fact: %s", encoded)
		}
	}
	for _, forbidden := range []string{"SELECT", "SourceDigest", "Offset", "private runtime"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("unsafe observation: %s", encoded)
		}
	}
}

func TestFailureDiagnosticSurvivesPersistenceWithoutRuntimeText(t *testing.T) {
	item := &execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{
		"code": "develop.query.snapshot_invalid", "message": "SELECT secret-business-value password=credential-sentinel",
		"diagnostic": execution.NewFailureDiagnostic("validation", "query_template_invalid"),
	}}
	payload, err := json.Marshal(item.ErrorDetails)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload, &item.ErrorDetails); err != nil {
		t.Fatal(err)
	}
	observation := execution.Observe(item)
	projected, err := json.Marshal(observation.ErrorDetails)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(projected), `"reason":"query_template_invalid"`) || !strings.Contains(string(projected), `"code":"develop.query.snapshot_invalid"`) {
		t.Fatalf("missing controlled failure facts: %s", projected)
	}
	for _, forbidden := range []string{"SELECT", "secret-business-value", "credential-sentinel", "message"} {
		if strings.Contains(string(projected), forbidden) {
			t.Fatalf("unsafe diagnostic: %s", projected)
		}
	}
	item.Status = "success"
	if len(execution.Observe(item).ErrorDetails) != 0 {
		t.Fatal("success retained a failure diagnostic")
	}
}

func TestProtectionFailureReasonsSurviveObservation(t *testing.T) {
	for _, reason := range []string{
		"protection_role_choice_unavailable", "protection_computed_output_unsupported", "protection_lineage_unverified", "protection_not_ready",
		"protection_expired", "protection_not_yet_valid", "protection_schema_mismatch", "protection_operation_unsupported",
	} {
		for _, stage := range []string{"preparation", "result"} {
			diagnostic := execution.NewFailureDiagnostic(stage, reason)
			if diagnostic == nil {
				t.Fatalf("missing controlled protection reason %s", reason)
			}
			observed := execution.Observe(&execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{
				"code": "develop.query.protection_required", "diagnostic": diagnostic, "message": "private-runtime-value",
			}})
			payload, _ := json.Marshal(observed.ErrorDetails)
			if !strings.Contains(string(payload), `"reason":"`+reason+`"`) || strings.Contains(string(payload), "private-runtime-value") {
				t.Fatalf("invalid protected diagnostic: %s", payload)
			}
		}
	}
}

func TestProtectionFailureReasonRequiresTypedEvidence(t *testing.T) {
	for _, item := range []struct {
		cause  error
		reason string
	}{
		{dataprotection.ErrComputedOutputUnsupported, "protection_computed_output_unsupported"},
		{dataprotection.ErrLineageUnverified, "protection_lineage_unverified"},
		{plugin.ErrQueryReadSetUnresolved, "protection_lineage_unverified"},
		{plugin.ErrQueryOutputLineageUnresolved, "protection_lineage_unverified"},
		{dataprotection.ErrExpired, "protection_expired"},
		{dataprotection.ErrNotYetValid, "protection_not_yet_valid"},
		{dataprotection.ErrRoleOptionIneligible, "protection_role_choice_unavailable"},
		{dataprotection.ErrRoleOptionUnavailable, "protection_role_choice_unavailable"},
		{dataprotection.ErrNotReady, "protection_not_ready"},
		{dataprotection.ErrSchemaMismatch, "protection_schema_mismatch"},
		{dataprotection.ErrOperationUnsupported, "protection_operation_unsupported"},
		{plugin.ErrQueryOutputTransformUnsupported, "protection_operation_unsupported"},
		{dataprotection.ErrDenied, "data_protection_required"},
		{errors.New("protection expired, computed output unsupported: private value"), "data_protection_required"},
		{nil, "data_protection_required"},
	} {
		for _, cause := range []error{item.cause, fmt.Errorf("private wrapper: %w", item.cause), errors.Join(errors.New("private"), item.cause)} {
			if got := execution.ProtectionFailureReason(cause); got != item.reason {
				t.Fatalf("got %s want %s", got, item.reason)
			}
		}
	}
}

func TestFailureDiagnosticRejectsUnknownContractAndFreeText(t *testing.T) {
	for _, raw := range []string{
		`{"schema_version":"addp.execution-failure/v1","stage":"validation","reason":"query_template_invalid"}`,
		`{"schema_version":"addp.execution-failure/v2","stage":"execution","reason":"table_write_failed"}`,
		`{"schema_version":"addp.execution-failure/v3","stage":"SELECT secret","reason":"query_template_invalid"}`,
		`{"schema_version":"addp.execution-failure/v3","stage":"validation","reason":"password=secret"}`,
		`{"schema_version":"addp.execution-failure/v3","stage":"validation","reason":"query_template_invalid","message":"business-secret"}`,
		`{"schema_version":"addp.execution-failure/v3","stage":"validation"}`,
		`"arbitrary runtime body"`, `null`,
		`{"schema_version":"addp.execution-failure/v3","stage":"execution","reason":"column_not_found","sql":{"object":{"kind":"table","name":"private"}}}`,
		`{"schema_version":"addp.execution-failure/v3","stage":"execution","reason":"column_not_found","sql":{"position":{"line":1,"column":0}}}`,
		`{"schema_version":"addp.execution-failure/v3","stage":"execution","reason":"column_not_found","sql":{"object":{"kind":"column","name":"a","message":"private"}}}`,
		`{"schema_version":"addp.execution-failure/v3","stage":"execution","reason":"column_not_found","sql":{"position":{"line":1,"column":1},"SourceDigest":"private"}}`,
	} {
		var value interface{}
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			t.Fatal(err)
		}
		observed := execution.Observe(&execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"diagnostic": value}})
		if observed.ErrorDetails["diagnostic"] != nil {
			t.Fatalf("accepted unsafe contract: %s", raw)
		}
	}
}

func TestWriteFailureObservationRoundTripAndClosedContext(t *testing.T) {
	possible := true
	diagnostic := execution.NewFailureDiagnostic("execution", "json_invalid")
	diagnostic.Write = &plugin.TableWriteField{ColumnIndex: 3, DeclaredType: datatype.FieldTypeJSON}
	diagnostic.TargetChangePossible = &possible
	payload, _ := json.Marshal(diagnostic)
	var value interface{}
	if err := json.Unmarshal(payload, &value); err != nil {
		t.Fatal(err)
	}
	observed := execution.Observe(&execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"diagnostic": value, "message": "permission denied private SELECT password=secret"}})
	if observed.ErrorDetails["category"] != "execution_failed" {
		t.Fatal("private text overrode the proven write cause")
	}
	encoded, _ := json.Marshal(observed.ErrorDetails)
	for _, want := range []string{`"column_index":3`, `"declared_type":"json"`, `"target_change_possible":true`} {
		if !strings.Contains(string(encoded), want) {
			t.Fatalf("missing safe fact %s: %s", want, encoded)
		}
	}
	if strings.Contains(string(encoded), "private") {
		t.Fatal("raw evidence leaked")
	}
	for _, suffix := range []string{
		`"write":{"column_index":0,"declared_type":"json"}`,
		`"write":{"column_index":3,"declared_type":"bytes"}`,
		`"write":{"column_index":3,"declared_type":"json","value":"private"}`,
		`"write":{"column_index":3.5,"declared_type":"json"}`,
		`"write":null`, `"target_change_possible":null`, `"target_change_possible":false`,
		`"target_change_possible":"true"`,
		`"write":{"column_index":3,"declared_type":"json"},"sql":{"position":{"line":1,"column":1}}`,
	} {
		raw := `{"schema_version":"addp.execution-failure/v3","stage":"execution","reason":"json_invalid",` + suffix + `}`
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			t.Fatal(err)
		}
		observed := execution.Observe(&execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"diagnostic": value}})
		if observed.ErrorDetails["diagnostic"] != nil {
			t.Fatalf("accepted unsafe context %s", raw)
		}
	}
}

func TestOperatorFailureObservationRoundTripRejectsRawContext(t *testing.T) {
	source := `{"schema_version":"addp.execution-failure/v3","stage":"execution","reason":"operator_field_conflict","operator":{"node_index":2,"operator_id":"batch_buffer","parameter":"input_gdf","field":"distance"}}`
	for _, raw := range []string{source, strings.Replace(source, `"distance"`, `"password=secret"`, 1),
		strings.Replace(source, `"node_index":2`, `"node_index":true`, 1), strings.Replace(source, `"parameter":"input_gdf"`, `"parameter":null`, 1),
		strings.Replace(source, `"node_index":2`, `"node_index":2,"node_id":"private"`, 1),
		strings.Replace(source, `"stage":"execution"`, `"stage":"validation"`, 1),
		strings.Replace(source, `"operator_field_conflict"`, `"execution_failed"`, 1)} {
		var value interface{}
		json.Unmarshal([]byte(raw), &value)
		item := &execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"message": "password=secret", "diagnostic": value}}
		encoded, _ := json.Marshal(execution.Observe(item).ErrorDetails)
		if strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "private") {
			t.Fatal("raw context leaked")
		}
		if (execution.Observe(item).ErrorDetails["diagnostic"] != nil) != (raw == source) {
			t.Fatalf("invalid projection: %s", raw)
		}
	}
}

func TestPolygonRingObservationRetainsOnlyConfirmedContractFacts(t *testing.T) {
	for _, tc := range []struct{ reason, field string }{
		{"operator_field_conflict", "source_id"},
		{"operator_field_conflict", "part_no"},
		{"operator_field_conflict", "ring_no"},
		{"operator_field_conflict", "ring_id"},
		{"operator_field_conflict", "is_hole"},
		{"operator_geometry_invalid", ""},
		{"operator_input_invalid", ""},
	} {
		operator := map[string]interface{}{"node_index": 2, "operator_id": "extract_polygon_rings", "parameter": "input_gdf"}
		if tc.field != "" {
			operator["field"] = tc.field
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": tc.reason, "operator": operator}
		item := &execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"message": "private-id /private/path password=secret GEOS", "diagnostic": diagnostic}}
		observed := execution.Observe(item).ErrorDetails
		if observed["diagnostic"] == nil {
			t.Fatalf("lost ring diagnostic %s/%s", tc.reason, tc.field)
		}
		encoded, _ := json.Marshal(observed)
		if strings.Contains(string(encoded), "private") || strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "GEOS") {
			t.Fatal("private context leaked")
		}
		operator["field"] = "private"
		if execution.Observe(item).ErrorDetails["diagnostic"] != nil {
			t.Fatal("accepted private column")
		}
	}
}

func TestLineTrimObservationRetainsOnlyTypedFacts(t *testing.T) {
	for reason, parameter := range map[string]string{
		"operator_distance_limit_invalid": "max_distance", "operator_input_invalid": "input_gdf",
		"operator_reference_invalid": "reference_gdf", "operator_crs_invalid": "",
		"operator_source_topology_invalid": "input_gdf", "operator_trim_conflict": "",
	} {
		operator := map[string]interface{}{"node_index": 1, "operator_id": "trim_line_endpoints"}
		if parameter != "" {
			operator["parameter"] = parameter
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": operator}
		item := &execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"message": "PRIVATE source coordinates GEOS", "diagnostic": diagnostic}}
		got := execution.Observe(item).ErrorDetails
		if got["diagnostic"] == nil {
			t.Fatalf("lost typed trim reason: %s", reason)
		}
		encoded, _ := json.Marshal(got)
		if strings.Contains(string(encoded), "PRIVATE") || strings.Contains(string(encoded), "GEOS") {
			t.Fatal("private payload leaked")
		}
		operator["field"] = "distance"
		if execution.Observe(item).ErrorDetails["diagnostic"] != nil {
			t.Fatal("accepted foreign field")
		}
	}
}

func TestIntersectionObservationRetainsOnlyClosedAdmissionFacts(t *testing.T) {
	for reason, parameter := range map[string]string{
		"operator_input_invalid": "input_gdf", "operator_reference_invalid": "gdf_b",
		"operator_crs_invalid": "", "operator_overlay_fields_conflict": "",
	} {
		operator := map[string]interface{}{"node_index": 2, "operator_id": "intersection"}
		if parameter != "" {
			operator["parameter"] = parameter
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": operator}
		item := &execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"message": "PRIVATE GEOS source geometry", "diagnostic": diagnostic}}
		got := execution.Observe(item).ErrorDetails
		if got["diagnostic"] == nil {
			t.Fatalf("lost intersection diagnostic %s", reason)
		}
		encoded, _ := json.Marshal(got)
		if strings.Contains(string(encoded), "PRIVATE") || strings.Contains(string(encoded), "GEOS") {
			t.Fatal("private source leaked")
		}
		operator["field"] = "PRIVATE_FIELD"
		if execution.Observe(item).ErrorDetails["diagnostic"] != nil {
			t.Fatal("accepted arbitrary overlay field")
		}
	}
}

func TestLineNodeObservationRetainsOnlyClosedInputFacts(t *testing.T) {
	for _, field := range []string{"", "node_id", "degree", "source_id", "source_part_no", "end"} {
		reasons := []string{"operator_field_conflict"}
		if field == "" {
			reasons = []string{"operator_input_invalid", "operator_projected_crs_required", "operator_endpoint_network_invalid"}
		}
		for _, reason := range reasons {
			operator := map[string]interface{}{"node_index": 2, "operator_id": "extract_line_nodes"}
			if reason != "operator_projected_crs_required" {
				operator["parameter"] = "input_gdf"
			}
			if field != "" {
				operator["field"] = field
			}
			diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": operator}
			item := &execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"message": "PRIVATE GEOS /source/path", "diagnostic": diagnostic}}
			got := execution.Observe(item).ErrorDetails
			if got["diagnostic"] == nil {
				t.Fatalf("lost node diagnostic %s/%s", reason, field)
			}
			encoded, _ := json.Marshal(got)
			if strings.Contains(string(encoded), "PRIVATE") || strings.Contains(string(encoded), "GEOS") {
				t.Fatal("private payload leaked")
			}
			operator["field"] = "PRIVATE_FIELD"
			if execution.Observe(item).ErrorDetails["diagnostic"] != nil {
				t.Fatal("accepted arbitrary field")
			}
		}
	}
}

func TestDifferenceObservationRetainsOnlyClosedAdmissionFacts(t *testing.T) {
	for reason, parameter := range map[string]string{
		"operator_input_invalid": "input_gdf", "operator_mask_invalid": "gdf_b",
		"operator_crs_invalid": "",
	} {
		operator := map[string]interface{}{"node_index": 2, "operator_id": "difference"}
		if parameter != "" {
			operator["parameter"] = parameter
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": operator}
		item := &execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"message": "PRIVATE GEOS source geometry", "diagnostic": diagnostic}}
		got := execution.Observe(item).ErrorDetails
		if got["diagnostic"] == nil {
			t.Fatalf("lost difference diagnostic %s", reason)
		}
		encoded, _ := json.Marshal(got)
		if strings.Contains(string(encoded), "PRIVATE") || strings.Contains(string(encoded), "GEOS") {
			t.Fatal("private source leaked")
		}
		operator["field"] = "PRIVATE_FIELD"
		if execution.Observe(item).ErrorDetails["diagnostic"] != nil {
			t.Fatal("accepted arbitrary overlay field")
		}
	}
}

func TestClipObservationRetainsOnlyClosedAdmissionFacts(t *testing.T) {
	for reason, parameter := range map[string]string{
		"operator_input_invalid": "input_gdf", "operator_mask_invalid": "mask_gdf",
		"operator_crs_invalid": "",
	} {
		operator := map[string]interface{}{"node_index": 2, "operator_id": "clip"}
		if parameter != "" {
			operator["parameter"] = parameter
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": operator}
		item := &execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"message": "PRIVATE GEOS source geometry", "diagnostic": diagnostic}}
		got := execution.Observe(item).ErrorDetails
		if got["diagnostic"] == nil {
			t.Fatalf("lost clip diagnostic %s", reason)
		}
		encoded, _ := json.Marshal(got)
		if strings.Contains(string(encoded), "PRIVATE") || strings.Contains(string(encoded), "GEOS") {
			t.Fatal("private source leaked")
		}
		operator["field"] = "PRIVATE_FIELD"
		if execution.Observe(item).ErrorDetails["diagnostic"] != nil {
			t.Fatal("accepted arbitrary overlay field")
		}
	}
}

func TestUnionObservationRetainsOnlyClosedAdmissionFacts(t *testing.T) {
	for reason, parameter := range map[string]string{"operator_input_invalid": "input_gdf", "operator_reference_invalid": "gdf_b", "operator_crs_invalid": "", "operator_overlay_fields_conflict": "", "operator_input_overlap": "input_gdf", "operator_reference_overlap": "gdf_b"} {
		operator := map[string]interface{}{"node_index": 2, "operator_id": "union"}
		if parameter != "" {
			operator["parameter"] = parameter
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": operator}
		item := &execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"message": "PRIVATE GEOS source geometry", "diagnostic": diagnostic}}
		got := execution.Observe(item).ErrorDetails
		if got["diagnostic"] == nil {
			t.Fatalf("lost union diagnostic %s", reason)
		}
		encoded, _ := json.Marshal(got)
		if strings.Contains(string(encoded), "PRIVATE") || strings.Contains(string(encoded), "GEOS") {
			t.Fatal("private source leaked")
		}
		operator["field"] = "PRIVATE_FIELD"
		if execution.Observe(item).ErrorDetails["diagnostic"] != nil {
			t.Fatal("accepted arbitrary overlay field")
		}
	}
}

func TestDissolveObservationRetainsOnlyClosedAdmissionFacts(t *testing.T) {
	for reason, parameter := range map[string]string{"operator_input_invalid": "input_gdf", "operator_crs_invalid": "", "operator_group_fields_invalid": "group_fields", "operator_dissolve_fields_conflict": ""} {
		operator := map[string]interface{}{"node_index": 2, "operator_id": "dissolve"}
		if parameter != "" {
			operator["parameter"] = parameter
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": reason, "operator": operator}
		item := &execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"message": "PRIVATE GEOS source geometry", "diagnostic": diagnostic}}
		got := execution.Observe(item).ErrorDetails
		if got["diagnostic"] == nil {
			t.Fatalf("lost dissolve diagnostic %s", reason)
		}
		encoded, _ := json.Marshal(got)
		if strings.Contains(string(encoded), "PRIVATE") || strings.Contains(string(encoded), "GEOS") {
			t.Fatal("private source leaked")
		}
		operator["field"] = "PRIVATE_FIELD"
		if execution.Observe(item).ErrorDetails["diagnostic"] != nil {
			t.Fatal("accepted arbitrary overlay field")
		}
	}
}

func TestLineWorkflowDiagnosticSurvivesObservationWithOnlyFixedContext(t *testing.T) {
	for _, tc := range []struct{ id, reason, parameter, field string }{
		{"split_line_intersections", "operator_enum_invalid", "scope", ""},
		{"split_line_intersections", "operator_field_conflict", "input_gdf", "segment_no"},
		{"merge_line_chains", "operator_match_fields_invalid", "match_fields", ""},
		{"merge_line_chains", "operator_field_conflict", "input_gdf", "member_no"},
		{"raster_sample_lines", "operator_raster_line_sample_spacing", "spacing_metres", ""},
		{"raster_sample_lines", "operator_raster_sample_alpha", "band", ""},
		{"raster_elevation_profile", "operator_raster_profile_unit_conflict", "elevation_unit", ""},
		{"raster_elevation_profile", "operator_raster_profile_scale", "input_raster", ""},
		{"raster_elevation_profile", "operator_raster_profile_numeric", "input_raster", ""},
		{"raster_sample_points", "operator_raster_sample_method", "method", ""},
		{"raster_interpolate_idw", "operator_raster_idw_radius", "radius_metres", ""},
		{"raster_flow_length_d8", "operator_raster_d8_length_code", "input_raster", ""},
		{"raster_flow_length_d8", "operator_raster_d8_length_terminal", "input_raster", ""},
		{"raster_flow_length_d8", "operator_raster_d8_length_outside", "input_raster", ""},
		{"raster_flow_length_d8", "operator_raster_d8_length_invalid", "input_raster", ""},
		{"raster_flow_length_d8", "operator_raster_d8_length_cycle", "input_raster", ""},
		{"raster_flow_length_d8", "operator_raster_d8_length_band", "band", ""},
		{"raster_flow_length_d8", "operator_raster_d8_length_grid", "input_raster", ""},
		{"raster_interpolate_idw", "operator_raster_idw_grid", "reference_raster", ""},
		{"raster_point_density", "operator_raster_point_density_weight", "input_gdf", ""},
		{"raster_line_density", "operator_raster_line_density_crs", "", ""},
		{"raster_vector_zonal_statistics", "operator_vector_zonal_weight_grid", "weights_raster", ""},
		{"raster_vector_zonal_statistics", "operator_vector_zonal_summary_percentiles", "percentiles", ""},
	} {
		operator := map[string]interface{}{"node_index": 1, "operator_id": tc.id}
		if tc.parameter != "" {
			operator["parameter"] = tc.parameter
		}
		if tc.field != "" {
			operator["field"] = tc.field
		}
		diagnostic := map[string]interface{}{"schema_version": "addp.execution-failure/v3", "stage": "execution", "reason": tc.reason, "operator": operator}
		item := &execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"message": "PRIVATE_SCOPE", "diagnostic": diagnostic}}
		got := execution.Observe(item).ErrorDetails
		if got["diagnostic"] == nil {
			t.Fatalf("lost %s diagnostic for %s", tc.id, tc.reason)
		}
		wire, _ := json.Marshal(got)
		if strings.Contains(string(wire), "PRIVATE_SCOPE") {
			t.Fatal("private value leaked")
		}
		operator["field"] = "PRIVATE_FIELD"
		if execution.Observe(item).ErrorDetails["diagnostic"] != nil {
			t.Fatal("accepted a non-contract field")
		}
	}
}

func TestGeometryValidityDiagnosticsSurviveObservationWithoutConfiguredNames(t *testing.T) {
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
		item := &execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"message": "PRIVATE_FIELD GEOS password=value", "diagnostic": diagnostic}}
		got := execution.Observe(item).ErrorDetails
		if got["diagnostic"] == nil {
			t.Fatalf("lost validity diagnostic: %+v", got)
		}
		wire, _ := json.Marshal(got)
		if strings.Contains(string(wire), "PRIVATE_FIELD") || strings.Contains(string(wire), "GEOS") || strings.Contains(string(wire), "password") {
			t.Fatal("private configured field leaked")
		}
		context["field"] = "geometry_valid"
		if execution.Observe(item).ErrorDetails["diagnostic"] != nil {
			t.Fatal("accepted dynamic output field")
		}
	}
}

func TestReferenceSnapDiagnosticsSurviveObservationWithoutPrivateValues(t *testing.T) {
	for _, tc := range []struct{ op, reason, param string }{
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
		item := &execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"message": "PRIVATE_FIELD GEOS password=value", "diagnostic": diagnostic}}
		got := execution.Observe(item).ErrorDetails
		if got["diagnostic"] == nil {
			t.Fatalf("lost validity diagnostic: %+v", got)
		}
		wire, _ := json.Marshal(got)
		if strings.Contains(string(wire), "PRIVATE_FIELD") || strings.Contains(string(wire), "GEOS") || strings.Contains(string(wire), "password") {
			t.Fatal("private configured field leaked")
		}
		context["field"] = "geometry_valid"
		if execution.Observe(item).ErrorDetails["diagnostic"] != nil {
			t.Fatal("accepted dynamic output field")
		}
	}
}

func TestDelimitedHeaderObservationRejectsUnprovenContext(t *testing.T) {
	for _, tc := range []struct{ reason, context string }{
		{"delimited_header_empty", `{"column":2,"first_column":null}`},
		{"delimited_header_empty", `{"column":0}`},
		{"delimited_header_duplicate", `{"column":2,"first_column":2}`},
		{"delimited_header_duplicate", `{"column":2}`},
		{"delimited_header_duplicate", `{"column":2,"first_column":1,"header":"private"}`},
		{"execution_failed", `{"column":2}`},
	} {
		raw := `{"schema_version":"addp.execution-failure/v3","stage":"execution","reason":"` + tc.reason + `","delimited_header":` + tc.context + `}`
		var value interface{}
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			t.Fatal(err)
		}
		observed := execution.Observe(&execution.TaskExecution{Status: "failed", ErrorDetails: models.JSONMap{"diagnostic": value}})
		if observed.ErrorDetails["diagnostic"] != nil {
			t.Fatalf("accepted unproven header context: %s", raw)
		}
	}
}
