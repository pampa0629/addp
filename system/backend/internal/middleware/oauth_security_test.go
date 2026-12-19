package middleware

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	commonauth "github.com/addp/common/authorization"
	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	redisv9 "github.com/redis/go-redis/v9"
)

func TestLoginRateLimitPreservesJSONAndReturns429(t *testing.T) {
	gin.SetMode(gin.TestMode)
	redisServer := miniredis.RunT(t)
	client := redisv9.NewClient(&redisv9.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	router := gin.New()
	router.POST("/api/v1/system/login", OAuthPublicRateLimitMiddleware(client, 1), func(c *gin.Context) {
		var request struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := c.ShouldBindJSON(&request); err != nil || request.Username != "alice" || request.Password != "secret" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "body_lost"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"next_action": "session_issued"})
	})
	body := []byte(`{"username":"alice","password":"secret"}`)
	firstRequest := httptest.NewRequest(http.MethodPost, "/api/v1/system/login", bytes.NewReader(body))
	firstRequest.Header.Set("Content-Type", "application/json")
	firstResponse := httptest.NewRecorder()
	router.ServeHTTP(firstResponse, firstRequest)
	first := firstResponse
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d, body = %s", first.Code, first.Body.String())
	}
	secondRequest := httptest.NewRequest(http.MethodPost, "/api/v1/system/login", bytes.NewReader(body))
	secondRequest.Header.Set("Content-Type", "application/json")
	secondResponse := httptest.NewRecorder()
	router.ServeHTTP(secondResponse, secondRequest)
	second := secondResponse
	if second.Code != http.StatusTooManyRequests || !strings.Contains(second.Body.String(), `"error":"temporarily_unavailable"`) {
		t.Fatalf("second response = %d %s", second.Code, second.Body.String())
	}
	if second.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
}

func TestLoginRateLimitFailsClosedWithoutRedis(t *testing.T) {
	router := gin.New()
	router.POST("/api/v1/system/login", OAuthPublicRateLimitMiddleware(nil, 60), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/system/login", strings.NewReader(`{"username":"alice","password":"secret"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), `"error":"temporarily_unavailable"`) {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
}

func TestOAuthUserRateLimitPreservesJSONAndReturnsOAuth429(t *testing.T) {
	gin.SetMode(gin.TestMode)
	redisServer := miniredis.RunT(t)
	client := redisv9.NewClient(&redisv9.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	router := gin.New()
	router.Use(withOAuthRateLimitAuthContext())
	router.POST("/api/v1/system/oauth/authorizations", OAuthUserRateLimitMiddleware(client, 1), func(c *gin.Context) {
		var request struct {
			RequestID string `json:"request_id"`
		}
		if err := c.ShouldBindJSON(&request); err != nil || request.RequestID != "request-1" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "body_lost"})
			return
		}
		c.Status(http.StatusNoContent)
	})

	body := []byte(`{"request_id":"request-1"}`)
	first := performJSONRateLimitRequest(router, body)
	if first.Code != http.StatusNoContent {
		t.Fatalf("first status = %d, body = %s", first.Code, first.Body.String())
	}
	second := performJSONRateLimitRequest(router, body)
	if second.Code != http.StatusTooManyRequests || !strings.Contains(second.Body.String(), `"error":"temporarily_unavailable"`) {
		t.Fatalf("second response = %d %s", second.Code, second.Body.String())
	}
	if second.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
}

func withOAuthRateLimitAuthContext() gin.HandlerFunc {
	return func(c *gin.Context) {
		now := time.Now().UTC()
		clientID := "addp-web"
		authContext := commonauth.AuthContext{
			SchemaVersion: commonauth.AuthContextSchemaVersion,
			Principal:     commonauth.AuthPrincipal{Type: "user", ID: "42"},
			Context:       commonauth.AuthSessionContext{Type: "platform"},
			Authentication: commonauth.AuthenticationFacts{
				Methods:         []string{"webauthn"},
				AssuranceLevel:  "aal2",
				AuthenticatedAt: now.Add(-time.Minute),
			},
			Client: commonauth.ClientConstraints{
				ClientID:  &clientID,
				Audiences: []string{"addp.api"},
				ScopeMode: "unrestricted",
				Scopes:    []string{},
			},
			Organization: commonauth.OrganizationContext{
				Departments:   []commonauth.DepartmentMembership{},
				ProjectGroups: []commonauth.ProjectGroupMembership{},
			},
			Authorization: commonauth.AuthorizationFacts{
				AuthorizationVersion: "1",
				RoleAssignments:      []commonauth.RoleAssignment{},
			},
			Token: commonauth.TokenFacts{
				Type:      IAMTokenTypeFirstPartyAccess,
				IssuedAt:  now,
				ExpiresAt: now.Add(15 * time.Minute),
			},
		}
		if err := sharedauth.SetAuthContextForGin(c, authContext); err != nil {
			panic(err)
		}
		c.Next()
	}
}

func TestOAuthRateLimitFailsClosedWithoutRedis(t *testing.T) {
	router := gin.New()
	router.POST("/api/v1/system/oauth/token", OAuthPublicRateLimitMiddleware(nil, 60), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/system/oauth/token", strings.NewReader("client_id=addp-cli"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), `"error":"temporarily_unavailable"`) {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
}

func performJSONRateLimitRequest(router http.Handler, body []byte) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/system/oauth/authorizations", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestOAuthRateLimitByClientAtSameIP(t *testing.T) {
	store := miniredis.RunT(t)
	client := redisv9.NewClient(&redisv9.Options{Addr: store.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	router := gin.New()
	var audit OAuthSecurityAudit
	router.Use(func(c *gin.Context) {
		c.Next()
		audit = ResolveOAuthSecurityAudit(c)
		if strings.Contains(OAuthSecurityAuditJSON(c), "test-only") {
			t.Error("unexpected credential in rate limit audit")
		}
	})
	for _, endpoint := range []string{"token", "revoke", "device/code"} {
		router.POST("/api/v1/system/oauth/"+endpoint, OAuthPublicRateLimitMiddleware(client, 1), func(c *gin.Context) {
			c.Status(http.StatusNoContent)
		})
	}
	for _, tt := range []struct {
		endpoint, basicID, formID string
		want                      int
		limitedClient             string
	}{
		{"token", "addp-meta", "", 204, ""},
		{"token", "addp-manager", "", 204, ""},
		{"token", "addp%2Dmeta", "other", 429, "addp-meta"},
		{"token", "addp-manager", "", 429, "addp-manager"},
		{"token", "", "addp-cli", 204, ""},
		{"token", "", "addp-cli", 429, "addp-cli"},
		{"token", "", "", 204, ""},
		{"token", "bad%zz", "", 429, ""},
		{"revoke", "addp-meta", "", 204, ""},
		{"revoke", "addp-manager", "", 204, ""},
		{"revoke", "addp-meta", "", 429, "addp-meta"},
		{"device/code", "", "addp-cli", 204, ""},
		{"device/code", "addp-meta", "addp-cli", 429, "addp-cli"},
	} {
		body := ""
		if tt.formID != "" {
			body = "client_id=" + tt.formID
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/system/oauth/"+tt.endpoint, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if tt.basicID != "" {
			req.SetBasicAuth(tt.basicID, "test-only")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != tt.want {
			t.Errorf("%+v: got status %d", tt, w.Code)
		}
		if w.Code == http.StatusTooManyRequests && (audit.Event != "oauth.rate_limit.exceeded" || audit.ClientID != tt.limitedClient) {
			t.Errorf("%+v: unexpected audit event %q for client %q", tt, audit.Event, audit.ClientID)
		}
	}
}
