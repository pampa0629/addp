// Package geoserver registers a project-operated GeoServer and its trusted PostGIS store.
package geoserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/middleware/i18n"
)

const Type = "geoserver"

var componentName = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_-]{0,127}$")

func ValidName(value string) bool { return componentName.MatchString(value) }

type Plugin struct{}

func init() { plugin.Register(&Plugin{}) }

func (*Plugin) Type() string         { return Type }
func (*Plugin) DisplayName() string  { return "GeoServer" }
func (*Plugin) EngineOrigin() string { return "general" }
func (*Plugin) DefaultPort() int     { return 0 }

func (*Plugin) ConnectionSpec() plugin.ConnectionSpec {
	return plugin.NewConnectionSpec(
		plugin.ConnectionFieldSpec{Key: "base_url", LabelKey: "storageEngine.endpoint", Input: plugin.ConnectionFieldText, Required: true, Identity: true, Placeholder: "https://gis.example.com/geoserver"},
		plugin.ConnectionFieldSpec{Key: "user", LabelKey: "storageEngine.username", Input: plugin.ConnectionFieldText, Required: true},
		plugin.ConnectionFieldSpec{Key: "password", LabelKey: "storageEngine.password", Input: plugin.ConnectionFieldPassword, Required: true, Sensitive: true},
		plugin.ConnectionFieldSpec{Key: "workspace", LabelKey: "storageEngine.geoServerWorkspace", Input: plugin.ConnectionFieldText, Required: true, Identity: true},
		plugin.ConnectionFieldSpec{Key: "datastore", LabelKey: "storageEngine.geoServerStore", Input: plugin.ConnectionFieldText, Required: true, Identity: true},
		plugin.ConnectionFieldSpec{Key: "source_engine_id", LabelKey: "storageEngine.geoServerSourceEngine", Input: plugin.ConnectionFieldText, Required: true},
		plugin.ConnectionFieldSpec{Key: "datastore_host", LabelKey: "storageEngine.geoServerStoreHost", Input: plugin.ConnectionFieldText, Required: true},
		plugin.ConnectionFieldSpec{Key: "datastore_port", LabelKey: "storageEngine.geoServerStorePort", Input: plugin.ConnectionFieldText, Required: true},
		plugin.ConnectionFieldSpec{Key: "provision_user", LabelKey: "storageEngine.geoServerProvisionUser", Input: plugin.ConnectionFieldText},
		plugin.ConnectionFieldSpec{Key: "provision_password", LabelKey: "storageEngine.geoServerProvisionPassword", Input: plugin.ConnectionFieldPassword, Sensitive: true},
	)
}

func (p *Plugin) RequiredFields() []string           { return p.ConnectionSpec().RequiredFields() }
func (p *Plugin) SensitiveFields() []string          { return p.ConnectionSpec().SensitiveFields() }
func (p *Plugin) ConnectionIdentityFields() []string { return p.ConnectionSpec().IdentityFields() }

func (*Plugin) Capabilities() plugin.EngineCapabilities {
	return plugin.EngineCapabilities{SchemaVersion: plugin.CapabilitiesSchemaVersion, EngineType: Type, EngineFamily: "serving",
		Serving: &plugin.ServingCapabilities{Publications: []plugin.ServingPublication{{
			SourceType: "postgresql", ObjectType: "table", ServiceType: "map", Protocol: "wms", Version: "1.1.1",
			Operations: []string{"GetCapabilities", "GetMap"},
		}}}}
}

type Connection struct {
	Base, User, Password, Workspace, Store, StoreHost, StorePort string
	ProvisionUser, ProvisionPassword                             string
	SourceEngineID                                               uint
}

func (p *Plugin) ValidateConnectionInfo(info plugin.ConnectionInfo) error {
	_, err := NewConnection(info)
	return err
}

func NewConnection(info plugin.ConnectionInfo) (Connection, error) {
	invalid := i18n.NewMessageError("engine.geoserver.configuration")
	spec := (&Plugin{}).ConnectionSpec()
	for key := range info {
		if _, ok := spec.Field(key); !ok {
			return Connection{}, invalid
		}
	}
	for _, key := range spec.RequiredFields() {
		if strings.TrimSpace(plugin.GetString(info, key)) == "" {
			return Connection{}, invalid
		}
	}
	raw := plugin.GetString(info, "base_url")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return Connection{}, invalid
	}
	workspace, store := plugin.GetString(info, "workspace"), plugin.GetString(info, "datastore")
	host, port := plugin.GetString(info, "datastore_host"), plugin.GetString(info, "datastore_port")
	portNumber, portErr := strconv.ParseUint(port, 10, 16)
	id, idErr := strconv.ParseUint(plugin.GetString(info, "source_engine_id"), 10, 64)
	provision, secret := plugin.GetString(info, "provision_user"), plugin.GetString(info, "provision_password")
	if (provision == "") != (secret == "") || !ValidName(workspace) || !ValidName(store) || strings.ContainsAny(host, " /\\\r\n") ||
		portErr != nil || portNumber == 0 || idErr != nil || id == 0 {
		return Connection{}, invalid
	}
	return Connection{Base: strings.TrimRight(raw, "/"), User: plugin.GetString(info, "user"),
		Password: plugin.GetString(info, "password"), Workspace: workspace, Store: store,
		ProvisionUser: provision, ProvisionPassword: secret, SourceEngineID: uint(id), StoreHost: host, StorePort: strconv.FormatUint(portNumber, 10)}, nil
}

var httpClient = &http.Client{Timeout: 12 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (c Connection) Get(ctx context.Context, endpoint string, authenticated bool) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+endpoint, nil)
	if err != nil {
		return nil, err
	}
	if authenticated {
		request.SetBasicAuth(c.User, c.Password)
	}
	return httpClient.Do(request)
}

// New features are empty until the publisher verifies anonymous WMS denial.
const ManagedPrefix = "addp-wms-"

func (c Connection) CreateStagedFeature(ctx context.Context, layer, table string) error {
	return c.writeFeature(ctx, http.MethodPost, c.StorePath()+"/featuretypes", map[string]any{
		"name": layer, "nativeName": table, "abstract": "ADDP " + layer, "cqlFilter": "EXCLUDE",
	}, http.StatusCreated)
}

func (c Connection) ActivateFeature(ctx context.Context, layer, table, srs, projectionPolicy string) error {
	if !strings.HasPrefix(layer, ManagedPrefix) || !ValidName(layer) {
		return i18n.NewMessageError("engine.geoserver.configuration")
	}
	// GeoServer computes extents from the incoming feature before merging its
	// fields into the catalog, so supply the already verified source binding.
	endpoint := c.StorePath() + "/featuretypes/" + layer + ".json?recalculate=nativebbox,latlonbbox"
	return c.writeFeature(ctx, http.MethodPut, endpoint, map[string]any{
		"name": layer, "nativeName": table, "srs": srs, "projectionPolicy": projectionPolicy, "cqlFilter": "INCLUDE",
		"namespace": map[string]string{"name": c.Workspace},
		"store":     map[string]string{"@class": "dataStore", "name": c.Workspace + ":" + c.Store},
	}, http.StatusOK)
}

func (c Connection) writeFeature(ctx context.Context, method, endpoint string, fields map[string]any, want int) error {
	body, err := json.Marshal(map[string]any{"featureType": fields})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(c.User, c.Password)
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		return i18n.NewMessageError("engine.geoserver.unavailable")
	}
	return nil
}

var ErrNotFound = errors.New("GeoServer catalog resource not found")

func (c Connection) StorePath() string {
	return "/rest/workspaces/" + c.Workspace + "/datastores/" + c.Store
}

func (c Connection) ReadJSON(ctx context.Context, endpoint string, result any) error {
	response, err := c.Get(ctx, endpoint, true)
	if err != nil {
		return i18n.NewMessageError("engine.geoserver.unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(result) != nil {
		return i18n.NewMessageError("engine.geoserver.unavailable")
	}
	return nil
}

type Store struct {
	Name, Type string
	Enabled    bool
	Parameters struct {
		Entries []struct {
			Key   string `json:"@key"`
			Value any    `json:"$"`
		} `json:"entry"`
	} `json:"connectionParameters"`
}

func (c Connection) ReadStore(ctx context.Context) (map[string]string, error) {
	var response struct {
		Store Store `json:"dataStore"`
	}
	if err := c.ReadJSON(ctx, c.StorePath()+".json", &response); err != nil {
		return nil, err
	}
	store := response.Store
	if store.Name != c.Store || !store.Enabled || store.Type != "PostGIS" {
		return nil, i18n.NewMessageError("engine.geoserver.configuration")
	}
	parameters := make(map[string]string, len(store.Parameters.Entries))
	for _, entry := range store.Parameters.Entries {
		parameters[entry.Key] = fmt.Sprint(entry.Value)
	}
	if parameters["dbtype"] != "postgis" || parameters["host"] != c.StoreHost || parameters["port"] != c.StorePort {
		return nil, i18n.NewMessageError("engine.geoserver.configuration")
	}
	return map[string]string{"user": parameters["user"], "database": parameters["database"], "schema": parameters["schema"], "jndiReferenceName": parameters["jndiReferenceName"]}, nil
}

func (*Plugin) TestConnection(ctx context.Context, info plugin.ConnectionInfo) error {
	connection, err := NewConnection(info)
	if err != nil {
		return err
	}
	_, err = connection.ReadStore(ctx)
	return err
}
