package netcdf

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/addp/common/datatype"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/workflowaccess"
	"github.com/addp/common/format"
)

type runtimeStub struct {
	engineplugin.WorkflowRuntimeProvider
	response map[string]interface{}
	calls    int
	path     string
}

func (r *runtimeStub) InvokeOperator(_ context.Context, _ engineplugin.ConnectionInfo, _ string, request engineplugin.OperatorInvokeRequest) (*engineplugin.OperatorInvokeResult, error) {
	r.calls++
	raw, _ := json.Marshal(request.Params["access_plan"])
	var plan workflowaccess.SourcePlan
	_ = json.Unmarshal(raw, &plan)
	r.path = plan.Source.Access.Path
	return &engineplugin.OperatorInvokeResult{Status: "success", Result: map[string]interface{}{"result": r.response}}, nil
}
func boundFixture(t *testing.T, r *runtimeStub) *bound {
	t.Helper()
	plan, err := workflowaccess.NewSourcePlan(workflowaccess.Source{Kind: workflowaccess.KindFile, Format: "netcdf", Access: workflowaccess.Access{Method: workflowaccess.MethodMountedPath, Path: "/data/exact.nc"}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := (&Plugin{}).BindContainerInfoProvider(r, engineplugin.ConnectionInfo{"host": "runtime"}, plan)
	if err != nil {
		t.Fatal(err)
	}
	plan.Source.Access.Path = "/data/other.nc"
	return p.(*bound)
}
func TestNetCDFDescribeAndBindingRejectIncompleteFacts(t *testing.T) {
	r := &runtimeStub{response: map[string]interface{}{"schema_version": "gdal.netcdf.inspect/v1", "format": "netcdf", "container": datatype.ContainerInfo{ChildCount: 1, Children: []datatype.ContainerChildInfo{{Name: "/v", ChildKind: "array", DataType: datatype.Media, Format: "netcdf", Native: map[string]interface{}{"name": "/v"}}}}, "format_info": map[string]interface{}{"driver": "netCDF", "encoding": "CDF-1", "scan_complete": true, "source_version": "sha256:" + strings.Repeat("a", 64)}}}
	b := boundFixture(t, r)
	described, err := b.DescribeContainer(context.Background(), nil)
	if err != nil || described.Container.ChildCount != 1 || r.path != "/data/exact.nc" {
		t.Fatal(described, err, r.path)
	}
	r.response["format_info"].(map[string]interface{})["scan_complete"] = false
	if _, err = b.DescribeContainer(context.Background(), nil); err == nil {
		t.Fatal("incomplete inspection accepted")
	}
	if _, err := format.GetModel3DCompositionProvider(format.FormatSKP); err == nil {
		t.Fatal("unrelated SKP admission opened")
	}
}
func TestNetCDFEncodingRequiresCompleteComposition(t *testing.T) {
	info := map[string]interface{}{"driver": "netCDF", "scan_complete": true, "source_version": "sha256:" + strings.Repeat("a", 64)}
	r := &runtimeStub{response: map[string]interface{}{"schema_version": "gdal.netcdf.inspect/v1", "format": "netcdf", "container": datatype.ContainerInfo{}, "format_info": info}}
	b := boundFixture(t, r)
	for _, encoding := range []string{"CDF-1", "CDF-2", "CDF-5"} {
		info["encoding"] = encoding
		if _, err := b.DescribeContainer(context.Background(), nil); err != nil {
			t.Fatal("classic container rejected", encoding, err)
		}
	}
	info["encoding"] = "NetCDF-4"
	for _, proof := range []interface{}{nil, true, map[string]interface{}{"profile": "root_numeric_v1", "complete": false}, map[string]interface{}{"profile": "unknown", "complete": true}} {
		info["composition"] = proof
		if _, err := b.DescribeContainer(context.Background(), nil); err == nil {
			t.Fatal("incomplete NetCDF-4 composition accepted", proof)
		}
	}
	info["composition"] = map[string]interface{}{"profile": "root_numeric_v1", "complete": true}
	if _, err := b.DescribeContainer(context.Background(), nil); err != nil {
		t.Fatal("verified NetCDF-4 container rejected", err)
	}
	if got := format.DetectFormat("sample.NC4", []byte("\x89HDF\r\n\x1a\n")); got != format.FormatNetCDF {
		t.Fatal("nc4 candidate not recognized", got)
	}
	for _, signature := range (&Plugin{}).Descriptor().Identification.ContentSignatures {
		if strings.Contains(strings.ToLower(signature), "89484446") {
			t.Fatal("generic HDF5 signature claimed as NetCDF")
		}
	}
}
func TestNetCDFSliceVersionShapeAndOriginalNumericText(t *testing.T) {
	version := "sha256:" + strings.Repeat("a", 64)
	selection := format.GridSliceSelection{Variable: "/v", Indices: []int64{}, Width: 2, Height: 1}
	r := &runtimeStub{response: map[string]interface{}{"schema_version": "gdal.netcdf.slice/v1", "format": "netcdf", "source_version": version, "selection": selection, "variable": map[string]interface{}{"name": "/v"}, "values": [][]string{{"9007199254740993", "18446744073709551615"}}, "valid": [][]bool{{true, false}}, "value_mode": "raw_storage"}}
	b := boundFixture(t, r)
	got, err := b.ReadGridSlice(context.Background(), version, selection)
	if err != nil || got.Values[0][0] != "9007199254740993" || got.Valid[0][1] {
		t.Fatal(got, err)
	}
	r.response["values"] = [][]string{{"1"}}
	if _, err = b.ReadGridSlice(context.Background(), version, selection); err == nil {
		t.Fatal("truncated window accepted")
	}
	r.response = map[string]interface{}{"error_code": "NETCDF_SOURCE_CHANGED"}
	if _, err = b.ReadGridSlice(context.Background(), version, selection); !errors.Is(err, format.ErrContainerSourceChanged) {
		t.Fatal(err)
	}
	calls := r.calls
	selection.Width = 129
	if _, err = b.ReadGridSlice(context.Background(), version, selection); err == nil || r.calls != calls {
		t.Fatal("unbounded request reached runtime")
	}
}

func TestNetCDFStridedSectionsUseBoundDimensionSizes(t *testing.T) {
	version := "sha256:" + strings.Repeat("a", 64)
	dimensions := []map[string]interface{}{
		{"name": "/north", "size": "181"},
		{"name": "/z", "size": "303"},
		{"name": "/east", "size": "360"},
	}
	globe := &format.GlobeSliceCoordinates{
		BatchSupported: true, Depth: make([]float64, 303), Latitude: make([]float64, 181), Longitude: make([]float64, 360),
	}
	tests := []struct {
		name          string
		axes          []string
		strides       []int
		fixed         int64
		height, width int
		valid         bool
	}{
		{"depth layer", []string{"/north", "/east"}, []int{3, 6}, 44, 61, 60, true},
		{"fixed latitude", []string{"/z", "/east"}, []int{5, 6}, 120, 61, 60, true},
		{"fixed longitude", []string{"/z", "/north"}, []int{5, 3}, 225, 61, 61, true},
		{"fixed latitude beyond its axis", []string{"/z", "/east"}, []int{5, 6}, 181, 61, 60, false},
		{"latitude window outside its sampling span", []string{"/z", "/north"}, []int{5, 3}, 225, 61, 62, false},
		{"unknown dimension", []string{"/z", "/other"}, []int{5, 3}, 30, 61, 61, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			selection := format.GridSliceSelection{
				Variable: "/v", Axes: tc.axes, Strides: tc.strides, Indices: []int64{tc.fixed},
				Height: tc.height, Width: tc.width,
			}
			values, valid := make([][]string, tc.height), make([][]bool, tc.height)
			for row := range values {
				values[row], valid[row] = make([]string, tc.width), make([]bool, tc.width)
				for column := range values[row] {
					values[row][column], valid[row][column] = "0.042215000838041306", true
				}
			}
			r := &runtimeStub{response: map[string]interface{}{
				"schema_version": "gdal.netcdf.slice/v1", "format": "netcdf", "source_version": version,
				"selection": selection, "variable": map[string]interface{}{"name": "/v", "dimensions": dimensions},
				"values": values, "valid": valid, "value_mode": "raw_storage", "globe": globe,
			}}
			b := boundFixture(t, r)
			slice, err := b.ReadGridSlice(context.Background(), version, selection)
			if tc.valid {
				if err != nil || !slice.Globe.BatchSupported || slice.Values[0][0] != values[0][0] {
					t.Fatalf("verified section was rejected or altered: %v", err)
				}
				r.response["globe"] = &format.GlobeSliceCoordinates{
					Depth: globe.Depth[:300], Latitude: globe.Latitude, Longitude: globe.Longitude,
				}
				if _, err := b.ReadGridSlice(context.Background(), version, selection); err == nil {
					t.Fatal("truncated verified coordinate axis accepted")
				}
			} else if err == nil {
				t.Fatal("invalid section binding accepted")
			}
		})
	}
}

func TestNetCDFCurtainBindsSampleIndicesAndResultShape(t *testing.T) {
	version := "sha256:" + strings.Repeat("a", 64)
	selection := format.GridSliceSelection{Variable: "/v", Curtain: &format.GridSliceCurtain{
		DepthIndices: []int64{44, 43}, Columns: [][]int64{{120, 359}, {120, 0}, {121, 1}},
	}}
	r := &runtimeStub{response: map[string]interface{}{
		"schema_version": "gdal.netcdf.slice/v1", "format": "netcdf", "source_version": version,
		"selection": selection, "variable": map[string]interface{}{"name": "/v"},
		"values": [][]string{{"1", "-2", "3"}, {"-4", "5", "6"}},
		"valid":  [][]bool{{true, false, true}, {true, true, true}}, "value_mode": "raw_storage",
	}}
	reader := boundFixture(t, r)
	window, err := reader.ReadGridSlice(context.Background(), version, selection)
	if err != nil || window.Values[1][0] != "-4" || window.Valid[0][1] {
		t.Fatalf("curtain payload changed: %v, %v", window, err)
	}
	r.response["selection"] = format.GridSliceSelection{Variable: "/v", Curtain: &format.GridSliceCurtain{
		DepthIndices: []int64{43, 44}, Columns: selection.Curtain.Columns,
	}}
	if _, err := reader.ReadGridSlice(context.Background(), version, selection); err == nil {
		t.Fatal("accepted a different depth order")
	}
	r.response["selection"] = selection
	r.response["values"] = [][]string{{"1", "2", "3"}, {"4", "5"}}
	if _, err := reader.ReadGridSlice(context.Background(), version, selection); err == nil {
		t.Fatal("accepted a shorter curtain row")
	}
}

func TestBoundNetCDFBatch(t *testing.T) {
	version := "sha256:" + strings.Repeat("a", 64)
	first := format.GridSliceSelection{Variable: "/v", Indices: []int64{43}, Width: 1, Height: 1}
	second := first
	second.Indices = []int64{44}
	batch := format.GridSliceBatch{Batch: []format.GridSliceSelection{first, second}}
	row := func(s format.GridSliceSelection) format.GridSliceResult {
		return format.GridSliceResult{SchemaVersion: "gdal.netcdf.slice/v1", Format: "netcdf", SourceVersion: version,
			Selection: s, Variable: map[string]interface{}{"name": "/v"}, Values: [][]string{{"9007199254740993"}}, Valid: [][]bool{{true}}, ValueMode: "raw_storage"}
	}
	r := &runtimeStub{response: map[string]interface{}{"schema_version": "gdal.netcdf.batch/v1", "format": "netcdf", "source_version": version, "slices": []format.GridSliceResult{row(first), row(second)}}}
	b := boundFixture(t, r)
	got, err := b.ReadGridSlices(context.Background(), version, batch)
	if err != nil || r.calls != 1 || r.path != "/data/exact.nc" || got.Slices[1].Values[0][0] != "9007199254740993" {
		t.Fatal(got, err, r.calls, r.path)
	}
	stale, missing := row(second), row(second)
	stale.SourceVersion = "stale"
	missing.Valid = nil
	for _, results := range [][]format.GridSliceResult{{row(first)}, {row(second), row(first)}, {row(first), stale}, {row(first), missing}} {
		r.response["slices"] = results
		if got, err := b.ReadGridSlices(context.Background(), version, batch); err == nil || got != nil {
			t.Fatal("invalid batch accepted")
		}
	}
	r.response = map[string]interface{}{"error_code": "NETCDF_SOURCE_CHANGED"}
	if _, err := b.ReadGridSlices(context.Background(), version, batch); !errors.Is(err, format.ErrContainerSourceChanged) {
		t.Fatal(err)
	}
	before := r.calls
	batch.Batch[1].Variable = "/other"
	if _, err := b.ReadGridSlices(context.Background(), version, batch); !errors.Is(err, format.ErrGridSliceSelection) || r.calls != before {
		t.Fatal(err, r.calls)
	}
}
