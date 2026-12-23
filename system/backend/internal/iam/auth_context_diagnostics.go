package iam

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net"
	"syscall"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/logger"
	"github.com/addp/common/middleware/requestid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

const slowAuthContextThreshold = 100 * time.Millisecond

type authContextTimingKey struct{}
type authContextStageTimingKey struct{}

type sessionSnapshotQueryTiming struct {
	beginToSnapshotUS sql.NullInt64
	wall              time.Duration
	serverNS          int64
	dispatch          time.Time
	firstRow          time.Time
	beforeDispatch    time.Duration
	toFirstRow        time.Duration
	afterFirstRow     time.Duration
}

// The existing pgx stdlib QueryContext preloads the first row before returning.
// Wrap only this statement's existing connection, which may be a transaction.
type snapshotQueryConnection struct {
	gorm.ConnPool
	timing *sessionSnapshotQueryTiming
}

func (c snapshotQueryConnection) QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error) {
	c.timing.dispatch = time.Now()
	rows, err := c.ConnPool.QueryContext(ctx, query, args...)
	c.timing.firstRow = time.Now()
	return rows, err
}

// WithAuthContextTiming observes successful resolutions in one synchronous
// request. The callback receives only durations in ns.
func WithAuthContextTiming(ctx context.Context, observe func(slog.Value)) context.Context {
	return context.WithValue(ctx, authContextTimingKey{}, observe)
}

// WithAuthContextStageTiming observes existing IAM stages without enabling
// the PostgreSQL driver and server-clock instrumentation of the snapshot query.
func WithAuthContextStageTiming(ctx context.Context, observe func(slog.Value)) context.Context {
	return context.WithValue(ctx, authContextStageTimingKey{}, observe)
}

func recordAuthContextTiming(ctx context.Context, stages map[string]time.Duration, query sessionSnapshotQueryTiming) {
	stageObserver, _ := ctx.Value(authContextStageTimingKey{}).(func(slog.Value))
	queryObserver, _ := ctx.Value(authContextTimingKey{}).(func(slog.Value))
	if stageObserver == nil && queryObserver == nil {
		return
	}
	fields := []slog.Attr{
		slog.Int64("transaction_begin", stages["transaction_begin"].Nanoseconds()),
		slog.Int64("session_snapshot", stages["session_snapshot"].Nanoseconds()),
		slog.Int64("organization", stages["organization"].Nanoseconds()),
		slog.Int64("role_permissions", stages["role_permissions"].Nanoseconds()),
		slog.Int64("projection", stages["projection"].Nanoseconds()),
		slog.Int64("transaction_commit", stages["transaction_commit"].Nanoseconds()),
	}
	if stageObserver != nil {
		stageObserver(slog.GroupValue(fields...))
	}
	if queryObserver != nil {
		queryObserver(slog.GroupValue(append(fields,
			slog.Int64("session_snapshot_query_wall", query.wall.Nanoseconds()),
			slog.Int64("session_snapshot_server_to_row", query.serverNS),
			slog.Int64("session_snapshot_before_query", query.beforeDispatch.Nanoseconds()),
			slog.Int64("session_snapshot_to_first_row", query.toFirstRow.Nanoseconds()),
			slog.Int64("session_snapshot_after_first_row", query.afterFirstRow.Nanoseconds()),
		)...))
	}
}

func (s *AuthContextService) authContextPoolStats() (sql.DBStats, bool) {
	pool, err := s.repository.db.DB()
	if err != nil {
		return sql.DBStats{}, false
	}
	return pool.Stats(), true
}

// This diagnostic never affects a decision. Stage durations include scheduling
// and database waits; pool deltas include all concurrent users of the same pool.
func (s *AuthContextService) logSlowAuthContextResolution(ctx context.Context, started, finished time.Time,
	stages map[string]time.Duration, before sql.DBStats, available bool, beginToSnapshotUS sql.NullInt64) {
	if finished.Sub(started) < slowAuthContextThreshold {
		return
	}
	wall := make(map[string]float64, len(stages))
	for stage, duration := range stages {
		wall[stage] = float64(duration) / float64(time.Millisecond)
	}
	after, afterAvailable := s.authContextPoolStats()
	available = available && afterAvailable
	fields := []any{"event", "iam.auth_context.resolve_slow",
		"elapsed_ms", float64(finished.Sub(started)) / float64(time.Millisecond),
		"stage_wall_ms", wall, "pool_stats_available", available}
	if beginToSnapshotUS.Valid && beginToSnapshotUS.Int64 >= 0 {
		fields = append(fields, "pg_begin_to_snapshot_ms", float64(beginToSnapshotUS.Int64)/1000)
	}
	if id := requestid.FromContext(ctx); id != "" {
		fields = append(fields, "request_id", id)
	}
	if available {
		fields = append(fields, "pool_open_before", before.OpenConnections, "pool_idle_before", before.Idle,
			"pool_max_idle_closed_delta", after.MaxIdleClosed-before.MaxIdleClosed,
			"pool_max_idle_time_closed_delta", after.MaxIdleTimeClosed-before.MaxIdleTimeClosed,
			"pool_open", after.OpenConnections, "pool_in_use", after.InUse,
			"pool_idle", after.Idle, "pool_max_open", after.MaxOpenConnections,
			"pool_wait_count_total", after.WaitCount,
			"pool_wait_duration_total_ms", float64(after.WaitDuration)/float64(time.Millisecond),
			"pool_wait_count_delta", after.WaitCount-before.WaitCount,
			"pool_wait_duration_delta_ms", float64(after.WaitDuration-before.WaitDuration)/float64(time.Millisecond))
	}
	logger.L().InfoContext(ctx, "AuthContext resolution slow", fields...)
}

func (s *AuthContextService) logAuthContextResolutionFailure(ctx context.Context, err error, startedAt time.Time, stage string, stageStartedAt time.Time) {
	// Authentication decisions and dependency failures have separate events.
	// Never log the credential, snapshot, SQL or raw error contents.
	if errors.Is(err, commonapi.ErrUnauthorized) {
		logAuthContextRejection(ctx, err)
		return
	}
	kind := "internal"
	var sqlState interface{ SQLState() string }
	var timeout net.Error
	state := ""
	if errors.As(err, &sqlState) {
		code := sqlState.SQLState()
		valid := len(code) == 5
		for _, character := range code {
			valid = valid && (character >= '0' && character <= '9' || character >= 'A' && character <= 'Z')
		}
		if valid {
			state, kind = code, "database"
		}
	}
	cause := err
	var connection *pgconn.ConnectError
	if errors.As(err, &connection) {
		if kind == "internal" {
			kind = "database_connection"
		}
		cause = authContextConnectionFailure(connection)
	}
	switch {
	case errors.Is(err, context.Canceled):
		kind = "context_canceled"
	case errors.Is(err, context.DeadlineExceeded):
		kind = "deadline_exceeded"
	case errors.As(cause, &timeout) && timeout.Timeout():
		kind = "network_timeout"
	case errors.Is(cause, syscall.ECONNREFUSED):
		kind = "connection_refused"
	case errors.Is(cause, syscall.ECONNRESET):
		kind = "connection_reset"
	case errors.Is(cause, io.EOF), errors.Is(cause, io.ErrUnexpectedEOF):
		kind = "connection_closed"
	}
	now := time.Now()
	fields := []any{
		"event", "iam.auth_context.resolve_failed",
		"stage", stage,
		"elapsed_ms", now.Sub(startedAt).Milliseconds(),
		"stage_elapsed_ms", now.Sub(stageStartedAt).Milliseconds(),
		"error_kind", kind,
	}
	if id := requestid.FromContext(ctx); id != "" {
		fields = append(fields, "request_id", id)
	}
	if state != "" {
		fields = append(fields, "sqlstate", state)
	}
	if pool, poolErr := s.repository.db.DB(); poolErr == nil {
		stats := pool.Stats()
		// These are process-wide pool observations at failure time, not waiting
		// attributed to this request. Reading Stats does not acquire a connection.
		fields = append(fields,
			"pool_open", stats.OpenConnections, "pool_in_use", stats.InUse,
			"pool_idle", stats.Idle, "pool_max_open", stats.MaxOpenConnections,
			"pool_wait_count_total", stats.WaitCount,
			"pool_wait_duration_total_ms", stats.WaitDuration.Milliseconds(),
		)
	}
	logger.L().ErrorContext(ctx, "AuthContext resolution failed", fields...)
}

func logAuthContextRejection(ctx context.Context, err error) {
	reason := "authentication_required"
	var validation *CredentialValidationError
	if errors.As(err, &validation) {
		switch validation.Reason {
		case CredentialInvalidFormat, CredentialInvalidNotFound, CredentialInvalidTokenExpired,
			CredentialInvalidTokenRevoked, CredentialInvalidSourceTokenExpired, CredentialInvalidSourceTokenRevoked,
			CredentialInvalidFamilyExpired, CredentialInvalidFamilyRevoked, CredentialInvalidPrincipalInactive,
			CredentialInvalidAuthorizationVersion, CredentialInvalidContext, CredentialInvalidMembershipInactive,
			CredentialInvalidTenantInactive, CredentialInvalidUnsupportedTokenType:
			reason = string(validation.Reason)
		}
	}
	fields := []any{"event", "iam.auth_context.rejected", "reason", reason}
	if id := requestid.FromContext(ctx); id != "" {
		fields = append(fields, "request_id", id)
	}
	if validation != nil && validation.record != nil {
		r := validation.record
		switch r.kind {
		case "access_token", "resource_access_ticket", "delegated_access_token":
			if r.credentialID > 0 && r.familyID > 0 {
				fields = append(fields, "credential_kind", r.kind,
					"credential_id", formatIAMID(r.credentialID), "family_id", formatIAMID(r.familyID))
			}
		}
	}
	logger.L().InfoContext(ctx, "AuthContext credential rejected", fields...)
}

func authContextConnectionFailure(connection *pgconn.ConnectError) error {
	cause := connection.Unwrap()
	// pgx joins failures in address-attempt order. A fast IPv6 refusal must not
	// obscure the later IPv4 timeout or disconnect that ended the connection.
	for current := cause; current != nil; current = errors.Unwrap(current) {
		if joined, ok := current.(interface{ Unwrap() []error }); ok {
			failures := joined.Unwrap()
			if len(failures) > 0 {
				return failures[len(failures)-1]
			}
		}
	}
	return cause
}
