package iserver

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/supermap_iserver"
)

// MapView is the supported WMS 1.1.1 viewport for a single published map.
type MapView struct {
	SRS    string
	Bounds [4]float64
	Width  int
	Height int
}

// GetMap requests the whole map. The caller selects only a viewport. iServer
// layer identifiers and credential parameters never come from the consumer.
func (p Publication) GetMap(ctx context.Context, connection plugin.ConnectionInfo, view MapView) ([]byte, error) {
	if !p.valid() ||
		view.Width < 1 || view.Height < 1 || view.Width > 2048 || view.Height > 2048 ||
		!(Extent{view.Bounds[0], view.Bounds[1], view.Bounds[2], view.Bounds[3]}).valid() {
		return nil, ErrConfiguration
	}
	var bounds [4]string
	for index, value := range view.Bounds {
		bounds[index] = strconv.FormatFloat(value, 'g', -1, 64)
	}
	params := url.Values{
		"SERVICE": {"WMS"},
		"VERSION": {"1.1.1"},
		"REQUEST": {"GetMap"},
		"LAYERS":  {"0"},
		"STYLES":  {""},
		"FORMAT":  {"image/png"},
		"SRS":     {view.SRS},
		"BBOX":    {strings.Join(bounds[:], ",")},
		"WIDTH":   {strconv.Itoa(view.Width)},
		"HEIGHT":  {strconv.Itoa(view.Height)},
	}
	var data []byte
	err := supermap_iserver.WithSession(ctx, connection, func(client *http.Client, base string) error {
		caps, err := p.readCapabilities(ctx, client, base)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(caps.Bounds, func(bounds CRSBounds) bool { return bounds.SRS == view.SRS }) {
			return ErrConfiguration
		}
		endpoint := base + "/services/" + p.Name + "/" + wmsInterface + "/" + url.PathEscape(p.Map)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+params.Encode(), nil)
		if err != nil {
			return ErrUpstream
		}
		response, err := client.Do(req)
		if err != nil {
			return ErrUpstream
		}
		defer response.Body.Close()
		contentType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
		if response.StatusCode != http.StatusOK || contentType != "image/png" {
			return fmt.Errorf("%w: iServer GetMap returned HTTP %d without a PNG", ErrUpstream, response.StatusCode)
		}
		const maxImage = 24 << 20
		image, err := io.ReadAll(io.LimitReader(response.Body, maxImage+1))
		if err != nil || len(image) > maxImage {
			return ErrUpstream
		}
		header, err := png.DecodeConfig(bytes.NewReader(image))
		if err != nil || header.Width != view.Width || header.Height != view.Height {
			return ErrUpstream
		}
		data = image
		return nil
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}
