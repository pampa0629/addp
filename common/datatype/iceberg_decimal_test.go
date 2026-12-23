package datatype

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestIcebergDecimalBinding(t *testing.T) {
	for _, native := range []string{"decimal", "decimal(0,0)", "decimal(39,0)", "decimal(1,2)", "decimal(10,-1)", "decimal(8,)", "decimal(2,1)x"} {
		if _, ok := ParseIcebergDecimal(native); ok {
			t.Fatalf("accepted %q", native)
		}
	}
	for _, bad := range []string{`{}`, `null`, `{"precision":1}`, `{"precision":1,"scale":0,"extra":2}`, `{"precision":10,"scale":null}`, `{"precision":19,"scale":21}`, `{"precision":39,"scale":0}`} {
		var d IcebergDecimal
		if json.Unmarshal([]byte(bad), &d) == nil {
			t.Fatal("accepted", bad)
		}
	}
	f := IcebergReadField{TableUUID: "t", FieldID: 1, Name: "x", Type: FieldTypeDecimal, Decimal: IcebergDecimal{19, 0}}
	data, err := json.Marshal(f)
	if err != nil || !strings.Contains(string(data), `"decimal":{"precision":19,"scale":0}`) {
		t.Fatal("lost explicit scale", err)
	}
	var got IcebergReadField
	if json.Unmarshal(data, &got) != nil || got != f {
		t.Fatal("identity roundtrip")
	}
	info := f.SourceInfo()
	info.NativeType = "DECIMAL(19, 0)"
	meta := TableInfoFromPayload(TableInfoPayload(&TableInfo{Fields: []FieldInfo{info}}), "t")
	source, ok := FreezeIcebergFields("t", meta.Fields)
	if !ok || source[0] != f {
		t.Fatal("lost Meta precision")
	}
	digest := IcebergFieldDigest("t", source)
	for _, d := range []IcebergDecimal{{20, 0}, {19, 1}, {38, 38}} {
		changed := f
		changed.Decimal = d
		selected := []IcebergReadField{changed}
		if next := IcebergFieldDigest("t", selected); next == "" || next == digest {
			t.Fatal("wrong digest", d)
		}
		if _, ok := ResolveIcebergSelection("t", source, selected, true); ok {
			t.Fatal("identity drift", d)
		}
	}
	for _, native := range []string{"", "decimal(19,1)", "decimal(18,0)"} {
		info.NativeType = native
		if _, ok := FreezeIcebergFields("t", []FieldInfo{info}); ok {
			t.Fatal("inconsistent", native)
		}
	}
	info.NativeType = "decimal(19,0)"
	info.Precision = 0
	if _, ok := FreezeIcebergFields("t", []FieldInfo{info}); ok {
		t.Fatal("guessed legacy precision")
	}
	f.Type = FieldTypeInt
	if ValidIcebergFields("t", []IcebergReadField{f}, false) {
		t.Fatal("foreign decimal facts")
	}
	f.Decimal = IcebergDecimal{}
	raw, err := json.Marshal(f)
	if err != nil || string(raw) != `{"table_uuid":"t","field_id":1,"name":"x","type":"int","nullable":false}` {
		t.Fatal("nondecimal wire changed")
	}
}
