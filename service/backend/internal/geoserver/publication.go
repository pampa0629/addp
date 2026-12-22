package geoserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/addp/common/engine/plugin"
	geo "github.com/addp/common/engine/plugins/geoserver"
	"github.com/addp/service/internal/wms"
	"github.com/google/uuid"
)

var ErrBinding = errors.New("GeoServer feature type does not match the managed PostGIS table")

var ErrLayerRead = errors.New("cannot read the configured GeoServer feature type")
var ErrProvisionLayer = errors.New("GeoServer feature type creation failed")

type Publication struct {
	StoreBinding, Database, Schema, Table, RemoteName string
	Versioned                                         bool
	EnsureRead                                        func(context.Context, geo.Connection, string) error
}

func (p Publication) layer() string {
	if strings.HasPrefix(p.RemoteName, geo.ManagedPrefix) {
		return p.RemoteName
	}
	return p.Table
}

type featureType struct {
	Name, NativeName, CQLFilter, Abstract string
	SRS, ProjectionPolicy                 string
	Enabled                               bool
	Metadata                              json.RawMessage
	Store, Namespace                      struct{ Name string }
}

func (p Publication) feature(ctx context.Context, c geo.Connection) (featureType, error) {
	var response struct {
		Type featureType `json:"featureType"`
	}
	if err := c.ReadJSON(ctx, c.StorePath()+"/featuretypes/"+p.layer()+".json", &response); err != nil {
		return featureType{}, errors.Join(ErrLayerRead, err)
	}
	ft := response.Type
	if !ft.Enabled || ft.Name != p.layer() || ft.NativeName != p.Table || ft.Store.Name != c.Workspace+":"+c.Store || ft.Namespace.Name != c.Workspace ||
		bytes.Contains(ft.Metadata, []byte(`"JDBC_VIRTUAL_TABLE"`)) {
		return featureType{}, ErrBinding
	}
	if strings.HasPrefix(p.RemoteName, geo.ManagedPrefix) {
		if ft.Abstract != "ADDP "+p.RemoteName || (ft.CQLFilter != "EXCLUDE" && ft.CQLFilter != "INCLUDE") {
			return featureType{}, ErrBinding
		}
	} else if strings.TrimSpace(ft.CQLFilter) != "" {
		return featureType{}, ErrBinding
	}
	return ft, nil
}

// Include the effective PostGIS destination and reader without persisting
// credentials. Password rotation does not change the published data source.
func storeBinding(c geo.Connection, database, schema, reader string) string {
	parts := []string{c.Base + c.StorePath(), c.StoreHost, c.StorePort, database, schema, reader}
	return fmt.Sprintf("geoserver:%x", sha256.Sum256([]byte(strings.Join(parts, "\x00"))))
}

// Bind resolves the final layer before System signs the definition. A prior
// draft may already own a staged alias; never switch it to a project layer.
func (p Publication) Bind(ctx context.Context, connection plugin.ConnectionInfo) (string, string, error) {
	c, reader, err := p.store(ctx, connection)
	if err != nil {
		return "", "", err
	}
	remote := p.RemoteName
	if !strings.HasPrefix(remote, geo.ManagedPrefix) {
		if _, err := p.feature(ctx, c); errors.Is(err, geo.ErrNotFound) {
			id := uuid.New()
			remote = geo.ManagedPrefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(id[:]))
		} else if err != nil {
			return "", "", err
		}
	}
	return remote, storeBinding(c, p.Database, p.Schema, reader), nil
}

func (p Publication) store(ctx context.Context, connection plugin.ConnectionInfo) (geo.Connection, string, error) {
	c, err := geo.NewConnection(connection)
	if err != nil {
		return c, "", err
	}
	if !geo.ValidName(p.Table) || !geo.ValidName(p.layer()) || (!p.Versioned && c.Base+c.StorePath() != p.StoreBinding) {
		return c, "", ErrBinding
	}
	store, err := c.ReadStore(ctx)
	if err != nil {
		return c, "", err
	}
	if store["database"] != p.Database || store["schema"] != p.Schema || store["jndiReferenceName"] != "" || store["user"] == "" {
		return c, "", ErrBinding
	}
	if p.Versioned && p.StoreBinding != storeBinding(c, p.Database, p.Schema, store["user"]) {
		return c, "", ErrBinding
	}
	return c, store["user"], nil
}

func (p Publication) binding(ctx context.Context, connection plugin.ConnectionInfo) (geo.Connection, error) {
	c, _, err := p.store(ctx, connection)
	if err != nil {
		return c, err
	}
	feature, err := p.feature(ctx, c)
	if feature.CQLFilter == "EXCLUDE" {
		return c, ErrBinding
	}
	return c, err
}

func (p Publication) Publish(ctx context.Context, connection plugin.ConnectionInfo) error {
	c, reader, err := p.store(ctx, connection)
	if err != nil {
		return err
	}
	feature, err := p.feature(ctx, c)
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
		feature, err = p.feature(ctx, c)
		if err != nil {
			return errors.Join(ErrProvisionLayer, createErr, err)
		}
		if createErr == nil && feature.CQLFilter != "EXCLUDE" {
			return ErrBinding
		}
	}
	view, address, err := p.probeView(ctx, c)
	if err != nil {
		return err
	}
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
	if feature.CQLFilter == "EXCLUDE" {
		if err := c.ActivateFeature(ctx, feature.Name, feature.NativeName, feature.SRS, feature.ProjectionPolicy); err != nil {
			return errors.Join(ErrProvisionLayer, err)
		}
		if _, err := p.binding(ctx, connection); err != nil {
			return err
		}
		view, address, err = p.probeView(ctx, c)
		if err != nil {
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

func (p Publication) probeView(ctx context.Context, c geo.Connection) (wms.MapView, string, error) {
	caps, err := p.capabilities(ctx, c)
	if err != nil {
		return wms.MapView{}, "", err
	}
	bounds := caps.Bounds[0]
	view := wms.MapView{SRS: bounds.SRS, Bounds: [4]float64{bounds.MinX, bounds.MinY, bounds.MaxX, bounds.MaxY}, Width: 64, Height: 64}
	return view, "/wms?" + view.Parameters(c.Workspace+":"+p.layer()).Encode(), nil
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
