package external

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
)

// OpenTenantTable accepts only a runtime endpoint selected by System.
// The caller separately establishes the authority to open its particular source.
func OpenTenantTable(ctx context.Context, system *client.SystemServiceClient, tenant uint, kind format.FormatType) (*TableClient, format.ExternalTableRelease, error) {
	if system == nil || tenant == 0 {
		return nil, format.ExternalTableRelease{}, errors.New("tenant and System client required")
	}
	c := system.WithTenantID(tenant)
	binding, err := c.ResolveExternalFormat(ctx, string(kind))
	if err != nil {
		return nil, format.ExternalTableRelease{}, err
	}
	release, err := format.ParseExternalTableRelease(bytes.NewReader(binding.Manifest))
	if err != nil {
		return nil, release, err
	}
	if release.Descriptor.Format != kind || binding.EngineID == 0 || binding.ManifestDigest == "" {
		return nil, format.ExternalTableRelease{}, errors.New("incomplete format binding")
	}
	runtime, err := c.GetEngineRuntimeDescriptor(ctx, binding.EngineID)
	if err != nil {
		return nil, format.ExternalTableRelease{}, err
	}
	if runtime.ID != binding.EngineID || runtime.EngineType != "geopython_workflow" || !runtime.IsBuiltin || runtime.RuntimeEndpoint == nil || runtime.LifecycleState != "active" {
		return nil, format.ExternalTableRelease{}, errors.New("format host unavailable")
	}
	endpoint, err := plugin.RuntimeBaseURL(plugin.ConnectionInfo(runtime.AsEngine().ConnectionInfo))
	if err != nil {
		return nil, format.ExternalTableRelease{}, err
	}
	base, err := url.JoinPath(endpoint, "api", "formats", string(kind), binding.ManifestDigest)
	if err != nil {
		return nil, format.ExternalTableRelease{}, err
	}
	transport := formatHostTransport{system: c, tenant: tenant, kind: kind, engine: binding.EngineID, digest: binding.ManifestDigest, id: release.Descriptor.ID, version: release.Descriptor.Version}
	reader, err := NewTableClient(base, transport)
	if err != nil {
		return nil, release, err
	}
	reader.tenantID = tenant
	reader.checkRelease = transport.checkRelease
	return reader, release, nil
}

type formatHostTransport struct {
	system  *client.SystemServiceClient
	tenant  uint
	kind    format.FormatType
	engine  uint
	digest  string
	id      string
	version string
}

func (t formatHostTransport) checkRelease(ctx context.Context) error {
	current, err := t.system.ResolveExternalFormat(ctx, string(t.kind))
	if err != nil {
		return err
	}
	var release format.ExternalTableRelease
	if err := json.Unmarshal(current.Manifest, &release); err != nil {
		return err
	}
	if current.EngineID != t.engine || current.ManifestDigest != t.digest || release.Descriptor.ID != t.id || release.Descriptor.Version != t.version {
		return errors.New("selected format release changed")
	}
	return nil
}

func (t formatHostTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	err := t.checkRelease(req.Context())
	var token string
	if err == nil {
		token, err = t.system.TenantServiceAccessToken(req.Context(), t.tenant)
	}
	if err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, fmt.Errorf("authorize format host request: %w", err)
	}
	outbound := req.Clone(req.Context())
	outbound.Header.Set("Authorization", "Bearer "+token)
	return http.DefaultTransport.RoundTrip(outbound)
}
