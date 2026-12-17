package client

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/addp/common/authorization"
	"github.com/addp/common/execution"
)

// CheckMetaCollection makes one current authorization observation. It never
// retries POST or follows redirects and never interprets an error as permission.
func (c *SystemServiceClient) CheckMetaCollection(ctx context.Context, tenantID uint, input execution.MetaCollectionAccessRequest) (*execution.MetaCollectionAccessObservation, error) {
	if c == nil || c.baseURL == "" || c.httpClient == nil || c.tenantTokens == nil || tenantID == 0 || (c.tenantID != nil && *c.tenantID != tenantID) || input.Validate() != nil {
		return nil, errors.New("invalid Meta collection authorization request")
	}
	transport := newTenantHTTPClient(c.baseURL, c.tenantTokens, c.httpClient).withTenantID(tenantID)
	token, err := transport.metaCollectionToken(ctx)
	if err != nil {
		return nil, err
	}
	const path = "/api/v1/system/runtime/meta_collection_checks"
	var result execution.MetaCollectionAccessObservation
	if err := transport.doStrictJSONWithToken(ctx, http.MethodPost, path, input, &result, 8192, token); err != nil {
		return nil, err
	}
	if result.ExecutionID != input.ExecutionID || result.ExecutionPlanDigest != input.ExecutionPlanDigest {
		return nil, errors.New("invalid Meta collection authorization response")
	}
	return &result, nil
}

// A role change in another tenant can invalidate a cached service credential.
// Only the read-only context probe may repeat, never the lease-bearing POST.
func (c tenantHTTPClient) metaCollectionToken(ctx context.Context) (string, error) {
	const path = "/api/v1/system/auth/context"
	var rejected string
	for {
		token, err := c.tokenSource.Token(ctx, *c.tenantID)
		if err != nil || token == "" || token == rejected || strings.ContainsAny(token, " \t\r\n") {
			return "", errors.New("Meta collection Service credential unavailable")
		}
		var ac authorization.AuthContext
		if err := c.doStrictJSONWithToken(ctx, http.MethodGet, path, nil, &ac, 1<<20, token); err != nil {
			// The strict transport evicts only the exact rejected token.
			_, canRefresh := c.tokenSource.(ServiceTokenInvalidator)
			if status, _ := TenantAPIStatusCode(err); status == http.StatusUnauthorized && canRefresh && rejected == "" {
				rejected = token
				continue
			}
			return "", err
		}
		if authorization.ValidateAuthContext(ac) != nil || ac.Principal.Type != "service_principal" ||
			ac.Token.Type != "service_access_token" || ac.Client.ClientID == nil || *ac.Client.ClientID != "addp-meta" ||
			ac.Context.Type != "tenant" || ac.Context.TenantID == nil || *ac.Context.TenantID != strconv.FormatUint(uint64(*c.tenantID), 10) {
			return "", errors.New("unexpected Meta collection service identity")
		}
		if !authorization.HasContextPermissions(ac, "system.meta_collection.execute") {
			return "", &TenantAPIError{Method: http.MethodGet, Path: path, StatusCode: http.StatusForbidden}
		}
		return token, nil
	}
}
