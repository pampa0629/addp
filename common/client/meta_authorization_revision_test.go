package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAuthorizationBasisRevisionUsesBoundedUncachedSystemOwner(t *testing.T) {
	for _, body := range []string{
		`{"schema_version":"addp.authorization_basis_revision/v1","generation":"03c40e08-fcbf-468c-932e-d54da85ca8e7","version":"3"}`,
		`{"schema_version":"addp.authorization_basis_revision/v1","generation":"03c40e08-fcbf-468c-932e-d54da85ca8e7","version":"3","ids":[]}`,
		`{"schema_version":"addp.authorization_basis_revision/v1","generation":"03c40e08-fcbf-468c-932e-d54da85ca8e7","version":"03"}`,
	} {
		t.Run(body, func(t *testing.T) {
			calls := 0
			owner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1/meta/runtime/data-items/authorization-facts/revision" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer current-system" || r.Header.Get("X-Tenant-ID") != "" {
					t.Error("wrong owner transport")
				}
				fmt.Fprint(w, body)
			}))
			defer owner.Close()
			tokens := ServiceTokenProviderFunc(func(_ context.Context, tenant uint) (string, error) {
				if tenant != 7 {
					t.Error("wrong Tenant")
				}
				return "current-system", nil
			})
			c := NewMetaClient(owner.URL, tokens)
			for i := 0; i < 2; i++ {
				got, err := c.ReadAuthorizationBasisRevision(t.Context(), 7)
				if body == `{"schema_version":"addp.authorization_basis_revision/v1","generation":"03c40e08-fcbf-468c-932e-d54da85ca8e7","version":"3"}` {
					if err != nil || got.Version != "3" {
						t.Fatal(got, err)
					}
				} else if err == nil {
					t.Fatal("accepted invalid revision")
				}
			}
			if calls != 2 {
				t.Fatal("revision was cached or retried")
			}
		})
	}
}

func TestAuthorizationBasisRevisionEvictsRejectedTokenWithoutReplay(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			issued, reads := 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/system/oauth/token" {
					issued++
					fmt.Fprintf(w, `{"access_token":"addp_at_test%d","token_type":"Bearer","expires_in":300}`, issued)
					return
				}
				reads++
				if reads == 1 {
					w.WriteHeader(status)
					return
				}
				want := "Bearer addp_at_test1"
				if status == http.StatusUnauthorized {
					want = "Bearer addp_at_test2"
				}
				if r.Header.Get("Authorization") != want {
					t.Error("unexpected credential on second explicit read")
				}
				fmt.Fprint(w, `{"schema_version":"addp.authorization_basis_revision/v1","generation":"03c40e08-fcbf-468c-932e-d54da85ca8e7","version":"3"}`)
			}))
			defer server.Close()
			source, err := NewOAuthServiceTokenSource(server.URL, "system", strings.Repeat("x", 32), server.Client())
			if err != nil {
				t.Fatal(err)
			}
			c := NewMetaClient(server.URL, source)
			_, err = c.ReadAuthorizationBasisRevision(t.Context(), 7)
			var failure *TenantAPIError
			if !errors.As(err, &failure) || failure.StatusCode != status || issued != 1 || reads != 1 {
				t.Fatalf("first request: err=%v issued=%d reads=%d", err, issued, reads)
			}
			if _, err := c.ReadAuthorizationBasisRevision(t.Context(), 7); err != nil || reads != 2 {
				t.Fatalf("second request: err=%v reads=%d", err, reads)
			}
		})
	}
}
