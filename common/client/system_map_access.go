package client

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/addp/common/engine/plugin"
)

type ServiceMapRenderReadRequest struct {
	PublisherID int64                      `json:"publisher_id,string"`
	Targets     []plugin.EngineCatalogPath `json:"targets"`
}

func (c *SystemServiceClient) CheckServiceMapRenderRead(ctx context.Context, request ServiceMapRenderReadRequest) error {
	var response struct {
		ObservedAt time.Time `json:"observed_at"`
	}
	err := c.doTenantJSON(ctx, http.MethodPost, "/api/v1/system/engine-access/read-checks/service-map-render", request, &response, 4096)
	if status, _ := SystemAPIStatusCode(err); status == http.StatusForbidden {
		return ErrManagerPreviewReadDenied
	}
	if err != nil || response.ObservedAt.IsZero() {
		return ErrManagerPreviewReadUnavailable
	}
	return nil
}

func (c *SystemServiceClient) CheckServiceMapRecipient(ctx context.Context, membership uint) error {
	path := fmt.Sprintf("/api/v1/system/engine-access/read-checks/service-map-recipient/%d", membership)
	return c.doTenantJSON(ctx, http.MethodGet, path, nil, nil, 4096)
}

// ServiceMemberLookup accepts a search term or a batch of existing grant recipients.
type ServiceMemberLookup struct {
	Search        string `json:"search,omitempty"`
	MembershipIDs []uint `json:"membership_ids,omitempty"`
}

type ServiceMember struct {
	MembershipID uint   `json:"membership_id,string"`
	DisplayName  string `json:"display_name,omitempty"`
	Username     string `json:"username,omitempty"`
}

const ServiceMemberBatchSize = 100

func (c *SystemServiceClient) ServiceMembers(ctx context.Context, request ServiceMemberLookup) ([]ServiceMember, error) {
	var rows []ServiceMember
	err := c.doTenantJSON(ctx, http.MethodPost, "/api/v1/system/engine-access/read-checks/service-members", request, &rows)
	return rows, err
}
