package geoserver

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/addp/common/engine/plugin"
	geo "github.com/addp/common/engine/plugins/geoserver"
	"github.com/addp/service/internal/wms"
)

var ErrBinding = errors.New("GeoServer feature type does not match the managed PostGIS table")

var ErrLayerRead = errors.New("cannot read the configured GeoServer feature type")
var ErrProvisionLayer = errors.New("GeoServer feature type creation failed")

type Publication struct {
	StoreURL, Database, Schema, Table, RemoteName string
	EnsureRead                                    func(context.Context, geo.Connection, string) error
}

func (p Publication) layer() string {
	if strings.HasPrefix(p.RemoteName, geo.ManagedPrefix) {
		return p.RemoteName
	}
	return p.Table
}

type featureDescription struct {
	Type struct {
		Name, NativeName, CQLFilter, Abstract string
		Enabled                               bool
		Metadata                              json.RawMessage
		Store, Namespace                      struct{ Name string }
	} `json:"featureType"`
}

func (p Publication) feature(ctx context.Context, c geo.Connection) (bool, error) {
	var feature featureDescription
	if err := c.ReadJSON(ctx, c.StorePath()+"/featuretypes/"+p.layer()+".json", &feature); err != nil {
		return false, errors.Join(ErrLayerRead, err)
	}
	ft := feature.Type
	if !ft.Enabled || ft.Name != p.layer() || ft.NativeName != p.Table || ft.Store.Name != c.Workspace+":"+c.Store || ft.Namespace.Name != c.Workspace ||
		bytes.Contains(ft.Metadata, []byte(`"JDBC_VIRTUAL_TABLE"`)) {
		return false, ErrBinding
	}
	if strings.HasPrefix(p.RemoteName, geo.ManagedPrefix) {
		if ft.Abstract != "ADDP "+p.RemoteName || (ft.CQLFilter != "EXCLUDE" && ft.CQLFilter != "INCLUDE") {
			return false, ErrBinding
		}
		return ft.CQLFilter == "EXCLUDE", nil
	}
	if strings.TrimSpace(ft.CQLFilter) != "" {
		return false, ErrBinding
	}
	return false, nil
}

func (p Publication) store(ctx context.Context, connection plugin.ConnectionInfo) (geo.Connection, string, error) {
	c, err := geo.NewConnection(connection)
	if err != nil {
		return c, "", err
	}
	if !geo.ValidName(p.Table) || !geo.ValidName(p.layer()) || c.Base+c.StorePath() != p.StoreURL {
		return c, "", ErrBinding
	}
	store, err := c.ReadStore(ctx)
	if err != nil {
		return c, "", err
	}
	if store["database"] != p.Database || store["schema"] != p.Schema || store["jndiReferenceName"] != "" || store["user"] == "" {
		return c, "", ErrBinding
	}
	return c, store["user"], nil
}

func (p Publication) binding(ctx context.Context, connection plugin.ConnectionInfo) (geo.Connection, error) {
	c, _, err := p.store(ctx, connection)
	if err != nil {
		return c, err
	}
	staged, err := p.feature(ctx, c)
	if staged {
		return c, ErrBinding
	}
	return c, err
}

func (p Publication) Publish(ctx context.Context, connection plugin.ConnectionInfo) error {
	c, reader, err := p.store(ctx, connection)
	if err != nil {
		return err
	}
	staged, err := p.feature(ctx, c)
	missing := errors.Is(err, geo.ErrNotFound) && strings.HasPrefix(p.RemoteName, geo.ManagedPrefix)
	if err != nil && !missing {
		return err
	}
	if missing {
		// GeoServer reads the table schema when creating the empty feature type.
		if err := p.EnsureRead(ctx, c, reader); err != nil {
			return err
		}
		createErr := c.CreateStagedFeature(ctx, p.layer(), p.Table)
		staged, err = p.feature(ctx, c)
		if err != nil {
			return errors.Join(ErrProvisionLayer, createErr, err)
		}
		if createErr == nil && !staged {
			return ErrBinding
		}
	}
	caps, err := p.capabilities(ctx, c)
	if err != nil {
		return err
	}
	bounds := caps.Bounds[0]
	view := wms.MapView{SRS: bounds.SRS, Bounds: [4]float64{bounds.MinX, bounds.MinY, bounds.MaxX, bounds.MaxY}, Width: 64, Height: 64}
	address := "/wms?" + view.Parameters(c.Workspace+":"+p.layer()).Encode()
	if err := checkAnonymous(ctx, c, address); err != nil {
		return err
	}
	if !missing {
		// An existing feature type can already serve data. Verify privacy
		// before giving its store any missing database privilege.
		if err := p.EnsureRead(ctx, c, reader); err != nil {
			return err
		}
	}
	if staged {
		if err := c.ActivateFeature(ctx, p.layer()); err != nil {
			return errors.Join(ErrProvisionLayer, err)
		}
		if _, err := p.binding(ctx, connection); err != nil {
			return err
		}
	}
	response, err := c.Get(ctx, address, true)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, err = wms.ReadPNG(response, view)
	return err
}

func checkAnonymous(ctx context.Context, c geo.Connection, address string) error {
	response, err := c.Get(ctx, address, false)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return nil
	case http.StatusOK:
		var report struct {
			XMLName    xml.Name `xml:"ServiceExceptionReport"`
			Exceptions []struct {
				Code string `xml:"code,attr"`
			} `xml:"ServiceException"`
		}
		if xml.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&report) == nil &&
			len(report.Exceptions) == 1 && report.Exceptions[0].Code == "LayerNotDefined" {
			return nil
		}
	}
	return ErrBinding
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
	return wms.DecodeCapabilities(io.LimitReader(response.Body, 4<<20), c.Workspace+":"+p.layer(), false)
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
	addr := "/wms?" + view.Parameters(c.Workspace+":"+p.layer()).Encode()
	response, err := c.Get(ctx, addr, true)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	return wms.ReadPNG(response, view)
}
