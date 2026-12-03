// Package supermap_iserver registers project-operated GIS servers with System.
package supermap_iserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/middleware/i18n"
)

const Type = "supermap_iserver"

type Plugin struct{}

func init() { plugin.Register(&Plugin{}) }

func (*Plugin) Type() string         { return Type }
func (*Plugin) DisplayName() string  { return "SuperMap iServer" }
func (*Plugin) EngineOrigin() string { return "general" }
func (*Plugin) DefaultPort() int     { return 0 }

func (*Plugin) ConnectionSpec() plugin.ConnectionSpec {
	return plugin.NewConnectionSpec(
		plugin.ConnectionFieldSpec{Key: "base_url", LabelKey: "storageEngine.endpoint", Input: plugin.ConnectionFieldText, Required: true, Identity: true, Placeholder: "https://gis.example.com/iserver"},
		plugin.ConnectionFieldSpec{Key: "user", LabelKey: "storageEngine.username", Input: plugin.ConnectionFieldText, Required: true},
		plugin.ConnectionFieldSpec{Key: "password", LabelKey: "storageEngine.password", Input: plugin.ConnectionFieldPassword, Required: true, Sensitive: true},
		plugin.ConnectionFieldSpec{Key: "nfs_engine_id", LabelKey: "storageEngine.iServerNFSEngine", Input: plugin.ConnectionFieldText},
		plugin.ConnectionFieldSpec{Key: "workspace_root", LabelKey: "storageEngine.iServerWorkspaceRoot", Input: plugin.ConnectionFieldText},
		plugin.ConnectionFieldSpec{Key: "publication_role", LabelKey: "storageEngine.iServerPublicationRole", Input: plugin.ConnectionFieldText, Required: true},
	)
}

func (p *Plugin) RequiredFields() []string           { return p.ConnectionSpec().RequiredFields() }
func (p *Plugin) SensitiveFields() []string          { return p.ConnectionSpec().SensitiveFields() }
func (p *Plugin) ConnectionIdentityFields() []string { return p.ConnectionSpec().IdentityFields() }

func (*Plugin) Capabilities() plugin.EngineCapabilities {
	return plugin.EngineCapabilities{SchemaVersion: plugin.CapabilitiesSchemaVersion, EngineType: Type, EngineFamily: "serving",
		Serving: &plugin.ServingCapabilities{Publications: []plugin.ServingPublication{{
			SourceType: "smwu", ObjectType: "map", ServiceType: "map", Protocol: "wms", Version: "1.1.1",
			Operations: []string{"GetCapabilities", "GetMap"},
		}}},
	}
}

func (p *Plugin) ValidateConnectionInfo(info plugin.ConnectionInfo) error {
	for key := range info {
		if _, ok := p.ConnectionSpec().Field(key); !ok {
			return i18n.NewMessageError("engine.iserver.configuration")
		}
	}
	for _, key := range p.RequiredFields() {
		value, ok := info[key].(string)
		if !ok || strings.TrimSpace(value) == "" {
			return i18n.NewMessageError("engine.iserver.configuration")
		}
	}
	raw := info["base_url"].(string)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return i18n.NewMessageError("engine.iserver.configuration")
	}
	engineID, root := plugin.GetString(info, "nfs_engine_id"), plugin.GetString(info, "workspace_root")
	if engineID != "" || root != "" {
		id, err := strconv.ParseUint(engineID, 10, 64)
		if err != nil || id == 0 || !path.IsAbs(root) || path.Clean(root) != root ||
			strings.ContainsAny(root, "\\\x00\r\n") {
			return i18n.NewMessageError("engine.iserver.mount_configuration")
		}
	}

	return nil
}

// TestConnection uses the iServer session protocol. A login page or a redirect
// must never count as successful authentication or receive a forwarded password.
func (p *Plugin) TestConnection(ctx context.Context, info plugin.ConnectionInfo) error {
	return WithSession(ctx, info, nil)
}

// WithSession uses the persisted account only at its registered base URL.
// The operation runs in a fresh cookie jar and shares neither cookies nor credentials.
func WithSession(ctx context.Context, info plugin.ConnectionInfo, operation func(*http.Client, string) error) error {
	if err := (&Plugin{}).ValidateConnectionInfo(info); err != nil {
		return err
	}
	base := strings.TrimRight(info["base_url"].(string), "/")
	security := base + "/services/security/"
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	body, err := json.Marshal(map[string]string{"username": info["user"].(string), "password": info["password"].(string)})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, security+"login.json", bytes.NewReader(body))
	if err != nil {
		return i18n.NewMessageError("engine.iserver.configuration")
	}
	request.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(request)
	if err != nil {
		return i18n.NewMessageError("engine.iserver.unavailable")
	}
	var result struct {
		Succeed bool `json:"succeed"`
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8193))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || err != nil || len(raw) > 8192 || json.Unmarshal(raw, &result) != nil || !result.Succeed || len(jar.Cookies(request.URL)) == 0 {
		return i18n.NewMessageError("engine.iserver.login_failed")
	}
	// The extensionless logout endpoint in 2026 Update1 ends the session and
	// redirects to the web UI. Leave the redirect unfollowed.
	var operationErr error
	if operation != nil {
		operationErr = operation(client, base)
	}

	logout, err := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodGet, security+"logout", nil)
	if err != nil {
		return err
	}
	end, err := client.Do(logout)
	if operationErr != nil {
		if end != nil {
			end.Body.Close()
		}
		return operationErr
	}
	if err != nil {
		return i18n.NewMessageError("engine.iserver.unavailable")
	}
	defer end.Body.Close()
	if end.StatusCode != http.StatusOK && end.StatusCode != http.StatusFound {
		return i18n.NewMessageError("engine.iserver.unavailable")
	}
	return nil
}
