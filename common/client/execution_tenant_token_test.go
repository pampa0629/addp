package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/execution"
)

func TestExecutionMachineAfterOtherTenantAssignment(t *testing.T) {
	for _, owner := range []string{"develop", "manager", "transfer"} {
		t.Run(owner, func(t *testing.T) {
			for _, tc := range []struct {
				name                          string
				probe, issuer, post           int
				client, tenant, permission    string
				wantGET, wantIssues, wantPOST int32
			}{
				{"stale", 401, 200, 200, "addp-" + owner, "3", "system.execution_authorization.execute", 2, 2, 1},
				{"revoked", 401, 200, 0, "addp-" + owner, "3", "system.engine_descriptor.read", 2, 2, 0},
				{"foreign", 401, 200, 0, "addp-" + owner, "4", "system.execution_authorization.execute", 2, 2, 0},
				{"wrong client", 401, 200, 0, "addp-meta", "3", "system.execution_authorization.execute", 2, 2, 0},
				{"disabled", 401, 401, 0, "", "", "", 1, 2, 0},
				{"issuer throttled", 401, 429, 0, "", "", "", 1, 2, 0},
				{"still unauthorized", 401, 200, 0, "", "", "", 2, 2, 0},
				{"unavailable", 503, 200, 0, "", "", "", 1, 1, 0},
				{"throttled", 429, 200, 0, "", "", "", 1, 1, 0},
				{"forbidden", 403, 200, 0, "", "", "", 1, 1, 0},
				{"expired after probe", 200, 200, 401, "addp-" + owner, "3", "system.execution_authorization.execute", 1, 1, 1},
				{"owner throttled", 200, 200, 429, "addp-" + owner, "3", "system.execution_authorization.execute", 1, 1, 1},
			} {
				t.Run(tc.name, func(t *testing.T) {
					var issues, other, probes, posts atomic.Int32
					identities := map[string]authtest.TenantServiceIdentity{}
					bearer := fmt.Sprintf("Bearer addp_at_3_%d", tc.wantIssues)
					if tc.client != "" {
						identities[bearer] = authtest.TenantServiceIdentity{ClientID: tc.client, Permissions: []string{tc.permission}}
					}
					identity := authtest.NewTenantServiceAuthContextServer(t, tc.tenant, identities)
					defer identity.Close()
					_, file := developFileClientFixture(t, false)
					path := "/api/v1/system/execution-authorizations/9/"
					var result any
					auth := &IssuedExecutionAuthorization{ID: "9", ExecutionID: profileClientExecution, Audience: owner, SourceType: "user", TenantID: "3", ActorPrincipalID: "33", TenantMembershipID: "34", IssuedAuthorizationVersion: "5", ExpiresAt: time.Now().Add(time.Hour)}
					switch owner {
					case "manager":
						path += "manager-profile-accesses"
						result = ManagerProfileAccessObservation{ObservedAt: time.Now()}
					case "develop":
						path += "develop-file-source-accesses"
						result = developFileClientSource(file)
					case "transfer":
						path += "subject-roles"
						result = execution.SubjectRoles{AuthorizationID: "9", ExecutionID: auth.ExecutionID, Attempt: 2, Owner: owner, TenantID: "3", ActorPrincipalID: "33", TenantMembershipID: "34", AuthorizationVersion: "5", RoleKeys: []string{"tenant.data_engineer"}, ObservedAt: time.Now(), ExpiresAt: time.Now().Add(time.Minute)}
					}
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						switch r.Method + " " + r.URL.Path {
						case "POST /api/v1/system/oauth/token":
							tenant := r.PostFormValue("tenant_id")
							if tenant == "4" {
								other.Add(1)
								fmt.Fprint(w, `{"access_token":"addp_at_4","token_type":"Bearer","expires_in":300}`)
								return
							}
							if tenant != "3" {
								t.Error("wrong tenant")
							}
							n := issues.Add(1)
							if n > 1 && tc.issuer != 200 {
								w.WriteHeader(tc.issuer)
								return
							}
							fmt.Fprintf(w, `{"access_token":"addp_at_3_%d","token_type":"Bearer","expires_in":300}`, n)
						case "GET /api/v1/system/auth/context":
							n := probes.Add(1)
							if r.Header.Get("Authorization") != fmt.Sprintf("Bearer addp_at_3_%d", n) || r.ContentLength != 0 || r.URL.RawQuery != "" {
								t.Error("wrong probe")
							}
							if n == 1 && tc.probe != 200 {
								w.WriteHeader(tc.probe)
								return
							}
							identity.Config.Handler.ServeHTTP(w, r)
						case "POST " + path:
							posts.Add(1)
							if tc.post == 0 || r.Header.Get("Authorization") != bearer {
								t.Error("unverified POST")
								w.WriteHeader(401)
								return
							}
							w.WriteHeader(tc.post)
							if tc.post == 200 {
								json.NewEncoder(w).Encode(result)
							}
						default:
							t.Error("unexpected request")
							w.WriteHeader(404)
						}
					}))
					defer server.Close()
					source, err := NewOAuthServiceTokenSource(server.URL, "addp-"+owner, testServiceClientSecret, nil)
					if err != nil {
						t.Fatal(err)
					}
					for _, tenant := range []uint{3, 4} {
						if _, e := source.Token(t.Context(), tenant); e != nil {
							t.Fatal(e)
						}
					}
					c := NewSystemServiceClient(server.URL, source, nil).WithTenantID(3)
					switch owner {
					case "develop":
						_, err = c.CheckDevelopFileSourceAccess(t.Context(), file, developFileClientAccessRequest(file))
					case "manager":
						_, err = c.CheckManagerProfileAccess(t.Context(), "9", profileClientRequest(t))
					case "transfer":
						_, err = c.ResolveExecutionSubjectRoles(t.Context(), auth, owner, ExecutionSubjectRolesRequest{ExecutionID: auth.ExecutionID, Attempt: 2, LeaseToken: profileClientLease})
					}
					if _, e := source.Token(t.Context(), 4); e != nil {
						t.Fatal(e)
					}
					if (err == nil) != (tc.post == 200) || issues.Load() != tc.wantIssues || other.Load() != 1 || probes.Load() != tc.wantGET || posts.Load() != tc.wantPOST {
						t.Fatalf("err=%v issues=%d other=%d probes=%d posts=%d", err, issues.Load(), other.Load(), probes.Load(), posts.Load())
					}
					if tc.issuer == 429 {
						var failure *ServiceTokenError
						if !errors.As(err, &failure) || failure.StatusCode != 429 {
							t.Error("lost issuer throttle")
						}
					}
					if tc.probe == 429 || tc.post == 429 || tc.probe == 503 || tc.probe == 403 {
						status, ok := SystemAPIStatusCode(err)
						expected := tc.probe
						if tc.post == 429 {
							expected = tc.post
						}
						if !ok || status != expected {
							t.Errorf("lost rejection status %d", expected)
						}
						if _, e := source.Token(t.Context(), 3); e != nil || issues.Load() != 1 {
							t.Error("evicted an unchallenged token")
						}
					}
					if tc.post == 401 {
						if _, e := source.Token(t.Context(), 3); e != nil || issues.Load() != 2 {
							t.Fatal("rejected POST token still cached")
						}
					}
				})
			}
		})
	}
}
