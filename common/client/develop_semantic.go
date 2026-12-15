package client

import (
	"context"
	"errors"
	"net/http"

	"github.com/addp/common/inference"
)

func (c *DevelopClient) ReadSemanticExecution(ctx context.Context, tenant uint, id string) (inference.SemanticExecution, error) {
	var result inference.SemanticExecution
	invalid := errors.New("invalid Develop semantic execution")
	if c == nil || tenant == 0 || !canonicalExecutionUUID(id) {
		return result, invalid
	}
	if err := c.WithTenantID(tenant).doStrictJSON(ctx, http.MethodGet, "/api/v1/develop/runtime/semantic-executions/"+id, &result, 4096); err != nil {
		return inference.SemanticExecution{}, err
	}
	if !result.Valid() || result.ExecutionID != id || result.TenantID != tenant {
		return inference.SemanticExecution{}, invalid
	}
	return result, nil
}
