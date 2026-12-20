package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/addp/common/authorization"
	commonmodels "github.com/addp/common/models"
)

// ApprovedCDCTarget is projected from one saved task and its current approval.
type ApprovedCDCTarget struct {
	Source         CDCCaptureSource `json:"source"`
	HasCapture     bool             `json:"has_capture"`
	TenantID       uint             `json:"tenant_id"`
	TaskID         uint             `json:"task_id"`
	DefinitionHash string           `json:"definition_hash"`
	ApplyIdentity  string           `json:"apply_identity"`
	EngineID       uint             `json:"engine_id"`
	EngineVersion  int64            `json:"engine_version"`
	Namespace      string           `json:"namespace"`
	Table          string           `json:"table"`
	Revision       uint64           `json:"revision"`
	ExpiresAt      time.Time        `json:"expires_at"`
}

// CDCApplyClaim identifies the running execution and proves possession of its lease.
type CDCApplyClaim struct {
	ExecutionID string `json:"execution_id" binding:"required,uuid"`
	ClaimProof  string `json:"claim_proof" binding:"required,uuid4"`
}

func (c *TransferClient) ReadApprovedCDCTarget(ctx context.Context, tenant, task uint) (*ApprovedCDCTarget, error) {
	return c.readApprovedCDCTarget(ctx, tenant, task, nil)
}

func (c *TransferClient) ReadClaimedCDCTarget(ctx context.Context, tenant, task uint, claim CDCApplyClaim) (*ApprovedCDCTarget, error) {
	return c.readApprovedCDCTarget(ctx, tenant, task, &claim)
}

func (c *TransferClient) readApprovedCDCTarget(ctx context.Context, tenant, task uint, claim *CDCApplyClaim) (*ApprovedCDCTarget, error) {
	var v ApprovedCDCTarget
	transport := newTenantHTTPClient(c.baseURL, c.tokenSource, c.httpClient).withTenantID(tenant)
	path := fmt.Sprintf("/api/v1/transfer/runtime/tasks/%d/cdc-target", task)
	var err error
	if claim == nil {
		err = transport.doStrictJSON(ctx, http.MethodGet, path, &v, 16<<10)
	} else {
		err = transport.doStrictJSONWithPayload(ctx, http.MethodPost, path+"/apply-claim-check", claim, &v, 16<<10)
	}
	if err != nil {
		return nil, err
	}
	if v.TenantID != tenant || v.TaskID != task || !nonzeroExecutionUUID(v.ApplyIdentity) || len(v.DefinitionHash) != 64 || v.EngineID == 0 || v.EngineVersion <= 0 || v.Namespace == "" || v.Table == "" || v.Revision == 0 || v.ExpiresAt.IsZero() {
		return nil, fmt.Errorf("invalid approved CDC target")
	}
	v.ExpiresAt = v.ExpiresAt.UTC()
	return &v, nil
}

type CDCTargetCheck struct {
	DefinitionHash string `json:"definition_hash" binding:"required,len=64,hexadecimal"`
	ApplyIdentity  string `json:"apply_identity" binding:"required,uuid"`
	EngineVersion  int64  `json:"engine_version" binding:"required,gt=0"`
	Phase          string `json:"phase" binding:"required,oneof=initial resume"`
}

type CDCTargetCheckResult struct {
	Ready bool `json:"ready"`
}

// CDCTargetConnection is the registered connection for a single claimed CDC target.
type CDCTargetConnection struct {
	EngineID       uint                        `json:"engine_id"`
	EngineVersion  int64                       `json:"engine_version"`
	EngineType     string                      `json:"engine_type"`
	Capabilities   *commonmodels.JSONString    `json:"capabilities,omitempty"`
	ConnectionInfo commonmodels.ConnectionInfo `json:"connection_info"`
	Namespace      string                      `json:"namespace"`
	Table          string                      `json:"table"`
}

func (c *SystemServiceClient) ReadCDCTargetConnection(ctx context.Context, task uint, claim CDCApplyClaim) (*CDCTargetConnection, error) {
	var result CDCTargetConnection
	if c == nil || c.tenantID == nil || *c.tenantID == 0 {
		return nil, fmt.Errorf("CDC target connection requires immutable Tenant context")
	}
	transport := newTenantHTTPClient(c.baseURL, c.tenantTokens, c.httpClient).withTenantID(*c.tenantID)
	path := fmt.Sprintf("/api/v1/system/runtime/cdc-tasks/%d/target-connection", task)
	if err := transport.doStrictJSONWithPayload(ctx, http.MethodPost, path, claim, &result, 256<<10); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *SystemServiceClient) PrepareCDCTarget(ctx context.Context, task uint, request CDCTargetCheck) error {
	var result CDCTargetCheckResult
	if err := c.doTenantJSON(ctx, http.MethodPost, fmt.Sprintf("/api/v1/system/runtime/cdc-tasks/%d/target-prepare", task), request, &result); err != nil {
		return err
	}
	if !result.Ready {
		return fmt.Errorf("CDC target check did not confirm readiness")
	}
	return nil
}

// CheckCDCWorker reads fresh authorization facts without requesting a database secret.
// A zero deadline with no transport error is an authoritative denial.
func (c *SystemServiceClient) CheckCDCWorker(ctx context.Context) (time.Time, error) {
	if c == nil || c.tenantID == nil || *c.tenantID == 0 {
		return time.Time{}, fmt.Errorf("CDC worker requires immutable Tenant context")
	}
	// A role change in a different tenant can invalidate the cached token.
	// Only this GET can repeat, within the supervisor's original heartbeat.
	const path = "/api/v1/system/auth/context"
	var ac authorization.AuthContext
	response, err := c.GetTenantService(ctx, c.httpClient, *c.tenantID, c.baseURL+path)
	if err == nil {
		err = decodeStrictTenantResponse(response, http.MethodGet, path, &ac, 256<<10)
	}
	if err != nil {
		status, _ := TenantAPIStatusCode(err)
		var tokenErr *ServiceTokenError
		if errors.As(err, &tokenErr) {
			status = tokenErr.StatusCode
		}
		if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusBadRequest {
			return time.Time{}, nil
		}
		return time.Time{}, err
	}
	const permission = "system.transfer_cdc_target_connection.read"
	if authorization.ValidateAuthContext(ac) != nil || ac.Token.Type != "service_access_token" ||
		ac.Principal.Type != "service_principal" || ac.Client.ClientID == nil || *ac.Client.ClientID != "addp-transfer-continuous-worker" ||
		ac.Context.Type != "tenant" || ac.Context.TenantID == nil || *ac.Context.TenantID != strconv.FormatUint(uint64(*c.tenantID), 10) ||
		!authorization.HasContextPermissions(ac, permission) {
		return time.Time{}, nil
	}
	until := ac.Token.ExpiresAt
	for _, assignment := range ac.Authorization.RoleAssignments {
		if expiry := assignment.ValidUntil; expiry != nil && expiry.Before(until) && slices.Contains(assignment.Permissions, permission) {
			until = *expiry
		}
	}
	return until, nil
}
