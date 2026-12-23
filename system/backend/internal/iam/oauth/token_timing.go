package oauth

import (
	"context"
	"log/slog"
	"time"

	"github.com/ory/fosite"
)

// TokenTiming belongs to one synchronous token exchange. Only fixed stage
// names and elapsed times enter diagnostics, never protocol inputs or errors.
// Runtime capture redacts entire groups and durations with sensitive key names.
type TokenTiming struct {
	elapsed     map[string]time.Duration
	gateStart   time.Time
	failed      string
	gateFailure string
}

type tokenTimingKey struct{}

func ObserveToken(ctx context.Context) (context.Context, *TokenTiming) {
	t := &TokenTiming{elapsed: make(map[string]time.Duration)}
	return context.WithValue(ctx, tokenTimingKey{}, t), t
}

func TokenTimingFrom(ctx context.Context) *TokenTiming {
	t, _ := ctx.Value(tokenTimingKey{}).(*TokenTiming)
	return t
}

func (t *TokenTiming) RateLimitFailure(kind string) { t.gateFailure = kind }

func (t *TokenTiming) StartGate() { t.gateStart = time.Now() }

func (t *TokenTiming) EndGate(rejected bool) {
	if t != nil && !t.gateStart.IsZero() {
		t.record("rate_limit", t.gateStart, rejected)
		t.gateStart = time.Time{}
	}
}

func (t *TokenTiming) record(name string, start time.Time, failed bool) {
	if t == nil {
		return
	}
	t.elapsed[name] += time.Since(start)
	if failed && t.failed == "" {
		t.failed = name
	}
}

func (t *TokenTiming) AccessRequest(start time.Time, err error) {
	t.record("access_request", start, err != nil)
}
func (t *TokenTiming) AccessResponse(start time.Time, err error) {
	t.record("access_response", start, err != nil)
}
func (t *TokenTiming) FailureAudit(start time.Time) { t.record("failure_audit", start, false) }

func (t *TokenTiming) Diagnostics(ctx context.Context, persisted bool) slog.Attr {
	fields := []slog.Attr{slog.Bool("request_canceled", ctx.Err() != nil), slog.Bool("audit_persisted", persisted)}
	if t.failed != "" {
		fields = append(fields, slog.String("failed_stage", t.failed))
	}
	if t.gateFailure != "" {
		fields = append(fields, slog.String("rate_limit_failure", t.gateFailure))
	}
	for key, elapsed := range t.elapsed {
		fields = append(fields, slog.Int64(key+"_ns", elapsed.Nanoseconds()))
	}
	return slog.Attr{Key: "oauth_issuance", Value: slog.GroupValue(fields...)}
}

// Delegate to the configured Fosite hasher unchanged, including its cost.
type timedClientHasher struct{ fosite.Hasher }

func (h timedClientHasher) Compare(ctx context.Context, hash, data []byte) error {
	start := time.Now()
	err := h.Hasher.Compare(ctx, hash, data)
	// A rotated secret can still match after an initial failed comparison.
	TokenTimingFrom(ctx).record("client_compare", start, false)
	return err
}
