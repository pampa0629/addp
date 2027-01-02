package gim

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
)

// StringLibrary is scoped to this one authorized source version.
// Shared geometry is sent once, never copied to each wire or scan metadata.
type StringLibrary struct {
	Meshes     map[string]StringMesh   `json:"meshes"`
	Assemblies map[string][]StringPart `json:"assemblies"`
}

type StringMesh struct {
	XYZ     []byte `json:"xyz"`     // Little-endian float32 XYZ in millimetres.
	Indices []byte `json:"indices"` // Little-endian uint16 triples.
}

type StringPart struct {
	Mesh string    `json:"mesh"`
	Kind string    `json:"kind"`
	Pose Placement `json:"pose"`
}

// Placement contains three orthonormal axes, optionally followed by XYZ in mm.
type Placement []float64

func (p *Placement) UnmarshalJSON(data []byte) error {
	var values []*float64
	if json.Unmarshal(data, &values) != nil || len(values) != 9 && len(values) != 12 {
		return errInventory
	}
	result := make(Placement, len(values))
	for i, v := range values {
		if v == nil || math.Abs(*v) > 500000 {
			return errInventory
		}
		result[i] = *v
	}
	for i := 0; i < 9; i += 3 {
		for j := 0; j <= i; j += 3 {
			dot := result[i]*result[j] + result[i+1]*result[j+1] + result[i+2]*result[j+2]
			if i == j {
				dot--
			}
			if math.Abs(dot) > 1e-5 {
				return errInventory
			}
		}
	}
	*p = result
	return nil
}

func (m StringMesh) valid() bool {
	vertices := len(m.XYZ) / 12
	if vertices < 3 || vertices > 65536 || len(m.XYZ)%12 != 0 || len(m.Indices) == 0 || len(m.Indices)%6 != 0 || len(m.Indices) > 65536*6 {
		return false
	}
	for i := 0; i < len(m.XYZ); i += 4 {
		n := math.Float32frombits(binary.LittleEndian.Uint32(m.XYZ[i:]))
		if !(n >= -100000 && n <= 100000) {
			return false
		}
	}
	for i := 0; i < len(m.Indices); i += 2 {
		if int(binary.LittleEndian.Uint16(m.Indices[i:])) >= vertices {
			return false
		}
	}
	return true
}

func stringLibrary(raw any, rows []map[string]any) (*StringLibrary, error) {
	used := map[string]bool{}
	for _, row := range rows {
		detail, _ := row["detail"].(ObjectDetail)
		for _, end := range detail.Attachments {
			if end.Assembly == "" && end.Basis == nil {
				continue
			}
			if !idPattern.MatchString(end.Assembly) || len(end.Basis) != 9 {
				return nil, errInventory
			}
			used[end.Assembly] = true
		}
	}
	if raw == nil && len(used) == 0 {
		return nil, nil
	}
	if len(used) == 0 || len(used) > 32 {
		return nil, errInventory
	}
	encoded, err := json.Marshal(raw)
	if err != nil || len(encoded) > 12<<20 {
		return nil, errInventory
	}
	var lib StringLibrary
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&lib) != nil || len(lib.Assemblies) != len(used) || len(lib.Meshes) > 128 {
		return nil, errInventory
	}
	total := 0
	for key, mesh := range lib.Meshes {
		total += len(mesh.Indices) / 6
		if total > 196608 || !idPattern.MatchString(key) || !mesh.valid() {
			return nil, errInventory
		}
	}
	referenced := map[string]bool{}
	for key, parts := range lib.Assemblies {
		if !used[key] || len(parts) == 0 || len(parts) > 128 {
			return nil, errInventory
		}
		faces := 0
		for _, part := range parts {
			mesh, ok := lib.Meshes[part.Mesh]
			faces += len(mesh.Indices) / 6
			if !ok || faces > 262144 || len(part.Pose) != 12 || part.Kind != "insulator" && part.Kind != "fittings" {
				return nil, errInventory
			}
			referenced[part.Mesh] = true
		}
	}
	if len(referenced) != len(lib.Meshes) {
		return nil, errInventory
	}
	return &lib, nil
}
