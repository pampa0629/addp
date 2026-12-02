// Package native_serving describes the tile serving runtime hosted by Service.
package native_serving

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/addp/common/engine/plugin"
)

const Type = "native_serving"

type Plugin struct{}

func init() { plugin.Register(&Plugin{}) }

func (*Plugin) Type() string                       { return Type }
func (*Plugin) DisplayName() string                { return "ADDP Native Serving" }
func (*Plugin) EngineOrigin() string               { return "extension" }
func (*Plugin) DefaultPort() int                   { return 8086 }
func (*Plugin) RequiredFields() []string           { return []string{"host", "port"} }
func (*Plugin) SensitiveFields() []string          { return nil }
func (*Plugin) ConnectionIdentityFields() []string { return []string{"protocol", "host", "port"} }
func (p *Plugin) ValidateConnectionInfo(conn plugin.ConnectionInfo) error {
	return plugin.ValidateRequiredFields(conn, p.RequiredFields())
}

func (*Plugin) Capabilities() plugin.EngineCapabilities {
	var publications []plugin.ServingPublication
	for _, layer := range []string{"static", "dynamic"} {
		for _, protocol := range []string{"xyz", "ogc_tiles", "wmts"} {
			publications = append(publications, TilePublication(layer, protocol))
		}
	}
	return plugin.EngineCapabilities{
		SchemaVersion: plugin.CapabilitiesSchemaVersion, EngineType: Type, EngineFamily: "serving",
		Serving: &plugin.ServingCapabilities{Publications: publications},
	}
}

// TilePublication translates the existing Service layer and protocol names into a publishable combination.
func TilePublication(layerType, protocol string) plugin.ServingPublication {
	p := plugin.ServingPublication{ServiceType: "tile", Protocol: protocol}
	switch layerType {
	case "static":
		p.SourceType, p.ObjectType = "pmtiles", "vector_tileset"
	case "dynamic":
		p.SourceType, p.ObjectType = "spatial_table", "geometry_column"
	}
	switch protocol {
	case "xyz":
		p.Operations = []string{"GetTile"}
	case "wmts":
		p.Version = "1.0.0"
		p.Operations = []string{"GetCapabilities"}
	case "ogc_tiles":
		p.Version = "1.0"
		p.Operations = []string{"GetTile", "GetTileSet"}
	}
	return p
}

func (*Plugin) TestConnection(ctx context.Context, conn plugin.ConnectionInfo) error {
	base, err := plugin.RuntimeBaseURL(conn)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/health/ready", nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("native serving readiness returned HTTP %d", resp.StatusCode)
	}
	var ready struct {
		Module string `json:"module"`
		Status string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ready); err != nil {
		return err
	}
	if ready.Module != "service" || ready.Status != "ready" {
		return fmt.Errorf("expected ready Service endpoint")
	}

	return nil
}
