package iserver

import (
	"context"
	"net/http"
	"net/url"
	"slices"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/supermap_iserver"
	"github.com/addp/service/internal/wms"
)

// GetMap requests the whole map. The caller selects only a viewport. iServer
// layer identifiers and credential parameters never come from the consumer.
func (p Publication) GetMap(ctx context.Context, connection plugin.ConnectionInfo, view wms.MapView) ([]byte, error) {
	if !p.valid() || !view.Valid() {
		return nil, ErrConfiguration
	}
	params := view.Parameters("0")
	var data []byte
	err := supermap_iserver.WithSession(ctx, connection, func(client *http.Client, base string) error {
		caps, err := p.readCapabilities(ctx, client, base)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(caps.Bounds, func(bounds wms.CRSBounds) bool { return bounds.SRS == view.SRS }) {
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
		data, err = wms.ReadPNG(response, view)
		if err != nil {
			return ErrUpstream
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}
