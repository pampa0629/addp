package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/gateway/pkg/client"
	"github.com/gin-gonic/gin"
)

func TestConsumerRateLimiterRejectsMissingRedis(t *testing.T) {
	router := gin.New()
	router.Use(commoni18n.I18nMiddleware())
	router.Use(func(c *gin.Context) {
		c.Set("api_consumer_info", &client.APIConsumerCredentialValidationResponse{APIConsumerID: 7, RateLimitPerMinute: 2})
	})
	router.Use(NewRateLimiterMiddleware(nil).Handler())
	router.GET("/query", func(c *gin.Context) { t.Fatal("unlimited request reached downstream") })
	for locale, message := range map[string]string{"zh-cn": "限流服务暂时不可用", "en": "Rate limit service is temporarily unavailable"} {
		w := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/query", nil)
		request.Header.Set("Accept-Language", locale)
		router.ServeHTTP(w, request)
		if w.Code != 503 || !strings.Contains(w.Body.String(), "rate_limit_unavailable") || !strings.Contains(w.Body.String(), message) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestRateLimitKeySeparatesExternalServices(t *testing.T) {
	if query, wms := rateLimitKey(7, "query", "orders"), rateLimitKey(7, "wms", "orders"); query == wms {
		t.Fatalf("query and WMS shared a rate-limit key: %q", query)
	}
	if got := rateLimitKey(7, "query", "orders"); got != "ratelimit:api-consumer:7:query:orders" {
		t.Fatalf("unexpected service key %q", got)
	}
}

func TestExternalServiceRoute(t *testing.T) {
	for _, test := range []struct {
		path, serviceType, serviceName string
	}{
		{path: "/api/query/orders/query", serviceType: "query", serviceName: "orders"},
		{path: "/wms/railway", serviceType: "wms", serviceName: "railway"},
		{path: "/api/gquery/orders", serviceType: "unknown", serviceName: "unknown"},
	} {
		serviceType, serviceName := externalServiceRoute(test.path)
		if serviceType != test.serviceType || serviceName != test.serviceName {
			t.Fatalf("externalServiceRoute(%q) = %q/%q, want %q/%q", test.path, serviceType, serviceName, test.serviceType, test.serviceName)
		}
	}
}
