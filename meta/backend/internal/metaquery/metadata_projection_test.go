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
