package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/addp/common/authorization/authtest"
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

func TestCheckCDCWorkerUsesLiveTenantPermission(t *testing.T) {
	const worker = "addp-transfer-continuous-worker"
	permission := []string{"system.transfer_cdc_target_connection.read"}
	server := authtest.NewTenantServiceAuthContextServer(t, "7", map[string]authtest.TenantServiceIdentity{
		"Bearer allowed":  {ClientID: worker, Permissions: permission},
		"Bearer transfer": {ClientID: "addp-transfer", Permissions: permission},
		"Bearer missing":  {ClientID: worker, Permissions: []string{"system.engine_descriptor.read"}},
	})
	defer server.Close()
	for _, c := range []struct {
		token   string
		tenant  uint
		allowed bool
	}{
		{"allowed", 7, true}, {"allowed", 8, false}, {"transfer", 7, false}, {"missing", 7, false}, {"revoked", 7, false},
	} {
		deadline, err := NewSystemServiceClient(server.URL, staticSystemServiceTokenSource(c.token), nil).WithTenantID(c.tenant).CheckCDCWorker(t.Context())
		if err != nil || deadline.After(time.Now()) != c.allowed {
			t.Errorf("%s tenant %d: deadline=%v err=%v", c.token, c.tenant, deadline, err)
		}
	}
}
