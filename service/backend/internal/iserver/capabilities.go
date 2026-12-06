package iserver

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/supermap_iserver"
	"github.com/addp/service/internal/wms"
)

var errWMSNotReady = errors.New("iServer WMS route not ready")

func (p Publication) MapCapabilities(ctx context.Context, connection plugin.ConnectionInfo) (wms.Capabilities, error) {
	var capabilities wms.Capabilities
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

func (p Publication) readCapabilities(ctx context.Context, client *http.Client, base string) (wms.Capabilities, error) {
	address := base + "/services/" + p.Name + "/" + wmsInterface + "/" + url.PathEscape(p.Map) + "?SERVICE=WMS&VERSION=1.1.1&REQUEST=GetCapabilities"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return wms.Capabilities{}, ErrUpstream
	}
	response, err := client.Do(req)
	if err != nil {
		return wms.Capabilities{}, ErrUpstream
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return wms.Capabilities{}, errWMSNotReady
	}
	if response.StatusCode != http.StatusOK {
		return wms.Capabilities{}, ErrUpstream
	}
	caps, err := wms.DecodeCapabilities(io.LimitReader(response.Body, 4<<20), "0", true)
	if err != nil {
		return wms.Capabilities{}, ErrRemoteConflict
	}
	return caps, nil
}
