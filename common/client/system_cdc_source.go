package client

import (
	"context"
	"time"

	"fmt"
	"github.com/addp/common/models"
	"net/http"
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
