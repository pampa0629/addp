package format

import (
	"context"
	"errors"
	"fmt"
)

var ErrGridSliceSelection = errors.New("invalid grid slice selection")

var ErrContainerSourceChanged = errors.New("container source version changed")

// GridSliceSelection selects one bounded XY grid with an explicit value mode. It is a temporary view
// of a container variable, not a new data type, DataItem, task or artifact.
type GridSliceSelection struct {
	Variable string   `json:"variable"`
	Axes     []string `json:"axes,omitempty"`    // Optional NetCDF row and column dimension names.
	Strides  []int    `json:"strides,omitempty"` // Optional NetCDF globe row and column sampling strides.
	Indices  []int64  `json:"indices"`
	X        int64    `json:"x"`
	Y        int64    `json:"y"`
	Width    int      `json:"width"`
	Height   int      `json:"height"`
}

func (s GridSliceSelection) Validate() error {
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
	Depth     []float64 `json:"depth"` // KM, positive down, in source index order.
	Latitude  []float64 `json:"latitude"`
	Longitude []float64 `json:"longitude"`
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
