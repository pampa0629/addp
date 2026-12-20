package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/models"
)

// An assignment in another tenant advances the service principal version while
// the local token for tenant 7 is still fresh. Exercise the persisted step, not
// just the transport, including the race between contract read and dispatch.
func TestExecutionAfterOtherTenantAssignment(t *testing.T) {
	for _, tc := range []struct {
		name                                             string
		detail, dispatch, poll, exchange                 int
		wantExchanges, wantDetails, wantPosts, wantPolls int32
		failure                                          string
	}{
		{"unchanged", 200, 202, 200, 200, 1, 1, 1, 1, ""},
		{"before contract", 401, 202, 200, 200, 2, 2, 1, 1, ""},
		{"before observation", 200, 202, 401, 200, 2, 1, 1, 2, ""},
		{"issuer limited", 401, 202, 200, 429, 2, 1, 0, 0, "contract_unavailable"},
		{"issuer revoked", 401, 202, 200, 401, 2, 1, 0, 0, "contract_unavailable"},
		{"read revoked", 403, 202, 200, 200, 1, 1, 0, 0, "contract_unavailable"},
		{"read limited", 429, 202, 200, 200, 1, 1, 0, 0, "contract_unavailable"},
		{"dispatch stale", 200, 401, 200, 200, 1, 1, 1, 0, "dispatch_denied"},
		{"dispatch revoked", 200, 403, 200, 200, 1, 1, 1, 0, "dispatch_denied"},
		{"dispatch limited", 200, 429, 200, 200, 1, 1, 1, 0, "dispatch_rejected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var issued, details, posts, polls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "POST" && r.URL.Path == "/api/v1/system/oauth/token" {
					if r.PostFormValue("tenant_id") != "7" {
						t.Error("wrong token tenant")
					}
					n := issued.Add(1)
					if n > 1 && tc.exchange != 200 {
						w.WriteHeader(tc.exchange)
						return
					}
					fmt.Fprintf(w, `{"access_token":"addp_at_7_%d","token_type":"Bearer","expires_in":300}`, n)
					return
				}
				if r.Header.Get("Authorization") != fmt.Sprintf("Bearer addp_at_7_%d", issued.Load()) || r.Header.Get("X-Tenant-ID") != "" {
					t.Error("unexpected tenant credential")
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /tasks/check/41":
					if details.Add(1) == 1 && tc.detail != 200 {
						w.WriteHeader(tc.detail)
						return
					}
					fmt.Fprintf(w, `{"id":41,"task_type":"check","execution_contract":%s}`, executionContractJSON(`{"type":"object","additionalProperties":false,"properties":{}}`))
				case "POST /tasks/check/41/execute":
					posts.Add(1)
					w.WriteHeader(tc.dispatch)
					fmt.Fprint(w, `{"execution_id":"child"}`)
				case "GET /executions/child":
					if polls.Add(1) == 1 && tc.poll != 200 {
						w.WriteHeader(tc.poll)
						return
					}
					fmt.Fprint(w, `{"execution_id":"child","status":"success"}`)
				default:
					t.Error("unexpected provider request")
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			source, err := client.NewOAuthServiceTokenSource(server.URL, "addp-orchestrator", strings.Repeat("x", 32), nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = source.Token(t.Context(), 7); err != nil {
				t.Fatal(err)
			}
			resolver := NewTaskProviderResolver(client.NewSystemServiceClient(server.URL, source, nil))
			resolver.loadProvider = func(context.Context, string) (*models.TaskProvider, error) {
				return &models.TaskProvider{ModuleName: "quality", Available: true, Enabled: true, Backends: taskProviderBackendsForTest(server.URL), TaskProviderDeclaration: models.TaskProviderDeclaration{
					TaskDetailEndpoint: "/tasks/{task_type}/{id}", TaskExecuteEndpoint: "/tasks/{task_type}/{id}/execute", TaskStatusEndpoint: "/executions/{execution_id}", Capabilities: capabilityJSONForTest("check", false),
				}}, nil
			}
			s, item, lease := reliabilityFixture(t, testSteps())
			ex := NewExecutor(s, resolver, source)
			for i := 0; i < 3; i++ {
				if err := ex.Advance(t.Context(), lease); err != nil {
					t.Fatal(err)
				}
				if tc.failure != "" {
					break
				}
			}
			got, err := s.GetExecution(t.Context(), uint(item.ID), 7)
			if err != nil {
				t.Fatal(err)
			}
			if tc.failure == "" && got.Status != "success" || tc.failure != "" && (got.Status != "failed" || got.ErrorDetails["code"] != "orchestrator.execution."+tc.failure) {
				t.Errorf("status=%s reason=%v", got.Status, got.ErrorDetails["code"])
			}
			if issued.Load() != tc.wantExchanges || details.Load() != tc.wantDetails || posts.Load() != tc.wantPosts || polls.Load() != tc.wantPolls {
				t.Fatalf("exchanges=%d details=%d posts=%d polls=%d", issued.Load(), details.Load(), posts.Load(), polls.Load())
			}
			if tc.dispatch == 401 {
				// The rejection can clear the cache but may not trigger another POST.
				if _, err := source.Token(t.Context(), 7); err != nil || issued.Load() != 2 || posts.Load() != 1 {
					t.Fatal("rejected dispatch credential was retained or POST repeated")
				}
			}
		})
	}
}
