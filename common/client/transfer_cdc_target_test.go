package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClaimedCDCTargetDoesNotForwardProofOnRedirect(t *testing.T) {
	claim := CDCApplyClaim{
		ExecutionID: "bb706a62-4256-453e-b471-0dbdbb305c53",
		ClaimProof:  "db50333e-dc21-4105-b6a8-440a545b0861",
	}
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("claim request followed a redirect")
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer redirect.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/transfer/runtime/tasks/7/cdc-target/apply-claim-check" || r.URL.RawQuery != "" {
			t.Error("unexpected claim request")
		}
		var received CDCApplyClaim
		if json.NewDecoder(r.Body).Decode(&received) != nil || received != claim {
			t.Error("unexpected claim payload")
		}
		http.Redirect(w, r, redirect.URL, http.StatusTemporaryRedirect)
	}))
	defer api.Close()
	result, err := NewTransferClient(api.URL, staticSystemServiceTokenSource("addp_st_test")).
		ReadClaimedCDCTarget(context.Background(), 2, 7, claim)
	if status, ok := TenantAPIStatusCode(err); result != nil || !ok || status != http.StatusTemporaryRedirect {
		t.Fatalf("redirect returned a binding or wrong error: %v %v", result, err)
	}
}
