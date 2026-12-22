package client

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/addp/common/engine/plugin"
)

// TransferClaimDeniedCode distinguishes an explicit denial of the frozen task
// from an unavailable provider or a refusal of the calling machine.
const TransferClaimDeniedCode = "transfer_execution_authorization_denied"

// TransferTableWriteRequest checks either a pending candidate or a live lease.
// System derives the actor and the operations from the immutable execution.
type TransferTableWriteRequest struct {
	Preflight      bool                     `json:"preflight,omitempty"`
	ExecutionID    string                   `json:"execution_id"`
	Attempt        int                      `json:"attempt"`
	LeaseToken     string                   `json:"lease_token"`
	Target         plugin.EngineCatalogPath `json:"target"`
	EngineVersion  int64                    `json:"engine_version,string" swaggertype:"string"`
	Original       *TransferWritePlan       `json:"original,omitempty"`
	ObservationTag string                   `json:"observation_tag,omitempty"`
}

type TransferWritePlan struct {
	Mode           string            `json:"mode"`
	OriginalDigest string            `json:"original_digest,omitempty"`
	Boundary       string            `json:"boundary,omitempty"`
	Grants         map[string]string `json:"grants"`
}
type TransferWriteDecision struct {
	Plan           TransferWritePlan `json:"plan"`
	ObservationTag string            `json:"observation_tag"`
	ObservedAt     time.Time         `json:"observed_at"`
	ExpiresAt      time.Time         `json:"expires_at"`
}

func (c *SystemServiceClient) CheckTransferTableWrite(ctx context.Context, req TransferTableWriteRequest) (TransferWriteDecision, error) {
	var result TransferWriteDecision
	if c == nil || c.tenantID == nil || *c.tenantID == 0 || c.httpClient == nil || c.tenantTokens == nil {
		return result, errors.New("Transfer table write requires a tenant service")
	}
	// Only the read-only identity probe can refresh a stale service token.
	// The write check records an audit event, so never repeat its POST.
	token, err := c.executionServiceCredential(ctx, "addp-transfer")
	if err != nil {
		return result, err
	}
	transport := newTenantHTTPClient(c.baseURL, c.tenantTokens, c.httpClient).withTenantID(*c.tenantID)
	err = transport.doStrictJSONWithToken(ctx, http.MethodPost, "/api/v1/system/engine-access/write-checks/transfer-table", req, &result, 4096, token)
	return result, err
}
