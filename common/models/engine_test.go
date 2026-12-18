package models

import (
	"encoding/json"
	"testing"
)

func TestEngineDecodesCapabilitiesView(t *testing.T) {
	var engine Engine
	if err := json.Unmarshal([]byte(`{
		"id":1,
		"name":"GeoPython Workflow",
		"engine_type":"geopython_workflow",
		"connection_info":{},
		"capabilities_view":{
			"summary":[{"id":"workflow","label_key":"system.engine.capabilityView.summary.workflow"}],
			"sections":[{"id":"compute","title_key":"system.engine.capabilityView.sections.compute"}],
			"json_view":[{"key":"schema_version","value":"engine.capabilities/v1"}]
		}
	}`), &engine); err != nil {
		t.Fatalf("unmarshal engine: %v", err)
	}

	if engine.CapabilitiesView == nil {
		t.Fatal("CapabilitiesView is nil")
	}
	if got := engine.CapabilitiesView.Summary[0].ID; got != "workflow" {
		t.Fatalf("summary id = %q, want workflow", got)
	}
	if got := engine.CapabilitiesView.Sections[0].ID; got != "compute" {
		t.Fatalf("section id = %q, want compute", got)
	}
	if got := engine.CapabilitiesView.JSONView[0].Value; got != "engine.capabilities/v1" {
		t.Fatalf("json view value = %q, want engine.capabilities/v1", got)
	}
}

func TestConnectionInfoScansStringAndBytes(t *testing.T) {
	var fromString ConnectionInfo
	if err := fromString.Scan(`{"host":"127.0.0.1","port":8103}`); err != nil {
		t.Fatalf("scan string: %v", err)
	}
	if got := fromString["host"]; got != "127.0.0.1" {
		t.Fatalf("host = %#v, want 127.0.0.1", got)
	}
	if got := fromString["port"]; got != float64(8103) {
		t.Fatalf("port = %#v, want 8103", got)
	}

	var fromBytes ConnectionInfo
	if err := fromBytes.Scan([]byte(`{"database":"gisdb"}`)); err != nil {
		t.Fatalf("scan bytes: %v", err)
	}
	if got := fromBytes["database"]; got != "gisdb" {
		t.Fatalf("database = %#v, want gisdb", got)
	}
}

func TestStoredJSONReplacesPreviousRow(t *testing.T) {
	conn := ConnectionInfo{"host": "previous", "port": 3333}
	if err := conn.Scan([]byte(`{"host":"current"}`)); err != nil || len(conn) != 1 || conn["host"] != "current" {
		t.Errorf("previous columns survived: %v, %v", conn, err)
	}
	if err := conn.Scan(nil); err != nil || conn != nil {
		t.Errorf("SQL NULL retained fields: %v", err)
	}
	raw := JSONString(`{"previous":true}`)
	if err := raw.Scan(nil); err != nil || raw != "" {
		t.Errorf("SQL NULL retained JSONString: %v", err)
	}
}

func TestStoredJSONNumbers(t *testing.T) {
	const input = `{"ordinary":42,"fraction":1.25,"engine_id":9007199254740993,"nested":[{"min":-9223372036854775808,"max":9223372036854775807,"decimal":1234567890.1234567891,"zero":0,"null":null}]}`
	for _, src := range []any{input, []byte(input)} {
		var m JSONMap
		if err := m.Scan(src); err != nil {
			t.Fatal(err)
		}
		if m["ordinary"] != float64(42) || m["fraction"] != 1.25 {
			t.Fatal("ordinary number type changed")
		}
		if v, ok := m.GetInt("engine_id"); !ok || int64(v) != 9007199254740993 {
			t.Errorf("engine_id=%v ok=%v", v, ok)
		}
		got, err := m.Clone().Value()
		if err != nil {
			t.Fatal(err)
		}
		const want = `{"engine_id":9007199254740993,"fraction":1.25,"nested":[{"decimal":1234567890.1234567891,"max":9223372036854775807,"min":-9223372036854775808,"null":null,"zero":0}],"ordinary":42}`
		if string(got.([]byte)) != want {
			t.Errorf("numeric round trip: %s", got)
		}
		if err := m.Scan(input + " {}"); err == nil {
			t.Fatal("accepted trailing object")
		}
		if err := m.Scan(nil); err != nil || m == nil || len(m) != 0 {
			t.Fatal("SQL NULL must produce an empty JSONMap")
		}
	}
}

func TestStoredJSONIntBounds(t *testing.T) {
	var m JSONMap
	if err := m.Scan(`{"negative":-9007199254740993,"max":9223372036854775807,"overflow":9223372036854775808,"fraction":1.25,"scientific":1.0e3,"plain":1.00}`); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int64{"negative": -9007199254740993, "max": 9223372036854775807, "scientific": 1000, "plain": 1} {
		if n, ok := m.GetInt(key); !ok || int64(n) != want {
			t.Errorf("%s=%d ok=%v", key, n, ok)
		}
	}
	for _, key := range []string{"fraction", "overflow"} {
		if n, ok := m.GetInt(key); ok || n != 0 {
			t.Errorf("%s became %d ok=%v", key, n, ok)
		}
	}
}
