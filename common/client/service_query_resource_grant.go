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
	ServiceQueryResourceType       = "query_service"
	ServiceQueryGrantSubjectType   = "tenant_membership"
	ServiceQueryGrantPermission    = "service.data_read.execute"
	ServiceQueryGrantStatusActive  = "effective"
	ServiceQueryGrantStatusRevoked = "revoked"
)

type ServiceQueryResourceGrantClient struct{ tenantHTTPClient }

func NewServiceQueryResourceGrantClient(baseURL string, tokenSource ServiceTokenProvider, httpClient *http.Client) *ServiceQueryResourceGrantClient {
	return &ServiceQueryResourceGrantClient{tenantHTTPClient: newTenantHTTPClient(baseURL, tokenSource, httpClient)}
}

func (c *ServiceQueryResourceGrantClient) WithTenantID(tenantID uint) *ServiceQueryResourceGrantClient {
	if c == nil {
		return nil
	}
	return &ServiceQueryResourceGrantClient{tenantHTTPClient: c.tenantHTTPClient.withTenantID(tenantID)}
}

type ServiceQueryAssetResourceGrantRequest struct {
	ResourceType        string     `json:"resource_type"`
	ResourceID          string     `json:"resource_id"`
	SubjectType         string     `json:"subject_type"`
	SubjectID           string     `json:"subject_id"`
	SubjectPrincipalID  string     `json:"subject_principal_id"`
	Permission          string     `json:"permission"`
	ContractFingerprint string     `json:"contract_fingerprint"`
	ExpiresAt           *time.Time `json:"expires_at,omitempty"`
}

type ServiceQueryAssetResourceGrantResponse struct {
	ID                  string     `json:"id"`
	SourceIdentity      string     `json:"source_identity"`
	Status              string     `json:"status"`
	ContractFingerprint string     `json:"contract_fingerprint"`
	ExpiresAt           *time.Time `json:"expires_at,omitempty"`
	RevokedAt           *time.Time `json:"revoked_at,omitempty"`
}

func NewServiceQueryResourceGrantRequest(resourceID string, membershipID, principalID uint, fingerprint string, expiresAt *time.Time) (ServiceQueryAssetResourceGrantRequest, error) {
	if !isCanonicalPositiveID(resourceID) || membershipID == 0 || principalID == 0 || strings.TrimSpace(fingerprint) == "" {
		return ServiceQueryAssetResourceGrantRequest{}, errors.New("invalid Service query resource grant target")
	}
	return ServiceQueryAssetResourceGrantRequest{
		ResourceType: ServiceQueryResourceType, ResourceID: resourceID,
		SubjectType: ServiceQueryGrantSubjectType, SubjectID: strconv.FormatUint(uint64(membershipID), 10),
		SubjectPrincipalID: strconv.FormatUint(uint64(principalID), 10), Permission: ServiceQueryGrantPermission,
		ContractFingerprint: strings.TrimSpace(fingerprint), ExpiresAt: expiresAt,
	}, nil
}

func (c *ServiceQueryResourceGrantClient) FulfillAssetGrant(ctx context.Context, sourceIdentity int64, request ServiceQueryAssetResourceGrantRequest) (*ServiceQueryAssetResourceGrantResponse, error) {
	return c.writeAssetGrant(ctx, http.MethodPut, sourceIdentity, request)
}

func (c *ServiceQueryResourceGrantClient) RevokeAssetGrant(ctx context.Context, sourceIdentity int64, request ServiceQueryAssetResourceGrantRequest) (*ServiceQueryAssetResourceGrantResponse, error) {
	return c.writeAssetGrant(ctx, http.MethodDelete, sourceIdentity, request)
}

func (c *ServiceQueryResourceGrantClient) writeAssetGrant(ctx context.Context, method string, sourceIdentity int64, request ServiceQueryAssetResourceGrantRequest) (*ServiceQueryAssetResourceGrantResponse, error) {
	if c == nil || sourceIdentity <= 0 {
		return nil, errors.New("Service query resource grant client requires a positive Asset authorization ID")
	}
	path := "/api/v1/service/runtime/resource-grants/query/" + url.PathEscape(strconv.FormatInt(sourceIdentity, 10))
	var response ServiceQueryAssetResourceGrantResponse
	if err := c.doJSON(ctx, method, path, request, &response); err != nil {
		return nil, fmt.Errorf("Service query resource grant %s: %w", strings.ToLower(method), err)
	}
	if response.SourceIdentity != strconv.FormatInt(sourceIdentity, 10) || response.ID == "" ||
		(response.Status != ServiceQueryGrantStatusActive && response.Status != ServiceQueryGrantStatusRevoked) {
		return nil, errors.New("Service query resource grant returned an invalid response")
	}
	return &response, nil
}

func isCanonicalPositiveID(value string) bool {
	parsed, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
	return err == nil && parsed > 0 && strconv.FormatUint(parsed, 10) == strings.TrimSpace(value)
}
