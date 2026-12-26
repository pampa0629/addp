package iam

import (
	"errors"
	"fmt"
	"strings"
)

// OverwriteWriteRequest is the minimum proof presented by a resource owner at
// the physical write boundary. The execution authorization proves that the
// caller may run a write-capable task. This proof separately binds the user's
// explicit overwrite intent to the target and the atomic provider action.
type OverwriteWriteRequest struct {
	TenantID            int64
	EngineID            int64
	AuthorizationID     int64
	TargetIdentityHash  string
	RequestedWriteMode  string
	PhysicalCommitMode  string
	OverwriteAuthorized bool
}

var (
	ErrOverwriteNotRequested = errors.New("overwrite write was not explicitly requested")
	ErrOverwriteForbidden    = errors.New("overwrite write authorization is missing")
	ErrOverwriteTarget       = errors.New("overwrite write target identity is missing")
	ErrOverwriteCommitMode   = errors.New("overwrite write must use atomic replace")
)

// ValidateOverwriteWriteRequest is deliberately storage-neutral. The owner
// calls it after rechecking the current tenant, target and grant version, and
// before invoking its provider. It prevents a provider's replace primitive
// from being mistaken for user permission.
func ValidateOverwriteWriteRequest(request OverwriteWriteRequest) error {
	if strings.TrimSpace(request.RequestedWriteMode) != "overwrite" {
		return ErrOverwriteNotRequested
	}
	if request.TenantID <= 0 || request.EngineID <= 0 || request.AuthorizationID <= 0 || strings.TrimSpace(request.TargetIdentityHash) == "" {
		return ErrOverwriteTarget
	}
	if !request.OverwriteAuthorized {
		return ErrOverwriteForbidden
	}
	if strings.TrimSpace(request.PhysicalCommitMode) != "replace" {
		return ErrOverwriteCommitMode
	}
	return nil
}

// OverwriteWriteError returns a stable business code for API or execution
// diagnostics without exposing provider paths or authorization details.
func OverwriteWriteError(err error) string {
	switch {
	case errors.Is(err, ErrOverwriteNotRequested):
		return "workflow.overwrite_not_requested"
	case errors.Is(err, ErrOverwriteForbidden):
		return "workflow.overwrite_forbidden"
	case errors.Is(err, ErrOverwriteTarget):
		return "workflow.target_identity_invalid"
	case errors.Is(err, ErrOverwriteCommitMode):
		return "workflow.overwrite_commit_invalid"
	default:
		return fmt.Sprintf("workflow.overwrite_invalid: %v", err)
	}
}
