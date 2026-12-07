package authorizationfacts

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/models"
)

func TestWholeScopeBindingAndStrictWire(t *testing.T) {
	root := plugin.FileDirectoryPath(14, "exports/public_test.gdb")
	f := AuthorizationFacts{SchemaVersion: AuthorizationFactsSchemaV1, EngineID: 14, ItemType: "file", FullName: root.StringPath(),
		ItemFingerprint: models.GenerateItemFingerprint(14, root.StringPath()), ObservedAt: time.Now(), BasisState: AuthorizationBasisComplete,
		Boundary: &AuthorizationBoundary{Layout: "whole", Scope: &ScopeBoundary{Format: "filegdb", RuleVersion: 1, Root: root}}}
	hash, err := f.ComputeBoundaryHash()
	if err != nil {
		t.Fatal(err)
	}
	f.BoundaryHash = &hash
	b, err := f.ProvePrimaryTarget(root)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	var roundtrip Binding
	if err := json.Unmarshal(raw, &roundtrip); err != nil {
		t.Fatal(err)
	}
	if roundtrip.Scope == nil || roundtrip.BoundaryHash != hash || strings.Contains(string(raw), "native_target") {
		t.Fatal(string(raw))
	}
	fraw, _ := json.Marshal(f)
	var decoded AuthorizationFacts
	if err := json.Unmarshal(fraw, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, mutated := range []string{
		strings.Replace(string(raw), `"rule_version":1`, `"rule_version":2`, 1),
		strings.Replace(string(raw), `"format":"filegdb"`, `"format":"sqlite"`, 1),
		strings.Replace(string(raw), "public_test.gdb", "other.gdb", 1),
		strings.Replace(string(raw), `"scope":{`, `"scope":{"refs":[],`, 1),
		strings.Replace(string(raw), `"scope":`, `"native_target":{},"scope":`, 1),
	} {
		if json.Unmarshal([]byte(mutated), &roundtrip) == nil {
			t.Fatalf("accepted changed/ambiguous scope: %s", mutated)
		}
	}
	if _, err := f.ProvePrimaryTarget(plugin.FileItemPath(14, root.StringPath()+"/a00000001.gdbtable")); err == nil {
		t.Fatal("physical fragment inherited the Grant")
	}
	if _, err := f.ProveNativeTarget(root); err == nil {
		t.Fatal("whole scope treated as native table")
	}
	for _, path := range []plugin.EngineCatalogPath{plugin.FileDirectoryPath(14, "exports"), plugin.FileDirectoryPath(14, "exports/other"), plugin.FileItemPath(14, root.StringPath())} {
		if ValidWholeScopeRoot(path) {
			t.Fatalf("accepted non-container scope: %#v", path)
		}
	}
}

func TestWholeParquetTableBinding(t *testing.T) {
	root := plugin.ObjectDirectoryPath(42, "lake", "sales")
	facts := AuthorizationFacts{SchemaVersion: AuthorizationFactsSchemaV1, EngineID: 42, ItemType: "object", FullName: root.StringPath(),
		ItemFingerprint: models.GenerateItemFingerprint(42, root.StringPath()), ObservedAt: time.Now(), BasisState: AuthorizationBasisComplete,
		Boundary: &AuthorizationBoundary{Layout: "whole", Scope: &ScopeBoundary{Format: "parquet", RuleVersion: 1, Root: root}}}
	hash, err := facts.ComputeBoundaryHash()
	if err != nil {
		t.Fatal(err)
	}
	facts.BoundaryHash = &hash
	binding, err := facts.ProvePrimaryTarget(root)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(binding)
	if err != nil {
		t.Fatal(err)
	}
	var observed Binding
	if err := json.Unmarshal(encoded, &observed); err != nil || observed.BoundaryHash != hash {
		t.Fatalf("table binding round trip: %v", err)
	}
	for _, other := range []plugin.EngineCatalogPath{
		plugin.ObjectDirectoryPath(42, "lake", "other"),
		plugin.ObjectItemPath(42, "lake", "sales/year=2026/part.parquet"),
		plugin.ObjectDirectoryPath(43, "lake", "sales"),
	} {
		if _, err := facts.ProvePrimaryTarget(other); err == nil {
			t.Fatal("table binding accepted a different DataItem", other)
		}
	}
	if err := (&ScopeBoundary{Format: "filegdb", RuleVersion: 1, Root: root}).Validate(42); err == nil {
		t.Fatal("object prefix accepted as FileGDB")
	}
}

func TestNativeDatasetScopeIsNotASingleTable(t *testing.T) {
	root := plugin.TabularItemPath(23, "schema", "survey", "routes")
	single, err := NativeCandidateBinding(root)
	if err != nil {
		t.Fatal(err)
	}
	f := AuthorizationFacts{SchemaVersion: AuthorizationFactsSchemaV1, EngineID: 23, ItemType: "table", FullName: "survey.routes",
		ItemFingerprint: single.ItemFingerprint, ObservedAt: time.Now(), BasisState: AuthorizationBasisComplete,
		Boundary: &AuthorizationBoundary{Layout: "whole", Scope: &ScopeBoundary{Format: datatype.NativeDatasetScope, RuleVersion: 1, Root: root}}}
	hash, err := f.ComputeBoundaryHash()
	if err != nil || hash == single.BoundaryHash {
		t.Fatalf("dataset boundary: %s, %v", hash, err)
	}
	f.BoundaryHash = &hash
	b, err := f.ProvePrimaryTarget(root)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(b)
	var got Binding
	if err != nil || json.Unmarshal(raw, &got) != nil || got.Validate() != nil || got.Scope == nil || got.BoundaryHash != hash {
		t.Fatalf("invalid whole binding %s: %v", raw, err)
	}
	if _, err := f.ProveNativeTarget(root); err == nil {
		t.Fatal("dataset used as ordinary table")
	}
	if _, err := f.ProvePrimaryTarget(plugin.TabularItemPath(23, "schema", "survey", "points")); err == nil {
		t.Fatal("independent access to a member")
	}
	b.BoundaryHash = single.BoundaryHash
	single.BoundaryHash = hash
	if b.Validate() == nil || single.Validate() == nil {
		t.Fatal("accepted exchanged digests")
	}
	for _, path := range []plugin.EngineCatalogPath{plugin.TabularItemPath(23, "database", "survey", "routes"), plugin.TabularItemPath(24, "schema", "survey", "routes"), plugin.FileDirectoryPath(23, "test.gdb"), plugin.ObjectDirectoryPath(23, "b", "routes")} {
		scope := ScopeBoundary{Format: datatype.NativeDatasetScope, RuleVersion: 1, Root: path}
		if scope.Validate(23) == nil {
			t.Fatalf("accepted invalid root %+v", path)
		}
	}
}
