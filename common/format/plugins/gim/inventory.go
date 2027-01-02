package gim

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"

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

// ValidFacts requires the exact content version and the bounded summary from
// the same deep scan. A suffix or unversioned summary cannot authorize reads.
func ValidFacts(attrs map[string]any) bool {
	version := jsonmap.String(attrs, "storage", "content_hash")
	size := jsonmap.Int64(attrs, "storage", "total_size")
	if !authorizationfacts.ValidItemFingerprint(version) || jsonmap.String(attrs, "storage", "content_hash_algorithm") != "sha256" ||
		size <= 0 || size > MaxBytes || jsonmap.String(attrs, "storage", "engine_type") != "nfs" ||
		jsonmap.String(attrs, "type_info.model_3d", "model_kind") != "bim_model" ||
		jsonmap.Int64(attrs, "type_info.model_3d", "size_bytes") != size ||
		jsonmap.String(attrs, "format_info.gim", "source_sha256") != version {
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
	idPattern    = regexp.MustCompile("^[0-9a-f]{16}$")
	valuePattern = regexp.MustCompile(`^[\p{L}\p{N}_.+()-]{0,32}$`)
	errInventory = errors.New("invalid GIM inventory")
)

// Inventory returns only the three allowlisted family fields per object.
// The ID is local to a source version, not an independent item or grant.
func Inventory(ctx context.Context, host *models.Engine, input io.Reader, towers, wires int64) ([]map[string]any, error) {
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
	return rows, nil
}
