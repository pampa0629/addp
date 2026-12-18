package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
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

// The same principal can acquire a role in another tenant while the worker's
// cached access token is still fresh. Only an affirmative new context can renew.
func TestCheckCDCWorkerAfterOtherTenantAssignment(t *testing.T) {
	const worker = "addp-transfer-continuous-worker"
	const permission = "system.transfer_cdc_target_connection.read"
	for _, tc := range []struct {
		name                    string
		first, exchange, second int
		identity, tenant, grant string
		issues, reads           int32
		allowed, unavailable    bool
	}{
		{"version change", 401, 200, 200, worker, "7", permission, 2, 2, true, false},
		{"revoked permission", 401, 200, 200, worker, "7", "system.engine_descriptor.read", 2, 2, false, false},
		{"wrong tenant", 401, 200, 200, worker, "8", permission, 2, 2, false, false},
		{"wrong client", 401, 200, 200, "addp-transfer", "7", permission, 2, 2, false, false},
		{"disabled client", 401, 401, 0, "", "", "", 2, 1, false, false},
		{"revoked token", 401, 200, 401, "", "", "", 2, 2, false, false},
		{"new credential forbidden", 401, 200, 403, "", "", "", 2, 2, false, false},
		{"issuer throttled", 401, 429, 0, "", "", "", 2, 1, false, true},
		{"owner throttled", 429, 0, 0, "", "", "", 1, 1, false, true},
		{"new credential throttled", 401, 200, 429, "", "", "", 2, 2, false, true},
		{"forbidden", 403, 0, 0, "", "", "", 1, 1, false, false},
		{"unavailable", 503, 0, 0, "", "", "", 1, 1, false, true},
		{"redirect", 307, 0, 0, "", "", "", 1, 1, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var issued, reads atomic.Int32
			identity := authtest.NewTenantServiceAuthContextServer(t, tc.tenant, map[string]authtest.TenantServiceIdentity{
				"Bearer addp_at_cdc_2": {ClientID: tc.identity, Permissions: []string{tc.grant}},
			})
			defer identity.Close()
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "POST /api/v1/system/oauth/token":
					if r.PostFormValue("tenant_id") != "7" {
						t.Error("wrong token tenant")
					}
					n := issued.Add(1)
					if n > 1 && tc.exchange != 200 {
						w.WriteHeader(tc.exchange)
						return
					}
					fmt.Fprintf(w, `{"access_token":"addp_at_cdc_%d","token_type":"Bearer","expires_in":300}`, n)
				case "GET /api/v1/system/auth/context":
					n := reads.Add(1)
					if r.Header.Get("Authorization") != fmt.Sprintf("Bearer addp_at_cdc_%d", n) || r.URL.RawQuery != "" || r.ContentLength != 0 {
						t.Error("wrong context probe")
					}
					status := tc.first
					if n > 1 {
						status = tc.second
					}
					if status != 200 {
						w.Header().Set("Location", "/never-follow")
						w.WriteHeader(status)
						return
					}
					identity.Config.Handler.ServeHTTP(w, r)
				default:
					t.Error("unexpected request during heartbeat")
					w.WriteHeader(400)
				}
			}))
			defer api.Close()
			source, err := NewOAuthServiceTokenSource(api.URL, worker, testServiceClientSecret, api.Client())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := source.Token(t.Context(), 7); err != nil {
				t.Fatal(err)
			}
			expires, err := NewSystemServiceClient(api.URL, source, api.Client()).WithTenantID(7).CheckCDCWorker(t.Context())
			if (err != nil) != tc.unavailable || expires.After(time.Now()) != tc.allowed || issued.Load() != tc.issues || reads.Load() != tc.reads {
				t.Fatalf("deadline=%v err=%v issues=%d reads=%d", expires, err, issued.Load(), reads.Load())
			}
		})
	}
}

func TestCDCWorkerConnectionClaimIsNeverReplayedOnUnauthorized(t *testing.T) {
	var issues, claims atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/system/oauth/token":
			n := issues.Add(1)
			fmt.Fprintf(w, `{"access_token":"addp_at_cdc_%d","token_type":"Bearer","expires_in":300}`, n)
		case "POST /api/v1/system/runtime/cdc-tasks/7/target-connection":
			claims.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
		default:
			t.Error("unexpected request")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer api.Close()
	source, err := NewOAuthServiceTokenSource(api.URL, "addp-transfer-continuous-worker", testServiceClientSecret, api.Client())
	if err != nil {
		t.Fatal(err)
	}
	worker := NewSystemServiceClient(api.URL, source, api.Client()).WithTenantID(2)
	conn, err := worker.ReadCDCTargetConnection(t.Context(), 7, CDCApplyClaim{
		ExecutionID: "9934691f-b772-451b-87b8-bf05792be2cc", ClaimProof: "34eca416-41a4-4a69-87ba-1af4655c07c9",
	})
	if status, ok := TenantAPIStatusCode(err); !ok || status != http.StatusUnauthorized || conn != nil || issues.Load() != 1 || claims.Load() != 1 {
		t.Fatalf("status=%d issues=%d claims=%d", status, issues.Load(), claims.Load())
	}
}
