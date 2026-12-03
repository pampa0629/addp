package iserver

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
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

// MapExtent projects only the whole-map bounds. The upstream hierarchy and
// operation URLs stay on the server.
func (p Publication) MapExtent(ctx context.Context, connection plugin.ConnectionInfo) (Extent, error) {
	var extent Extent
	err := supermap_iserver.WithSession(ctx, connection, func(client *http.Client, base string) error {
		var err error
		extent, err = p.readMapExtent(ctx, client, base)
		return err
	})
	return extent, err
}

// iServer can acknowledge enabling the component before it mounts the WMS route.
func (p Publication) waitForWMS(ctx context.Context, client *http.Client, base string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		_, err := p.readMapExtent(ctx, client, base)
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

func (p Publication) readMapExtent(ctx context.Context, client *http.Client, base string) (Extent, error) {
	address := base + "/services/" + p.Name + "/" + wmsInterface + "/" + url.PathEscape(p.Map) + "?SERVICE=WMS&VERSION=1.1.1&REQUEST=GetCapabilities"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return Extent{}, ErrUpstream
	}
	response, err := client.Do(req)
	if err != nil {
		return Extent{}, ErrUpstream
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return Extent{}, errWMSNotReady
	}
	if response.StatusCode != http.StatusOK {
		return Extent{}, ErrUpstream
	}
	var caps struct {
		XMLName xml.Name `xml:"WMT_MS_Capabilities"`
		Layers  []struct {
			Name   string `xml:"Name"`
			Extent Extent `xml:"LatLonBoundingBox"`
		} `xml:"Capability>Layer>Layer"`
	}
	if err := xml.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&caps); err != nil {
		return Extent{}, ErrUpstream
	}
	if len(caps.Layers) != 1 || caps.Layers[0].Name != "0" {
		return Extent{}, ErrRemoteConflict
	}
	extent := caps.Layers[0].Extent
	if !(extent.MinX < extent.MaxX && extent.MinY < extent.MaxY &&
		extent.MinX >= -180 && extent.MaxX <= 180 && extent.MinY >= -90 && extent.MaxY <= 90) {
		return Extent{}, ErrUpstream
	}
	return extent, nil
}
