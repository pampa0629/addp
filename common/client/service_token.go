package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/addp/common/httptrace"
)

type ServiceTokenProvider interface {
	Token(ctx context.Context, tenantID uint) (string, error)
}

type PlatformServiceTokenProvider interface {
	PlatformToken(ctx context.Context) (string, error)
}

type ServiceTokenError struct {
	Code                string
	StatusCode          int
	Retryable           bool
	ResponseReason      string
	ResponseContentType string
	ResponseBodyBytes   int
}

func (e *ServiceTokenError) Error() string {
	detail := e.Code
	if e.ResponseReason != "" {
		detail += ": " + e.ResponseReason
	}
	if e.StatusCode > 0 {
		return fmt.Sprintf("service token endpoint returned HTTP %d: %s", e.StatusCode, detail)
	}
	return detail
}

// ServiceTokenInvalidator removes a rejected tenant token from a provider's
// cache. The rejected token is part of the contract so concurrent callers do
// not evict a newer token obtained by another request.
type ServiceTokenInvalidator interface {
	InvalidateToken(tenantID uint, rejectedToken string)
}

// PlatformServiceTokenInvalidator is the platform-context counterpart of
// ServiceTokenInvalidator.
type PlatformServiceTokenInvalidator interface {
	InvalidatePlatformToken(rejectedToken string)
}

type ServiceTokenProviderFunc func(ctx context.Context, tenantID uint) (string, error)

func (f ServiceTokenProviderFunc) Token(ctx context.Context, tenantID uint) (string, error) {
	return f(ctx, tenantID)
}

type OAuthServiceTokenSource struct {
	tokenURL             string
	clientID             string
	clientSecret         string
	httpClient           *http.Client
	mu                   sync.Mutex
	nextSweep            time.Time
	pending              *serviceTokenExchange
	cache                map[string]cachedServiceToken
	now                  func() time.Time
	authorizationVersion func(context.Context, string) (int64, error)
}

// Preserve the per-client issuance budget without holding the cache lock
// across HTTP. Waiters revalidate the cache instead of receiving a raw token.
type serviceTokenExchange struct {
	key     string
	version int64
	done    chan struct{}
	err     error
}

type cachedServiceToken struct {
	value     string
	refreshAt time.Time
	version   int64
}

type serviceTokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
	Scope       string `json:"scope"`
}

type serviceTokenErrorResponse struct {
	Error            string `json:"error"`
	ErrorCode        string `json:"error_code"`
	ErrorDescription string `json:"error_description"`
}

func NewOAuthServiceTokenSource(systemURL, clientID, clientSecret string, httpClient *http.Client) (*OAuthServiceTokenSource, error) {
	systemURL = strings.TrimRight(strings.TrimSpace(systemURL), "/")
	clientID = strings.TrimSpace(clientID)
	if systemURL == "" || clientID == "" || len(clientSecret) < 32 {
		return nil, errors.New("service token source requires System URL, client ID and a 32-byte client secret")
	}
	parsed, err := url.Parse(systemURL)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, errors.New("service token source System URL must be an absolute HTTP(S) URL")
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &OAuthServiceTokenSource{
		tokenURL: systemURL + "/api/v1/system/oauth/token", clientID: clientID,
		clientSecret: clientSecret, httpClient: httpClient,
		cache: make(map[string]cachedServiceToken), now: time.Now,
	}, nil
}

// SetAuthorizationVersionReader lets the issuer check its local principal
// version before cache reuse. Configure once before sharing the source.
func (s *OAuthServiceTokenSource) SetAuthorizationVersionReader(read func(context.Context, string) (int64, error)) {
	s.authorizationVersion = read
}

func (s *OAuthServiceTokenSource) Token(ctx context.Context, tenantID uint) (string, error) {
	if s == nil || tenantID == 0 {
		return "", errors.New("service token requires a tenant ID")
	}
	return s.token(ctx, "tenant:"+strconv.FormatUint(uint64(tenantID), 10), url.Values{
		"tenant_id": {strconv.FormatUint(uint64(tenantID), 10)},
	})
}

func (s *OAuthServiceTokenSource) PlatformToken(ctx context.Context) (string, error) {
	if s == nil {
		return "", errors.New("service token source is required")
	}
	return s.token(ctx, "platform", url.Values{"context_type": {"platform"}})
}

func (s *OAuthServiceTokenSource) InvalidateToken(tenantID uint, rejectedToken string) {
	if s == nil || tenantID == 0 || rejectedToken == "" {
		return
	}
	s.invalidate("tenant:"+strconv.FormatUint(uint64(tenantID), 10), rejectedToken)
}

func (s *OAuthServiceTokenSource) InvalidatePlatformToken(rejectedToken string) {
	if s == nil || rejectedToken == "" {
		return
	}
	s.invalidate("platform", rejectedToken)
}

func (s *OAuthServiceTokenSource) invalidate(cacheKey, rejectedToken string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cached, exists := s.cache[cacheKey]; exists && cached.value == rejectedToken {
		delete(s.cache, cacheKey)
	}
}

type sweepTokenKey struct{}

// ErrSweepInterrupted tells a single-writer sweep to handle pending reads first.
var ErrSweepInterrupted = errors.New("tenant token wait interrupted by pending read")

// WithTenantSweep paces only new tenant token exchanges in background scans.
// A non-nil wake channel lets the worker yield to an interactive request.
func WithTenantSweep(ctx context.Context, wake <-chan struct{}) context.Context {
	return context.WithValue(ctx, sweepTokenKey{}, wake)
}

func (s *OAuthServiceTokenSource) token(ctx context.Context, cacheKey string, contextValues url.Values) (string, error) {
	wake, sweep := ctx.Value(sweepTokenKey{}).(<-chan struct{})
	sweep = sweep && cacheKey != "platform"
	if !sweep {
		wake = nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		var version int64
		if s.authorizationVersion != nil {
			var err error
			version, err = s.authorizationVersion(ctx, s.clientID)
			if err != nil || version <= 0 {
				return "", errors.New("service authorization version unavailable")
			}
		}
		s.mu.Lock()
		now := s.now().UTC()
		// Version lookup and cache contention can outlive the caller.
		if err := ctx.Err(); err != nil {
			s.mu.Unlock()
			return "", err
		}
		if cached, exists := s.cache[cacheKey]; exists && cached.version == version && cached.refreshAt.After(now) {
			s.mu.Unlock()
			return cached.value, nil
		}
		if pending := s.pending; pending != nil {
			s.mu.Unlock()
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-wake:
				return "", ErrSweepInterrupted
			case <-pending.done:
				if pending.err != nil && pending.key == cacheKey && pending.version == version {
					return "", pending.err
				}
				// Recheck version, invalidation, expiry and budget after every wait.
				continue
			}
		}
		if sweep && s.nextSweep.After(now) {
			delay := s.nextSweep.Sub(now)
			s.mu.Unlock()
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return "", ctx.Err()
			case <-wake:
				timer.Stop()
				return "", ErrSweepInterrupted
			case <-timer.C:
				continue
			}
		}
		pending := &serviceTokenExchange{key: cacheKey, version: version, done: make(chan struct{})}
		s.pending = pending
		s.mu.Unlock()

		token, err := s.exchange(ctx, cacheKey, contextValues, version, now, sweep)
		s.mu.Lock()
		// A canceled leader cannot decide the outcome for a live waiter.
		if ctx.Err() == nil {
			pending.err = err
		}
		s.pending = nil
		close(pending.done)
		s.mu.Unlock()
		return token, err
	}
}

// The issuer reports the end of its minute window truncated to Unix seconds.
// Spread scans over half the remaining budget, leaving room for first reads
// and platform requests. The server still enforces the limit for every call.
func (s *OAuthServiceTokenSource) observeBudget(h http.Header, sweep bool) {
	limit, err := strconv.ParseInt(h.Get("X-RateLimit-Limit"), 10, 32)
	if err != nil || limit <= 0 {
		return
	}
	remaining, err := strconv.ParseInt(h.Get("X-RateLimit-Remaining"), 10, 32)
	if err != nil || remaining < 0 || remaining > limit {
		return
	}
	reset, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64)
	now := s.now()
	if err != nil || reset < now.Unix() || reset > now.Unix()+60 {
		return
	}
	window := time.Unix(reset+1, 0).Sub(now)
	// Even near reset, avoid compressing unused slots into a final burst.
	// A foreground exchange often starts a sequence: first read, existing
	// reader, and registration. Give that sequence priority over scans.
	spacing := time.Minute / time.Duration(limit)
	if !sweep {
		spacing *= 3
	}
	s.nextSweep = now.Add(max(spacing, window/time.Duration(remaining/2+1)))
}

func (s *OAuthServiceTokenSource) exchange(ctx context.Context, cacheKey string, contextValues url.Values, version int64, now time.Time, sweep bool) (string, error) {
	form := url.Values{
		"grant_type": {"client_credentials"},
		"scope":      {"addp.api"},
		"audience":   {"addp.api"},
	}
	for key, values := range contextValues {
		form[key] = append([]string(nil), values...)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("create service token request: %w", err)
	}
	request.SetBasicAuth(s.clientID, s.clientSecret)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := httptrace.Do(s.httpClient, request, s.tokenURL)
	if err != nil {
		return "", &ServiceTokenError{Code: "service_token_unavailable", Retryable: true}
	}
	defer response.Body.Close()
	s.mu.Lock()
	s.observeBudget(response.Header, sweep)
	s.mu.Unlock()
	responseBody, readErr := io.ReadAll(io.LimitReader(response.Body, 8192))
	if readErr != nil {
		return "", &ServiceTokenError{Code: "service_token_unavailable", Retryable: true}
	}
	if response.StatusCode != http.StatusOK {
		code := "service_token_rejected"
		var failure serviceTokenErrorResponse
		if err := json.Unmarshal(responseBody, &failure); err == nil {
			code = strings.TrimSpace(failure.ErrorCode)
			if code == "" {
				code = strings.TrimSpace(failure.Error)
			}
			if code == "" {
				code = "service_token_rejected"
			}
		}
		return "", &ServiceTokenError{
			Code: code, StatusCode: response.StatusCode,
			Retryable: response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= http.StatusInternalServerError,
		}
	}
	responseContentType := strings.TrimSpace(response.Header.Get("Content-Type"))
	if len(responseContentType) > 256 {
		responseContentType = responseContentType[:256]
	}
	responseDiagnostics := ServiceTokenError{
		ResponseContentType: responseContentType,
		ResponseBodyBytes:   len(responseBody),
	}
	var envelope any
	if err := json.Unmarshal(responseBody, &envelope); err != nil {
		responseDiagnostics.Code = "service_token_response_malformed"
		responseDiagnostics.Retryable = true
		responseDiagnostics.ResponseReason = "json_decode_failed"
		return "", &responseDiagnostics
	}
	fields, ok := envelope.(map[string]any)
	if !ok {
		responseDiagnostics.Code = "service_token_response_invalid"
		responseDiagnostics.ResponseReason = "top_level_type"
		return "", &responseDiagnostics
	}
	allowedFields := map[string]struct{}{
		"access_token": {},
		"token_type":   {},
		"expires_in":   {},
		"scope":        {},
	}
	for field := range fields {
		if _, allowed := allowedFields[field]; !allowed {
			responseDiagnostics.Code = "service_token_response_invalid"
			responseDiagnostics.ResponseReason = "unexpected_fields"
			return "", &responseDiagnostics
		}
	}
	var payload serviceTokenResponse
	if err := json.Unmarshal(responseBody, &payload); err != nil {
		responseDiagnostics.Code = "service_token_response_invalid"
		responseDiagnostics.ResponseReason = "field_types"
		return "", &responseDiagnostics
	}
	responseDiagnostics.Code = "service_token_response_invalid"
	if !strings.HasPrefix(payload.AccessToken, "addp_at_") || len(payload.AccessToken) == len("addp_at_") {
		responseDiagnostics.ResponseReason = "access_token"
		return "", &responseDiagnostics
	}
	if !strings.EqualFold(payload.TokenType, "Bearer") {
		responseDiagnostics.ResponseReason = "token_type"
		return "", &responseDiagnostics
	}
	if payload.ExpiresIn <= 0 || payload.ExpiresIn > 300 {
		responseDiagnostics.ResponseReason = "expires_in"
		return "", &responseDiagnostics
	}
	if payload.Scope != "" && payload.Scope != "addp.api" {
		responseDiagnostics.ResponseReason = "scope"
		return "", &responseDiagnostics
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, warm := s.cache[cacheKey]
	refreshAt := now.Add(time.Duration(payload.ExpiresIn-30) * time.Second)
	// Shift only the first renewal. Separate paired requests even when the
	// caller polls every 30s, without increasing the steady-state issue rate.
	if !warm && payload.ExpiresIn >= 240 {
		advance := rand.IntN(15)
		if cacheKey != "platform" {
			advance = 45 + rand.IntN(30)
		}
		refreshAt = refreshAt.Add(-time.Duration(advance) * time.Second)
	}
	// A buffered HTTP response may win the transport cancellation race.
	// Check at publication so live waiters cannot reuse a canceled result.
	if err := ctx.Err(); err != nil {
		return "", err
	}
	s.cache[cacheKey] = cachedServiceToken{value: payload.AccessToken, version: version, refreshAt: refreshAt}
	return payload.AccessToken, nil
}
