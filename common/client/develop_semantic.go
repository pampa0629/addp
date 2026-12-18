package client

import (
	"context"
	"errors"
	"net/http"

	"github.com/addp/common/inference"
)

func (c *DevelopClient) ReadSemanticExecution(ctx context.Context, tenant uint, id string) (inference.SemanticExecution, error) {
	return c.readRecognitionExecution(ctx, tenant, id, false)
}
func (c *DevelopClient) ReadDetectionExecution(ctx context.Context, tenant uint, id string) (inference.SemanticExecution, error) {
	return c.readRecognitionExecution(ctx, tenant, id, true)
}
func (c *DevelopClient) readRecognitionExecution(ctx context.Context, tenant uint, id string, detection bool) (inference.SemanticExecution, error) {
	var result inference.SemanticExecution
	path := "/api/v1/develop/runtime/semantic-executions/"
	if detection {
		path = "/api/v1/develop/runtime/detection-executions/"
	}
	invalid := errors.New("invalid Develop semantic execution")
	if c == nil || tenant == 0 || !canonicalExecutionUUID(id) {
		return result, invalid
	}
	if err := c.WithTenantID(tenant).doStrictJSON(ctx, http.MethodGet, path+id, &result, 4096); err != nil {
		return inference.SemanticExecution{}, err
	}
	if result.Detection != detection || !result.Valid() || result.ExecutionID != id || result.TenantID != tenant {
		return inference.SemanticExecution{}, invalid
	}
	return result, nil
}
