package netcdf

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"

	"github.com/addp/common/datatype"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/workflowaccess"
	"github.com/addp/common/format"
)

type Plugin struct{}

func (*Plugin) Format() format.FormatType { return format.FormatNetCDF }
func (p *Plugin) Descriptor() format.FormatDescriptor {
	// HDF5's shared signature is not a NetCDF identity. The exact .nc/.cdf
	// candidate is refined by the Runtime's NetCDF-4 composition inspection.
	return format.FormatDescriptor{ID: "builtin-netcdf", Format: p.Format(), I18nKey: "format.netcdf", DataType: datatype.Container, Layouts: []string{format.LayoutSingle}, Identification: format.FormatIdentification{Extensions: []string{".nc", ".cdf", ".nc4"}, MimeTypes: []string{"application/x-netcdf"}, ContentSignatures: []string{"hex:43444601", "hex:43444602", "hex:43444605"}}}
}
func (*Plugin) RequiredContainerInfoOperators() []string  { return []string{"netcdf.inspect"} }
func (*Plugin) RequiredContainerSliceOperators() []string { return []string{"netcdf.read_slice"} }
func (*Plugin) BindContainerInfoProvider(runtime engineplugin.WorkflowRuntimeProvider, conn engineplugin.ConnectionInfo, plan workflowaccess.SourcePlan) (format.BoundContainerInfoProvider, error) {
	source, err := format.BindContainerRuntimeSource(runtime, conn, plan, format.FormatNetCDF)
	if err != nil {
		return nil, err
	}
	return &bound{source: source}, nil
}

type bound struct {
	source *format.ContainerRuntimeSource
}

func (*bound) Format() format.FormatType { return format.FormatNetCDF }
func (b *bound) DescribeContainer(ctx context.Context, _ *format.ParseOptions) (*format.ContainerDescribeResult, error) {
	payload, err := b.source.Invoke(ctx, "inspect", map[string]interface{}{})
	if err != nil {
		return nil, err
	}
	if payload["schema_version"] != "gdal.netcdf.inspect/v1" {
		return nil, fmt.Errorf("NetCDF inspection schema mismatch")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var description struct {
		Container  *datatype.ContainerInfo `json:"container"`
		FormatInfo map[string]interface{}  `json:"format_info"`
	}
	if err = json.Unmarshal(raw, &description); err != nil {
		return nil, err
	}
	if description.Container == nil || description.Container.ChildCount != len(description.Container.Children) || len(description.Container.Children) > 256 || !ValidInspectionFacts(description.FormatInfo) {
		return nil, fmt.Errorf("NetCDF inspection facts incomplete")
	}
	seen := map[string]bool{}
	for _, child := range description.Container.Children {
		if child.Name == "" || seen[child.Name] || child.ChildKind != "array" || child.Format != "netcdf" || child.Native["name"] != child.Name || child.DataType != datatype.Media && child.DataType != datatype.Unknown {
			return nil, fmt.Errorf("invalid NetCDF variable facts")
		}
		seen[child.Name] = true
	}
	return &format.ContainerDescribeResult{Container: description.Container, FormatInfo: description.FormatInfo}, nil
}

// ValidInspectionFacts reports whether the committed Runtime facts establish
// a complete single-file NetCDF container eligible for the built-in reader.
func ValidInspectionFacts(info map[string]interface{}) bool {
	if info["scan_complete"] != true || info["driver"] != "netCDF" || !format.ValidContainerSourceVersion(info["source_version"]) {
		return false
	}
	switch info["encoding"] {
	case "CDF-1", "CDF-2", "CDF-5":
		return info["composition"] == nil
	case "NetCDF-4":
		proof, ok := info["composition"].(map[string]interface{})
		return ok && len(proof) == 2 && proof["profile"] == "root_numeric_v1" && proof["complete"] == true
	default:
		return false
	}
}
func (b *bound) ReadGridSlice(ctx context.Context, version string, selection format.GridSliceSelection) (*format.GridSliceResult, error) {
	var result format.GridSliceResult
	if err := b.invokeSlices(ctx, version, selection, &result); err != nil {
		return nil, err
	}
	if err := validateSlice(version, selection, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (b *bound) ReadGridSlices(ctx context.Context, version string, batch format.GridSliceBatch) (*format.GridSliceBatchResult, error) {
	var result format.GridSliceBatchResult
	if err := b.invokeSlices(ctx, version, batch, &result); err != nil {
		return nil, err
	}
	if result.SchemaVersion != "gdal.netcdf.batch/v1" || result.Format != "netcdf" || result.SourceVersion != version || len(result.Slices) != len(batch.Batch) {
		return nil, fmt.Errorf("NetCDF batch binding or count mismatch")
	}
	for i, selection := range batch.Batch {
		if err := validateSlice(version, selection, &result.Slices[i]); err != nil {
			return nil, err
		}
	}
	return &result, nil
}

func (b *bound) invokeSlices(ctx context.Context, version string, selection interface{ Validate() error }, out any) error {
	if !format.ValidContainerSourceVersion(version) {
		return fmt.Errorf("NetCDF requires the scanned content version")
	}
	if err := selection.Validate(); err != nil {
		return err
	}
	payload, err := b.source.Invoke(ctx, "read_slice", map[string]interface{}{"source_version": version, "selection": selection})
	if err != nil {
		return err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func validateSlice(version string, selection format.GridSliceSelection, result *format.GridSliceResult) error {
	width, height := selection.Shape()
	if result.Format != "netcdf" || result.SchemaVersion != "gdal.netcdf.slice/v1" || result.SourceVersion != version || result.ValueMode != "raw_storage" || !reflect.DeepEqual(result.Selection, selection) || result.Variable["name"] != selection.Variable || len(result.Values) != height || len(result.Valid) != height {
		return fmt.Errorf("NetCDF slice binding or shape mismatch")
	}
	if selection.Strides != nil {
		if !validGlobeWindow(selection, result.Variable, result.Globe) {
			return fmt.Errorf("NetCDF globe coordinate binding or shape mismatch")
		}
	} else if result.Globe != nil {
		return fmt.Errorf("unexpected NetCDF globe coordinates")
	}
	for i, row := range result.Values {
		if len(row) != width || len(result.Valid[i]) != width {
			return fmt.Errorf("NetCDF slice incomplete")
		}
		for _, v := range row {
			if v == "" || len(v) > 128 {
				return fmt.Errorf("NetCDF numeric text invalid")
			}
			if _, err := strconv.ParseFloat(v, 64); err != nil {
				return fmt.Errorf("NetCDF numeric text invalid")
			}
		}
	}
	return nil
}

// GeoPython verifies the coordinate roles before returning a strided result.
// The selected row, column and fixed axis follow the variable's actual dimension names.
func validGlobeWindow(selection format.GridSliceSelection, variable map[string]interface{}, globe *format.GlobeSliceCoordinates) bool {
	dimensions, ok := variable["dimensions"].([]interface{})
	if !ok || len(dimensions) != 3 || globe == nil {
		return false
	}

	coordinateSizes := map[int]int{}
	for _, axis := range [][]float64{globe.Depth, globe.Latitude, globe.Longitude} {
		if len(axis) < 2 || len(axis) > 4096 {
			return false
		}
		coordinateSizes[len(axis)]++
	}

	sizesByName := make(map[string]int, len(dimensions))
	for _, dimension := range dimensions {
		facts, _ := dimension.(map[string]interface{})
		name, _ := facts["name"].(string)
		length, _ := facts["size"].(string)
		size, err := strconv.Atoi(length)
		if name == "" || sizesByName[name] != 0 || err != nil || coordinateSizes[size] == 0 {
			return false
		}
		sizesByName[name] = size
		coordinateSizes[size]--
	}

	row, column := selection.Axes[0], selection.Axes[1]
	if !fitsSampledAxis(selection.Y, selection.Height, selection.Strides[0], sizesByName[row]) ||
		!fitsSampledAxis(selection.X, selection.Width, selection.Strides[1], sizesByName[column]) {
		return false
	}
	for name, size := range sizesByName {
		if name != row && name != column {
			return selection.Indices[0] < int64(size)
		}
	}
	return false
}

func fitsSampledAxis(start int64, count, stride, size int) bool {
	return start < int64(size) && count-1 <= (size-1-int(start))/stride
}

func init() {
	if err := format.RegisterFormatPlugin(&Plugin{}); err != nil {
		panic(err)
	}
}

var _ format.RuntimeContainerSliceProviderFactory = (*Plugin)(nil)
var _ format.ContainerSliceReader = (*bound)(nil)
