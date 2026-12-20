package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/execution"
	"github.com/google/uuid"
)

type collectionTokenProbe struct{ metaScanTokenProbe }

func (p *collectionTokenProbe) PlatformToken(context.Context) (string, error) {
	return "", errors.New("platform credential must not be requested")
}

func TestMetaCollectionCheckSingleBoundedRequest(t *testing.T) {
	request := execution.MetaCollectionAccessRequest{ExecutionID: uuid.NewString(), Attempt: 1, LeaseToken: uuid.NewString(), ExecutionPlanDigest: strings.Repeat("a", 64)}
	response := execution.MetaCollectionAccessObservation{ExecutionID: request.ExecutionID, ExecutionPlanDigest: request.ExecutionPlanDigest, ObservedAt: time.Now().UTC()}
	raw, _ := json.Marshal(response)
	identity := authtest.NewTenantServiceAuthContextServer(t, "7", map[string]authtest.TenantServiceIdentity{
		"Bearer test-token": {ClientID: "addp-meta", Permissions: []string{"system.meta_collection.execute"}},
	})
	defer identity.Close()
	for _, tc := range []struct {
		name   string
		status int
		body   string
		ok     bool
	}{
		{"observed", 200, string(raw), true},
		{"wrong execution", 200, strings.Replace(string(raw), request.ExecutionID, uuid.NewString(), 1), false},
		{"wrong plan", 200, strings.Replace(string(raw), request.ExecutionPlanDigest, strings.Repeat("b", 64), 1), false},
		{"empty result", 200, `{}`, false},
		{"unknown", 200, strings.Replace(string(raw), `"observed_at":`, `"token":"secret","observed_at":`, 1), false},
		{"oversized", 200, strings.Repeat(" ", 8192) + string(raw), false},
		{"denied", 403, `{"error":"secret"}`, false},
		{"expired", 401, `{"error":"secret"}`, false},
		{"redirect", 307, `{"error":"secret"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, probes := 0, 0
			tokens := &collectionTokenProbe{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == "/api/v1/system/auth/context" {
					probes++
					identity.Config.Handler.ServeHTTP(w, r)
					return
				}
				calls++
				if r.Method != "POST" || r.URL.Path != "/api/v1/system/runtime/meta_collection_checks" || r.Header.Get("Authorization") != "Bearer test-token" || r.Header.Get("X-Tenant-ID") != "" {
					t.Error("escaped fixed service contract")
				}
				var got execution.MetaCollectionAccessRequest
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil || got != request {
					t.Error("changed read binding", err)
				}
				if tc.status == 307 {
					w.Header().Set("Location", "/never-follow")
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			result, err := NewSystemServiceClient(server.URL, tokens, nil).CheckMetaCollection(context.Background(), 7, request)
			wantInvalidations := 0
			if tc.status == http.StatusUnauthorized {
				wantInvalidations = 1
			}
			if (err == nil) != tc.ok || calls != 1 || probes != 1 || tokens.calls != 1 || tokens.invalidations != wantInvalidations || tokens.tenant != 7 {
				t.Fatalf("result=%+v err=%v calls=%d tokens=%+v", result, err, calls, tokens)
			}
			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Fatal("error leaked upstream body")
			}
		})
	}
}

// Tenant 8 joins the same service principal after tenant 7 has warmed its cache.
// System rejects the old family even though its local refresh time is in the future.
func TestMetaCollectionAfterOtherTenantAssignment(t *testing.T) {
	for _, tc := range []struct {
		name, client, tenant, permission                     string
		probeStatus, exchangeStatus, wantGETs, wantExchanges int
		wantOK                                               bool
	}{
		{"unchanged", "addp-meta", "7", "system.meta_collection.execute", 200, 200, 1, 1, true},
		{"new assignment", "addp-meta", "7", "system.meta_collection.execute", 401, 200, 2, 2, true},
		{"revoked permission", "addp-meta", "7", "system.engine_descriptor.read", 401, 200, 2, 2, false},
		{"wrong tenant", "addp-meta", "8", "system.meta_collection.execute", 401, 200, 2, 2, false},
		{"wrong service", "addp-manager", "7", "system.meta_collection.execute", 401, 200, 2, 2, false},
		{"replacement rejected", "", "7", "", 401, 200, 2, 2, false},
		{"issuer rate limited", "", "7", "", 401, 429, 1, 2, false},
		{"denied", "", "7", "", 403, 200, 1, 1, false},
		{"probe rate limited", "", "7", "", 429, 200, 1, 1, false},
		{"unavailable", "", "7", "", 503, 200, 1, 1, false},
		{"no redirects", "", "7", "", 307, 200, 1, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := execution.MetaCollectionAccessRequest{ExecutionID: uuid.NewString(), Attempt: 1, LeaseToken: uuid.NewString(), ExecutionPlanDigest: strings.Repeat("a", 64)}
			current := "Bearer addp_at_7_2"
			if tc.probeStatus == 200 {
				current = "Bearer addp_at_7_1"
			}
			identities := map[string]authtest.TenantServiceIdentity{}
			if tc.client != "" {
				identities[current] = authtest.TenantServiceIdentity{ClientID: tc.client, Permissions: []string{tc.permission}}
			}
			identity := authtest.NewTenantServiceAuthContextServer(t, tc.tenant, identities)
			defer identity.Close()
			var issued, other, probes, posts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "POST /api/v1/system/oauth/token":
					tenant := r.PostFormValue("tenant_id")
					var n int32
					switch tenant {
					case "7":
						n = issued.Add(1)
					case "8":
						n = other.Add(1)
					default:
						t.Error("unexpected token context")
						w.WriteHeader(400)
						return
					}
					if n > 1 && tc.exchangeStatus != 200 {
						w.WriteHeader(tc.exchangeStatus)
						return
					}
					fmt.Fprintf(w, `{"access_token":"addp_at_%s_%d","token_type":"Bearer","expires_in":300}`, tenant, n)
				case "GET /api/v1/system/auth/context":
					n := probes.Add(1)
					if r.ContentLength != 0 || r.URL.RawQuery != "" || r.Header.Get("X-Tenant-ID") != "" ||
						r.Header.Get("Authorization") != fmt.Sprintf("Bearer addp_at_7_%d", n) {
						t.Error("invalid context probe")
					}
					if n == 1 && tc.probeStatus != 200 {
						w.Header().Set("Location", "/never-follow")
						w.WriteHeader(tc.probeStatus)
						return
					}
					identity.Config.Handler.ServeHTTP(w, r)
				case "POST /api/v1/system/runtime/meta_collection_checks":
					posts.Add(1)
					var got execution.MetaCollectionAccessRequest
					if r.Header.Get("Authorization") != current || json.NewDecoder(r.Body).Decode(&got) != nil || got != request {
						t.Error("wrong credential or lease")
						w.WriteHeader(401)
						return
					}
					json.NewEncoder(w).Encode(execution.MetaCollectionAccessObservation{ExecutionID: request.ExecutionID, ExecutionPlanDigest: request.ExecutionPlanDigest, ObservedAt: time.Now().UTC()})
				default:
					t.Error("unexpected request")
					w.WriteHeader(400)
				}
			}))
			defer server.Close()
			source, err := NewOAuthServiceTokenSource(server.URL, "addp-meta", testServiceClientSecret, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := source.Token(t.Context(), 7); err != nil {
				t.Fatal(err)
			}
			if _, err := source.Token(t.Context(), 8); err != nil {
				t.Fatal(err)
			}
			result, err := NewSystemServiceClient(server.URL, source, nil).CheckMetaCollection(t.Context(), 7, request)
			if _, e := source.Token(t.Context(), 8); e != nil {
				t.Fatal(e)
			}
			wantPosts := int32(0)
			if tc.wantOK {
				wantPosts = 1
			}
			if (err == nil) != tc.wantOK || (result != nil) != tc.wantOK || other.Load() != 1 || int(issued.Load()) != tc.wantExchanges || int(probes.Load()) != tc.wantGETs || posts.Load() != wantPosts {
				t.Fatalf("err=%v exchanges=%d other=%d probes=%d posts=%d", err, issued.Load(), other.Load(), probes.Load(), posts.Load())
			}
		})
	}
}
