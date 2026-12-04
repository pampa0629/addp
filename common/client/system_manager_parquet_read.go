package client

import (
	"context"

	"github.com/addp/common/engine/plugin"
)

// ManagerParquetReadCheckRequest observes current access to one native object.
// UserCredential is request-scoped. Never log or persist it.
type ManagerParquetReadCheckRequest struct {
	UserCredential string                   `json:"user_credential"`
	Target         plugin.EngineCatalogPath `json:"target"`
	EngineVersion  int64                    `json:"engine_version"`
}

func (c *SystemServiceClient) CheckManagerParquetRead(ctx context.Context, tenant uint, credential string, target plugin.EngineCatalogPath, engineVersion int64) error {
	if credential == "" {
		return ErrManagerPreviewCredentialRejected
	}
	if c == nil {
		return ErrManagerPreviewReadUnavailable
	}
	return c.WithTenantID(tenant).checkManagerSourceRead(ctx, "/api/v1/system/engine-access/read-checks/manager-parquet-content", ManagerParquetReadCheckRequest{
		UserCredential: credential, Target: target, EngineVersion: engineVersion,
	})
}
