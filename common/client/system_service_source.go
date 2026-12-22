package client

import (
	"context"
	"net/http"
	"time"

	"github.com/addp/common/engine/plugin"
)

// ServiceSource identifies one frozen output and its managed table or workspace.
// Revision is assigned by Service and is not a bearer capability.
type ServiceSource struct {
	Revision        string                   `json:"revision"`
	ServiceType     string                   `json:"service_type"`
	ServiceID       uint                     `json:"service_id"`
	ItemID          uint                     `json:"item_id"`
	Target          plugin.EngineCatalogPath `json:"target"`
	WorkspaceSHA256 string                   `json:"workspace_sha256,omitempty"`
	// Dependencies is the sorted set of UDB DataItems for a SMWU target.
	Dependencies   []plugin.EngineCatalogPath `json:"dependencies,omitempty"`
	DefinitionHash string                     `json:"definition_hash"`
}

type ServiceSourcePublication struct {
	Source         ServiceSource `json:"source"`
	UserCredential string        `json:"user_credential"`
}

func (c *SystemServiceClient) IssueServiceSource(ctx context.Context, source ServiceSource, bearer string) error {
	if bearer == "" {
		return ErrManagerPreviewReadDenied
	}
	return c.serviceSource(ctx, "service-source-publication", ServiceSourcePublication{source, bearer})
}

func (c *SystemServiceClient) CheckServiceSource(ctx context.Context, source ServiceSource) error {
	return c.serviceSource(ctx, "service-source", source)
}

func (c *SystemServiceClient) serviceSource(ctx context.Context, path string, request any) error {
	var result struct {
		ObservedAt time.Time `json:"observed_at"`
	}
	err := c.doTenantJSON(ctx, http.MethodPost, "/api/v1/system/engine-access/read-checks/"+path, request, &result, 4096)
	switch status, _ := SystemAPIStatusCode(err); status {
	case http.StatusForbidden, http.StatusUnauthorized, http.StatusConflict, http.StatusNotFound:
		return ErrManagerPreviewReadDenied
	}
	if err != nil || result.ObservedAt.IsZero() {
		return ErrManagerPreviewReadUnavailable
	}
	return nil
}
