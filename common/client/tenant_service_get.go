package client

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/addp/common/authorization"
	"github.com/addp/common/httptrace"
)

// Keep provider diagnostics out of owner responses, while retaining typed
// failures (such as issuer throttling) for callers using errors.As.
type tenantCredentialError struct{ cause error }

func (e *tenantCredentialError) Error() string { return "tenant service credential unavailable" }
func (e *tenantCredentialError) Unwrap() error { return e.cause }

// GetTenantService reads a discovered service endpoint with a tenant credential.
// Only a 401 may trigger one new credential and one repeat of the same GET.
// The caller owns the final response body, including on non-2xx responses.
func GetTenantService(ctx context.Context, httpClient *http.Client, tokens ServiceTokenProvider, tenantID uint, target string) (*http.Response, error) {
	resp, _, err := getTenantService(ctx, httpClient, tokens, tenantID, target, nil)
	return resp, err
}

// GetTenantService uses the same tenant token cache as the System client.
func (c *SystemServiceClient) GetTenantService(ctx context.Context, httpClient *http.Client, tenantID uint, target string) (*http.Response, error) {
	if c == nil || (c.tenantID != nil && *c.tenantID != tenantID) {
		return nil, errors.New("invalid service tenant context")
	}
	return GetTenantService(ctx, httpClient, c.tenantTokens, tenantID, target)
}

// Only callers that must bind a subsequent operation to a successful identity
// probe need the credential. Never accept a caller-supplied method or body.
func getTenantService(ctx context.Context, httpClient *http.Client, tokens ServiceTokenProvider, tenantID uint, target string, valid func(string) bool) (*http.Response, string, error) {
	if httpClient == nil || tokens == nil || tenantID == 0 {
		return nil, "", errors.New("tenant service GET is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil || req.URL.User != nil || req.URL.Host == "" || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
		return nil, "", errors.New("invalid tenant service URL")
	}
	transport := *httpClient
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var rejected string
	for {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		token, err := tokens.Token(ctx, tenantID)
		if err != nil {
			return nil, "", &tenantCredentialError{cause: err}
		}
		if token == "" || token == rejected || (valid != nil && !valid(token)) || strings.ContainsAny(token, " \t\r\n") {
			return nil, "", errors.New("tenant service credential unavailable")
		}
		attempt := req.Clone(ctx)
		attempt.Header.Set("Authorization", "Bearer "+token)
		resp, err := httptrace.Do(&transport, attempt, target)
		if err != nil {
			return nil, "", &TenantTransportError{Method: http.MethodGet, Path: req.URL.Path, Cause: err}
		}
		invalidator, ok := tokens.(ServiceTokenInvalidator)
		if resp.StatusCode != http.StatusUnauthorized || !ok {
			return resp, token, nil
		}
		invalidator.InvalidateToken(tenantID, token)
		if rejected != "" {
			return resp, "", nil
		}
		resp.Body.Close()
		rejected = token
	}
}

// A role change in another tenant can invalidate a cached service credential.
// Only the read-only context probe may repeat, never the lease-bearing POST.
func (c tenantHTTPClient) verifiedServiceToken(ctx context.Context, clientID, permission string, valid func(string) bool) (string, error) {
	const path = "/api/v1/system/auth/context"
	response, token, err := getTenantService(ctx, c.httpClient, c.tokenSource, *c.tenantID, c.baseURL+path, valid)
	if err != nil {
		return "", err
	}
	var ac authorization.AuthContext
	if err := decodeStrictTenantResponse(response, http.MethodGet, path, &ac, 1<<20); err != nil {
		return "", err
	}
	if authorization.ValidateAuthContext(ac) != nil || ac.Principal.Type != "service_principal" ||
		ac.Token.Type != "service_access_token" || ac.Client.ClientID == nil || *ac.Client.ClientID != clientID ||
		ac.Context.Type != "tenant" || ac.Context.TenantID == nil || *ac.Context.TenantID != strconv.FormatUint(uint64(*c.tenantID), 10) {
		return "", errors.New("unexpected tenant service identity")
	}
	if !authorization.HasContextPermissions(ac, permission) {
		return "", &TenantAPIError{Method: http.MethodGet, Path: path, StatusCode: http.StatusForbidden}
	}
	return token, nil
}
