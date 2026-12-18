package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestTenantServiceGETRejectsInvalidContextOrUnchangedCredential(t *testing.T) {
	var reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer test-token" || r.URL.RequestURI() != "/items?page=2" {
			t.Error("unexpected GET")
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	tokens := &collectionTokenProbe{}
	c := NewSystemServiceClient(server.URL, tokens, nil).WithTenantID(7)
	target := server.URL + "/items?page=2"
	for _, tenant := range []uint{0, 8} {
		if _, err := c.GetTenantService(t.Context(), server.Client(), tenant, target); err == nil {
			t.Fatal("invalid tenant accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.GetTenantService(ctx, server.Client(), 7, target); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation ignored")
	}
	if tokens.calls != 0 || reads.Load() != 0 {
		t.Fatal("invalid request reached token issuer or owner")
	}
	if _, err := c.GetTenantService(t.Context(), server.Client(), 7, target); err == nil || tokens.calls != 2 || tokens.invalidations != 1 || reads.Load() != 1 {
		t.Fatalf("same credential reused: err=%v calls=%d invalidations=%d reads=%d", err, tokens.calls, tokens.invalidations, reads.Load())
	}
}

func TestTenantServiceGETDoesNotEvictConcurrentReplacement(t *testing.T) {
	var issued, reads atomic.Int32
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/system/oauth/token" {
			if r.PostFormValue("tenant_id") != "7" {
				t.Error("unexpected tenant")
			}
			n := issued.Add(1)
			if n == 1 {
				w.Write([]byte(`{"access_token":"addp_at_old","token_type":"Bearer","expires_in":300}`))
				return
			}
			w.Write([]byte(`{"access_token":"addp_at_new","token_type":"Bearer","expires_in":300}`))
			return
		}
		t.Error("unexpected token endpoint")
	}))
	defer issuer.Close()
	source, err := NewOAuthServiceTokenSource(issuer.URL, "addp-orchestrator", testServiceClientSecret, issuer.Client())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reads.Add(1) == 1 {
			// Another request already replaced the credential before this late 401 arrives.
			source.InvalidateToken(7, "addp_at_old")
			if _, err := source.Token(r.Context(), 7); err != nil {
				t.Error(err)
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Authorization") != "Bearer addp_at_new" {
			t.Error("wrong replacement")
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	resp, err := GetTenantService(t.Context(), server.Client(), source, 7, server.URL+"/items")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 403 || issued.Load() != 2 || reads.Load() != 2 {
		t.Fatalf("status=%d issues=%d reads=%d", resp.StatusCode, issued.Load(), reads.Load())
	}
}

func TestTenantServiceGETPreservesIssuerStatusWithoutExposingDetail(t *testing.T) {
	source := ServiceTokenProviderFunc(func(context.Context, uint) (string, error) {
		return "", &ServiceTokenError{StatusCode: 429, Code: "private-issuer-detail"}
	})
	_, err := GetTenantService(t.Context(), http.DefaultClient, source, 7, "https://owner.invalid/items")
	var status *ServiceTokenError
	if !errors.As(err, &status) || status.StatusCode != 429 || err.Error() != "tenant service credential unavailable" {
		t.Fatal("issuer rejection was exposed or lost")
	}
}
