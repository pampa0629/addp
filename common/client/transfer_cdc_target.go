package client

import (
	"context"
	"fmt"
	"net/http"
	"time"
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
