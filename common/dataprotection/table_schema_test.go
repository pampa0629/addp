package dataprotection

import (
	"testing"
	"time"

	"github.com/addp/common/datatype"
)

func TestTableSchemaSnapshotHashIsStableAcrossDisplayFactsAndFieldOrder(t *testing.T) {
	left := outdoorPersonFields()
	right := []datatype.FieldInfo{
		{Name: "userInfo.phone", Path: []string{"userInfo", "phone"}, Type: datatype.FieldTypeString, Nullable: true, Comment: "changed", NativeType: "varchar", OrdinalPosition: 99},
		{Name: "_id", Type: datatype.FieldTypeString},
		{Name: "userInfo", Path: []string{"userInfo"}, Type: datatype.FieldTypeJSON, Nullable: true, NativeType: "document"},
	}
	leftHash, err := TableSchemaSnapshotHash(left)
	if err != nil {
		t.Fatal(err)
	}
	rightHash, err := TableSchemaSnapshotHash(right)
	if err != nil {
		t.Fatal(err)
	}
	if leftHash != rightHash {
		t.Fatalf("schema hashes differ: %q / %q", leftHash, rightHash)
	}
}

func TestValidateTableProjectionAcceptsOutdoorPhoneAndRejectsDrift(t *testing.T) {
	fields := outdoorPersonFields()
	component := Component{
		Key: "userInfo.phone",
		Path: []PathSegment{
			{Name: "userInfo", Container: "object"},
			{Name: "phone", Container: "scalar"},
		},
		ValueType: "string",
	}
	componentFingerprint, err := ComponentSchemaFingerprint(fields, component)
	if err != nil {
		t.Fatal(err)
	}
	component.SchemaFingerprint = componentFingerprint
	snapshotHash, err := TableSchemaSnapshotHash(fields)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	projection := Projection{
		TargetEngineID: 1,
		SchemaVersion:  ProjectionSchemaV5, ProjectionID: "projection-1", Revision: "00000000000000000001",
		ConsumerOwner: "manager", State: ProjectionStateActive,
		Target:             ResourceReference{OwnerModule: "meta", ResourceType: "data_item", ResourceIdentity: "sha256:item", ComponentKey: "userInfo.phone"},
		SourceSnapshotHash: snapshotHash,
		Rules: []Rule{{
			Action: "preview", Component: component,
			Decision: Decision{Effect: EffectMask, Algorithm: AlgorithmKeepPrefixSuffixV2, Parameters: map[string]any{"prefix_runes": 3, "suffix_runes": 4, "mask_rune": "*"}, InvalidValueEffect: EffectSuppress},
		}},
		ValidFrom: now.Add(-time.Hour), ExpiresAt: ProjectionDeadline(now.Add(time.Hour)),
	}
	if err := projection.Seal(); err != nil {
		t.Fatal(err)
	}
	rules, err := ValidateTableProjection(projection, "preview", fields, now)
	if err != nil || len(rules) != 1 {
		t.Fatalf("ValidateTableProjection() rules=%#v error=%v", rules, err)
	}

	drifted := outdoorPersonFields()
	drifted[2].Type = datatype.FieldTypeBigInt
	if _, err := ValidateTableProjection(projection, "preview", drifted, now); err == nil {
		t.Fatal("ValidateTableProjection() accepted schema drift")
	}
}

func TestComponentSchemaFingerprintRejectsContainerMismatch(t *testing.T) {
	component := Component{
		Key: "userInfo.phone", ValueType: "string",
		Path: []PathSegment{{Name: "userInfo", Container: "array"}, {Name: "phone", Container: "scalar"}},
	}
	if _, err := ComponentSchemaFingerprint(outdoorPersonFields(), component); err == nil {
		t.Fatal("ComponentSchemaFingerprint() accepted an object as an array")
	}
}

func outdoorPersonFields() []datatype.FieldInfo {
	return []datatype.FieldInfo{
		{Name: "_id", Type: datatype.FieldTypeString},
		{Name: "userInfo", Path: []string{"userInfo"}, Type: datatype.FieldTypeJSON, Nullable: true},
		{Name: "userInfo.phone", Path: []string{"userInfo", "phone"}, Type: datatype.FieldTypeString, Nullable: true},
	}
}

func TestIcebergProtectionIdentity(t *testing.T) {
	const table = "01234567-0000-4000-8000-111111111111"
	f := []datatype.FieldInfo{
		{Name: "phone", Type: datatype.FieldTypeString, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: table, FieldID: 3}},
		{Name: "station", Type: datatype.FieldTypeString, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: table, FieldID: 5}},
	}
	if err := RequireIcebergTable(f, table); err != nil {
		t.Fatal(err)
	}
	if err := RequireIcebergTable(f, "01234567-0000-4000-8000-111111111112"); err == nil {
		t.Fatal("wrong table accepted")
	}
	for name, edit := range map[string]func([]datatype.FieldInfo){
		"missing first": func(c []datatype.FieldInfo) { c[0].Iceberg = nil },
		"missing last":  func(c []datatype.FieldInfo) { c[1].Iceberg = nil },
		"duplicate":     func(c []datatype.FieldInfo) { c[1].Iceberg.FieldID = 3 },
		"negative":      func(c []datatype.FieldInfo) { c[0].Iceberg.FieldID = -1 },
		"another table": func(c []datatype.FieldInfo) { c[1].Iceberg.TableUUID = "01234567-0000-4000-8000-111111111112" },
		"nil UUID": func(c []datatype.FieldInfo) {
			for i := range c {
				c[i].Iceberg.TableUUID = "00000000-0000-0000-0000-000000000000"
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := datatype.CloneFieldInfos(f)
			edit(c)
			if _, err := TableSchemaSnapshotHash(c); err == nil {
				t.Fatal("invalid field identities accepted")
			}
		})
	}
	if _, err := TableSchemaSnapshotHash(f); err != nil {
		t.Fatal(err)
	}
}

func TestIcebergDecimalProtectionIdentity(t *testing.T) {
	f := datatype.IcebergReadField{TableUUID: "4dba380d-9013-42c9-b3ff-3efa16589c96", FieldID: 7, Name: "amount", Type: datatype.FieldTypeDecimal}
	component := Component{Key: "amount", ValueType: "decimal", Path: []PathSegment{{Name: "amount", Container: "scalar"}}}
	seen := map[string]bool{}
	for _, d := range []datatype.IcebergDecimal{{Precision: 19}, {Precision: 20}, {Precision: 19, Scale: 1}} {
		f.Decimal = d
		fields := []datatype.FieldInfo{f.SourceInfo()}
		snapshot, err := TableSchemaSnapshotHash(fields)
		if err != nil || seen[snapshot] {
			t.Fatal("snapshot did not bind precision", err)
		}
		fingerprint, err := ComponentSchemaFingerprint(fields, component)
		if err != nil || seen[fingerprint] {
			t.Fatal("field did not bind precision", err)
		}
		seen[snapshot], seen[fingerprint] = true, true
		fields[0].Precision = 0
		if _, err := TableSchemaSnapshotHash(fields); err == nil {
			t.Fatal("accepted unverified legacy precision")
		}
	}
}
