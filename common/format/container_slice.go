package format

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

var ErrGridSliceSelection = errors.New("invalid grid slice selection")

var ErrContainerSourceChanged = errors.New("container source version changed")

// GridSliceSelection selects one bounded XY grid with an explicit value mode. It is a temporary view
// of a container variable, not a new data type, DataItem, task or artifact.
type GridSliceSelection struct {
	Variable string            `json:"variable"`
	Axes     []string          `json:"axes,omitempty"`    // Optional NetCDF row and column dimension names.
	Strides  []int             `json:"strides,omitempty"` // Optional NetCDF globe row and column sampling strides.
	Indices  []int64           `json:"indices"`
	X        int64             `json:"x"`
	Y        int64             `json:"y"`
	Width    int               `json:"width"`
	Height   int               `json:"height"`
	Curtain  *GridSliceCurtain `json:"curtain,omitempty"`
}

// GridSliceCurtain selects a NetCDF mantle wall by original depth, latitude and longitude indices.
type GridSliceCurtain struct {
	DepthIndices []int64   `json:"depth_indices"`
	Columns      [][]int64 `json:"columns"` // Source latitude/longitude index pairs in path order.
}

func (s GridSliceSelection) MarshalJSON() ([]byte, error) {
	if s.Curtain != nil {
		return json.Marshal(struct {
			Variable string            `json:"variable"`
			Curtain  *GridSliceCurtain `json:"curtain"`
		}{s.Variable, s.Curtain})
	}
	type rectangle GridSliceSelection
	return json.Marshal(rectangle(s))
}

func (s GridSliceSelection) Shape() (width, height int) {
	if s.Curtain != nil {
		return len(s.Curtain.Columns), len(s.Curtain.DepthIndices)
	}
	return s.Width, s.Height
}

func (s GridSliceSelection) Validate() error {
	if s.Curtain != nil {
		return s.validateCurtain()
	}
	if s.Variable == "" || len(s.Variable) > 1024 || len(s.Indices) > 6 || s.X < 0 || s.Y < 0 || s.Width < 1 || s.Height < 1 || s.Width > 128 || s.Height > 128 || s.Width*s.Height > 4096 {
		return fmt.Errorf("invalid bounded grid slice selection")
	}
	if s.Axes != nil && (len(s.Axes) != 2 || s.Axes[0] == "" || s.Axes[1] == "" || s.Axes[0] == s.Axes[1] || len(s.Axes[0]) > 1024 || len(s.Axes[1]) > 1024) {
		return ErrGridSliceSelection
	}
	if s.Strides != nil && (len(s.Axes) != 2 || len(s.Strides) != 2 || len(s.Indices) != 1 || s.Strides[0] < 1 || s.Strides[1] < 1) {
		return ErrGridSliceSelection
	}
	for _, i := range s.Indices {
		if i < 0 {
			return fmt.Errorf("negative grid slice index")
		}
	}
	return nil
}

func (s GridSliceSelection) validateCurtain() error {
	width, height := s.Shape()
	if s.Variable == "" || len(s.Variable) > 1024 || width < 3 || width > 96 ||
		height < 2 || height > 128 || width*height > 4096 || s.Axes != nil || s.Strides != nil ||
		s.Indices != nil || s.X != 0 || s.Y != 0 || s.Width != 0 || s.Height != 0 {
		return ErrGridSliceSelection
	}
	depths := make(map[int64]bool, height)
	for _, index := range s.Curtain.DepthIndices {
		if index < 0 || index >= 4096 || depths[index] {
			return ErrGridSliceSelection
		}
		depths[index] = true
	}
	for _, column := range s.Curtain.Columns {
		if len(column) != 2 || column[0] < 0 || column[0] >= 4096 || column[1] < 0 || column[1] >= 4096 {
			return ErrGridSliceSelection
		}
	}
	return nil
}

type GridSliceResult struct {
	SchemaVersion string                 `json:"schema_version"`
	Format        string                 `json:"format"`
	SourceVersion string                 `json:"source_version"`
	Selection     GridSliceSelection     `json:"selection"`
	Variable      map[string]interface{} `json:"variable"`
	Values        [][]string             `json:"values"`
	Valid         [][]bool               `json:"valid"`
	ValueMode     string                 `json:"value_mode"`
	Spatial       map[string]interface{} `json:"spatial"`
	Globe         *GlobeSliceCoordinates `json:"globe,omitempty"`
}

// GlobeSliceCoordinates are the verified source axes for a globe overview.
type GlobeSliceCoordinates struct {
	BatchSupported bool      `json:"batch_supported,omitempty"` // Only forwarded when advertised by the runtime.
	Depth          []float64 `json:"depth"`                     // KM, positive down, in source index order.
	Latitude       []float64 `json:"latitude"`
	Longitude      []float64 `json:"longitude"`
}

// The existing container factory remains the only runtime binding path.
// Slicing is an optional content capability of that bound provider.
type RuntimeContainerSliceProviderFactory interface {
	RuntimeContainerInfoProviderFactory
	RequiredContainerSliceOperators() []string
}

type ContainerSliceReader interface {
	BoundContainerInfoProvider
	ReadGridSlice(context.Context, string, GridSliceSelection) (*GridSliceResult, error)
}

// GridSliceBatch binds a small ordered group of windows to one variable and source plan.
type GridSliceBatch struct {
	Batch []GridSliceSelection `json:"batch"`
}

func (b GridSliceBatch) Validate() error {
	if len(b.Batch) < 2 || len(b.Batch) > 4 {
		return ErrGridSliceSelection
	}
	cells := 0
	for _, s := range b.Batch {
		if s.Variable != b.Batch[0].Variable || s.Validate() != nil {
			return ErrGridSliceSelection
		}
		width, height := s.Shape()
		cells += width * height
	}
	if cells > 12288 {
		return ErrGridSliceSelection
	}
	return nil
}

type GridSliceBatchResult struct {
	SchemaVersion string            `json:"schema_version"`
	Format        string            `json:"format"`
	SourceVersion string            `json:"source_version"`
	Slices        []GridSliceResult `json:"slices"`
}

type ContainerSliceBatchReader interface {
	ContainerSliceReader
	ReadGridSlices(context.Context, string, GridSliceBatch) (*GridSliceBatchResult, error)
}
