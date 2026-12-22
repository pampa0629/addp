package continuous

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	commonSpatial "github.com/addp/common/spatial"
	"github.com/addp/transfer/internal/planner"
	"github.com/twpayne/go-geom"
)

func TestDecodePostgreSQLDebeziumRecordNormalizesSnapshotUpsertAndDelete(t *testing.T) {
	plan := postgresqlCDCAdapterPlan()
	tests := []struct {
		name      string
		key       string
		value     string
		operation string
		wantName  interface{}
	}{
		{
			name: "snapshot", key: `{"id":1}`,
			value:     debeziumEnvelope("r", `null`, `{"id":1,"name":"snapshot"}`, "business", "public", "orders"),
			operation: changeEventOperationSnapshot, wantName: "snapshot",
		},
		{
			name: "upsert", key: `{"id":1}`,
			value:     debeziumEnvelope("u", `{"id":1,"name":"old"}`, `{"id":1,"name":"updated"}`, "business", "public", "orders"),
			operation: changeEventOperationUpsert, wantName: "updated",
		},
		{
			name: "delete", key: `{"id":1}`,
			value:     debeziumEnvelope("d", `{"id":1,"name":"deleted"}`, `null`, "business", "public", "orders"),
			operation: changeEventOperationDelete, wantName: nil,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			event, err := decodePostgreSQLDebeziumRecord(plugin.ChangeRecord{Key: []byte(test.key), Value: []byte(test.value)}, plan)
			if err != nil {
				t.Fatalf("decodePostgreSQLDebeziumRecord() error = %v", err)
			}
			if event.Operation != test.operation || event.Row["id"] != int64(1) || event.Row["name"] != test.wantName {
				t.Fatalf("event = %#v", event)
			}
		})
	}
}

func TestDecodePostgreSQLDebeziumRecordRejectsProtocolEventsWithoutAdvancing(t *testing.T) {
	plan := postgresqlCDCAdapterPlan()
	tests := []struct {
		name  string
		key   []byte
		value []byte
		want  string
	}{
		{name: "tombstone", key: []byte(`{"id":1}`), value: nil, want: "tombstone"},
		{name: "truncate", key: []byte(`{"id":1}`), value: []byte(debeziumEnvelope("t", `null`, `null`, "business", "public", "orders")), want: "unsupported Debezium operation"},
		{name: "message", key: []byte(`{"id":1}`), value: []byte(debeziumEnvelope("m", `null`, `null`, "business", "public", "orders")), want: "unsupported Debezium operation"},
		{name: "source mismatch", key: []byte(`{"id":1}`), value: []byte(debeziumEnvelope("c", `null`, `{"id":1,"name":"bad"}`, "business", "other", "orders")), want: "source table identity"},
		{name: "key mismatch", key: []byte(`{"id":2}`), value: []byte(debeziumEnvelope("c", `null`, `{"id":1,"name":"bad"}`, "business", "public", "orders")), want: "record key does not match"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := decodePostgreSQLDebeziumRecord(plugin.ChangeRecord{Key: test.key, Value: test.value}, plan); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestMySQLSnapshotMarkers(t *testing.T) {
	for _, tc := range []struct {
		op, marker, server string
		valid              bool
	}{
		{"r", "first", "0", true},
		{"r", "true", "0", true},
		{"r", "last", "0", true},
		{"r", "first", "1", false},
		{"r", "false", "0", false},
		{"r", "other", "0", false},
		{"c", "first", "1", false},
	} {
		value := mysqlDebeziumEnvelope(tc.op, `null`, `{"id":1,"name":"order"}`, "business", "orders")
		value = strings.NewReplacer(
			`"snapshot":"last"`, `"snapshot":"`+tc.marker+`"`,
			`"snapshot":"false"`, `"snapshot":"`+tc.marker+`"`,
			`"server_id":0`, `"server_id":`+tc.server,
		).Replace(value)
		event, err := decodeMySQLDebeziumRecord(plugin.ChangeRecord{Key: []byte(`{"id":1}`), Value: []byte(value)}, mysqlCDCAdapterPlan())
		if tc.valid {
			if err != nil || event.Operation != changeEventOperationSnapshot || event.Row["id"] != int64(1) {
				t.Errorf("%+v: snapshot = %#v, error = %v", tc, event, err)
			}
			continue
		}
		var drift *SchemaChangeError
		if !errors.As(err, &drift) || drift.Scope != "Debezium source" {
			t.Errorf("%+v: expected source drift, got %v", tc, err)
		}
	}
}

func TestDecodeMySQLDebeziumRecordNormalizesAndValidatesExactSource(t *testing.T) {
	plan := mysqlCDCAdapterPlan()
	event, err := decodeMySQLDebeziumRecord(plugin.ChangeRecord{
		Key:   []byte(`{"id":1}`),
		Value: []byte(mysqlDebeziumEnvelope("r", `null`, `{"id":1,"name":"snapshot"}`, "business", "orders")),
	}, plan)
	if err != nil {
		t.Fatal(err)
	}
	if event.Operation != changeEventOperationSnapshot || event.Row["id"] != int64(1) || event.Row["name"] != "snapshot" {
		t.Fatalf("MySQL snapshot event = %#v", event)
	}

	unknownSource := strings.Replace(
		mysqlDebeziumEnvelope("c", `null`, `{"id":1,"name":"bad"}`, "business", "orders"),
		`"query":null}`, `"query":null,"new_source_field":true}`, 1,
	)
	_, err = decodeMySQLDebeziumRecord(plugin.ChangeRecord{Key: []byte(`{"id":1}`), Value: []byte(unknownSource)}, plan)
	var schemaErr *SchemaChangeError
	if !errors.As(err, &schemaErr) || schemaErr.Scope != "Debezium source" || !containsTestString(schemaErr.UnexpectedFields, "new_source_field") {
		t.Fatalf("unknown MySQL source field error = %#v", err)
	}

	_, err = decodeMySQLDebeziumRecord(plugin.ChangeRecord{
		Key: []byte(`{"id":1}`), Value: []byte(mysqlDebeziumEnvelope("c", `null`, `{"id":1,"name":"bad"}`, "other", "orders")),
	}, plan)
	if err == nil || !strings.Contains(err.Error(), "source table identity") {
		t.Fatalf("MySQL source mismatch error = %v", err)
	}

	badDeleteBefore := mysqlDebeziumEnvelope("d", `{"id":1,"name":"old","extra":true}`, `null`, "business", "orders")
	_, err = decodeMySQLDebeziumRecord(plugin.ChangeRecord{Key: []byte(`{"id":1}`), Value: []byte(badDeleteBefore)}, plan)
	if !errors.As(err, &schemaErr) || !containsTestString(schemaErr.UnexpectedFields, "extra") {
		t.Fatalf("MySQL delete before schema drift error = %#v", err)
	}
}

func TestDecodeDebeziumSnapshotNotifications(t *testing.T) {
	plan := mysqlCDCAdapterPlan()
	plan.CDC.ConnectorName = "addp-cdc-task42-g1"
	for _, notificationType := range []string{"STARTED", "IN_PROGRESS", "TABLE_SCAN_COMPLETED", "COMPLETED", "SKIPPED"} {
		t.Run(notificationType, func(t *testing.T) {
			value := fmt.Sprintf(`{"id":"notification-1","type":%q,"aggregate_type":"Initial Snapshot","additional_data":{"connector_name":"addp-cdc-task42-g1"},"timestamp":1786528984676}`, notificationType)
			event, err := decodeMySQLDebeziumRecord(plugin.ChangeRecord{Value: []byte(value)}, plan)
			if err != nil {
				t.Fatal(err)
			}
			if event.Operation != changeEventOperationSkip {
				t.Fatalf("operation = %q, want skip", event.Operation)
			}
			if event.SnapshotComplete != (notificationType == "COMPLETED") {
				t.Fatalf("SnapshotComplete = %v for %s", event.SnapshotComplete, notificationType)
			}
		})
	}
}

func TestDecodeDebeziumSnapshotNotificationAcceptsProgressAdditionalData(t *testing.T) {
	plan := mysqlCDCAdapterPlan()
	plan.CDC.ConnectorName = "addp-cdc-task42-g1"
	value := `{"id":"notification-1","type":"IN_PROGRESS","aggregate_type":"Initial Snapshot","additional_data":{"connector_name":"addp-cdc-task42-g1","current_collection_in_progress":"BUSINESS.SPATIAL_FEATURES","data_collections":"BUSINESS.SPATIAL_FEATURES"},"timestamp":1786528984676}`
	event, err := decodeMySQLDebeziumRecord(plugin.ChangeRecord{Value: []byte(value)}, plan)
	if err != nil {
		t.Fatal(err)
	}
	if event.Operation != changeEventOperationSkip || event.SnapshotComplete {
		t.Fatalf("event = %#v", event)
	}
}

func TestDecodeDebeziumSnapshotNotificationRejectsInvalidProgressAdditionalData(t *testing.T) {
	plan := mysqlCDCAdapterPlan()
	plan.CDC.ConnectorName = "expected"
	value := `{"id":"1","type":"IN_PROGRESS","aggregate_type":"Initial Snapshot","additional_data":{"connector_name":"expected","data_collections":["BUSINESS.SPATIAL_FEATURES"]},"timestamp":1}`
	_, err := decodeMySQLDebeziumRecord(plugin.ChangeRecord{Value: []byte(value)}, plan)
	var schemaErr *SchemaChangeError
	if !errors.As(err, &schemaErr) || !containsTestString(schemaErr.IncompatibleFields, "data_collections") {
		t.Fatalf("error = %#v", err)
	}
}

func TestDecodeDebeziumSnapshotNotificationAcceptsTableScanCompletionAdditionalData(t *testing.T) {
	plan := mysqlCDCAdapterPlan()
	plan.CDC.ConnectorName = "expected"
	value := `{"id":"1","type":"TABLE_SCAN_COMPLETED","aggregate_type":"Initial Snapshot","additional_data":{"connector_name":"expected","scanned_collection":"BUSINESS.SPATIAL_FEATURES","total_rows_scanned":"6","status":"SUCCEEDED","data_collections":"BUSINESS.SPATIAL_FEATURES"},"timestamp":1}`
	event, err := decodeMySQLDebeziumRecord(plugin.ChangeRecord{Value: []byte(value)}, plan)
	if err != nil {
		t.Fatal(err)
	}
	if event.Operation != changeEventOperationSkip || event.SnapshotComplete {
		t.Fatalf("event = %#v", event)
	}
}

func TestDecodeDebeziumSnapshotNotificationRejectsWrongConnectorAndUnknownType(t *testing.T) {
	plan := mysqlCDCAdapterPlan()
	plan.CDC.ConnectorName = "expected"
	for _, value := range []string{
		`{"id":"1","type":"COMPLETED","aggregate_type":"Initial Snapshot","additional_data":{"connector_name":"other"},"timestamp":1}`,
		`{"id":"1","type":"PAUSED","aggregate_type":"Initial Snapshot","additional_data":{"connector_name":"expected"},"timestamp":1}`,
		`{"id":"1","type":"COMPLETED","aggregate_type":"Initial Snapshot","additional_data":{},"timestamp":1}`,
	} {
		if _, err := decodeMySQLDebeziumRecord(plugin.ChangeRecord{Value: []byte(value)}, plan); err == nil {
			t.Fatalf("notification %s was accepted", value)
		}
	}
}

func TestMapPartitionRecordsSnapshotCompletedNotificationUsesSkipAndTriggersScan(t *testing.T) {
	plan := mysqlCDCAdapterPlan()
	plan.CDC.ConnectorName = "expected"
	record := plugin.ChangeRecord{
		Partition: "0", Offset: 2, Position: kafkaOffsetPosition("0", 3),
		Value: []byte(`{"id":"1","type":"COMPLETED","aggregate_type":"Initial Snapshot","additional_data":{"connector_name":"expected"},"timestamp":1}`),
	}
	changes, err := mapPartitionRecords([]plugin.ChangeRecord{record}, kafkaOffsetPosition("0", 0), plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].Operation != plugin.TableChangeOperationSkip || changes[0].Row != nil {
		t.Fatalf("mapped notification = %#v", changes)
	}
	if !shouldScanContinuousTargetAfterBatch(plan, []plugin.ChangeRecord{record}) {
		t.Fatal("COMPLETED notification did not mark snapshot complete")
	}
}

func TestDatabaseCDCInitialSnapshotCompletionMarkerSurvivesPositionRoundTrip(t *testing.T) {
	position := withDatabaseCDCInitialSnapshotCommitted(kafkaOffsetPosition("0", 9))
	if !databaseCDCInitialSnapshotCommitted(map[string]plugin.ChangeStreamPosition{"0": position}) {
		t.Fatal("completion marker was not detected")
	}
	encoded, err := json.Marshal(position)
	if err != nil {
		t.Fatal(err)
	}
	var decoded plugin.ChangeStreamPosition
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if !databaseCDCInitialSnapshotCommitted(map[string]plugin.ChangeStreamPosition{"0": decoded}) {
		t.Fatal("completion marker did not survive JSON position round trip")
	}
}

func TestDecodeMySQLDebeziumBinaryUsesStrictBase64(t *testing.T) {
	plan := mysqlCDCAdapterPlan()
	plan.Mappings = append(plan.Mappings, planner.ContinuousFieldPlan{Source: "payload", Target: "payload", Type: datatype.FieldTypeBytes, Nullable: false})
	event, err := decodeMySQLDebeziumRecord(plugin.ChangeRecord{
		Key:   []byte(`{"id":1}`),
		Value: []byte(mysqlDebeziumEnvelope("c", `null`, `{"id":1,"name":"ok","payload":"AQID"}`, "business", "orders")),
	}, plan)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(event.Row["payload"].([]byte), []byte{1, 2, 3}) {
		t.Fatalf("decoded payload = %#v", event.Row["payload"])
	}
	_, err = decodeMySQLDebeziumRecord(plugin.ChangeRecord{
		Key:   []byte(`{"id":1}`),
		Value: []byte(mysqlDebeziumEnvelope("c", `null`, `{"id":1,"name":"ok","payload":"not-base64"}`, "business", "orders")),
	}, plan)
	if !errors.As(err, new(*SchemaChangeError)) {
		t.Fatalf("invalid base64 error = %v, want SchemaChangeError", err)
	}
}

func TestDecodeOracleDebeziumRecordUsesPDBIdentityAndStringNumbers(t *testing.T) {
	plan := oracleCDCAdapterPlan()
	event, err := decodeOracleDebeziumRecord(plugin.ChangeRecord{
		Key:   []byte(`{"ID":"1"}`),
		Value: []byte(oracleDebeziumEnvelope("r", `null`, `{"ID":"1","NAME":"snapshot","CREATED_AT":1768435200000}`, "FREEPDB1", "BUSINESS", "CUSTOMERS")),
	}, plan)
	if err != nil {
		t.Fatal(err)
	}
	if event.Operation != changeEventOperationSnapshot || event.Row["id"] != int64(1) || event.Row["name"] != "snapshot" {
		t.Fatalf("Oracle snapshot event = %#v", event)
	}
	wantTime := time.UnixMilli(1768435200000).UTC()
	if got, ok := event.Row["created_at"].(time.Time); !ok || !got.Equal(wantTime) {
		t.Fatalf("Oracle DATE = %#v, want %s", event.Row["created_at"], wantTime)
	}

	_, err = decodeOracleDebeziumRecord(plugin.ChangeRecord{
		Key:   []byte(`{"ID":"1"}`),
		Value: []byte(oracleDebeziumEnvelope("c", `null`, `{"ID":"1","NAME":"bad","CREATED_AT":1768435200000}`, "OTHERPDB", "BUSINESS", "CUSTOMERS")),
	}, plan)
	if err == nil || !strings.Contains(err.Error(), "source table identity") {
		t.Fatalf("Oracle source mismatch error = %v", err)
	}
}

func TestDecodeOracleDebeziumRecordAcceptsDebezium36LogMinerDiagnostics(t *testing.T) {
	plan := oracleCDCAdapterPlan()
	event, err := decodeOracleDebeziumRecord(plugin.ChangeRecord{
		Key:   []byte(`{"ID":"2"}`),
		Value: []byte(oracleDebeziumEnvelope("c", `null`, `{"ID":"2","NAME":"stream","CREATED_AT":1768435200000}`, "FREEPDB1", "BUSINESS", "CUSTOMERS")),
	}, plan)
	if err != nil {
		t.Fatal(err)
	}
	if event.Operation != changeEventOperationUpsert || event.Row["id"] != int64(2) || event.Row["name"] != "stream" {
		t.Fatalf("Oracle streaming event = %#v", event)
	}
}

func TestDecodeOracleDebeziumRecordBlocksSourceFieldDrift(t *testing.T) {
	plan := oracleCDCAdapterPlan()
	tests := []struct {
		name        string
		op          string
		after       string
		before      string
		wantMissing string
		wantExtra   string
	}{
		{
			name:      "unexpected after field",
			op:        "c",
			after:     `{"ID":"2","NAME":"stream","CREATED_AT":1768435200000,"NEW_FIELD":"blocked"}`,
			before:    `null`,
			wantExtra: "NEW_FIELD",
		},
		{
			name:        "missing before field",
			op:          "d",
			after:       `null`,
			before:      `{"ID":"2","CREATED_AT":1768435200000}`,
			wantMissing: "NAME",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := decodeOracleDebeziumRecord(plugin.ChangeRecord{
				Key:   []byte(`{"ID":"2"}`),
				Value: []byte(oracleDebeziumEnvelope(test.op, test.before, test.after, "FREEPDB1", "BUSINESS", "CUSTOMERS")),
			}, plan)
			var schemaErr *SchemaChangeError
			if !errors.As(err, &schemaErr) || schemaErr.Scope == "" {
				t.Fatalf("error = %#v, want SchemaChangeError", err)
			}
			if test.wantMissing != "" && !containsTestString(schemaErr.MissingFields, test.wantMissing) {
				t.Fatalf("missing fields = %#v, want %q", schemaErr.MissingFields, test.wantMissing)
			}
			if test.wantExtra != "" && !containsTestString(schemaErr.UnexpectedFields, test.wantExtra) {
				t.Fatalf("unexpected fields = %#v, want %q", schemaErr.UnexpectedFields, test.wantExtra)
			}
		})
	}
}

func TestDecodeOracleSpatialMirrorRecordConvertsWKBAndIgnoresUnavailableBeforeGeometry(t *testing.T) {
	plan := oracleCDCAdapterPlan()
	plan.Mappings = []planner.ContinuousFieldPlan{
		{Source: "ID", Target: "id", Type: datatype.FieldTypeBigInt, Nullable: false},
		{Source: "NAME", Target: "name", Type: datatype.FieldTypeString, Nullable: false},
		{Source: "SHAPE", Target: "geometry", Type: datatype.FieldTypeGeometry, Nullable: false},
	}
	plan.CDC.Table = "CUSTOMER_LOCATIONS"
	plan.CDC.CaptureTable = "ADDP_M_2"
	plan.CDC.SpatialInfo = datatype.NewSingleGeometrySpatialInfo("SHAPE", "Point", 4326, 2)

	before := `{"ID":"1","NAME":"old","SHAPE":"X19kZWJleml1bV91bmF2YWlsYWJsZV92YWx1ZQ=="}`
	after := `{"ID":"1","NAME":"updated","SHAPE":"AAAAAAFAXRlocrAgxUBD9DlYEGJO"}`
	event, err := decodeOracleDebeziumRecord(plugin.ChangeRecord{
		Key:   []byte(`{"ID":"1"}`),
		Value: []byte(oracleDebeziumEnvelope("u", before, after, "FREEPDB1", "BUSINESS", "ADDP_M_2")),
	}, plan)
	if err != nil {
		t.Fatal(err)
	}
	geometry, err := commonSpatial.ParseGeometryBytes(event.Row["geometry"].([]byte))
	if err != nil {
		t.Fatal(err)
	}
	if event.Operation != changeEventOperationUpsert || geometry.SRID() != 4326 || geometryTopology(geometry) != datatype.GeometryTypePoint {
		t.Fatalf("Oracle Spatial event = %#v geometry=%#v", event, geometry)
	}
}

func TestDecodeOracleSpatialMirrorRecordConvertsGeoJSONXYZ(t *testing.T) {
	plan := oracleCDCAdapterPlan()
	plan.Mappings = []planner.ContinuousFieldPlan{
		{Source: "ID", Target: "id", Type: datatype.FieldTypeBigInt, Nullable: false},
		{Source: "NAME", Target: "name", Type: datatype.FieldTypeString, Nullable: false},
		{Source: "SHAPE", Target: "geometry", Type: datatype.FieldTypeGeometry, Nullable: false},
	}
	plan.CDC.Table = "ADDP_M_Z"
	plan.CDC.CaptureTable = "ADDP_M_Z"
	plan.CDC.SpatialInfo = datatype.NewSingleGeometrySpatialInfo("SHAPE", "Point", 4326, 3)
	after := `{"ID":"1","NAME":"xyz","SHAPE":"{\"type\":\"Point\",\"coordinates\":[1,2,3]}"}`
	event, err := decodeOracleDebeziumRecord(plugin.ChangeRecord{
		Key:   []byte(`{"ID":"1"}`),
		Value: []byte(oracleDebeziumEnvelope("c", `null`, after, "FREEPDB1", "BUSINESS", "ADDP_M_Z")),
	}, plan)
	if err != nil {
		t.Fatal(err)
	}
	geometry, err := commonSpatial.ParseGeometryBytes(event.Row["geometry"].([]byte))
	if err != nil {
		t.Fatal(err)
	}
	if geometry.Layout() != geom.XYZ || geometry.SRID() != 4326 || geometryTopology(geometry) != datatype.GeometryTypePoint {
		t.Fatalf("Oracle Spatial XYZ event geometry=%#v layout=%v", geometry, geometry.Layout())
	}
	if got := geometry.FlatCoords(); len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 3 {
		t.Fatalf("Oracle Spatial XYZ flat coords=%v", got)
	}
}

func TestDecodeOracleDebeziumRecordRejectsIncompatibleLogMinerDiagnostics(t *testing.T) {
	plan := oracleCDCAdapterPlan()
	tests := []struct {
		name        string
		oldFragment string
		newFragment string
		field       string
	}{
		{name: "commit timestamp string", oldFragment: `"commit_ts_ms":1`, newFragment: `"commit_ts_ms":"1"`, field: "commit_ts_ms"},
		{name: "negative start timestamp", oldFragment: `"start_ts_ms":1`, newFragment: `"start_ts_ms":-1`, field: "start_ts_ms"},
		{name: "numeric start SCN", oldFragment: `"start_scn":"2102934"`, newFragment: `"start_scn":2102934`, field: "start_scn"},
		{name: "transaction sequence string", oldFragment: `"txSeq":1`, newFragment: `"txSeq":"1"`, field: "txSeq"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			value := strings.Replace(
				oracleDebeziumEnvelope("c", `null`, `{"ID":"2","NAME":"stream","CREATED_AT":1768435200000}`, "FREEPDB1", "BUSINESS", "CUSTOMERS"),
				test.oldFragment,
				test.newFragment,
				1,
			)
			_, err := decodeOracleDebeziumRecord(plugin.ChangeRecord{Key: []byte(`{"ID":"2"}`), Value: []byte(value)}, plan)
			var schemaErr *SchemaChangeError
			if !errors.As(err, &schemaErr) || !containsTestString(schemaErr.IncompatibleFields, test.field) {
				t.Fatalf("error = %#v, want incompatible field %q", err, test.field)
			}
		})
	}
}

func TestDecodePostgreSQLDebeziumRecordReportsSchemaDiff(t *testing.T) {
	plan := postgresqlCDCAdapterPlan()
	value := debeziumEnvelope("c", `null`, `{"id":1,"name":"ok","extra":true}`, "business", "public", "orders")
	_, err := decodePostgreSQLDebeziumRecord(plugin.ChangeRecord{Key: []byte(`{"id":1}`), Value: []byte(value)}, plan)
	var schemaErr *SchemaChangeError
	if !errors.As(err, &schemaErr) {
		t.Fatalf("error = %v, want SchemaChangeError", err)
	}
	if len(schemaErr.UnexpectedFields) != 1 || schemaErr.UnexpectedFields[0] != "extra" {
		t.Fatalf("schema diff = %#v", schemaErr)
	}
}

func TestDecodePostgreSQLDebeziumRecordReportsEnvelopeAndSourceSchemaDiff(t *testing.T) {
	plan := postgresqlCDCAdapterPlan()
	tests := []struct {
		name       string
		value      string
		scope      string
		missing    string
		unexpected string
	}{
		{
			name:  "missing envelope source",
			value: `{"before":null,"after":{"id":1,"name":"ok"},"op":"c","ts_ms":1,"ts_us":1000,"ts_ns":1000000,"transaction":null}`,
			scope: "Debezium envelope", missing: "source",
		},
		{
			name:  "unknown envelope field",
			value: strings.TrimSuffix(debeziumEnvelope("c", `null`, `{"id":1,"name":"ok"}`, "business", "public", "orders"), "}") + `,"new_field":true}`,
			scope: "Debezium envelope", unexpected: "new_field",
		},
		{
			name:  "missing source table",
			value: strings.Replace(debeziumEnvelope("c", `null`, `{"id":1,"name":"ok"}`, "business", "public", "orders"), `,"table":"orders"`, "", 1),
			scope: "Debezium source", missing: "table",
		},
		{
			name:  "unknown source field",
			value: strings.Replace(debeziumEnvelope("c", `null`, `{"id":1,"name":"ok"}`, "business", "public", "orders"), `,"origin_lsn":1}`, `,"origin_lsn":1,"new_source_field":true}`, 1),
			scope: "Debezium source", unexpected: "new_source_field",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := decodePostgreSQLDebeziumRecord(plugin.ChangeRecord{Key: []byte(`{"id":1}`), Value: []byte(test.value)}, plan)
			var schemaErr *SchemaChangeError
			if !errors.As(err, &schemaErr) {
				t.Fatalf("error = %v, want SchemaChangeError", err)
			}
			if schemaErr.Scope != test.scope || (test.missing != "" && !containsTestString(schemaErr.MissingFields, test.missing)) ||
				(test.unexpected != "" && !containsTestString(schemaErr.UnexpectedFields, test.unexpected)) {
				t.Fatalf("schema diff = %#v", schemaErr)
			}
		})
	}
}

func TestCoerceContinuousValueAcceptsFrozenDebeziumSchemalessTypes(t *testing.T) {
	tests := []struct {
		name      string
		value     interface{}
		fieldType datatype.FieldType
		want      interface{}
	}{
		{name: "decimal string", value: "12345678901234567890.1234", fieldType: datatype.FieldTypeDecimal, want: "12345678901234567890.1234"},
		{name: "date epoch days", value: pluginJSONNumber("1"), fieldType: datatype.FieldTypeDate, want: "1970-01-02"},
		{name: "time epoch millis", value: pluginJSONNumber("3723004"), fieldType: datatype.FieldTypeTime, want: "01:02:03.004"},
		{name: "timestamp epoch millis", value: pluginJSONNumber("1704164645006"), fieldType: datatype.FieldTypeTimestamp, want: time.Date(2024, 1, 2, 3, 4, 5, 6_000_000, time.UTC)},
		{name: "zoned timestamp", value: "2024-01-02T03:04:05.006Z", fieldType: datatype.FieldTypeTimestamp, want: time.Date(2024, 1, 2, 3, 4, 5, 6_000_000, time.UTC)},
		{name: "json logical string", value: `{"enabled":true}`, fieldType: datatype.FieldTypeJSON, want: `{"enabled":true}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := coerceContinuousValue(test.value, test.fieldType)
			if err != nil {
				t.Fatalf("coerceContinuousValue() error = %v", err)
			}
			if !equalContinuousTestValue(got, test.want) {
				t.Fatalf("coerceContinuousValue() = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestDecodePostgreSQLDebeziumRecordReportsIncompatibleField(t *testing.T) {
	plan := postgresqlCDCAdapterPlan()
	value := debeziumEnvelope("c", `null`, `{"id":1,"name":123}`, "business", "public", "orders")
	_, err := decodePostgreSQLDebeziumRecord(plugin.ChangeRecord{Key: []byte(`{"id":1}`), Value: []byte(value)}, plan)
	var schemaErr *SchemaChangeError
	if !errors.As(err, &schemaErr) {
		t.Fatalf("error = %v, want SchemaChangeError", err)
	}
	if schemaErr.Scope != "Debezium after" || !containsTestString(schemaErr.IncompatibleFields, "name") {
		t.Fatalf("schema diff = %#v", schemaErr)
	}
}

func TestDecodePostgreSQLDebeziumGeometryAsEWKB(t *testing.T) {
	plan := postgresqlCDCGeometryAdapterPlan("MultiPolygon", 4549, 2)
	geometry := geom.NewMultiPolygonFlat(geom.XY, []float64{
		0, 0, 10, 0, 10, 10, 0, 0,
	}, [][]int{{8}})
	wkb, err := commonSpatial.GeomToEWKB(geometry, 4549)
	if err != nil {
		t.Fatal(err)
	}
	geometryValue, err := json.Marshal(map[string]interface{}{
		"wkb": base64.StdEncoding.EncodeToString(wkb), "srid": 4549,
	})
	if err != nil {
		t.Fatal(err)
	}
	after := `{"id":1,"shape":` + string(geometryValue) + `}`
	event, err := decodePostgreSQLDebeziumRecord(plugin.ChangeRecord{
		Key:   []byte(`{"id":1}`),
		Value: []byte(debeziumEnvelope("c", `null`, after, "business", "public", "orders")),
	}, plan)
	if err != nil {
		t.Fatalf("decodePostgreSQLDebeziumRecord() error = %v", err)
	}
	ewkb, ok := event.Row["geometry"].([]byte)
	if !ok || len(ewkb) == 0 {
		t.Fatalf("geometry row value = %T, want non-empty []byte EWKB", event.Row["geometry"])
	}
	decoded, err := commonSpatial.DecodeGeometryValue(ewkb, "ewkb", 0)
	if err != nil {
		t.Fatalf("decode EWKB: %v", err)
	}
	if decoded.SRID() != 4549 {
		t.Fatalf("EWKB SRID = %d, want 4549", decoded.SRID())
	}
	if _, ok := decoded.(*geom.MultiPolygon); !ok {
		t.Fatalf("EWKB geometry = %T, want *geom.MultiPolygon", decoded)
	}
}

func TestDecodePostgreSQLDebeziumGeometryRejectsSchemaDrift(t *testing.T) {
	pointXY := geom.NewPointFlat(geom.XY, []float64{1, 2})
	pointXYZ := geom.NewPointFlat(geom.XYZ, []float64{1, 2, 3})
	multiPolygon := geom.NewMultiPolygonFlat(geom.XY, []float64{0, 0, 1, 0, 1, 1, 0, 0}, [][]int{{8}})
	encode := func(geometry geom.T) string {
		wkb, err := commonSpatial.GeomToWKB(geometry)
		if err != nil {
			t.Fatal(err)
		}
		return base64.StdEncoding.EncodeToString(wkb)
	}
	tests := []struct {
		name  string
		value map[string]interface{}
	}{
		{name: "unexpected member", value: map[string]interface{}{"wkb": encode(multiPolygon), "srid": 4549, "encoding": "wkb"}},
		{name: "wrong srid", value: map[string]interface{}{"wkb": encode(multiPolygon), "srid": 4326}},
		{name: "wrong topology", value: map[string]interface{}{"wkb": encode(pointXY), "srid": 4549}},
		{name: "wrong dimension", value: map[string]interface{}{"wkb": encode(pointXYZ), "srid": 4549}},
		{name: "invalid base64", value: map[string]interface{}{"wkb": "not-base64", "srid": 4549}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			plan := postgresqlCDCGeometryAdapterPlan("MultiPolygon", 4549, 2)
			geometryValue, err := json.Marshal(test.value)
			if err != nil {
				t.Fatal(err)
			}
			after := `{"id":1,"shape":` + string(geometryValue) + `}`
			_, err = decodePostgreSQLDebeziumRecord(plugin.ChangeRecord{
				Key:   []byte(`{"id":1}`),
				Value: []byte(debeziumEnvelope("c", `null`, after, "business", "public", "orders")),
			}, plan)
			var schemaErr *SchemaChangeError
			if !errors.As(err, &schemaErr) || !containsTestString(schemaErr.IncompatibleFields, "shape") {
				t.Fatalf("error = %v, want incompatible geometry field", err)
			}
		})
	}
}

func pluginJSONNumber(value string) interface{} {
	var decoded interface{}
	decoder := json.NewDecoder(strings.NewReader(value))
	decoder.UseNumber()
	_ = decoder.Decode(&decoded)
	return decoded
}

func equalContinuousTestValue(got, want interface{}) bool {
	gotTime, gotIsTime := got.(time.Time)
	wantTime, wantIsTime := want.(time.Time)
	if gotIsTime || wantIsTime {
		return gotIsTime && wantIsTime && gotTime.Equal(wantTime)
	}
	return got == want
}

func containsTestString(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}

func postgresqlCDCAdapterPlan() *planner.ContinuousPlan {
	return &planner.ContinuousPlan{
		Envelope: planner.ContinuousEnvelopePostgreSQLDebezium,
		Mappings: []planner.ContinuousFieldPlan{
			{Source: "id", Target: "id", Type: datatype.FieldTypeBigInt, Nullable: false},
			{Source: "name", Target: "name", Type: datatype.FieldTypeString, Nullable: true},
		},
		SourceKeys: []string{"id"},
		Target:     planner.ContinuousTargetPlan{Keys: []string{"id"}},
		CDC: &planner.DatabaseCDCSourcePlan{
			Provider: "postgresql", Database: "business", Schema: "public", Table: "orders",
		},
	}
}

func postgresqlCDCGeometryAdapterPlan(geometryType string, srid, dimension int) *planner.ContinuousPlan {
	plan := postgresqlCDCAdapterPlan()
	plan.Mappings = []planner.ContinuousFieldPlan{
		{Source: "id", Target: "id", Type: datatype.FieldTypeBigInt, Nullable: false},
		{Source: "shape", Target: "geometry", Type: datatype.FieldTypeGeometry, Nullable: true},
	}
	plan.CDC.SpatialInfo = datatype.NewSingleGeometrySpatialInfo("shape", geometryType, srid, dimension)
	return plan
}

func mysqlCDCAdapterPlan() *planner.ContinuousPlan {
	return &planner.ContinuousPlan{
		Envelope: planner.ContinuousEnvelopeMySQLDebezium,
		Mappings: []planner.ContinuousFieldPlan{
			{Source: "id", Target: "id", Type: datatype.FieldTypeBigInt, Nullable: false},
			{Source: "name", Target: "name", Type: datatype.FieldTypeString, Nullable: true},
		},
		SourceKeys: []string{"id"}, Target: planner.ContinuousTargetPlan{Keys: []string{"id"}},
		CDC: &planner.DatabaseCDCSourcePlan{Provider: "mysql", ConnectorName: "test-connector", Database: "business", Table: "orders"},
	}
}

func oracleCDCAdapterPlan() *planner.ContinuousPlan {
	return &planner.ContinuousPlan{
		Envelope: planner.ContinuousEnvelopeOracleDebezium,
		Mappings: []planner.ContinuousFieldPlan{
			{Source: "ID", Target: "id", Type: datatype.FieldTypeBigInt, Nullable: false},
			{Source: "NAME", Target: "name", Type: datatype.FieldTypeString, Nullable: true},
			{Source: "CREATED_AT", Target: "created_at", Type: datatype.FieldTypeTimestamp, Nullable: false},
		},
		SourceKeys: []string{"ID"}, Target: planner.ContinuousTargetPlan{Keys: []string{"id"}},
		CDC: &planner.DatabaseCDCSourcePlan{Provider: "oracle", ConnectorName: "test-connector", Database: "FREEPDB1", Schema: "BUSINESS", Table: "CUSTOMERS"},
	}
}

func debeziumEnvelope(op, before, after, database, schema, table string) string {
	return `{"before":` + before + `,"after":` + after + `,"source":{` +
		`"version":"3.6.0.Final","connector":"postgresql","name":"addp",` +
		`"ts_ms":1,"snapshot":"false","db":"` + database + `","sequence":"[]",` +
		`"ts_us":1000,"ts_ns":1000000,"schema":"` + schema + `","table":"` + table + `",` +
		`"txId":1,"lsn":1,"xmin":null,"origin":"postgresql","origin_lsn":1},"op":"` + op + `","ts_ms":1,"ts_us":1000,"ts_ns":1000000,"transaction":null}`
}

func mysqlDebeziumEnvelope(op, before, after, database, table string) string {
	serverID := "1"
	snapshot := "false"
	if op == "r" {
		serverID = "0"
		snapshot = "last"
	}
	return `{"before":` + before + `,"after":` + after + `,"source":{` +
		`"version":"3.6.0.Final","connector":"mysql","name":"addp",` +
		`"ts_ms":1,"snapshot":"` + snapshot + `","db":"` + database + `","sequence":null,` +
		`"ts_us":1000,"ts_ns":1000000,"table":"` + table + `","server_id":` + serverID + `,` +
		`"gtid":null,"file":"binlog.000001","pos":4,"row":0,"thread":1,"query":null},` +
		`"op":"` + op + `","ts_ms":1,"ts_us":1000,"ts_ns":1000000,"transaction":null}`
}

func oracleDebeziumEnvelope(op, before, after, database, schema, table string) string {
	snapshot := "false"
	logMinerDiagnostics := `"txId":"06001c00c5020000","commit_scn":"2102935","lcr_position":null,"rs_id":"0x000014.00005d59.0010","ssn":0,"redo_thread":1,` +
		`"user_name":"BUSINESS","redo_sql":null,"row_id":"AAAAAAAAYAAAAAPAAA","commit_ts_ms":1,"start_scn":"2102934","start_ts_ms":1,"txSeq":1`
	if op == "r" {
		snapshot = "first"
		logMinerDiagnostics = `"txId":null,"commit_scn":null,"lcr_position":null,"rs_id":null,"ssn":0,"redo_thread":null,` +
			`"user_name":null,"redo_sql":null,"row_id":null,"commit_ts_ms":null,"start_scn":null,"start_ts_ms":null,"txSeq":null`
	}
	return `{"before":` + before + `,"after":` + after + `,"source":{` +
		`"version":"3.6.0.Final","connector":"oracle","name":"addp",` +
		`"ts_ms":1,"snapshot":"` + snapshot + `","db":"` + database + `","sequence":null,` +
		`"ts_us":1000,"ts_ns":1000000,"schema":"` + schema + `","table":"` + table + `",` +
		`"scn":"2102934",` + logMinerDiagnostics + `},` +
		`"op":"` + op + `","ts_ms":1,"ts_us":1000,"ts_ns":1000000,"transaction":null}`
}
