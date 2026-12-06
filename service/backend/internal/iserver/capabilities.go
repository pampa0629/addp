package iserver

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/supermap_iserver"
)

var errWMSNotReady = errors.New("iServer WMS route not ready")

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

func (p Publication) MapCapabilities(ctx context.Context, connection plugin.ConnectionInfo) (Capabilities, error) {
	var capabilities Capabilities
	err := supermap_iserver.WithSession(ctx, connection, func(client *http.Client, base string) error {
		var err error
		capabilities, err = p.readCapabilities(ctx, client, base)
		return err
	})
	return capabilities, err
}

// iServer can acknowledge enabling the component before it mounts the WMS route.
func (p Publication) waitForWMS(ctx context.Context, client *http.Client, base string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		_, err := p.readCapabilities(ctx, client, base)
		if !errors.Is(err, errWMSNotReady) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func (p Publication) readCapabilities(ctx context.Context, client *http.Client, base string) (Capabilities, error) {
	address := base + "/services/" + p.Name + "/" + wmsInterface + "/" + url.PathEscape(p.Map) + "?SERVICE=WMS&VERSION=1.1.1&REQUEST=GetCapabilities"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return Capabilities{}, ErrUpstream
	}
	response, err := client.Do(req)
	if err != nil {
		return Capabilities{}, ErrUpstream
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return Capabilities{}, errWMSNotReady
	}
	if response.StatusCode != http.StatusOK {
		return Capabilities{}, ErrUpstream
	}
	return decodeCapabilities(io.LimitReader(response.Body, 4<<20))
}

func decodeCapabilities(body io.Reader) (Capabilities, error) {
	var caps struct {
		XMLName xml.Name `xml:"WMT_MS_Capabilities"`
		Root    struct {
			Systems    []string    `xml:"SRS"`
			Bounds     []CRSBounds `xml:"BoundingBox"`
			Geographic *Extent     `xml:"LatLonBoundingBox"`
			Layers     []struct {
				Name       string      `xml:"Name"`
				Systems    []string    `xml:"SRS"`
				Bounds     []CRSBounds `xml:"BoundingBox"`
				Geographic *Extent     `xml:"LatLonBoundingBox"`
			} `xml:"Layer"`
		} `xml:"Capability>Layer"`
	}
	if err := xml.NewDecoder(body).Decode(&caps); err != nil {
		return Capabilities{}, ErrUpstream
	}
	if len(caps.Root.Layers) != 1 || caps.Root.Layers[0].Name != "0" {
		return Capabilities{}, ErrRemoteConflict
	}

	layer := caps.Root.Layers[0]
	systems := strings.Fields(strings.Join(caps.Root.Systems, " ") + " " + strings.Join(layer.Systems, " "))
	advertised := make(map[string]bool, len(systems))
	for _, code := range systems {
		advertised[code] = true
	}
	boxes := make(map[string]Extent)
	for _, box := range caps.Root.Bounds {
		boxes[box.SRS] = box.Extent
	}
	for _, box := range layer.Bounds {
		boxes[box.SRS] = box.Extent
	}
	geographic := layer.Geographic
	if geographic == nil {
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
		if extent.valid() {
			result.Bounds = append(result.Bounds, CRSBounds{SRS: srs, Extent: extent})
		}
	}
	if len(result.Bounds) == 0 {
		return Capabilities{}, ErrUpstream
	}
	if result.Bounds[0].SRS != "EPSG:0" {
		result.Geographic = geographic
	}
	return result, nil
}

func (extent Extent) valid() bool {
	for _, value := range []float64{extent.MinX, extent.MinY, extent.MaxX, extent.MaxY} {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
	}
	return extent.MinX < extent.MaxX && extent.MinY < extent.MaxY
}

func (extent Extent) validGeographic() bool {
	return extent.valid() && extent.MinX >= -180 && extent.MaxX <= 180 && extent.MinY >= -90 && extent.MaxY <= 90
}
