package continuous

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/client"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/repository"
)

// A different tenant's role assignment invalidates the first token. Revoking
// the worker's own grant invalidates the second. Only the former may renew.
func TestCDCWorkerRechecksPermissionWithinOriginalClaim(t *testing.T) {
	const worker = "addp-transfer-continuous-worker"
	allowed := authtest.TenantServiceIdentity{ClientID: worker, Permissions: []string{"system.transfer_cdc_target_connection.read"}}
	auth := authtest.NewTenantServiceAuthContextServer(t, "2", map[string]authtest.TenantServiceIdentity{
		"Bearer addp_at_1": allowed,
		"Bearer addp_at_2": allowed,
		"Bearer addp_at_3": {ClientID: worker, Permissions: []string{"system.engine_descriptor.read"}},
	})
	defer auth.Close()
	var issues, reads atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/system/oauth/token":
			if r.PostFormValue("tenant_id") != "2" {
				t.Error("wrong tenant")
			}
			fmt.Fprintf(w, `{"access_token":"addp_at_%d","token_type":"Bearer","expires_in":300}`, issues.Add(1))
		case "GET /api/v1/system/auth/context":
			switch reads.Add(1) {
			case 2, 4:
				w.WriteHeader(http.StatusUnauthorized)
			case 1, 3, 5:
				auth.Config.Handler.ServeHTTP(w, r)
			default:
				t.Error("continued checking after denial")
				w.WriteHeader(http.StatusForbidden)
			}
		default:
			t.Error("unexpected request")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer api.Close()
	source, err := client.NewOAuthServiceTokenSource(api.URL, worker, strings.Repeat("x", 32), api.Client())
	if err != nil {
		t.Fatal(err)
	}
	system := client.NewSystemServiceClient(api.URL, source, api.Client())
	store := &liveWorkerStore{fakeLeaseStore: &fakeLeaseStore{}}
	claim := repository.RuntimeLeaseClaim{Task: models.TransferTask{ID: 7, TenantID: 2, Config: postgresqlCDCRunnerConfig()}, Lease: models.RuntimeLease{OwnerInstanceID: "live", FencingToken: 3, LeaseUntil: time.Now().Add(time.Minute)}}
	var stopped error
	s := Supervisor{repo: store, cfg: Config{LeaseDuration: time.Minute, HeartbeatInterval: 200 * time.Millisecond, CheckCDCWorker: func(ctx context.Context, tenant uint) (time.Time, error) {
		return system.WithTenantID(tenant).CheckCDCWorker(ctx)
	}}, runner: SessionRunnerFunc(func(ctx context.Context, _ repository.RuntimeLeaseClaim) error {
		<-ctx.Done()
		stopped = context.Cause(ctx)
		return ctx.Err()
	})}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if got := s.runClaim(ctx, claim); got != errWorkerDenied || stopped != errWorkerDenied || store.renewals != 1 || issues.Load() != 3 || reads.Load() != 5 {
		t.Fatalf("claim=%v stopped=%v renewals=%d issued=%d reads=%d", got, stopped, store.renewals, issues.Load(), reads.Load())
	}
}
