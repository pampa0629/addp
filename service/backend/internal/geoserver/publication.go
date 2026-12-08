package geoserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/addp/common/engine/plugin"
	geo "github.com/addp/common/engine/plugins/geoserver"
	"github.com/addp/service/internal/wms"
)

var (
	ErrBinding   = errors.New("GeoServer feature type does not match the managed PostGIS table")
	ErrLayerRead = errors.New("cannot read the configured GeoServer feature type")
)

type Publication struct {
	StoreURL, Database, Schema, Table string
}

func (p Publication) binding(ctx context.Context, connection plugin.ConnectionInfo) (geo.Connection, error) {
	c, err := geo.NewConnection(connection)
	if err != nil {
		return c, err
	}
	if !geo.ValidName(p.Table) || c.Base+c.StorePath() != p.StoreURL {
		return c, ErrBinding
	}
	store, err := c.ReadStore(ctx)
	if err != nil {
		return c, err
	}
	if store["database"] != p.Database || store["schema"] != p.Schema ||
		store["jndiReferenceName"] != "" {
		return c, ErrBinding
	}
	var feature struct {
		Type struct {
			Name, NativeName, CQLFilter string
			Enabled                     bool
			Metadata                    json.RawMessage
			Store, Namespace            struct{ Name string }
		} `json:"featureType"`
	}
	if err := c.ReadJSON(ctx, c.StorePath()+"/featuretypes/"+p.Table+".json", &feature); err != nil {
		return c, fmt.Errorf("%w: %w", ErrLayerRead, err)
	}
	ft := feature.Type
	if !ft.Enabled || ft.Name != p.Table || ft.NativeName != p.Table ||
		ft.Store.Name != c.Workspace+":"+c.Store || ft.Namespace.Name != c.Workspace ||
		bytes.Contains(ft.Metadata, []byte(`"JDBC_VIRTUAL_TABLE"`)) || strings.TrimSpace(ft.CQLFilter) != "" {
		return c, ErrBinding
	}
	return c, nil
}

func (p Publication) Publish(ctx context.Context, connection plugin.ConnectionInfo) error {
	c, err := p.binding(ctx, connection)
	if err != nil {
		return err
	}
	caps, err := p.capabilities(ctx, c)
	if err != nil {
		return err
	}
	bounds := caps.Bounds[0]
	view := wms.MapView{SRS: bounds.SRS, Bounds: [4]float64{bounds.MinX, bounds.MinY, bounds.MaxX, bounds.MaxY}, Width: 64, Height: 64}
	address := "/wms?" + view.Parameters(c.Workspace+":"+p.Table).Encode()
	response, err := c.Get(ctx, address, false)
	if err != nil {
		return err
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	response.Body.Close()
	// GeoServer's HIDE and MIXED modes can use a WMS LayerNotDefined exception
	// or an HTTP rejection to hide a private layer. Successful anonymous PNG is
	// never eligible for an ADDP private publication.
	if err != nil || (response.StatusCode != http.StatusUnauthorized &&
		response.StatusCode != http.StatusForbidden && response.StatusCode != http.StatusNotFound &&
		!(response.StatusCode == http.StatusOK && bytes.Contains(body, []byte(`code="LayerNotDefined"`)))) {
		return ErrBinding
	}
	response, err = c.Get(ctx, address, true)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, err = wms.ReadPNG(response, view)
	return err
}

func (p Publication) MapCapabilities(ctx context.Context, connection plugin.ConnectionInfo) (wms.Capabilities, error) {
	c, err := p.binding(ctx, connection)
	if err != nil {
		return wms.Capabilities{}, err
	}
	return p.capabilities(ctx, c)
}

func (p Publication) capabilities(ctx context.Context, c geo.Connection) (wms.Capabilities, error) {
	request := "/wms?SERVICE=WMS&VERSION=1.1.1&REQUEST=GetCapabilities&namespace=" + c.Workspace
	response, err := c.Get(ctx, request, true)
	if err != nil {
		return wms.Capabilities{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return wms.Capabilities{}, wms.ErrResponse
	}
	return wms.DecodeCapabilities(io.LimitReader(response.Body, 4<<20), c.Workspace+":"+p.Table, false)
}

func (p Publication) GetMap(ctx context.Context, connection plugin.ConnectionInfo, view wms.MapView) ([]byte, error) {
	c, err := p.binding(ctx, connection)
	if err != nil {
		return nil, err
	}
	caps, err := p.capabilities(ctx, c)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(caps.Bounds, func(bounds wms.CRSBounds) bool { return bounds.SRS == view.SRS }) {
		return nil, wms.ErrView
	}
	addr := "/wms?" + view.Parameters(c.Workspace+":"+p.Table).Encode()
	response, err := c.Get(ctx, addr, true)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	return wms.ReadPNG(response, view)
}
