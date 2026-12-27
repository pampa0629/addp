package cors

import (
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
)

const defaultDevelopmentOrigins = "http://localhost:5170,http://localhost:5173"

const (
	allowHeaders  = "Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, X-ADDP-Query-Intent, Authorization, accept, origin, Cache-Control, X-Requested-With"
	exposeHeaders = "Content-Disposition, X-ADDP-Has-More, X-ADDP-Next-Cursor, X-ADDP-Service-Version, X-Request-ID"
	allowMethods  = "POST, OPTIONS, GET, PUT, DELETE, PATCH"
)

// CORS returns a middleware that handles Cross-Origin Resource Sharing (CORS).
// Origins are read once when the middleware is created. ALLOWED_ORIGINS is a
// comma-separated exact-origin allowlist. When the variable is absent, local
// development origins are used. An explicitly empty variable allows no browser
// origin, which makes a production misconfiguration fail closed.
func CORS() gin.HandlerFunc {
	allowedOrigins := defaultOrigins()
	return New(allowedOrigins)
}

// New returns a CORS middleware for an exact-origin allowlist. A wildcard is
// intentionally ignored because credentials are enabled for ADDP browser APIs.
func New(allowedOrigins []string) gin.HandlerFunc {
	allowed := make(map[string]struct{}, len(allowedOrigins))
	for _, origin := range allowedOrigins {
		origin = strings.TrimSpace(origin)
		if origin == "" || origin == "*" {
			continue
		}
		allowed[origin] = struct{}{}
	}

	return func(c *gin.Context) {
		origin := strings.TrimSpace(c.Request.Header.Get("Origin"))
		originAllowed := false
		if origin != "" {
			_, originAllowed = allowed[origin]
			c.Writer.Header().Add("Vary", "Origin")
		}
		if originAllowed {
			c.Writer.Header().Set("Access-Control-Allow-Origin", origin)
			c.Writer.Header().Set("Access-Control-Allow-Credentials", "true")
			c.Writer.Header().Set("Access-Control-Allow-Headers", allowHeaders)
			c.Writer.Header().Set("Access-Control-Expose-Headers", exposeHeaders)
			c.Writer.Header().Set("Access-Control-Allow-Methods", allowMethods)
		}

		if c.Request.Method == "OPTIONS" {
			if origin != "" && !originAllowed {
				c.AbortWithStatus(http.StatusForbidden)
				return
			}
			c.AbortWithStatus(204)
			return
		}

		c.Next()
	}
}

func defaultOrigins() []string {
	value, configured := os.LookupEnv("ALLOWED_ORIGINS")
	if !configured {
		value = defaultDevelopmentOrigins
	}
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return strings.Split(value, ",")
}
