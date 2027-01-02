// Package gim binds line project inspection to the managed Model3D host.
package gim

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/addp/common/datatype"
	engine "github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	"github.com/addp/common/models"
)

const (
	probe    = "gim_probe"
	inspect  = "gim_inspect"
	maxBytes = 8 << 20
)

type Plugin struct{}

func init() {
	if err := format.RegisterFormatPlugin(Plugin{}); err != nil {
		panic(err)
	}
}

func (Plugin) Format() format.FormatType { return format.FormatGIM }
func (Plugin) Descriptor() format.FormatDescriptor {
	return format.FormatDescriptor{
		ID: "builtin-gim", Format: format.FormatGIM, I18nKey: "format.gim",
		DataType: datatype.Model3D, Layouts: []string{format.LayoutSingle},
		Identification: format.FormatIdentification{Extensions: []string{".gim"}},
	}
}

func (Plugin) RequiredModel3DProbeOperators() []string { return []string{probe} }
func (Plugin) RequiredModel3DInfoOperators() []string  { return []string{inspect} }

func (Plugin) ProbeModel3D(ctx context.Context, host *models.Engine, input io.Reader) (bool, error) {
	result, _, err := invoke(ctx, host, input, probe)
	return result != nil, err
}

func (Plugin) InspectModel3D(ctx context.Context, host *models.Engine, input io.Reader) (*format.Model3DDescribeResult, error) {
	result, size, err := invoke(ctx, host, input, inspect)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, errors.New("not a supported GIM package")
	}
	summary, ok := result["summary"].(map[string]any)
	if !ok || !validSummary(summary) {
		return nil, errors.New("invalid GIM summary")
	}
	return &format.Model3DDescribeResult{
		Model3D:    &datatype.Model3DInfo{ModelKind: datatype.Model3DKindBIMModel, SizeBytes: &size},
		FormatInfo: summary,
	}, nil
}

func invoke(ctx context.Context, host *models.Engine, input io.Reader, operator string) (map[string]any, int64, error) {
	if input == nil || host == nil || host.ID == 0 || host.TenantID != nil || !host.IsBuiltin || host.DeletedAt != nil ||
		host.EngineType != "model3d_workflow" || host.RuntimeRegistrar != "addp-model3d" ||
		host.LifecycleState != models.EngineLifecycleActive || host.ConnectionStatus != models.EngineConnectionOnline {
		return nil, 0, errors.New("managed Model3D host and authorized source required")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	conn := engine.ConnectionInfo(host.ConnectionInfo)
	ops, err := engine.HTTPListOperators(ctx, conn)
	if err != nil {
		return nil, 0, errors.New("Model3D discovery failed")
	}
	i := slices.IndexFunc(ops, func(op engine.OperatorDescriptor) bool { return op.Name == operator || op.ID == operator })
	if i < 0 || ops[i].EngineType != host.EngineType || !slices.Contains(ops[i].ExecutionModes, "direct") || !slices.Equal(ops[i].Effects, []string{"read"}) {
		return nil, 0, fmt.Errorf("required read-only direct operator unavailable: %s", operator)
	}
	data, err := io.ReadAll(io.LimitReader(input, maxBytes+1))
	if err != nil {
		return nil, 0, err
	}
	if len(data) > maxBytes {
		return nil, 0, errors.New("GIM source exceeds limit")
	}
	if len(data) == 0 {
		return nil, 0, nil
	}
	response, err := engine.HTTPInvokeOperator(ctx, conn, operator, engine.OperatorInvokeRequest{
		EngineID: host.ID, Params: map[string]any{}, UseNumber: true,
		BinaryPayload: &engine.BinaryPayload{Data: data, ContentType: "application/octet-stream", Encoding: "base64"},
	})
	if err != nil || response.Status != "success" {
		return nil, 0, errors.New("GIM operator failed")
	}
	result, _ := response.Result["result"].(map[string]any)
	switch result["outcome"] {
	case "matched":
		return result, int64(len(data)), nil
	case "not_matched":
		return nil, 0, nil
	case "unsupported":
		return nil, 0, errors.New("unsupported GIM variant")
	case "limit_exceeded":
		return nil, 0, errors.New("GIM inspection exceeds limit")
	default:
		return nil, 0, errors.New("invalid GIM operator result")
	}
}

// Only counts and fixed classifications may enter format_info. In particular,
// graph nodes cannot be used as render node counts or as evidence of a CRS.
func validSummary(summary map[string]any) bool {
	keys := []string{"expanded_bytes", "file_count", "cbm_count", "node_count", "edge_count", "missing_child_count", "tower_count", "wire_count"}
	if len(summary) != len(keys)+2 || summary["envelope"] != "GIMPKGT" || summary["project_kind"] != "line" {
		return false
	}
	n := make(map[string]int64, len(keys))
	for _, k := range keys {
		number, ok := summary[k].(json.Number)
		if !ok {
			return false
		}
		value, err := number.Int64()
		if err != nil || value < 0 || value > 32<<20 {
			return false
		}
		n[k] = value
	}
	return n["expanded_bytes"] > 0 && n["file_count"] <= 4096 && n["cbm_count"] <= n["file_count"] &&
		n["node_count"] >= 2 && n["node_count"] <= n["cbm_count"] && n["edge_count"] >= n["node_count"]-1 &&
		n["edge_count"]+n["missing_child_count"] <= 65536 && n["tower_count"]+n["wire_count"] <= n["node_count"]-2
}
