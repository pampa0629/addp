package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testServiceClientSecret = "0123456789abcdef0123456789abcdef"

func TestOAuthServiceTokenSourceUsesClientCredentialsAndCachesByTenant(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	requestsByTenant := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/system/oauth/token" {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		clientID, secret, ok := r.BasicAuth()
		if !ok || clientID != "addp-manager" || secret != testServiceClientSecret {
			t.Fatalf("basic auth = client:%q secret-match:%t ok:%t", clientID, secret == testServiceClientSecret, ok)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		if r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("audience") != "addp.api" || r.Form.Get("scope") != "addp.api" {
			t.Fatalf("oauth form = %#v", r.Form)
		}
		tenantID := r.Form.Get("tenant_id")
		mu.Lock()
		requestsByTenant[tenantID]++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "addp_at_tenant_" + tenantID,
			"token_type":   "bearer",
			"expires_in":   300,
			"scope":        "addp.api",
		})
	}))
	defer server.Close()

	source, err := NewOAuthServiceTokenSource(server.URL, "addp-manager", testServiceClientSecret, server.Client())
	if err != nil {
		t.Fatalf("NewOAuthServiceTokenSource() error = %v", err)
	}
	for _, tenantID := range []uint{7, 7, 11, 11} {
		got, err := source.Token(context.Background(), tenantID)
		if err != nil {
			t.Fatalf("Token(%d) error = %v", tenantID, err)
		}
		if want := fmt.Sprintf("addp_at_tenant_%d", tenantID); got != want {
			t.Fatalf("Token(%d) = %q, want %q", tenantID, got, want)
		}
	}
	if requestsByTenant["7"] != 1 || requestsByTenant["11"] != 1 || len(requestsByTenant) != 2 {
		t.Fatalf("token requests by tenant = %#v", requestsByTenant)
	}
}

func TestOAuthServiceTokenSourceUsesExplicitPlatformContextAndCachesSeparately(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	requests := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		contextKey := r.Form.Get("context_type") + ":" + r.Form.Get("tenant_id")
		mu.Lock()
		requests[contextKey]++
		mu.Unlock()
		if r.Form.Get("context_type") == "platform" && r.Form.Get("tenant_id") != "" {
			t.Fatal("platform token request included tenant_id")
		}
		_, _ = w.Write([]byte(`{"access_token":"addp_at_service_token","token_type":"bearer","expires_in":300,"scope":"addp.api"}`))
	}))
	defer server.Close()

	source, err := NewOAuthServiceTokenSource(server.URL, "addp-meta", testServiceClientSecret, server.Client())
	if err != nil {
		t.Fatalf("NewOAuthServiceTokenSource() error = %v", err)
	}
	if _, err := source.PlatformToken(context.Background()); err != nil {
		t.Fatalf("PlatformToken() error = %v", err)
	}
	if _, err := source.PlatformToken(context.Background()); err != nil {
		t.Fatalf("cached PlatformToken() error = %v", err)
	}
	if _, err := source.Token(context.Background(), 7); err != nil {
		t.Fatalf("Token(7) error = %v", err)
	}
	if requests["platform:"] != 1 || requests[":7"] != 1 || len(requests) != 2 {
		t.Fatalf("token requests = %#v", requests)
	}
}

func TestOAuthServiceTokenSourceInvalidatesOnlyTheRejectedCachedToken(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	tokenRequests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tokenRequests++
		sequence := tokenRequests
		mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"access_token":"addp_at_token_%d","token_type":"bearer","expires_in":300,"scope":"addp.api"}`, sequence)
	}))
	defer server.Close()

	source, err := NewOAuthServiceTokenSource(server.URL, "addp-manager", testServiceClientSecret, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	first, err := source.Token(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	source.InvalidateToken(7, "addp_at_an_older_token")
	stillCached, err := source.Token(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if stillCached != first || tokenRequests != 1 {
		t.Fatalf("non-matching invalidation evicted token: token=%q requests=%d", stillCached, tokenRequests)
	}
	source.InvalidateToken(7, first)
	refreshed, err := source.Token(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed == first || tokenRequests != 2 {
		t.Fatalf("matching invalidation did not refresh token: first=%q refreshed=%q requests=%d", first, refreshed, tokenRequests)
	}
}

func TestMetaClientWithServiceTokenSendsOnlyBearerToMeta(t *testing.T) {
	t.Parallel()

	systemServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse token form: %v", err)
		}
		if got := r.Form.Get("tenant_id"); got != "7" {
			t.Fatalf("token tenant_id = %q, want 7", got)
		}
		_, _ = w.Write([]byte(`{"access_token":"addp_at_service_token","token_type":"bearer","expires_in":300,"scope":"addp.api"}`))
	}))
	defer systemServer.Close()

	metaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer addp_at_service_token" {
			t.Fatalf("Authorization = %q", got)
		}
		if r.Header.Get("X-Internal-API-Key") != "" || r.Header.Get("X-Tenant-ID") != "" {
			t.Fatal("Meta request must not send legacy internal authentication headers")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 12})
	}))
	defer metaServer.Close()

	source, err := NewOAuthServiceTokenSource(systemServer.URL, "addp-manager", testServiceClientSecret, systemServer.Client())
	if err != nil {
		t.Fatalf("NewOAuthServiceTokenSource() error = %v", err)
	}
	metaClient := NewMetaClient(metaServer.URL, source).WithTenantID(7)
	if _, err := metaClient.GetItemByID(context.Background(), 12); err != nil {
		t.Fatalf("GetItemByID() error = %v", err)
	}
}

func TestMetaClientRefreshesRejectedServiceTokenOnce(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	tokenRequests := 0
	metaRequests := 0
	systemServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tokenRequests++
		sequence := tokenRequests
		mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"access_token":"addp_at_service_%d","token_type":"bearer","expires_in":300,"scope":"addp.api"}`, sequence)
	}))
	defer systemServer.Close()

	metaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		metaRequests++
		mu.Unlock()
		switch r.Header.Get("Authorization") {
		case "Bearer addp_at_service_1":
			http.Error(w, "authorization version changed", http.StatusUnauthorized)
		case "Bearer addp_at_service_2":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 12})
		default:
			t.Fatalf("Authorization = %q", r.Header.Get("Authorization"))
		}
	}))
	defer metaServer.Close()

	source, err := NewOAuthServiceTokenSource(systemServer.URL, "addp-manager", testServiceClientSecret, systemServer.Client())
	if err != nil {
		t.Fatal(err)
	}
	metaClient := NewMetaClient(metaServer.URL, source).WithTenantID(7)
	item, err := metaClient.GetItemByID(context.Background(), 12)
	if err != nil {
		t.Fatalf("GetItemByID() error = %v", err)
	}
	if item.ID != 12 || tokenRequests != 2 || metaRequests != 2 {
		t.Fatalf("item=%#v token requests=%d Meta requests=%d", item, tokenRequests, metaRequests)
	}
}

func TestMetaClientReplaysRequestBodyAfterServiceTokenRefresh(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	tokenRequests := 0
	requestBodies := make([]string, 0, 2)
	systemServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tokenRequests++
		sequence := tokenRequests
		mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"access_token":"addp_at_service_%d","token_type":"bearer","expires_in":300,"scope":"addp.api"}`, sequence)
	}))
	defer systemServer.Close()

	metaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		requestBodies = append(requestBodies, string(body))
		sequence := len(requestBodies)
		mu.Unlock()
		if sequence == 1 {
			http.Error(w, "authorization version changed", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed"})
	}))
	defer metaServer.Close()

	source, err := NewOAuthServiceTokenSource(systemServer.URL, "addp-manager", testServiceClientSecret, systemServer.Client())
	if err != nil {
		t.Fatal(err)
	}
	metaClient := NewMetaClient(metaServer.URL, source).WithTenantID(7)
	result, err := metaClient.CreateManualScanRun(context.Background(), MetaScanOptions{EngineID: 5, Force: true})
	if err != nil {
		t.Fatalf("CreateManualScanRun() error = %v", err)
	}
	if result.Status != "completed" || len(requestBodies) != 2 || requestBodies[0] == "" || requestBodies[0] != requestBodies[1] {
		t.Fatalf("result=%#v request bodies=%q", result, requestBodies)
	}
}

func TestOAuthServiceTokenSourceRejectsErrorWithoutLeakingSecret(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "invalid client "+testServiceClientSecret, http.StatusUnauthorized)
	}))
	defer server.Close()

	source, err := NewOAuthServiceTokenSource(server.URL, "addp-manager", testServiceClientSecret, server.Client())
	if err != nil {
		t.Fatalf("NewOAuthServiceTokenSource() error = %v", err)
	}
	_, err = source.Token(context.Background(), 7)
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("Token() error = %v", err)
	}
	if strings.Contains(err.Error(), testServiceClientSecret) {
		t.Fatal("Token() error leaked the client secret")
	}
}

func TestOAuthServiceTokenSourceReportsSafeOAuthErrorCode(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"tenant membership is missing","error_code":"invalid_grant"}`))
	}))
	defer server.Close()

	source, err := NewOAuthServiceTokenSource(server.URL, "addp-model", testServiceClientSecret, server.Client())
	if err != nil {
		t.Fatalf("NewOAuthServiceTokenSource() error = %v", err)
	}
	_, err = source.Token(context.Background(), 1)
	if err == nil || !strings.Contains(err.Error(), "HTTP 400: invalid_grant") {
		t.Fatalf("Token() error = %v", err)
	}
	if strings.Contains(err.Error(), "tenant membership is missing") {
		t.Fatal("Token() error exposed upstream error description")
	}
}

func TestOAuthServiceTokenSourceClassifiesMalformedSuccessResponseAsRetryableWithoutLeakingBody(t *testing.T) {
	t.Parallel()

	const malformedBody = `{"access_token":"addp_at_sensitive_token"`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(malformedBody))
	}))
	defer server.Close()

	source, err := NewOAuthServiceTokenSource(server.URL, "addp-manager", testServiceClientSecret, server.Client())
	if err != nil {
		t.Fatalf("NewOAuthServiceTokenSource() error = %v", err)
	}
	_, err = source.PlatformToken(context.Background())
	var tokenError *ServiceTokenError
	if !errors.As(err, &tokenError) {
		t.Fatalf("PlatformToken() error type = %T, want *ServiceTokenError", err)
	}
	if tokenError.Code != "service_token_response_malformed" || !tokenError.Retryable ||
		tokenError.ResponseReason != "json_decode_failed" ||
		tokenError.ResponseContentType != "application/json; charset=utf-8" ||
		tokenError.ResponseBodyBytes != len(malformedBody) {
		t.Fatalf("ServiceTokenError = %#v", tokenError)
	}
	if strings.Contains(err.Error(), "addp_at_sensitive_token") {
		t.Fatal("PlatformToken() error leaked the token response body")
	}
}

func TestOAuthServiceTokenSourceClassifiesSemanticSuccessResponseAsDeterministic(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		body   string
		reason string
	}{
		{name: "missing access token", body: `{"token_type":"bearer","expires_in":300,"scope":"addp.api"}`, reason: "access_token"},
		{name: "unexpected field", body: `{"access_token":"addp_at_valid","token_type":"bearer","expires_in":300,"scope":"addp.api","refresh_token":"addp_rt_sensitive"}`, reason: "unexpected_fields"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()

			source, err := NewOAuthServiceTokenSource(server.URL, "addp-manager", testServiceClientSecret, server.Client())
			if err != nil {
				t.Fatalf("NewOAuthServiceTokenSource() error = %v", err)
			}
			_, err = source.PlatformToken(context.Background())
			var tokenError *ServiceTokenError
			if !errors.As(err, &tokenError) {
				t.Fatalf("PlatformToken() error type = %T, want *ServiceTokenError", err)
			}
			if tokenError.Code != "service_token_response_invalid" || tokenError.Retryable ||
				tokenError.ResponseReason != test.reason || tokenError.ResponseBodyBytes != len(test.body) {
				t.Fatalf("ServiceTokenError = %#v", tokenError)
			}
			if strings.Contains(err.Error(), "addp_at_") {
				t.Fatal("PlatformToken() error leaked a token value")
			}
		})
	}
}

func TestOAuthServiceTokenSourceRejectsUnexpectedScope(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"addp_at_wrong_scope","token_type":"bearer","expires_in":300,"scope":"openid"}`))
	}))
	defer server.Close()

	source, err := NewOAuthServiceTokenSource(server.URL, "addp-manager", testServiceClientSecret, server.Client())
	if err != nil {
		t.Fatalf("NewOAuthServiceTokenSource() error = %v", err)
	}
	_, err = source.Token(context.Background(), 7)
	var tokenError *ServiceTokenError
	if !errors.As(err, &tokenError) || tokenError.Code != "service_token_response_invalid" ||
		tokenError.ResponseReason != "scope" || tokenError.Retryable {
		t.Fatalf("Token() error = %#v", err)
	}
}

func TestIssuerChecksAuthorizationVersionBeforeReusingServiceToken(t *testing.T) {
	issued := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		issued++
		fmt.Fprintf(w, `{"access_token":"addp_at_test%d","token_type":"Bearer","expires_in":300}`, issued)
	}))
	defer server.Close()
	s, err := NewOAuthServiceTokenSource(server.URL, "addp-system", testServiceClientSecret, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	version := int64(5)
	s.SetAuthorizationVersionReader(func(ctx context.Context, client string) (int64, error) {
		if client != "addp-system" {
			t.Fatal("wrong principal")
		}
		return version, ctx.Err()
	})
	check := func(tenant uint, want string) {
		t.Helper()
		if got, err := s.Token(t.Context(), tenant); err != nil || got != want {
			t.Fatal("unexpected cache selection", err)
		}
	}
	check(2, "addp_at_test1")
	check(2, "addp_at_test1")
	check(3, "addp_at_test2")
	version = 7
	check(2, "addp_at_test3")
	check(3, "addp_at_test4")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if token, err := s.Token(ctx, 3); err == nil || token != "" || issued != 4 {
		t.Fatal("version read failed open")
	}
}

func TestTenantSweepBudgetAndAuthorization(t *testing.T) {
	now := time.Unix(1800000000, 0)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Limit", "60")
		w.Header().Set("X-RateLimit-Remaining", "4")
		w.Header().Set("X-RateLimit-Reset", "1800000059")
		fmt.Fprintf(w, `{"access_token":"addp_at_%d","token_type":"Bearer","expires_in":300}`, calls.Add(1))
	}))
	defer server.Close()
	source, err := NewOAuthServiceTokenSource(server.URL, "addp-manager", testServiceClientSecret, nil)
	if err != nil {
		t.Fatal(err)
	}
	source.now = func() time.Time { return now }
	version := int64(1)
	source.SetAuthorizationVersionReader(func(context.Context, string) (int64, error) { return version, nil })
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	wake := make(chan struct{})
	close(wake)
	sweep := WithTenantSweep(ctx, wake)
	initial, err := source.Token(sweep, 1)
	if err != nil || source.nextSweep.Sub(now) != 20*time.Second {
		t.Fatalf("initial exchange: %v, delay %v", err, source.nextSweep.Sub(now))
	}
	if got, err := source.Token(sweep, 1); err != nil || got != initial {
		t.Fatal("cached tenant was delayed", err)
	}
	if _, err := source.Token(sweep, 2); !errors.Is(err, ErrSweepInterrupted) {
		t.Fatal("pending read must interrupt sweep", err)
	}
	if _, err := source.PlatformToken(sweep); err != nil {
		t.Fatal("platform blocked", err)
	}
	if _, err := source.Token(ctx, 2); err != nil {
		t.Fatal("foreground blocked", err)
	}
	version++
	if _, err := source.Token(sweep, 1); !errors.Is(err, ErrSweepInterrupted) {
		t.Fatal("stale authorization reused", err)
	}
	short, stop := context.WithTimeout(WithTenantSweep(ctx, nil), 20*time.Millisecond)
	defer stop()
	if _, err := source.Token(short, 3); !errors.Is(err, context.DeadlineExceeded) || calls.Load() != 3 {
		t.Fatalf("cancelled sweep: %v, calls %d", err, calls.Load())
	}
	now = now.Add(20 * time.Second)
	if got, err := source.Token(sweep, 1); err != nil || got == initial || calls.Load() != 4 {
		t.Fatalf("expected fresh authorization after wait: %v, calls %d", err, calls.Load())
	}
}

func TestTenantSweepExhaustedWindow(t *testing.T) {
	now := time.Unix(1800000000, 0)
	source := OAuthServiceTokenSource{now: func() time.Time { return now }}
	h := http.Header{}
	h.Set("X-RateLimit-Limit", "60")
	h.Set("X-RateLimit-Remaining", "0")
	for _, reset := range []string{"", "invalid", "1799999999", "1800000061"} {
		h.Set("X-RateLimit-Reset", reset)
		source.observeBudget(h, true)
		if !source.nextSweep.IsZero() {
			t.Fatalf("invalid reset %q delayed requests", reset)
		}
	}
	h.Set("X-RateLimit-Reset", "1800000059")
	source.observeBudget(h, true)
	if source.nextSweep.Sub(now) != time.Minute {
		t.Fatal("must wait for the next window")
	}
}

func TestTenantSweepDoesNotSpendSpareCapacityDuringForegroundBurst(t *testing.T) {
	now := time.Unix(1800000000, 0)
	source := OAuthServiceTokenSource{now: func() time.Time { return now }}
	h := http.Header{}
	h.Set("X-RateLimit-Limit", "60")
	h.Set("X-RateLimit-Remaining", "30")
	h.Set("X-RateLimit-Reset", "1800000009")
	source.observeBudget(h, true)
	if source.nextSweep.Sub(now) != time.Second {
		t.Fatal("scan must not burst before reset")
	}
	for range 3 {
		source.observeBudget(h, false)
		now = now.Add(2500 * time.Millisecond)
		if !source.nextSweep.After(now) {
			t.Fatal("scan consumed capacity between foreground calls")
		}
	}
	now = now.Add(time.Second)
	if source.nextSweep.After(now) {
		t.Fatal("scan did not resume after foreground burst")
	}
}

func TestServiceTokenRenewalPhases(t *testing.T) {
	for _, ttl := range []int{30, 120, 239, 240, 299, 300} {
		t.Run(fmt.Sprint(ttl), func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"access_token":"addp_at_%d","token_type":"Bearer","expires_in":%d}`, requests.Add(1), ttl)
			}))
			defer server.Close()
			source, err := NewOAuthServiceTokenSource(server.URL, "test", testServiceClientSecret, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			start := time.Unix(1800000000, 0).UTC()
			now := start
			source.now = func() time.Time { return now }
			for _, key := range []string{"platform", "tenant:1"} {
				now = start
				get := func() string {
					var value string
					var err error
					if key == "platform" {
						value, err = source.PlatformToken(t.Context())
					} else {
						value, err = source.Token(t.Context(), 1)
					}
					if err != nil {
						t.Fatal(err)
					}
					return value
				}
				first := get()
				deadline := source.cache[key].refreshAt
				period := time.Duration(ttl-30) * time.Second
				early := start.Add(period).Sub(deadline)
				if ttl < 240 && early != 0 || ttl >= 240 && (key == "platform" && (early < 0 || early >= 15*time.Second) || key != "platform" && (early < 45*time.Second || early >= 75*time.Second)) {
					t.Fatalf("%s first renewal advanced by %s", key, early)
				}
				if deadline.After(start) {
					now = deadline.Add(-time.Nanosecond)
					if get() != first {
						t.Fatal("renewed before deadline")
					}
				}
				now = deadline
				if get() == first || !source.cache[key].refreshAt.Equal(now.Add(period)) {
					t.Fatal("renewal did not return to normal cadence")
				}
			}
		})
	}
}

func TestServiceTokenCacheIndependentOfSlowIssuance(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if r.FormValue("tenant_id") == "2" {
			close(started)
			<-release
		}
		fmt.Fprintf(w, `{"access_token":"addp_at_test%d","token_type":"Bearer","expires_in":300}`, n)
	}))
	defer server.Close()
	var once sync.Once
	releaseIssue := func() { once.Do(func() { close(release) }) }
	defer releaseIssue()
	source, err := NewOAuthServiceTokenSource(server.URL, "addp-system", testServiceClientSecret, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	initial, err := source.Token(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	platform, err := source.PlatformToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := source.Token(t.Context(), 2); done <- err }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("expected blocked issuance: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("issuance never started")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	waiting := make(chan error, 1)
	go func() { _, err := source.Token(ctx, 2); waiting <- err }()
	hit := make(chan bool, 1)
	start := time.Now()
	go func() {
		tenant, e := source.Token(t.Context(), 1)
		p, pe := source.PlatformToken(t.Context())
		hit <- e == nil && pe == nil && tenant == initial && p == platform
	}()
	select {
	case ok := <-hit:
		if !ok {
			t.Fatal("cached credentials changed")
		}
	case <-time.After(time.Second):
		t.Fatal("cache hit blocked behind unrelated tenant exchange")
	}
	t.Logf("tenant and platform cache hits completed in %s with issuance blocked", time.Since(start))
	cancel()
	select {
	case e := <-waiting:
		if !errors.Is(e, context.Canceled) {
			t.Fatalf("canceled waiter returned %v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter did not honor cancellation")
	}
	releaseIssue()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatalf("unexpected exchanges: %d", calls.Load())
	}
}

// The first Done call on a follower is its cancellable wait on the pending exchange.
// Synchronize the test on that wait rather than a scheduler delay.
type tokenWaitContext struct {
	context.Context
	joined chan struct{}
	once   sync.Once
}

func (c *tokenWaitContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.joined) })
	return c.Context.Done()
}

func TestServiceTokenOverlappingRefresh(t *testing.T) {
	for _, scenario := range []string{"expired", "invalidated", "limited", "version_changed", "revoked", "leader_canceled"} {
		t.Run(scenario, func(t *testing.T) {
			var calls atomic.Int32
			var version atomic.Int64
			version.Store(1)
			entered, release := make(chan struct{}), make(chan struct{})
			var unblock sync.Once
			resume := func() { unblock.Do(func() { close(release) }) }
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				if n == 2 {
					close(entered)
					<-release
					if scenario == "limited" {
						http.Error(w, `{"error":"temporarily_unavailable"}`, 429)
						return
					}
				}
				fmt.Fprintf(w, `{"access_token":"addp_at_round%d","token_type":"Bearer","expires_in":300}`, n)
			}))
			defer server.Close()
			defer resume()
			s, err := NewOAuthServiceTokenSource(server.URL, "addp-system", testServiceClientSecret, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			s.SetAuthorizationVersionReader(func(context.Context, string) (int64, error) { return version.Load(), nil })
			first, err := s.Token(t.Context(), 7)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "expired" {
				now := s.cache["tenant:7"].refreshAt
				s.now = func() time.Time { return now }
			} else {
				s.InvalidateToken(7, first)
			}
			type result struct {
				token string
				err   error
			}
			get := func(ctx context.Context, out chan result) { v, e := s.Token(ctx, 7); out <- result{v, e} }
			leader := make(chan result, 1)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			go get(ctx, leader)
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("no new exchange")
			}
			const count = 16
			followers := make(chan result, count)
			for range count {
				waiter := &tokenWaitContext{Context: t.Context(), joined: make(chan struct{})}
				go get(waiter, followers)
				select {
				case <-waiter.joined:
				case <-time.After(3 * time.Second):
					t.Fatal("waiter did not join exchange")
				}
			}
			wantCalls := int32(2)
			switch scenario {
			case "revoked":
				version.Store(0)
			case "version_changed":
				version.Store(2)
				wantCalls = 3
			case "leader_canceled":
				cancel()
				wantCalls = 3
			}
			resume()
			primary := <-leader
			if scenario == "leader_canceled" && (primary.err == nil || primary.token != "") {
				t.Fatal("canceled leader returned a token")
			}
			if scenario != "limited" && scenario != "leader_canceled" && (primary.err != nil || primary.token != "addp_at_round2") {
				t.Fatal("leader did not complete")
			}
			for range count {
				r := <-followers
				switch scenario {
				case "revoked":
					if r.err == nil || r.token != "" {
						t.Fatal("revoked waiter reused token")
					}
				case "limited":
					var limited *ServiceTokenError
					if !errors.As(r.err, &limited) || limited.StatusCode != 429 || r.token != "" {
						t.Fatal("rate limit not propagated")
					}
				default:
					if r.err != nil || r.token != fmt.Sprintf("addp_at_round%d", wantCalls) {
						t.Fatal("waiter used wrong token")
					}
				}
			}
			if calls.Load() != wantCalls {
				t.Fatalf("exchanges %d want %d", calls.Load(), wantCalls)
			}
		})
	}
}

func TestServiceTokenCancellationBeforePublication(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	client := &http.Client{Transport: executionReadTransport(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		calls++
		body := fmt.Sprintf(`{"access_token":"addp_at_round%d","token_type":"Bearer","expires_in":300}`, calls)
		if calls == 1 {
			// A buffered success can still arrive after the caller has canceled.
			cancel()
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	s, err := NewOAuthServiceTokenSource("https://system.invalid", "addp-system", testServiceClientSecret, client)
	if err != nil {
		t.Fatal(err)
	}
	cachedCtx, cancelCached := context.WithCancel(t.Context())
	defer cancelCached()
	s.SetAuthorizationVersionReader(func(ctx context.Context, _ string) (int64, error) {
		if ctx == cachedCtx {
			cancelCached()
		}
		return 1, nil
	})
	if token, err := s.Token(ctx, 7); token != "" || !errors.Is(err, context.Canceled) {
		t.Error("canceled exchange did not return cancellation and an empty token")
	}
	if token, err := s.Token(t.Context(), 7); err != nil || token != "addp_at_round2" || calls != 2 {
		t.Errorf("live caller did not obtain a fresh token, exchanges=%d", calls)
	}

	if _, err := s.PlatformToken(t.Context()); err != nil {
		t.Fatal(err)
	}
	if token, err := s.PlatformToken(cachedCtx); token != "" || !errors.Is(err, context.Canceled) || calls != 3 {
		t.Error("canceled cache hit returned a token")
	}
}
