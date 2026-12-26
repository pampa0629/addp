package iam

import (
	"errors"
	"testing"
)

func validOverwriteRequest() OverwriteWriteRequest {
	return OverwriteWriteRequest{
		TenantID: 7, EngineID: 12, AuthorizationID: 19, TargetIdentityHash: "target-sha256",
		RequestedWriteMode: "overwrite", PhysicalCommitMode: "replace", OverwriteAuthorized: true,
	}
}

func TestValidateOverwriteWriteRequestRequiresExplicitIntentAndProof(t *testing.T) {
	if err := ValidateOverwriteWriteRequest(validOverwriteRequest()); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		mutate func(*OverwriteWriteRequest)
		want   error
	}{
		{"create intent", func(r *OverwriteWriteRequest) { r.RequestedWriteMode = "create" }, ErrOverwriteNotRequested},
		{"missing grant", func(r *OverwriteWriteRequest) { r.OverwriteAuthorized = false }, ErrOverwriteForbidden},
		{"missing target", func(r *OverwriteWriteRequest) { r.TargetIdentityHash = "" }, ErrOverwriteTarget},
		{"non atomic provider", func(r *OverwriteWriteRequest) { r.PhysicalCommitMode = "create" }, ErrOverwriteCommitMode},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := validOverwriteRequest()
			tc.mutate(&req)
			if err := ValidateOverwriteWriteRequest(req); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestOverwriteWriteErrorUsesStableCodes(t *testing.T) {
	cases := map[error]string{
		ErrOverwriteNotRequested: "workflow.overwrite_not_requested",
		ErrOverwriteForbidden:    "workflow.overwrite_forbidden",
		ErrOverwriteTarget:       "workflow.target_identity_invalid",
		ErrOverwriteCommitMode:   "workflow.overwrite_commit_invalid",
	}
	for err, code := range cases {
		if got := OverwriteWriteError(err); got != code {
			t.Fatalf("OverwriteWriteError(%v) = %q, want %q", err, got, code)
		}
	}
}
