package api

import (
	commonauth "github.com/addp/common/middleware/auth"
	"github.com/gin-gonic/gin"
)

func nativeResourceCredential(c *gin.Context) string {
	current, ok := commonauth.AuthContextFromGin(c)
	if ok && current.Token.Type == "resource_access_ticket" {
		// The route middleware has already authenticated the unique Owner cookie.
		if cookie, err := c.Request.Cookie(commonauth.BrowserResourceAccessTicketCookieName); err == nil {
			return cookie.Value
		}
		return ""
	}
	return bearerToken(c)
}
