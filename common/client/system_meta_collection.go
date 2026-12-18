package client

import (
	"context"
	"errors"
	"net/http"

	"github.com/addp/common/execution"
)

// CheckMetaCollection makes one current authorization observation. It never
// retries POST or follows redirects and never interprets an error as permission.
func (c *SystemServiceClient) CheckMetaCollection(ctx context.Context, tenantID uint, input execution.MetaCollectionAccessRequest) (*execution.MetaCollectionAccessObservation, error) {
	if c == nil || c.baseURL == "" || c.httpClient == nil || c.tenantTokens == nil || tenantID == 0 || (c.tenantID != nil && *c.tenantID != tenantID) || input.Validate() != nil {
		return nil, errors.New("invalid Meta collection authorization request")
	}
	transport := newTenantHTTPClient(c.baseURL, c.tenantTokens, c.httpClient).withTenantID(tenantID)
	token, err := transport.verifiedServiceToken(ctx, "addp-meta", "system.meta_collection.execute", nil)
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
