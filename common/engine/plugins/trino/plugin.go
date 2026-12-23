// Package trino registers Business Trino as a native SQL compute target.
package trino

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/addp/common/engine/plugin"
	commoni18n "github.com/addp/common/middleware/i18n"
)

const (
	Type       = "trino"
	RuntimeAPI = "trino.statement/v1"
)

type Plugin struct {
	probeTransport *http.Transport
}

func init()                               { plugin.Register(&Plugin{}) }
func (*Plugin) Type() string              { return Type }
func (*Plugin) DisplayName() string       { return "Trino" }
func (*Plugin) EngineOrigin() string      { return "general" }
func (*Plugin) RegistrationGroup() string { return plugin.EngineRegistrationGroupCompute }

// NewWithProbeCA confines deployment-provided trust to this plugin's HTTPS probe.
func NewWithProbeCA(path string) (*Plugin, error) {
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read Trino probe CA: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("Trino probe CA file contains no PEM certificates")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: roots}
	return &Plugin{probeTransport: transport}, nil
}

func (*Plugin) ConnectionSpec() plugin.ConnectionSpec {
	return plugin.NewConnectionSpec(
		plugin.ConnectionFieldSpec{Key: "host", LabelKey: "storageEngine.host", Input: plugin.ConnectionFieldText, Required: true, Identity: true},
		plugin.ConnectionFieldSpec{Key: "port", LabelKey: "storageEngine.port", Input: plugin.ConnectionFieldNumber, Required: true, Identity: true, Min: plugin.Int(1), Max: plugin.Int(65535)},
		plugin.ConnectionFieldSpec{Key: "protocol", LabelKey: "storageEngine.protocol", Input: plugin.ConnectionFieldSelect, Required: true, Default: "https", Options: []plugin.ConnectionFieldOption{{Value: "https", Label: "HTTPS"}}},
	)
}
func (p *Plugin) DefaultPort() int                   { return p.ConnectionSpec().DefaultPortValue() }
func (p *Plugin) RequiredFields() []string           { return p.ConnectionSpec().RequiredFields() }
func (p *Plugin) SensitiveFields() []string          { return p.ConnectionSpec().SensitiveFields() }
func (p *Plugin) ConnectionIdentityFields() []string { return p.ConnectionSpec().IdentityFields() }

func (*Plugin) Capabilities() plugin.EngineCapabilities {
	caps := plugin.NewFederatedQueryCapabilities(Type, RuntimeAPI, []string{"postgresql", "mysql", "clickhouse", "starrocks", "doris"}, nil)
	caps.EngineFamily = "compute"
	return caps
}

func (p *Plugin) ValidateConnectionInfo(info plugin.ConnectionInfo) error {
	for key := range info {
		if _, ok := p.ConnectionSpec().Field(key); !ok {
			return commoni18n.NewMessageError("engine.trino.configuration")
		}
	}
	_, err := p.NativeFederationEndpoint(info)
	return err
}

func (*Plugin) NativeFederationEndpoint(info plugin.ConnectionInfo) (string, error) {
	host, _ := info["host"].(string)
	port := plugin.GetInt(info, "port")
	switch value := info["port"].(type) {
	case int:
	case float64:
		if float64(port) != value {
			port = 0
		}
	default:
		port = 0
	}
	if info["protocol"] != "https" || host == "" || port < 1 || port > 65535 ||
		strings.ContainsAny(host, "/@?#\\%[]") || strings.ContainsFunc(host, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) ||
		strings.Contains(host, ":") && net.ParseIP(host) == nil {
		return "", commoni18n.NewMessageError("engine.trino.configuration")
	}
	endpoint := url.URL{Scheme: "https", Host: net.JoinHostPort(host, strconv.Itoa(port))}
	return endpoint.String(), nil
}

func (p *Plugin) TestConnection(ctx context.Context, info plugin.ConnectionInfo) error {
	endpoint, err := p.NativeFederationEndpoint(info)
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if p.probeTransport != nil {
		client.Transport = p.probeTransport
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/v1/info", nil)
	if err != nil {
		return commoni18n.NewMessageError("engine.trino.configuration")
	}
	response, err := client.Do(req)
	if err != nil {
		return commoni18n.NewMessageError("engine.trino.unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return commoni18n.NewMessageError("engine.trino.unavailable")
	}
	var state struct {
		NodeVersion struct {
			Version string `json:"version"`
		} `json:"nodeVersion"`
		Coordinator bool  `json:"coordinator"`
		Starting    *bool `json:"starting"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&state) != nil ||
		state.NodeVersion.Version != "484" || !state.Coordinator || state.Starting == nil || *state.Starting {
		return commoni18n.NewMessageError("engine.trino.state")
	}
	return nil
}
