package wms

import (
	"encoding/xml"
	"errors"
	"io"
	"math"
	"slices"
	"strings"
)

var ErrResponse = errors.New("invalid WMS response")

type Extent struct {
	MinX float64 `xml:"minx,attr" json:"minx"`
	MinY float64 `xml:"miny,attr" json:"miny"`
	MaxX float64 `xml:"maxx,attr" json:"maxx"`
	MaxY float64 `xml:"maxy,attr" json:"maxy"`
}

type CRSBounds struct {
	SRS string `xml:"SRS,attr"`
	Extent
}

type Capabilities struct {
	Bounds     []CRSBounds
	Geographic *Extent
}

type capabilityLayer struct {
	Name       string      `xml:"Name"`
	Systems    []string    `xml:"SRS"`
	Bounds     []CRSBounds `xml:"BoundingBox"`
	Geographic *Extent     `xml:"LatLonBoundingBox"`
}

func DecodeCapabilities(body io.Reader, name string, singleLayer bool) (Capabilities, error) {
	var caps struct {
		XMLName xml.Name `xml:"WMT_MS_Capabilities"`
		Root    struct {
			Systems    []string          `xml:"SRS"`
			Bounds     []CRSBounds       `xml:"BoundingBox"`
			Geographic *Extent           `xml:"LatLonBoundingBox"`
			Layers     []capabilityLayer `xml:"Layer"`
		} `xml:"Capability>Layer"`
	}
	if err := xml.NewDecoder(body).Decode(&caps); err != nil {
		return Capabilities{}, ErrResponse
	}
	if singleLayer && len(caps.Root.Layers) != 1 {
		return Capabilities{}, ErrResponse
	}
	index := slices.IndexFunc(caps.Root.Layers, func(layer capabilityLayer) bool { return layer.Name == name })
	if index == -1 {
		return Capabilities{}, ErrResponse
	}
	layer := caps.Root.Layers[index]
	systems := strings.Fields(strings.Join(caps.Root.Systems, " ") + " " + strings.Join(layer.Systems, " "))
	advertised := make(map[string]bool, len(systems))
	for _, code := range systems {
		advertised[code] = true
	}
	boxes := make(map[string]Extent)
	if singleLayer {
		for _, box := range caps.Root.Bounds {
			boxes[box.SRS] = box.Extent
		}
	}
	for _, box := range layer.Bounds {
		boxes[box.SRS] = box.Extent
	}
	geographic := layer.Geographic
	if geographic == nil && singleLayer {
		geographic = caps.Root.Geographic
	}
	if geographic != nil && !geographic.validGeographic() {
		geographic = nil
	}

	var result Capabilities
	for _, srs := range []string{"EPSG:4326", "EPSG:3857", "EPSG:0"} {
		if !advertised[srs] {
			continue
		}
		extent, hasBox := boxes[srs]
		if srs == "EPSG:4326" {
			if !hasBox && geographic != nil {
				extent = *geographic
			}
			if !extent.validGeographic() {
				continue
			}
			geographic = &extent
		}
		if extent.Valid() {
			result.Bounds = append(result.Bounds, CRSBounds{SRS: srs, Extent: extent})
		}
	}
	if len(result.Bounds) == 0 {
		return Capabilities{}, ErrResponse
	}
	if result.Bounds[0].SRS != "EPSG:0" {
		result.Geographic = geographic
	}
	return result, nil
}

func (extent Extent) Valid() bool {
	for _, value := range []float64{extent.MinX, extent.MinY, extent.MaxX, extent.MaxY} {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
	}
	return extent.MinX < extent.MaxX && extent.MinY < extent.MaxY
}

func (extent Extent) validGeographic() bool {
	return extent.Valid() && extent.MinX >= -180 && extent.MaxX <= 180 && extent.MinY >= -90 && extent.MaxY <= 90
}
