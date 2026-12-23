package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	commonratelimit "github.com/addp/common/middleware/ratelimit"
	iamoauth "github.com/addp/system/internal/iam/oauth"
	"github.com/gin-gonic/gin"
	redisv9 "github.com/redis/go-redis/v9"
)

const oauthSecurityAuditKey = "oauth_security_audit"
const oauthSecurityAuditPersistedKey = "oauth_security_audit_persisted"

type OAuthSecurityAudit struct {
	Event     string `json:"event"`
	Result    string `json:"result"`
	ClientID  string `json:"client_id,omitempty"`
	GrantType string `json:"grant_type,omitempty"`
	Decision  string `json:"decision,omitempty"`
	Scope     string `json:"scope,omitempty"`
	Error     string `json:"error,omitempty"`
}

func SetOAuthSecurityAudit(c *gin.Context, event, result, clientID, grantType, decision, scope, errorCode string) {
	c.Set(oauthSecurityAuditKey, OAuthSecurityAudit{
		Event: event, Result: result, ClientID: strings.TrimSpace(clientID), GrantType: strings.TrimSpace(grantType),
		Decision: strings.TrimSpace(decision), Scope: strings.TrimSpace(scope), Error: strings.TrimSpace(errorCode),
	})
}

func OAuthSecurityAuditFromContext(c *gin.Context) (OAuthSecurityAudit, bool) {
	value, ok := c.Get(oauthSecurityAuditKey)
	if !ok {
		return OAuthSecurityAudit{}, false
	}
	audit, ok := value.(OAuthSecurityAudit)
	return audit, ok
}

func MarkOAuthSecurityAuditPersisted(c *gin.Context) {
	c.Set(oauthSecurityAuditPersistedKey, true)
}

func OAuthSecurityAuditWasPersisted(c *gin.Context) bool {
	persisted, _ := c.Get(oauthSecurityAuditPersistedKey)
	value, _ := persisted.(bool)
	return value
}

func OAuthSecurityAuditJSON(c *gin.Context) string {
	audit := ResolveOAuthSecurityAudit(c)
	body, _ := json.Marshal(audit)
	return string(body)
}

func ResolveOAuthSecurityAudit(c *gin.Context) OAuthSecurityAudit {
	if audit, ok := OAuthSecurityAuditFromContext(c); ok {
		return audit
	}
	audit := OAuthSecurityAudit{Event: oauthFailureEvent(c.Request.URL.Path), Result: "failed"}
	if c.Writer.Status() == http.StatusUnauthorized {
		audit.Error = "authentication_required"
	}
	return audit
}

func IsOAuthSecurityPath(path string) bool {
	return strings.HasPrefix(path, "/api/v1/system/oauth/") || path == "/api/v1/system/login"
}

func oauthFailureEvent(path string) string {
	switch {
	case strings.Contains(path, "/authorization_requests"):
		return "oauth.authorization_request.failed"
	case strings.HasSuffix(path, "/authorizations") && strings.Contains(path, "/device/"):
		return "oauth.device.authorization.failed"
	case strings.HasSuffix(path, "/authorizations"):
		return "oauth.authorization.failed"
	case strings.HasSuffix(path, "/device/code"):
		return "oauth.device.code.failed"
	case strings.HasSuffix(path, "/token"):
		return "oauth.token.failed"
	case strings.HasSuffix(path, "/revoke"):
		return "oauth.token.revoke_ignored"
	case path == "/api/v1/system/login":
		return "iam.authentication.failed"
	default:
		return "oauth.request.failed"
	}
}

func OAuthPublicRateLimitMiddleware(client redisv9.Scripter, limit int64) gin.HandlerFunc {
	return newOAuthRateLimitMiddleware(client, limit, func(c *gin.Context) string {
		return c.FullPath() + "|" + c.ClientIP() + "|" + oauthRequestClientID(c)
	})
}

func OAuthUserRateLimitMiddleware(client redisv9.Scripter, limit int64) gin.HandlerFunc {
	return newOAuthRateLimitMiddleware(client, limit, func(c *gin.Context) string {
		principalID := "missing_auth_context"
		if authContext, exists := IAMAuthContextFromGin(c); exists {
			principalID = authContext.Principal.ID
		}
		return c.FullPath() + "|" + principalID + "|" + oauthRequestClientID(c)
	})
}

func newOAuthRateLimitMiddleware(client redisv9.Scripter, limit int64, keyGetter func(*gin.Context) string) gin.HandlerFunc {
	middleware, err := commonratelimit.RedisFixedWindowMiddleware(client, commonratelimit.RedisFixedWindowOptions{
		Prefix: "addp:oauth:rate", Period: time.Minute, Limit: limit, KeyGetter: keyGetter,
		OnLimitReached: func(c *gin.Context, _ int64) {
			SetOAuthSecurityAudit(c, rateLimitEvent(c, "exceeded"), "rejected", oauthRequestClientID(c), c.PostForm("grant_type"), "", c.PostForm("scope"), "temporarily_unavailable")
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "temporarily_unavailable"})
			c.Abort()
		},
		OnUnavailable: func(c *gin.Context, err error) {
			if timing := iamoauth.TokenTimingFrom(c.Request.Context()); timing != nil {
				timing.RateLimitFailure(rateLimitFailureKind(err))
			}
			SetOAuthSecurityAudit(c, rateLimitEvent(c, "unavailable"), "failed", oauthRequestClientID(c), c.PostForm("grant_type"), "", c.PostForm("scope"), "temporarily_unavailable")
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "temporarily_unavailable"})
			c.Abort()
		},
	})
	if err != nil {
		panic(err)
	}
	return middleware
}

// Log a bounded category only. Network errors can contain addresses and
// Redis replies can include command arguments. A timeout does not prove
// the counter was untouched.
func rateLimitFailureKind(err error) string {
	var op *net.OpError
	var reply redisv9.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline"
	case errors.Is(err, redisv9.ErrPoolTimeout):
		return "pool_timeout"
	case errors.Is(err, redisv9.ErrClosed):
		return "closed"
	case errors.As(err, &op):
		switch op.Op {
		case "dial", "read", "write":
			if op.Timeout() {
				return op.Op + "_timeout"
			}
			return op.Op + "_error"
		}
		return "network_error"
	case errors.As(err, &reply):
		return "redis_reply"
	default:
		return "unavailable"
	}
}

func oauthRequestClientID(c *gin.Context) string {
	switch c.FullPath() {
	case "/api/v1/system/oauth/token", "/api/v1/system/oauth/revoke":
		// Match Fosite's client ID precedence and form decoding without authenticating here.
		if username, _, ok := c.Request.BasicAuth(); ok {
			clientID, err := url.QueryUnescape(username)
			if err != nil {
				return ""
			}
			return strings.TrimSpace(clientID)
		}
	}
	if clientID := strings.TrimSpace(c.PostForm("client_id")); clientID != "" {
		return clientID
	}
	if c.Request.Body == nil || !strings.Contains(c.ContentType(), "json") {
		return ""
	}
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return ""
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(body))
	var request struct {
		ClientID string `json:"client_id"`
	}
	if json.Unmarshal(body, &request) != nil {
		return ""
	}
	return strings.TrimSpace(request.ClientID)
}

func rateLimitEvent(c *gin.Context, suffix string) string {
	if c.Request.URL.Path == "/api/v1/system/login" {
		return "iam.login.rate_limit." + suffix
	}
	return "oauth.rate_limit." + suffix
}
