package client

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/addp/common/engine/plugin"
)

var ErrTopicReadDenied = errors.New("transfer_topic_read_denied")
var ErrTopicReadUnavailable = errors.New("transfer_topic_read_unavailable")

// TransferTopicReadRequest proves one running attempt. System derives the user
// and topic from the recorded execution, never from a worker-supplied identity.
type TransferTopicReadRequest struct {
	ExecutionID     string                   `json:"execution_id"`
	EngineVersion   int64                    `json:"engine_version,string"`
	Target          plugin.EngineCatalogPath `json:"target"`
	OwnerInstanceID string                   `json:"owner_instance_id,omitempty"`
	FencingToken    uint64                   `json:"fencing_token,string,omitempty"`
	Attempt         int                      `json:"attempt,omitempty"`
	LeaseToken      string                   `json:"lease_token,omitempty"`
}

func (c *SystemServiceClient) CheckTransferTopicRead(ctx context.Context, credential string, target plugin.EngineCatalogPath) error {
	return c.checkSourceRead(ctx, credential, []plugin.EngineCatalogPath{target}, "/api/v1/system/engine-access/read-checks/transfer-topic", false)
}

func (c *SystemServiceClient) CheckTransferTopicExecution(ctx context.Context, request TransferTopicReadRequest) error {
	var result struct {
		ObservedAt time.Time `json:"observed_at"`
	}
	if err := c.doTenantJSON(ctx, http.MethodPost, "/api/v1/system/engine-access/read-checks/transfer-topic-execution", request, &result, 4096); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if status, ok := SystemAPIStatusCode(err); ok && status == http.StatusForbidden {
			return ErrTopicReadDenied
		}
		return ErrTopicReadUnavailable
	}
	if result.ObservedAt.IsZero() {
		return ErrTopicReadUnavailable
	}
	return nil
}
