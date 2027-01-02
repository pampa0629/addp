package gim

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"
)

func TestAssemblyReferencesAndMeshLimits(t *testing.T) {
	const assembly, mesh = "0000000000000001", "0000000000000002"
	pose := Placement{1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 25, 0}
	end := WireAttachment{Assembly: assembly, Basis: pose[:9]}
	rows := []map[string]any{{"detail": ObjectDetail{Attachments: []WireAttachment{end, end}}}}
	fixture := func() StringLibrary {
		points := make([]byte, 36)
		for _, i := range []int{12, 28} {
			binary.LittleEndian.PutUint32(points[i:], math.Float32bits(50))
		}
		return StringLibrary{
			Meshes:     map[string]StringMesh{mesh: {XYZ: points, Indices: []byte{0, 0, 1, 0, 2, 0}}},
			Assemblies: map[string][]StringPart{assembly: {{Kind: "fittings", Mesh: mesh, Pose: pose}}},
		}
	}
	if got, err := stringLibrary(fixture(), rows); err != nil || len(got.Meshes) != 1 || len(got.Assemblies) != 1 {
		t.Fatalf("valid assembly rejected: %v", err)
	}
	for name, mutate := range map[string]func(StringLibrary){
		"wrong kind":     func(l StringLibrary) { l.Assemblies[assembly][0].Kind = "tower" },
		"missing mesh":   func(l StringLibrary) { delete(l.Meshes, mesh) },
		"extra mesh":     func(l StringLibrary) { l.Meshes[assembly] = l.Meshes[mesh] },
		"extra assembly": func(l StringLibrary) { l.Assemblies[mesh] = l.Assemblies[assembly] },
		"missing offset": func(l StringLibrary) { l.Assemblies[assembly][0].Pose = pose[:9] },
		"index":          func(l StringLibrary) { l.Meshes[mesh].Indices[0] = 3 },
		"nonfinite": func(l StringLibrary) {
			binary.LittleEndian.PutUint32(l.Meshes[mesh].XYZ, math.Float32bits(float32(math.NaN())))
		},
		"part count": func(l StringLibrary) { l.Assemblies[assembly] = make([]StringPart, 129) },
		"expanded faces": func(l StringLibrary) {
			l.Meshes[mesh] = StringMesh{XYZ: l.Meshes[mesh].XYZ, Indices: make([]byte, 65536*6)}
			part := l.Assemblies[assembly][0]
			l.Assemblies[assembly] = []StringPart{part, part, part, part, part}
		},
	} {
		bad := fixture()
		mutate(bad)
		if got, err := stringLibrary(bad, rows); err != errInventory || got != nil {
			t.Errorf("accepted %s", name)
		}
	}
	for _, tc := range []struct {
		raw any
		ref WireAttachment
	}{
		{nil, end}, {fixture(), WireAttachment{}}, {fixture(), WireAttachment{Assembly: assembly}}, {nil, WireAttachment{Basis: pose[:9]}},
	} {
		if _, err := stringLibrary(tc.raw, []map[string]any{{"detail": ObjectDetail{Attachments: []WireAttachment{tc.ref}}}}); err != errInventory {
			t.Error("accepted inconsistent assembly reference")
		}
	}
	if lib, err := stringLibrary(nil, nil); err != nil || lib != nil {
		t.Fatal("legacy inventory requires no library")
	}
}

func TestPlacementAndCoincidentEvidence(t *testing.T) {
	for _, data := range []string{"null", "[1,0,0,0,1,0,0,0,null]", "[1,0,0,1,0,0,0,0,1]", "[1,0,0,0,1,0,0,0,1,0,0,500001]"} {
		var p Placement
		if json.Unmarshal([]byte(data), &p) == nil {
			t.Errorf("accepted %s", data)
		}
	}
	end := WireAttachment{Name: "a", Anchor: &LocalPoint{}, Template: &LocalPoint{1, 0, 0}, Tips: []LocalPoint{{1, 2, 3}}, Coincident: []string{"b", "c"}}
	detail := ObjectDetail{Ends: []string{"1", "2"}, Attachments: []WireAttachment{end, end}}
	if !validAttachments(detail) {
		t.Fatal("valid alternative names rejected")
	}
	for _, names := range [][]string{{"a"}, {"b", "b"}, {"../b"}, {"c", "b"}} {
		detail.Attachments[0].Coincident = names
		if validAttachments(detail) {
			t.Errorf("accepted %v", names)
		}
	}
	detail.Attachments[0] = end
	detail.Attachments[0].Template = end.Anchor
	if validAttachments(detail) {
		t.Fatal("alternatives require a mismatch")
	}
}
