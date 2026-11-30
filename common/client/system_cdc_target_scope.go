package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/addp/common/authorization"
)

func (c *SystemServiceClient) GetCDCTargetApprovalScope(ctx context.Context, engineID uint, token string) (*authorization.CDCTargetApprovalScope, error) {
	if c == nil || engineID == 0 || !strings.HasPrefix(token, "addp_at_") || len(token) <= len("addp_at_") || strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("current user token and target engine required")
	}
	var result authorization.CDCTargetApprovalScope
	status, err := c.doJSON(ctx, http.MethodGet, fmt.Sprintf("/api/v1/system/engines/%d/cdc_target_approval_scope", engineID), token, nil, &result)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK || result.EngineID != int64(engineID) || result.EngineVersion <= 0 || result.TenantID <= 0 || result.VerifiedAt.IsZero() || result.Operator.PrincipalID <= 0 || result.Operator.MembershipID <= 0 || result.Operator.AuthorizationVersion <= 0 {
		return nil, errors.New("invalid CDC approval scope observation")
	}
	return &result, nil
}
