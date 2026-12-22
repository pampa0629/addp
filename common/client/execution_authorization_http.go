package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/addp/common/jsonmap"
	"github.com/google/uuid"
)

// Only the identity GET can repeat. The business request must use the exact
// token verified for this tenant and service, including after a cache race.
func (c *SystemServiceClient) executionServiceCredential(ctx context.Context, clientID string) (string, error) {
	transport := newTenantHTTPClient(c.baseURL, c.tenantTokens, c.httpClient).withTenantID(*c.tenantID)
	token, err := transport.verifiedServiceToken(ctx, clientID, "system.execution_authorization.execute", validExecutionBearer)
	if status, ok := TenantAPIStatusCode(err); ok {
		return "", &SystemAPIError{Method: http.MethodGet, Path: "/api/v1/system/auth/context", StatusCode: status}
	}
	return token, err
}

// executionAuthorizationJSON is the one bounded fixed-purpose EA transport:
// no redirects, hidden POST retries, legacy parsing or upstream body leakage.
func (c *SystemServiceClient) executionAuthorizationJSON(ctx context.Context, path, credential string, request, response any, wantStatus int) error {
	return c.boundedAuthorizationJSON(ctx, http.MethodPost, path, credential, request, response, wantStatus)
}

func (c *SystemServiceClient) boundedAuthorizationJSON(ctx context.Context, method, path, credential string, request, response any, wantStatus int) error {
	if c == nil || c.httpClient == nil || c.baseURL == "" {
		return errors.New("execution authorization System endpoint unavailable")
	}
	bound := *c
	transport := *c.httpClient
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	bound.httpClient = &transport
	var raw json.RawMessage
	status, err := bound.doJSON(ctx, method, path, credential, request, &raw, 512<<10)
	// A later change may have invalidated the verified token. Evict that
	// exact credential only, without replaying this operation. User reads
	// and caller-supplied issuance credentials never touch the service cache.
	if status == http.StatusUnauthorized && c.tenantID != nil && strings.HasPrefix(path, "/api/v1/system/execution-authorizations/") {
		if invalidator, ok := c.tenantTokens.(ServiceTokenInvalidator); ok {
			invalidator.InvalidateToken(*c.tenantID, credential)
		}
	}
	if err != nil || status != wantStatus {
		code := "execution_authorization_internal_error"
		switch status {
		case 400:
			code = "invalid_execution_authorization_request"
		case 401:
			code = "authentication_required"
		case 403:
			code = "permission_denied"
		case 409:
			code = "execution_authorization_conflict"
		}
		var apiError *SystemAPIError
		if req, ok := request.(ExecutionEngineAccessRequest); ok && req.DevelopAdmission != nil && status == http.StatusForbidden {
			// A generic proxy, middleware or unrecognized denial is not a business decision.
			if !errors.As(err, &apiError) || apiError.ErrorCode != "permission_denied" && apiError.ErrorCode != "execution_authorization_unavailable" {
				code = "admission_unavailable"
			}
		}
		if errors.As(err, &apiError) && apiError.ErrorCode == "execution_authorization_unavailable" {
			code = apiError.ErrorCode
		}
		return &SystemAPIError{Method: method, Path: path, StatusCode: status, ErrorCode: code}
	}
	if _, err := jsonmap.DecodeObjectStrict(raw, 512<<10, 64); err != nil {
		return errors.New("invalid execution authorization System response")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(response) != nil || decoder.Decode(new(any)) != io.EOF {
		return errors.New("invalid execution authorization System response")
	}
	return nil
}

func canonicalExecutionUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}

func validExecutionBearer(credential string) bool {
	return strings.HasPrefix(credential, "addp_at_") && len(credential) > len("addp_at_") && !strings.ContainsAny(credential, " \t\r\n")
}
