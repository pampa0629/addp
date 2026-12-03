package iserver

import (
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/supermap_iserver"
)

type Extent struct {
	MinX float64 `xml:"minx,attr" json:"minx"`
	MinY float64 `xml:"miny,attr" json:"miny"`
	MaxX float64 `xml:"maxx,attr" json:"maxx"`
	MaxY float64 `xml:"maxy,attr" json:"maxy"`
}

// MapExtent projects only the whole-map bounds. The upstream hierarchy and
// operation URLs stay on the server.
func (p Publication) MapExtent(ctx context.Context, connection plugin.ConnectionInfo) (Extent, error) {
	var extent Extent
	err := supermap_iserver.WithSession(ctx, connection, func(client *http.Client, base string) error {
		address := base + "/services/" + p.Name + "/" + wmsInterface + "/" + url.PathEscape(p.Map) + "?SERVICE=WMS&VERSION=1.1.1&REQUEST=GetCapabilities"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return ErrUpstream
		}
		response, err := client.Do(req)
		if err != nil {
			return ErrUpstream
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return ErrUpstream
		}
		var caps struct {
			XMLName xml.Name `xml:"WMT_MS_Capabilities"`
			Layers  []struct {
				Name   string `xml:"Name"`
				Extent Extent `xml:"LatLonBoundingBox"`
			} `xml:"Capability>Layer>Layer"`
		}
		if err := xml.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&caps); err != nil {
			return ErrUpstream
		}
		if len(caps.Layers) != 1 || caps.Layers[0].Name != "0" {
			return ErrRemoteConflict
		}
		extent = caps.Layers[0].Extent
		if !(extent.MinX < extent.MaxX && extent.MinY < extent.MaxY &&
			extent.MinX >= -180 && extent.MaxX <= 180 && extent.MinY >= -90 && extent.MaxY <= 90) {
			return ErrUpstream
		}
		return nil
	})
	return extent, err
}
