package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	ServiceTileResourceType       = "tile_service"
	ServiceTileGrantSubjectType   = "tenant_membership"
	ServiceTileGrantPermission    = "service.data_read.execute"
	ServiceTileGrantStatusActive  = "effective"
	ServiceTileGrantStatusRevoked = "revoked"
)

type ServiceTileResourceGrantClient struct{ tenantHTTPClient }

func NewServiceTileResourceGrantClient(baseURL string, tokenSource ServiceTokenProvider, httpClient *http.Client) *ServiceTileResourceGrantClient {
	return &ServiceTileResourceGrantClient{tenantHTTPClient: newTenantHTTPClient(baseURL, tokenSource, httpClient)}
}

func (c *ServiceTileResourceGrantClient) WithTenantID(tenantID uint) *ServiceTileResourceGrantClient {
	if c == nil {
		return nil
	}
	return &ServiceTileResourceGrantClient{tenantHTTPClient: c.tenantHTTPClient.withTenantID(tenantID)}
}

type ServiceTileAssetResourceGrantRequest struct {
	ResourceType        string     `json:"resource_type"`
	ResourceID          string     `json:"resource_id"`
	SubjectType         string     `json:"subject_type"`
	SubjectID           string     `json:"subject_id"`
	SubjectPrincipalID  string     `json:"subject_principal_id"`
	Permission          string     `json:"permission"`
	ContractFingerprint string     `json:"contract_fingerprint"`
	ExpiresAt           *time.Time `json:"expires_at,omitempty"`
}

type ServiceTileAssetResourceGrantResponse struct {
	ID                  string     `json:"id"`
	SourceIdentity      string     `json:"source_identity"`
	Status              string     `json:"status"`
	ContractFingerprint string     `json:"contract_fingerprint"`
	ExpiresAt           *time.Time `json:"expires_at,omitempty"`
	RevokedAt           *time.Time `json:"revoked_at,omitempty"`
}

func NewServiceTileResourceGrantRequest(resourceID string, membershipID, principalID uint, fingerprint string, expiresAt *time.Time) (ServiceTileAssetResourceGrantRequest, error) {
	if !isCanonicalPositiveID(resourceID) || membershipID == 0 || principalID == 0 || strings.TrimSpace(fingerprint) == "" {
		return ServiceTileAssetResourceGrantRequest{}, errors.New("invalid Service tile resource grant target")
	}
	return ServiceTileAssetResourceGrantRequest{
		ResourceType: ServiceTileResourceType, ResourceID: resourceID,
		SubjectType: ServiceTileGrantSubjectType, SubjectID: strconv.FormatUint(uint64(membershipID), 10),
		SubjectPrincipalID: strconv.FormatUint(uint64(principalID), 10), Permission: ServiceTileGrantPermission,
		ContractFingerprint: strings.TrimSpace(fingerprint), ExpiresAt: expiresAt,
	}, nil
}

func (c *ServiceTileResourceGrantClient) FulfillAssetGrant(ctx context.Context, sourceIdentity int64, request ServiceTileAssetResourceGrantRequest) (*ServiceTileAssetResourceGrantResponse, error) {
	return c.writeAssetGrant(ctx, http.MethodPut, sourceIdentity, request)
}

func (c *ServiceTileResourceGrantClient) RevokeAssetGrant(ctx context.Context, sourceIdentity int64, request ServiceTileAssetResourceGrantRequest) (*ServiceTileAssetResourceGrantResponse, error) {
	return c.writeAssetGrant(ctx, http.MethodDelete, sourceIdentity, request)
}

func (c *ServiceTileResourceGrantClient) writeAssetGrant(ctx context.Context, method string, sourceIdentity int64, request ServiceTileAssetResourceGrantRequest) (*ServiceTileAssetResourceGrantResponse, error) {
	if c == nil || sourceIdentity <= 0 {
		return nil, errors.New("Service tile resource grant client requires a positive Asset authorization ID")
	}
	path := "/api/v1/service/runtime/resource-grants/tile/" + url.PathEscape(strconv.FormatInt(sourceIdentity, 10))
	var response ServiceTileAssetResourceGrantResponse
	if err := c.doJSON(ctx, method, path, request, &response); err != nil {
		return nil, fmt.Errorf("Service tile resource grant %s: %w", strings.ToLower(method), err)
	}
	if response.SourceIdentity != strconv.FormatInt(sourceIdentity, 10) || response.ID == "" ||
		(response.Status != ServiceTileGrantStatusActive && response.Status != ServiceTileGrantStatusRevoked) {
		return nil, errors.New("Service tile resource grant returned an invalid response")
	}
	return &response, nil
}
