package client

import (
	"context"
	"fmt"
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
