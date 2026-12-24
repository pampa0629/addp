package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/logger"
	"github.com/addp/common/middleware/logging"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/common/runtimelog"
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

func TestRequestAuditCompletion(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		writeFails bool
		canceled   bool
	}{
		{"not_ready", 503, false, false},
		{"denied", 403, false, false},
		{"write_failed", 503, true, false},
		{"write_failed_after_success", 200, true, false},
		{"canceled_before_write", 503, true, true},
		{"ordinary_success", 200, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger.Init(logger.Options{Writer: &buf})
			t.Cleanup(func() { logger.Init(logger.Options{}) })
			writer := &recordingIAMOAuthAuditWriter{}
			if tc.writeFails {
				writer.onWrite = func(ctx context.Context) error {
					if tc.canceled {
						if ctx.Err() != context.Canceled {
							t.Fatal("outer request audit detached from canceled request")
						}
						return ctx.Err()
					}
					return errors.New("private-database-error")
				}
			}
			r := modulelifecycle.NewRouter()
			r.Use(LoggerMiddleware(writer))
			var observed time.Duration
			r.POST("/api/v1/system/oauth/token", func(c *gin.Context) {
				ObserveRequestAudit(c, func(d time.Duration) {
					observed = d
					logging.SetCompletionDiagnostics(c, slog.Group("route_timing", slog.Int64("request_audit_ns", d.Nanoseconds())))
				})
				c.AbortWithStatus(tc.status)
			})
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/system/oauth/token?code=private-value", nil)
			if tc.canceled {
				ctx, cancel := context.WithCancel(req.Context())
				cancel()
				req = req.WithContext(ctx)
			}
			r.ServeHTTP(rec, req)
			if rec.Code != tc.status || len(writer.events) != 1 || strings.Contains(buf.String(), "private-") {
				t.Fatal("unexpected status, audit count or unsafe diagnostic")
			}
			var entry struct {
				Message     string `json:"msg"`
				Diagnostics struct {
					Route map[string]int64 `json:"route_timing"`
					Audit map[string]any   `json:"request_audit"`
				} `json:"diagnostics"`
			}
			lines := bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n"))
			log := runtimelog.Normalize(runtimelog.Options{}, "stdout", lines[len(lines)-1], 1, false)
			id := rec.Header().Get("X-Request-ID")
			auditID := writer.events[0].Metadata.RequestID
			if json.Unmarshal([]byte(log.Message), &entry) != nil || entry.Message != "http.request.completed" ||
				id == "" || log.RequestID != id || auditID == nil || *auditID != id ||
				entry.Diagnostics.Route["request_audit_ns"] != observed.Nanoseconds() {
				t.Fatal("missing linked completion or overwritten route diagnostic")
			}
			d := entry.Diagnostics.Audit
			if tc.status < 400 && !tc.writeFails {
				if d != nil {
					t.Fatal("unexpected ordinary audit diagnostic")
				}
				return
			}
			before, ok := d["before_write_ns"].(float64)
			if !ok || before < 0 || d["write_ns"] != float64(observed.Nanoseconds()) || d["write_succeeded"] != !tc.writeFails || d["request_canceled"] != tc.canceled || len(d) != 4 {
				t.Fatalf("invalid request audit diagnostic: %v", d)
			}
		})
	}
}
