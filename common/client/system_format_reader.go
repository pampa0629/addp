package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// ExternalFormatBinding is the selected release. It deliberately contains no
// source credentials or deployment URL.
type ExternalFormatBinding struct {
	EngineID       uint            `json:"engine_id"`
	ManifestDigest string          `json:"manifest_digest"`
	Manifest       json.RawMessage `json:"manifest"`
}

func (c *SystemServiceClient) ExternalFormatCandidates(ctx context.Context, extension string) ([]ExternalFormatBinding, error) {
	var result []ExternalFormatBinding
	err := c.doTenantJSON(ctx, http.MethodGet, "/api/v1/system/runtime/format-bindings?"+url.Values{"extension": {extension}}.Encode(), nil, &result)
	return result, err
}

func (c *SystemServiceClient) ResolveExternalFormat(ctx context.Context, kind string) (ExternalFormatBinding, error) {
	var result ExternalFormatBinding
	err := c.doTenantJSON(ctx, http.MethodGet, "/api/v1/system/runtime/format-bindings/"+url.PathEscape(kind), nil, &result)
	return result, err
}
