package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/addp/system/internal/iam"
	"github.com/gin-gonic/gin"
)

type requestAuditWriterStub struct {
	events []iam.AuditEvent
}

func (w *requestAuditWriterStub) Write(_ context.Context, event iam.AuditEvent) error {
	w.events = append(w.events, event)
	return nil
}

func TestLoggerMiddlewarePersistsOnlyStructuredOAuthSecurityAudit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	writer := &requestAuditWriterStub{}
	router := gin.New()
	router.Use(LoggerMiddleware(writer))
	router.POST("/api/v1/system/oauth/token", func(c *gin.Context) {
		SetOAuthSecurityAudit(c, "oauth.token.failed", "failed", "addp-cli", "refresh_token", "", "addp.api", "invalid_grant")
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_grant"})
	})
	form := url.Values{
		"grant_type": {"refresh_token"}, "client_id": {"addp-cli"},
		"refresh_token": {"addp_rt_secret"}, "code_verifier": {"pkce-secret"},
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/system/oauth/token?code=addp_ac_secret", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	router.ServeHTTP(httptest.NewRecorder(), request)

	if len(writer.events) != 1 {
		t.Fatalf("audit event count = %d, want 1", len(writer.events))
	}
	event := writer.events[0]
	if event.EventName != "oauth.token.failed" || event.EntityType != "oauth_security_event" ||
		event.Details["client_id"] != "addp-cli" || event.Details["error_code"] != "invalid_grant" {
		t.Fatalf("OAuth audit event = %#v", event)
	}
	encoded := strings.Join([]string{event.EntityID, event.EventName}, " ")
	for key, value := range event.Details {
		encoded += key + "=" + value.(string)
	}
	for _, secret := range []string{"addp_rt_secret", "addp_ac_secret", "pkce-secret"} {
		if strings.Contains(encoded, secret) {
			t.Fatalf("OAuth secret %q persisted in %#v", secret, event)
		}
	}
}

func TestLoggerMiddlewareUsesStableOAuthFailureEventBeforeHandler(t *testing.T) {
	writer := &requestAuditWriterStub{}
	router := gin.New()
	router.Use(LoggerMiddleware(writer))
	router.POST("/api/v1/system/oauth/authorizations", func(c *gin.Context) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication_required"})
	})
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(
		http.MethodPost, "/api/v1/system/oauth/authorizations", strings.NewReader(`{"request_id":"secret"}`),
	))
	if len(writer.events) != 1 || writer.events[0].EventName != "oauth.authorization.failed" ||
		writer.events[0].Details["error_code"] != "authentication_required" {
		t.Fatalf("OAuth failure audit = %#v", writer.events)
	}
}

func TestLoggerMiddlewareSkipsOAuthAlreadyPersistedByTargetIAM(t *testing.T) {
	writer := &requestAuditWriterStub{}
	router := gin.New()
	router.Use(LoggerMiddleware(writer))
	router.POST("/api/v1/system/oauth/token", func(c *gin.Context) {
		MarkOAuthSecurityAuditPersisted(c)
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_grant"})
	})
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/v1/system/oauth/token", nil))
	if len(writer.events) != 0 {
		t.Fatalf("duplicate OAuth audit events = %#v", writer.events)
	}
}

func TestLoggerMiddlewareWritesGenericRequestWithoutBodyOrQuery(t *testing.T) {
	writer := &requestAuditWriterStub{}
	router := gin.New()
	router.Use(LoggerMiddleware(writer))
	router.POST("/api/v1/system/example", func(c *gin.Context) { c.Status(http.StatusCreated) })
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(
		http.MethodPost, "/api/v1/system/example?password=secret", strings.NewReader(`{"token":"secret"}`),
	))
	if len(writer.events) != 1 || writer.events[0].EventName != "http.request.completed" ||
		writer.events[0].Result != iam.AuditResultSucceeded || len(writer.events[0].Details) != 1 {
		t.Fatalf("generic audit event = %#v", writer.events)
	}
}

func TestLoggerMiddlewareSkipsOnlyRoutineHeartbeatAudit(t *testing.T) {
	writer := &requestAuditWriterStub{}
	router := gin.New()
	router.Use(LoggerMiddleware(writer))
	router.POST("/api/v1/system/runtime/modules/heartbeat", func(c *gin.Context) {
		SuppressRoutineHeartbeatAudit(c)
		c.Status(http.StatusOK)
	})
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/v1/system/runtime/modules/heartbeat", nil))
	if len(writer.events) != 0 {
		t.Fatalf("routine heartbeat audit events = %#v, want none", writer.events)
	}

	writer = &requestAuditWriterStub{}
	router = gin.New()
	router.Use(LoggerMiddleware(writer))
	router.POST("/api/v1/system/runtime/modules/heartbeat", func(c *gin.Context) { c.Status(http.StatusOK) })
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/v1/system/runtime/modules/heartbeat", nil))
	if len(writer.events) != 1 || writer.events[0].EventName != "http.request.completed" {
		t.Fatalf("recovery heartbeat audit = %#v, want one generic event", writer.events)
	}
}

func TestLoggerMiddlewareAuditsOnlyTheSignedCDCSourceDecisionTimes(t *testing.T) {
	checked := time.Date(2026, 12, 5, 12, 0, 0, 1234, time.UTC)
	expiry := checked.Add(time.Minute)
	writer := &requestAuditWriterStub{}
	router := gin.New()
	router.Use(LoggerMiddleware(writer))
	const route = "/api/v1/system/runtime/cdc-tasks/1/source-lease"
	router.POST(route, func(c *gin.Context) {
		RecordCDCSourceLeaseWindow(c, checked, expiry)
		c.JSON(http.StatusOK, gin.H{"assertion": "private-signed-assertion"})
	})
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, route,
		strings.NewReader(`{"challenge":"private-challenge"}`)))
	if len(writer.events) != 1 {
		t.Fatalf("audit event count = %d, want 1", len(writer.events))
	}
	details := writer.events[0].Details
	if len(details) != 3 || details["cdc_source_checked_at"] != checked.Format(time.RFC3339Nano) ||
		details["cdc_source_expires_at"] != expiry.Format(time.RFC3339Nano) {
		t.Fatal("audit did not contain exactly the generic duration and signed decision times")
	}
}

func TestRuntimeLogReadsAuditedWithoutKeywordOrOutput(t *testing.T) {
	for _, status := range []int{200, 403, 502} {
		writer := &requestAuditWriterStub{}
		router := gin.New()
		router.Use(LoggerMiddleware(writer))
		router.GET("/api/v1/system/platform/modules/:module_name/instances/:instance_id/logs", func(c *gin.Context) { c.JSON(status, gin.H{"message": "private-output"}) })
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/v1/system/platform/modules/manager/instances/old-instance/logs?from=2026-10-01T00:00:00Z&to=2026-10-01T01:00:00Z&keyword=private-keyword", nil))
		if len(writer.events) != 1 {
			t.Fatal(writer.events)
		}
		event := writer.events[0]
		if event.EventName != "platform.module_log.read" || event.EntityID != "old-instance" || len(event.Details) != 3 || event.Details["module_name"] != "manager" {
			t.Fatalf("unexpected event %+v", event)
		}
		for k, v := range event.Details {
			if strings.Contains(k+v.(string), "private") {
				t.Fatal("audit leaked log or search text")
			}
		}
	}
}
