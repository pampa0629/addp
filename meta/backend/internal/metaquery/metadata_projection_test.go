package metaquery

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/addp/common/datatype"
	"github.com/addp/meta/internal/models"
)

func TestMetadataProjectionListsSMWUMapNamesWithoutSourceFacts(t *testing.T) {
	item := models.MetaItemLite{
		ItemType: "file",
		Attributes: map[string]interface{}{
			"item": map[string]interface{}{"format": "smwu", "layout": "single"},
			"format_info": map[string]interface{}{
				"smwu": map[string]interface{}{
					"maps": map[string]interface{}{
						"China_4326": map[string]interface{}{"direct_sources_resolved": false},
						"China": map[string]interface{}{
							"direct_sources_resolved": true,
							"sources": map[string]interface{}{
								"private-alias": map[string]interface{}{"catalog_path": "private/land.udb"},
							},
						},
					},
				},
			},
		},
	}
	expected := map[string]interface{}{"smwu": map[string]interface{}{
		"map_names": []string{"China", "China_4326"},
	}}
	if got := MetadataOnlyItem(item).Attributes["format_info"]; !reflect.DeepEqual(got, expected) {
		t.Fatalf("SMWU structure projection = %#v, want only sorted map names", got)
	}
}

func TestMetadataProjectionPreservesNestedStructureWithoutContentOrMutation(t *testing.T) {
	secret := "private-content-marker"
	leaf := datatype.FieldInfo{Enum: &datatype.EnumInfo{Name: "example.State", Symbols: []string{"z", "A", "a"}}, Name: "value", Type: datatype.FieldTypeString, NativeType: "enum", Comment: secret, DefaultExpression: secret, GenerationExpression: secret}
	field := datatype.FieldInfo{Name: "nested", Fields: []datatype.FieldInfo{leaf}, Element: &leaf, MapValue: &leaf, Comment: secret}
	count := int64(91)
	item := models.MetaItemLite{ID: 3, TenantID: 7, EngineID: 9, NodeID: 2, Name: "visible", FullName: "public.visible", Fingerprint: "fp", RowCount: &count, SizeBytes: &count,
		Attributes: map[string]interface{}{
			"item":         map[string]interface{}{"data_type": "table", "format": "postgresql", "layout": "single", "sample": secret},
			"storage":      map[string]interface{}{"physical_path": secret},
			"type_info":    map[string]interface{}{"container": map[string]interface{}{"children": []interface{}{map[string]interface{}{"name": "roads", "child_kind": "feature_class", "data_type": "table", "row_count": 99, "native": secret, "sample": secret}}, "default_child": "roads", "child_count": 99}, "table": datatype.TableInfoPayload(&datatype.TableInfo{Name: "visible", Fields: []datatype.FieldInfo{field}, RowCount: &count, Native: map[string]interface{}{"sample": secret}})},
			"capabilities": map[string]interface{}{"statistics": map[string]interface{}{"sample": secret}, "spatial": map[string]interface{}{"srid": 4326, "extent": []float64{1, 2, 3, 4}}},
		}}
	before, _ := json.Marshal(item)
	safe := MetadataOnlyItem(item)
	encoded, err := json.Marshal(safe)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{secret, `"row_count"`, `"size_bytes"`, `"extent"`, `"storage"`, `"statistics"`} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("projection leaked %s: %s", forbidden, encoded)
		}
	}
	container := safe.Attributes["type_info"].(map[string]interface{})["container"].(map[string]interface{})
	if container["default_child"] != "roads" || len(container["children"].([]interface{})) != 1 {
		t.Fatal("container structure lost")
	}
	table := tableInfoFromMetaAttributes(safe.Attributes)
	if table == nil || len(table.Fields) != 1 || len(table.Fields[0].Fields) != 1 || table.Fields[0].Element == nil || table.Fields[0].Fields[0].NativeType != "enum" || table.Fields[0].Element.Name != "value" {
		t.Fatalf("nested schema lost: %s", encoded)
	}
	for _, f := range []datatype.FieldInfo{table.Fields[0].Fields[0], *table.Fields[0].Element, *table.Fields[0].MapValue} {
		if f.Enum == nil || f.Enum.Name != "example.State" || strings.Join(f.Enum.Symbols, ",") != "z,A,a" {
			t.Fatalf("enum structure lost: %#v", f)
		}
	}
	direct := metadataOnlyFields([]datatype.FieldInfo{leaf})
	direct[0].Enum.Symbols[0] = "changed"
	if leaf.Enum.Symbols[0] != "z" {
		t.Fatal("projection shares enum symbols")
	}
	if safe.ID != item.ID || safe.Fingerprint != item.Fingerprint || safe.FullName != item.FullName || !strings.Contains(string(encoded), `"srid":4326`) {
		t.Fatalf("identity/CRS lost: %s", encoded)
	}
	after, _ := json.Marshal(item)
	if string(before) != string(after) {
		t.Fatal("projection mutated owner snapshot")
	}
	// Machine readers still project the stored facts, including statistics.
	raw, err := SpatialMetadataFromItem(models.MetaItem{Attributes: item.Attributes, RowCount: item.RowCount})
	if err != nil || raw.RowCount != count || len(raw.Extent) != 4 {
		t.Fatalf("machine facts changed: %+v %v", raw, err)
	}
}

func TestIcebergMetadataProjection(t *testing.T) {
	const tableUUID = "c49115b7-9523-410a-b92a-405b4910d4c9"
	const snapshot = "8540610258537798545"
	var item models.MetaItemLite
	err := json.Unmarshal([]byte(`{"item_type":"table","attributes":{
		"schema_version":1,"item":{"data_type":"table","format":"iceberg","layout":"single"},
		"type_info":{"table":{"name":"records","kind":"table","row_count":97,
			"native":{"table_uuid":"`+tableUUID+`","metadata_location":"s3://hidden/path","secret":"hidden"},
			"comment":"hidden"}}}}`), &item)
	if err != nil {
		t.Fatal(err)
	}
	table := item.Attributes["type_info"].(map[string]any)["table"].(map[string]any)
	native := table["native"].(map[string]any)
	project := func() *datatype.TableInfo {
		t.Helper()
		attrs := MetadataOnlyItem(item).Attributes
		encoded, err := json.Marshal(attrs)
		if err != nil || strings.Contains(string(encoded), "hidden") || strings.Contains(string(encoded), "row_count") {
			t.Fatalf("private fields in structure: %s, %v", encoded, err)
		}
		info := tableInfoFromMetaAttributes(attrs)
		if info == nil || info.Native["table_uuid"] != tableUUID {
			t.Fatalf("missing UUID: %s", encoded)
		}
		return info
	}
	if got := project(); len(got.Native) != 1 || len(got.Fields) != 0 {
		t.Fatalf("invented basic facts: %+v", got)
	}
	table["fields"] = []datatype.FieldInfo{{Name: "a.b", NativeType: "timestamp", Comment: "hidden", DefaultExpression: "hidden"}}
	if err := json.Unmarshal([]byte(`{"format_version":2,"schema_id":0,"spec_id":0,
		"schema":{"fields":[{"id":14,"name":"a.b","doc":"hidden","initial-default":"hidden"}]},
		"partition_spec":{"fields":[{"source-id":14,"transform":"day","hidden":true}]}}`), &native); err != nil {
		t.Fatal(err)
	}
	info := project()
	if len(info.Fields) != 1 || info.Fields[0].NativeType != "timestamp" || info.Native["snapshot_id"] != nil {
		t.Fatalf("wrong empty table: %+v", info)
	}
	native["snapshot_id"] = snapshot
	got, _ := json.Marshal(project().Native)
	for _, want := range []string{`"snapshot_id":"` + snapshot + `"`, `"id":14`, `"source-id":14`, `"transform":"day"`, `"schema_id":0`, `"spec_id":0`, `"format_version":2`} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
	native["snapshot_id"] = "s3://hidden"
	project()
	native["snapshot_id"] = snapshot
	native["schema"] = []any{123, 125}
	if got := project(); len(got.Native) != 1 || len(got.Fields) != 1 || got.Fields[0].Name != "a.b" {
		t.Fatalf("incomplete declaration leaked or hid safe standard fields: %+v", got)
	}
	if native["metadata_location"] != "s3://hidden/path" {
		t.Fatal("source metadata was mutated")
	}
}
