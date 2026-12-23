package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/logger"
	"github.com/addp/common/middleware/logging"
	"github.com/addp/common/middleware/requestid"
	"github.com/addp/common/runtimelog"
	"github.com/addp/system/internal/iam"
	"github.com/gin-gonic/gin"
)

type recordingIAMOAuthAuditWriter struct {
	events  []iam.AuditEvent
	ctx     context.Context
	onWrite func(context.Context) error
}

func (writer *recordingIAMOAuthAuditWriter) Write(ctx context.Context, event iam.AuditEvent) error {
	writer.ctx = ctx
	writer.events = append(writer.events, event)
	if writer.onWrite != nil {
		return writer.onWrite(ctx)
	}
	return nil
}

func TestIAMOAuthFailureAuditMiddlewarePersistsOnlySafeFacts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	writer := &recordingIAMOAuthAuditWriter{}
	auditMiddleware, err := NewIAMOAuthFailureAuditMiddleware(writer)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(auditMiddleware)
	router.POST("/api/v1/system/oauth/token", func(c *gin.Context) {
		SetOAuthSecurityAudit(
			c,
			"oauth.token.failed",
			"denied",
			"addp-cli",
			"refresh_token",
			"",
			"addp.api",
			"invalid_grant",
		)
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_grant"})
	})
	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/system/oauth/token?code=addp_ac_secret",
		strings.NewReader("client_id=addp-cli&grant_type=refresh_token&scope=addp.api&refresh_token=addp_rt_secret"),
	)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest || len(writer.events) != 1 {
		t.Fatalf("status = %d events = %#v", response.Code, writer.events)
	}
	event := writer.events[0]
	if event.EventName != "oauth.token.failed" || event.EntityID != event.EventName ||
		event.Result != iam.AuditResultDenied || event.Metadata.HTTPStatus == nil ||
		*event.Metadata.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("event = %#v", event)
	}
	if event.Details["client_id"] != "addp-cli" || event.Details["grant_type"] != "refresh_token" ||
		event.Details["scope"] != "addp.api" || event.Details["error_code"] != "invalid_grant" {
		t.Fatalf("details = %#v", event.Details)
	}
	encoded := strings.Join([]string{
		event.EventName,
		event.EntityID,
		event.Details["client_id"].(string),
		event.Details["grant_type"].(string),
		event.Details["scope"].(string),
		event.Details["error_code"].(string),
	}, " ")
	for _, secret := range []string{"addp_rt_secret", "addp_ac_secret"} {
		if strings.Contains(encoded, secret) {
			t.Fatalf("OAuth secret %q entered audit event", secret)
		}
	}
}

func TestIAMOAuthFailureAuditMiddlewareSkipsCommittedTransactionAudit(t *testing.T) {
	writer := &recordingIAMOAuthAuditWriter{}
	auditMiddleware, err := NewIAMOAuthFailureAuditMiddleware(writer)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(auditMiddleware)
	router.POST("/api/v1/system/oauth/token", func(c *gin.Context) {
		MarkOAuthSecurityAuditPersisted(c)
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_grant"})
	})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/system/oauth/token", nil))
	if len(writer.events) != 0 {
		t.Fatalf("duplicate OAuth audit events = %#v", writer.events)
	}
}

func TestIAMOAuthFailureAuditMiddlewareRejectsNilWriter(t *testing.T) {
	if _, err := NewIAMOAuthFailureAuditMiddleware(nil); err == nil {
		t.Fatal("NewIAMOAuthFailureAuditMiddleware(nil) succeeded")
	}
}

func TestOAuthTokenFailureAuditCancellation(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		cancelBefore, writeFails bool
	}{
		{"cancel_before_audit", true, false},
		{"cancel_during_audit", false, false},
		{"uncertain_write_not_repeated", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger.Init(logger.Options{Writer: &logs})
			t.Cleanup(func() { logger.Init(logger.Options{}) })
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			writer := &recordingIAMOAuthAuditWriter{onWrite: func(auditCtx context.Context) error {
				cancel()
				deadline, ok := auditCtx.Deadline()
				if auditCtx.Err() != nil || !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 2*time.Second || requestid.FromContext(auditCtx) == "" {
					t.Fatal("audit must retain the request ID and use its own bounded context")
				}
				if tc.writeFails {
					return errors.New("private-storage-marker")
				}
				return nil
			}}
			audit, err := NewIAMOAuthFailureAuditMiddleware(writer)
			if err != nil {
				t.Fatal(err)
			}
			router := gin.New()
			router.Use(logging.LoggingMiddleware(), requestid.RequestIDMiddleware(), LoggerMiddleware(writer), audit)
			router.POST("/api/v1/system/oauth/token", OAuthPublicRateLimitMiddleware(nil, 1), func(c *gin.Context) {
				t.Fatal("rate limiter unavailable but issuance reached")
			})
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/system/oauth/token?code=private-query-marker", strings.NewReader("grant_type=client_credentials&client_secret=private-form-marker"))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Authorization", "Bearer private-auth-marker")
			if tc.cancelBefore {
				cancel()
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			if response.Code != 503 || len(writer.events) != 1 || writer.events[0].EventName != "oauth.rate_limit.unavailable" || requestid.FromContext(writer.ctx) != response.Header().Get(requestid.RequestIDHeader) {
				t.Fatalf("status=%d audit attempts=%d", response.Code, len(writer.events))
			}
			if strings.Contains(logs.String(), "private-") || strings.Contains(response.Body.String(), "diagnostics") {
				t.Fatal("unsafe token diagnostics")
			}
			var event struct {
				Msg         string `json:"msg"`
				ID          string `json:"request_id"`
				Diagnostics struct {
					Token map[string]any `json:"oauth_issuance"`
				} `json:"diagnostics"`
			}
			lines := bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n"))
			entry := runtimelog.Normalize(runtimelog.Options{}, "stdout", lines[len(lines)-1], 1, false)
			if err := json.Unmarshal([]byte(entry.Message), &event); err != nil || event.Msg != "http.request.completed" || event.ID != requestid.FromContext(writer.ctx) {
				t.Fatal("missing request completion")
			}
			d := event.Diagnostics.Token
			if d["failed_stage"] != "rate_limit" || d["rate_limit_ns"] == nil || d["access_request_ns"] != nil || d["failure_audit_ns"] == nil || d["request_canceled"] != true || d["audit_persisted"] != !tc.writeFails {
				t.Fatal("unexpected token failure diagnostics")
			}
		})
	}
}
