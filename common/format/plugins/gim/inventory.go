package gim

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/selection"
	"github.com/addp/common/jsonmap"
	"github.com/addp/common/models"
)

const InventoryOperator = "gim_inventory"

type DescriptorClient interface {
	ListEngineRuntimeDescriptors(context.Context) ([]models.EngineRuntimeDescriptor, error)
}

// Resolve uses only System-attested platform endpoints. Never try the bytes
// against another instance after invocation has started.
func Resolve(ctx context.Context, client DescriptorClient, inventory bool) (*models.Engine, error) {
	descriptors, err := client.ListEngineRuntimeDescriptors(ctx)
	if err != nil {
		return nil, err
	}
	required := []string{probe, inspect}
	if inventory {
		required = []string{InventoryOperator}
	}
	for i := range descriptors {
		d := &descriptors[i]
		if !d.ManagedModel3D || d.ID == 0 || !d.IsBuiltin || d.EngineType != "model3d_workflow" || d.RuntimeEndpoint == nil ||
			d.LifecycleState != models.EngineLifecycleActive || d.ConnectionStatus != models.EngineConnectionOnline {
			continue
		}
		host := d.AsEngine()
		if !selection.IsSelectionOptionForComputeEntrypoint(host, "workflow") {
			continue
		}
		ops, err := plugin.HTTPListOperators(ctx, plugin.ConnectionInfo(host.ConnectionInfo))
		if err != nil {
			continue
		}
		if slices.ContainsFunc(required, func(name string) bool { return !supports(ops, name) }) {
			continue
		}
		host.RuntimeRegistrar = "addp-model3d"
		return host, nil
	}
	return nil, errors.New("managed Model3D host unavailable for GIM")
}

func supports(ops []plugin.OperatorDescriptor, name string) bool {
	i := slices.IndexFunc(ops, func(op plugin.OperatorDescriptor) bool { return op.Name == name || op.ID == name })
	return i >= 0 && ops[i].EngineType == "model3d_workflow" && slices.Contains(ops[i].ExecutionModes, "direct") && slices.Equal(ops[i].Effects, []string{"read"})
}

// MatchesSource binds a single GIM item to the native path used for both
// authorization and opening the bytes. A bucket prefix is never an object.
func MatchesSource(engineID uint, engineType, itemType, fullName, configuredBucket string, target plugin.EngineCatalogPath) bool {
	if engineID == 0 || target.StringPath() != fullName || !strings.EqualFold(path.Ext(fullName), ".gim") {
		return false
	}
	switch engineType {
	case "nfs":
		return itemType == plugin.EngineCatalogTermFile && reflect.DeepEqual(target, plugin.FileItemPath(engineID, fullName))
	case "minio":
		bucket, key, err := plugin.SplitObjectRefPath(fullName)
		return err == nil && itemType == plugin.EngineCatalogTermObject && (configuredBucket == "" || bucket == configuredBucket) &&
			reflect.DeepEqual(target, plugin.ObjectItemPath(engineID, bucket, key))
	default:
		return false
	}
}

// ValidFacts requires the exact content version and the bounded summary from
// the same deep scan. A suffix or unversioned summary cannot authorize reads.
func ValidFacts(attrs map[string]any) bool {
	version := jsonmap.String(attrs, "storage", "content_hash")
	size := jsonmap.Int64(attrs, "storage", "total_size")
	if !authorizationfacts.ValidItemFingerprint(version) || jsonmap.String(attrs, "storage", "content_hash_algorithm") != "sha256" ||
		size <= 0 || size > MaxBytes ||
		jsonmap.String(attrs, "type_info.model_3d", "model_kind") != "bim_model" ||
		jsonmap.Int64(attrs, "type_info.model_3d", "size_bytes") != size ||
		jsonmap.String(attrs, "format_info.gim", "source_sha256") != version {
		return false
	}
	switch jsonmap.String(attrs, "storage", "engine_type") {
	case "nfs":
	case "minio":
		bucket, _, err := plugin.SplitObjectRefPath(jsonmap.String(attrs, "storage", "physical_path"))
		if err != nil || bucket != jsonmap.String(attrs, "storage", "bucket") || jsonmap.Int64(attrs, "storage", "object_count") != 1 {
			return false
		}
	default:
		return false
	}
	encoded, err := json.Marshal(jsonmap.Section(attrs, "format_info.gim"))
	if err != nil {
		return false
	}
	var summary map[string]any
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.UseNumber()
	if dec.Decode(&summary) != nil {
		return false
	}
	delete(summary, "source_sha256")
	return validSummary(summary)
}

var (
	mountPattern       = regexp.MustCompile(`^[\p{L}\p{N}_+()-]{1,32}$`)
	coefficientPattern = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,18})?$`)
	idPattern          = regexp.MustCompile("^[0-9a-f]{16}$")
	valuePattern       = regexp.MustCompile(`^[\p{L}\p{N}_.+()-]{0,32}$`)
	errInventory       = errors.New("invalid GIM inventory")
)

type InventoryResult struct {
	Rows    []map[string]any
	Strings *StringLibrary
}

// Inventory returns allowlisted family fields and validated project details.
// The ID is local to a source version, not an independent item or grant.
func Inventory(ctx context.Context, host *models.Engine, input io.Reader, towers, wires int64) (*InventoryResult, error) {
	result, _, err := invoke(ctx, host, input, InventoryOperator)
	if err != nil {
		return nil, err
	}
	records, ok := result["inventory"].([]any)
	if !ok || len(records) > 4096 || int64(len(records)) != towers+wires {
		return nil, errInventory
	}
	seen := map[string]bool{}
	rows := make([]map[string]any, 0, len(records))
	for _, raw := range records {
		record, _ := raw.(map[string]any)
		id, _ := record["id"].(string)
		kind, _ := record["kind"].(string)
		values, _ := record["values"].([]any)
		if len(record) != 3 || !idPattern.MatchString(id) || seen[id] || len(values) != 3 {
			return nil, errInventory
		}
		seen[id] = true
		switch kind {
		case "tower":
			towers--
		case "wire":
			wires--
		default:
			return nil, errInventory
		}
		row := map[string]any{"kind": kind, "id": id}
		for i, key := range []string{"label", "parameter", "measure"} {
			value, ok := values[i].(string)
			if !ok || !valuePattern.MatchString(value) {
				return nil, errInventory
			}
			row[key] = value
		}
		rows = append(rows, row)
	}
	if towers != 0 || wires != 0 {
		return nil, errInventory
	}
	if raw, ok := result["details"]; ok {
		if err := attachDetails(rows, raw); err != nil {
			return nil, err
		}
	}
	library, err := stringLibrary(result["gim_strings"], rows)
	if err != nil {
		return nil, err
	}
	return &InventoryResult{Rows: rows, Strings: library}, nil
}

// ObjectDetail is transient content bound to one verified source. Paths are
// source SECTION and STRAINSECTION indices. Ends are independently checked
// model references, never substitutions for the original declared tower numbers.
type ObjectDetail struct {
	AxisMdeg    *int             `json:"axis_mdeg,omitempty"`
	KValue      string           `json:"k_value,omitempty"`
	Attachments []WireAttachment `json:"attachments,omitempty"`
	OffsetDM    *LocalOffset     `json:"offset_dm,omitempty"` // Local east, north and relative height in decimetres.
	Paths       [][]int          `json:"paths"`
	Strings     *int             `json:"strings,omitempty"`
	Parts       *TowerParts      `json:"parts,omitempty"`
	Type        string           `json:"type,omitempty"`
	Declared    []string         `json:"declared,omitempty"`
	Ends        []string         `json:"ends,omitempty"`
}

// WireAttachment keeps instance placement and template evidence separate.
type WireAttachment struct {
	Coincident []string     `json:"coincident,omitempty"`
	Assembly   string       `json:"assembly,omitempty"`
	Basis      Placement    `json:"basis,omitempty"`
	Name       string       `json:"name"`
	Anchor     *LocalPoint  `json:"anchor_mm"`
	Template   *LocalPoint  `json:"template_mm,omitempty"`
	Tips       []LocalPoint `json:"tips_mm"`
}

type LocalPoint [3]int

func (v *LocalPoint) UnmarshalJSON(data []byte) error {
	return decodeXYZ(data, (*[3]int)(v), 500000, 500000)
}

func validAttachments(d ObjectDetail) bool {
	if d.KValue != "" && !coefficientPattern.MatchString(d.KValue) {
		return false
	}
	if d.Attachments == nil {
		return true
	}
	if len(d.Ends) != 2 || len(d.Attachments) != 2 || len(d.Attachments[0].Tips) != len(d.Attachments[1].Tips) {
		return false
	}
	for _, end := range d.Attachments {
		if !mountPattern.MatchString(end.Name) || end.Anchor == nil || len(end.Tips) < 1 || len(end.Tips) > 8 {
			return false
		}
		if len(end.Coincident) > 0 {
			if len(end.Coincident) > 8 || end.Template == nil || *end.Template == *end.Anchor {
				return false
			}
			for i, name := range end.Coincident {
				if !mountPattern.MatchString(name) || name == end.Name || i > 0 && end.Coincident[i-1] >= name {
					return false
				}
			}
		}
		for i, tip := range end.Tips {
			if slices.Contains(end.Tips[:i], tip) {
				return false
			}
		}
	}
	return true
}

// LocalOffset is one complete triplet. Decoding JSON directly into [3]int
// would pad short arrays and silently discard extra coordinates.
type LocalOffset [3]int

func (v *LocalOffset) UnmarshalJSON(data []byte) error {
	return decodeXYZ(data, (*[3]int)(v), 1000000, 400000)
}

func decodeXYZ(data []byte, v *[3]int, horizontal, vertical int) error {
	var values []*int
	if json.Unmarshal(data, &values) != nil || len(values) != 3 {
		return errInventory
	}
	for i, n := range values {
		limit := horizontal
		if i == 2 {
			limit = vertical
		}
		if n == nil || *n < -limit || *n > limit {
			return errInventory
		}
		v[i] = *n
	}
	return nil
}

// TowerParts carries independent pairs of XYZ endpoints in template millimetres.
type TowerParts struct {
	Body []int `json:"body"`
	Legs []int `json:"legs"`
	Feet []int `json:"feet"`
}

func attachDetails(rows []map[string]any, raw any) error {
	encoded, err := json.Marshal(raw)
	if err != nil {
		return errInventory
	}
	var details map[string]ObjectDetail
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&details) != nil || details == nil || len(details) != len(rows) {
		return errInventory
	}
	towers := map[string]bool{}
	for _, row := range rows {
		if row["kind"] == "tower" {
			towers[row["id"].(string)] = true
		}
	}
	positions := map[LocalOffset]bool{}
	paths, segments := 0, 0
	for _, row := range rows {
		id := row["id"].(string)
		d, ok := details[id]
		paths += len(d.Paths)
		if !ok || d.Paths == nil || paths > 65536 {
			return errInventory
		}
		for i, path := range d.Paths {
			if len(path) != 2 || path[0] < 0 || path[0] > 99999 || path[1] < 0 || path[1] > 99999 || i > 0 && slices.Compare(d.Paths[i-1], path) >= 0 {
				return errInventory
			}
		}
		if towers[id] {
			if d.Attachments != nil || d.KValue != "" || d.AxisMdeg != nil && (d.OffsetDM == nil || *d.AxisMdeg < -360000 || *d.AxisMdeg > 360000) {
				return errInventory
			}
			if d.Ends != nil || d.Type != "" || d.Declared != nil || d.Strings != nil && (*d.Strings < 0 || *d.Strings > 65536) {
				return errInventory
			}
			if v := d.OffsetDM; v != nil {
				if positions[*v] {
					return errInventory
				}
				positions[*v] = true
			}
			if d.Parts != nil {
				for _, part := range [][]int{d.Parts.Body, d.Parts.Legs, d.Parts.Feet} {
					segments += len(part) / 6
					if len(part) == 0 || len(part)%6 != 0 || segments > 32768 {
						return errInventory
					}
					for _, n := range part {
						if n < -500000 || n > 500000 {
							return errInventory
						}
					}
				}
			}
		} else {
			if d.AxisMdeg != nil || !validAttachments(d) {
				return errInventory
			}
			if d.OffsetDM != nil || d.Parts != nil || d.Strings != nil || !slices.Contains([]string{"", "ground", "jumper", "conductor"}, d.Type) {
				return errInventory
			}
			if d.Ends != nil && (len(d.Ends) != 2 || !towers[d.Ends[0]] || !towers[d.Ends[1]]) {
				return errInventory
			}
			if d.Declared != nil && (len(d.Declared) != 2 || !valuePattern.MatchString(d.Declared[0]) || !valuePattern.MatchString(d.Declared[1])) {
				return errInventory
			}
		}
		row["detail"] = d
	}
	return nil
}
