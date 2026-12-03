package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/addp/common/models"
)

type CDCSourceCheck struct {
	Provider    string `json:"provider" binding:"required,oneof=postgresql mysql oracle"`
	Database    string `json:"database" binding:"required"`
	Fingerprint string `json:"fingerprint" binding:"required,len=64,hexadecimal"`
}

type CDCSourceCheckResult struct {
	Matched bool `json:"matched"`
}

func (c *SystemServiceClient) CheckCDCSource(ctx context.Context, engineID uint, expected CDCSourceCheck) error {
	var result CDCSourceCheckResult
	if err := c.doTenantJSON(ctx, http.MethodPost, fmt.Sprintf("/api/v1/system/runtime/engine-descriptors/%d/cdc-source-check", engineID), expected, &result); err != nil {
		return err
	}
	if !result.Matched {
		return fmt.Errorf("CDC capture source does not match the available registered engine %d", engineID)
	}
	return nil
}

// CDCCaptureSource is Transfer's saved source and latest capture generation.
type CDCCaptureSource struct {
	Locator     string            `json:"locator"`
	CaptureID   uint              `json:"capture_id"`
	Generation  uint64            `json:"generation"`
	Provider    string            `json:"provider"`
	Database    string            `json:"database"`
	Fingerprint string            `json:"fingerprint"`
	Subject     CDCCaptureSubject `json:"subject"`
}

type CDCCaptureSubject struct {
	PrincipalID    int64  `json:"principal_id"`
	MembershipID   int64  `json:"membership_id"`
	DefinitionHash string `json:"definition_hash"`
}

type CDCCaptureSourceRequest struct {
	ApplyIdentity  string `json:"apply_identity" binding:"required,uuid"`
	DefinitionHash string `json:"definition_hash" binding:"required,len=64,hexadecimal"`
	CaptureID      uint   `json:"capture_id"`
	Generation     uint64 `json:"generation"`
	UserCredential string `json:"user_credential,omitempty"`
}

type CDCCaptureSourceConnection struct {
	EngineID       uint                  `json:"engine_id"`
	Provider       string                `json:"provider"`
	ConnectionInfo models.ConnectionInfo `json:"connection_info,omitempty"`
	Subject        CDCCaptureSubject     `json:"subject"`
	ExpiresAt      *time.Time            `json:"expires_at,omitempty"`
}

func (c *SystemServiceClient) AuthorizeCDCCaptureSource(ctx context.Context, task uint, request CDCCaptureSourceRequest) (*CDCCaptureSourceConnection, error) {
	var result CDCCaptureSourceConnection
	if err := c.doTenantJSON(ctx, http.MethodPost, fmt.Sprintf("/api/v1/system/runtime/cdc-tasks/%d/source-connection", task), request, &result); err != nil {
		return nil, err
	}
	if result.EngineID == 0 || result.Provider == "" || (len(result.ConnectionInfo) == 0) != (request.CaptureID != 0 && request.UserCredential != "") || result.Subject.PrincipalID <= 0 ||
		result.Subject.MembershipID <= 0 || result.Subject.DefinitionHash != request.DefinitionHash {
		return nil, fmt.Errorf("invalid authorized CDC source connection")
	}
	return &result, nil
}

// CDCSourceBinding contains only the Transfer-owned facts needed for source authorization.
type CDCSourceBinding struct {
	TenantID       uint             `json:"tenant_id"`
	TaskID         uint             `json:"task_id"`
	ApplyIdentity  string           `json:"apply_identity"`
	DefinitionHash string           `json:"definition_hash"`
	Source         CDCCaptureSource `json:"source"`
}

// Digest is the SHA-256 of the serialized Transfer binding, in its declared field order.
func (b CDCSourceBinding) Digest() (string, error) {
	data, err := json.Marshal(b)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:]), nil
}

func (c *TransferClient) ReadRunningCDCSource(ctx context.Context, tenant, task uint) (*CDCSourceBinding, error) {
	var result CDCSourceBinding
	transport := newTenantHTTPClient(c.baseURL, c.tokenSource, c.httpClient).withTenantID(tenant)
	if err := transport.doStrictJSON(ctx, http.MethodGet, fmt.Sprintf("/api/v1/transfer/runtime/tasks/%d/cdc-source", task), &result, 16<<10); err != nil {
		return nil, err
	}
	if result.TenantID != tenant || result.TaskID != task || !nonzeroExecutionUUID(result.ApplyIdentity) || result.Source.CaptureID == 0 || result.Source.Generation == 0 || result.Source.Subject.PrincipalID <= 0 || result.Source.Subject.MembershipID <= 0 || result.Source.Subject.DefinitionHash != result.DefinitionHash || len(result.DefinitionHash) != 64 {
		return nil, fmt.Errorf("invalid running CDC source binding")
	}
	return &result, nil
}

// CDCSourceLeaseRequest pins the exact principal and generation under which the connector started.
type CDCSourceLeaseRequest struct {
	Challenge      string `json:"challenge" binding:"required,uuid4"`
	ApplyIdentity  string `json:"apply_identity" binding:"required,uuid"`
	DefinitionHash string `json:"definition_hash" binding:"required,len=64,hexadecimal"`
	CaptureID      uint   `json:"capture_id" binding:"required"`
	Generation     uint64 `json:"generation" binding:"required"`
	PrincipalID    int64  `json:"principal_id" binding:"gt=0"`
	MembershipID   int64  `json:"membership_id" binding:"gt=0"`
}
type CDCSourceLease struct {
	Assertion string `json:"assertion"`
}

func (c *SystemServiceClient) RenewCDCSourceLease(ctx context.Context, task uint, binding CDCSourceLeaseRequest) (*CDCSourceLease, error) {
	var result CDCSourceLease
	if err := c.doTenantJSON(ctx, http.MethodPost, fmt.Sprintf("/api/v1/system/runtime/cdc-tasks/%d/source-lease", task), binding, &result); err != nil {
		return nil, err
	}
	if result.Assertion == "" {
		return nil, fmt.Errorf("missing signed CDC source lease")
	}
	return &result, nil
}
