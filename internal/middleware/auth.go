package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/wiz-jayyy/TeamBoard-be/internal/auth"
)

const UserIDKey = "user_id"

// RequireAuth checks the JWT access token and stores the user ID in the context.
//
// Browsers cannot set headers on WebSocket connections, so for WebSocket
// upgrade requests only, the token may come from the ?token= query parameter.
func RequireAuth(tm *auth.TokenManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		if token == "" || token == c.GetHeader("Authorization") {
			token = ""
			if strings.EqualFold(c.GetHeader("Upgrade"), "websocket") {
				token = c.Query("token")
			}
		}
		if token == "" {
			abortUnauthorized(c, "missing access token")
			return
		}
		userID, err := tm.Parse(token)
		if err != nil {
			abortUnauthorized(c, "invalid or expired access token")
			return
		}
		c.Set(UserIDKey, userID)
		c.Next()
	}
}

func abortUnauthorized(c *gin.Context, msg string) {
	c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "message": msg})
}
