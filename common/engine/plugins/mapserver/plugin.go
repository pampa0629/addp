// Package mapserver registers the ADDP-managed, private MapServer runtime.
package mapserver

import (
	"context"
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

const Type = "mapserver"

var (
	roleName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)
	token      = regexp.MustCompile(`^[A-Za-z0-9_-]{32,128}$`)
	httpClient = &http.Client{
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
)

type Plugin struct{}

func init() { plugin.Register(&Plugin{}) }

func (*Plugin) Type() string         { return Type }
func (*Plugin) DisplayName() string  { return "MapServer" }
func (*Plugin) EngineOrigin() string { return "general" }
func (*Plugin) DefaultPort() int     { return 0 }

func (*Plugin) ConnectionSpec() plugin.ConnectionSpec {
	return plugin.NewConnectionSpec(
		plugin.ConnectionFieldSpec{Key: "base_url", LabelKey: "storageEngine.endpoint", Input: plugin.ConnectionFieldText, Required: true, Identity: true, Placeholder: "http://mapserver:8080"},
		plugin.ConnectionFieldSpec{Key: "token", LabelKey: "system.engine.mapServerFields.token", Input: plugin.ConnectionFieldPassword, Required: true, Sensitive: true},
		plugin.ConnectionFieldSpec{Key: "source_engine_id", LabelKey: "system.engine.mapServerFields.sourceEngine", Input: plugin.ConnectionFieldText, Required: true, Identity: true},
		plugin.ConnectionFieldSpec{Key: "reader", LabelKey: "system.engine.mapServerFields.reader", Input: plugin.ConnectionFieldText, Required: true},
		plugin.ConnectionFieldSpec{Key: "provision_user", LabelKey: "storageEngine.geoServerProvisionUser", Input: plugin.ConnectionFieldText},
		plugin.ConnectionFieldSpec{Key: "provision_password", LabelKey: "storageEngine.geoServerProvisionPassword", Input: plugin.ConnectionFieldPassword, Sensitive: true},
	)
}

func (p *Plugin) RequiredFields() []string           { return p.ConnectionSpec().RequiredFields() }
func (p *Plugin) SensitiveFields() []string          { return p.ConnectionSpec().SensitiveFields() }
func (p *Plugin) ConnectionIdentityFields() []string { return p.ConnectionSpec().IdentityFields() }

func (*Plugin) Capabilities() plugin.EngineCapabilities {
	return plugin.EngineCapabilities{
		SchemaVersion: plugin.CapabilitiesSchemaVersion, EngineType: Type, EngineFamily: "serving",
		Serving: &plugin.ServingCapabilities{Publications: []plugin.ServingPublication{{
			SourceType: "postgresql", ObjectType: "table", ServiceType: "map", Protocol: "wms", Version: "1.1.1",
			Operations: []string{"GetCapabilities", "GetMap"},
		}}},
	}
}

type Connection struct {
	Base, Token, Reader, ProvisionUser, ProvisionPassword string
	SourceEngineID                                        uint
}

func (*Plugin) ValidateConnectionInfo(info plugin.ConnectionInfo) error {
	_, err := NewConnection(info)
	return err
}

func NewConnection(info plugin.ConnectionInfo) (Connection, error) {
	invalid := i18n.NewMessageError("engine.mapserver.configuration")
	spec := (&Plugin{}).ConnectionSpec()
	for key := range info {
		if _, ok := spec.Field(key); !ok {
			return Connection{}, invalid
		}
	}
	rawURL := plugin.GetString(info, "base_url")
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" ||
		parsed.User != nil || (parsed.EscapedPath() != "" && parsed.EscapedPath() != "/") || strings.ContainsAny(rawURL, "?#") {
		return Connection{}, invalid
	}
	source, err := strconv.ParseUint(plugin.GetString(info, "source_engine_id"), 10, strconv.IntSize)
	secret := plugin.GetString(info, "token")
	reader := plugin.GetString(info, "reader")
	provisionUser, provisionPassword := plugin.GetString(info, "provision_user"), plugin.GetString(info, "provision_password")
	if err != nil || source == 0 || !token.MatchString(secret) || !roleName.MatchString(reader) ||
		(provisionUser == "") != (provisionPassword == "") ||
		(provisionUser != "" && (!roleName.MatchString(provisionUser) || reader == provisionUser)) {
		return Connection{}, invalid
	}
	return Connection{
		Base: parsed.Scheme + "://" + parsed.Host, Token: secret, SourceEngineID: uint(source),
		Reader: reader, ProvisionUser: provisionUser, ProvisionPassword: provisionPassword,
	}, nil
}

func (c Connection) Get(ctx context.Context, endpoint string, query url.Values, authenticated bool) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+endpoint, nil)
	if err != nil {
		return nil, err
	}
	request.URL.RawQuery = query.Encode()
	if authenticated {
		request.Header.Set("Authorization", "Bearer "+c.Token)
	}
	return httpClient.Do(request)
}

func (*Plugin) TestConnection(ctx context.Context, info plugin.ConnectionInfo) error {
	connection, err := NewConnection(info)
	if err != nil {
		return err
	}
	return connection.Check(ctx)
}

func (connection Connection) Check(ctx context.Context) error {
	unavailable := i18n.NewMessageError("engine.mapserver.unavailable")
	response, err := connection.Get(ctx, "/health", nil, true)
	if err != nil {
		return unavailable
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 64))
	if err != nil || response.StatusCode != http.StatusOK || string(body) != "addp-mapserver/1" {
		return unavailable
	}
	return nil
}
