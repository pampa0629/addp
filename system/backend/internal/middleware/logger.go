package middleware

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/logger"
	"github.com/addp/common/middleware/logging"
	"github.com/addp/system/internal/iam"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type RequestAuditWriter interface {
	Write(context.Context, iam.AuditEvent) error
}

type cdcSourceLeaseAuditWindow struct {
	checkedAt time.Time
	expiresAt time.Time
}

const cdcSourceLeaseAuditWindowKey = "system.cdc_source.lease_audit_window"
const routineHeartbeatAuditSuppressedKey = "system.routine_heartbeat_audit_suppressed"

// RecordCDCSourceLeaseWindow records the signed decision times without persisting the assertion.
func RecordCDCSourceLeaseWindow(c *gin.Context, checkedAt, expiresAt time.Time) {
	c.Set(cdcSourceLeaseAuditWindowKey, cdcSourceLeaseAuditWindow{checkedAt: checkedAt, expiresAt: expiresAt})
}

// SuppressRoutineHeartbeatAudit marks a successful in-lease renewal as runtime
// statistics. Recovery and failed heartbeat requests remain auditable.
func SuppressRoutineHeartbeatAudit(c *gin.Context) {
	c.Set(routineHeartbeatAuditSuppressedKey, true)
}

const requestAuditTimingKey = "system.request_audit_timing"

// ObserveRequestAudit reports only the synchronous audit write for this request.
func ObserveRequestAudit(c *gin.Context, observe func(time.Duration)) {
	c.Set(requestAuditTimingKey, observe)
}

func LoggerMiddleware(writer RequestAuditWriter) gin.HandlerFunc {
	return func(c *gin.Context) {
		if strings.Contains(c.Request.URL.Path, "/internal/") || (c.Request.Method == "GET" && !isRuntimeLogRead(c)) {
			c.Next()
			return
		}

		startedAt := time.Now()
		requestID := c.GetString("request_id")
		if requestID == "" {
			requestID = uuid.NewString()
			c.Set("request_id", requestID)
		}
		c.Next()
		if suppressed, ok := c.Get(routineHeartbeatAuditSuppressedKey); ok && suppressed == true {
			return
		}
		// Do not repeat a token failure write with an uncertain commit outcome.
		if writer == nil || c.GetBool(tokenFailureAuditAttemptedKey) || (IsOAuthSecurityPath(c.Request.URL.Path) && OAuthSecurityAuditWasPersisted(c)) {
			return
		}

		event := requestAuditEvent(c, requestID, time.Since(startedAt))
		observer, _ := c.Get(requestAuditTimingKey)
		before := time.Now()
		err := writer.Write(c.Request.Context(), event)
		elapsed := time.Since(before)
		if report, ok := observer.(func(time.Duration)); ok {
			report(elapsed)
		}
		if c.Writer.Status() >= http.StatusBadRequest || err != nil {
			logging.AppendCompletionDiagnostics(c, slog.Group("request_audit",
				slog.Int64("before_write_ns", before.Sub(startedAt).Nanoseconds()),
				slog.Int64("write_ns", elapsed.Nanoseconds()),
				slog.Bool("write_succeeded", err == nil),
				slog.Bool("request_canceled", c.Request.Context().Err() != nil)))
		}
		if err != nil {
			logger.L().Error("写入请求审计事件失败", "event", event.EventName, "request_id", requestID)
		}
	}
}

func requestAuditEvent(c *gin.Context, requestID string, duration time.Duration) iam.AuditEvent {
	method := c.Request.Method
	path := c.Request.URL.Path
	status := c.Writer.Status()
	ipAddress := c.ClientIP()
	userAgent := c.Request.UserAgent()
	metadata := iam.AuditMetadata{
		HTTPMethod: &method, ResourcePath: &path, HTTPStatus: &status, RequestID: &requestID,
		IPAddress: &ipAddress, UserAgent: &userAgent,
	}
	if authContext, exists := IAMAuthContextFromGin(c); exists {
		if principalID, err := strconv.ParseInt(authContext.Principal.ID, 10, 64); err == nil && principalID > 0 {
			principalType := iam.PrincipalType(authContext.Principal.Type)
			metadata.PrincipalID, metadata.PrincipalType = &principalID, &principalType
		}
		contextType := iam.ContextType(authContext.Context.Type)
		metadata.ContextType = &contextType
		if authContext.Context.TenantID != nil {
			if tenantID, err := strconv.ParseInt(*authContext.Context.TenantID, 10, 64); err == nil && tenantID > 0 {
				metadata.TenantID = &tenantID
			}
		}
	}

	result := iam.AuditResultSucceeded
	risk := iam.AuditRiskMedium
	if status >= 500 {
		result, risk = iam.AuditResultFailed, iam.AuditRiskHigh
	} else if status >= 400 {
		result = iam.AuditResultDenied
	}
	if strings.Contains(path, "/emergency_session_requests") || strings.HasPrefix(path, "/api/v1/system/auth/administrator-recovery/") || strings.HasPrefix(path, "/api/v1/system/platform/administrator_changes") {
		risk = iam.AuditRiskHigh
	}
	event := iam.AuditEvent{
		Metadata: metadata, EventName: "http.request.completed", Result: result, RiskLevel: risk,
		ModuleName: "system", EntityType: "http_request", EntityID: requestID,
		Details: map[string]any{"duration_ms": duration.Milliseconds()},
	}
	if status == 200 {
		if window, ok := c.Get(cdcSourceLeaseAuditWindowKey); ok {
			decision := window.(cdcSourceLeaseAuditWindow)
			event.Details["cdc_source_checked_at"] = decision.checkedAt.UTC().Format(time.RFC3339Nano)
			event.Details["cdc_source_expires_at"] = decision.expiresAt.UTC().Format(time.RFC3339Nano)
		}
	}
	if isRuntimeLogRead(c) {
		event.EventName = "platform.module_log.read"
		event.EntityType = "module_runtime_instance"
		event.EntityID = c.Param("instance_id")
		if event.EntityID == "" {
			event.EntityID = requestID
		}
		event.Details = map[string]any{"module_name": c.Param("module_name")}
		for _, key := range []string{"from", "to"} {
			if t, err := time.Parse(time.RFC3339Nano, c.Query(key)); err == nil {
				event.Details[key] = t.UTC().Format(time.RFC3339Nano)
			}
		}
	}
	if IsOAuthSecurityPath(path) {
		oauthAudit := ResolveOAuthSecurityAudit(c)
		event.EventName = oauthAudit.Event
		event.EntityType = "oauth_security_event"
		event.EntityID = oauthAudit.Event
		event.Result = oauthAuditResult(oauthAudit.Result)
		event.Details = map[string]any{}
		for key, value := range map[string]string{
			"client_id": oauthAudit.ClientID, "grant_type": oauthAudit.GrantType,
			"decision": oauthAudit.Decision, "scope": oauthAudit.Scope, "error_code": oauthAudit.Error,
		} {
			if value != "" {
				event.Details[key] = value
			}
		}
		if oauthAudit.Event == "oauth.token.refresh_reuse_detected" {
			event.RiskLevel = iam.AuditRiskHigh
		}
	}
	return event
}

func isRuntimeLogRead(c *gin.Context) bool {
	parts := strings.Split(strings.Trim(c.Request.URL.Path, "/"), "/")
	return c.Request.Method == "GET" && len(parts) == 9 && strings.Join(parts[:5], "/") == "api/v1/system/platform/modules" && parts[6] == "instances" && parts[8] == "logs"
}

func oauthAuditResult(result string) iam.AuditResult {
	switch result {
	case "succeeded":
		return iam.AuditResultSucceeded
	case "ignored":
		return iam.AuditResultIgnored
	case "denied", "rejected":
		return iam.AuditResultDenied
	default:
		return iam.AuditResultFailed
	}
}
