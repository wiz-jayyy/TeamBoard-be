package middleware

import (
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/wiz-jayyy/TeamBoard-be/internal/ratelimit"
)

// RateLimit limits requests per user (when logged in) or per IP address.
// name separates buckets, so the strict login limit doesn't eat into the
// general API limit.
func RateLimit(l *ratelimit.Limiter, name string, perMinute, burst int) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := name + ":ip:" + c.ClientIP()
		if uid := c.GetUint(UserIDKey); uid != 0 {
			key = fmt.Sprintf("%s:user:%d", name, uid)
		}
		res, err := l.Allow(c.Request.Context(), key, perMinute, burst)
		if err != nil {
			slog.Warn("rate limiter unavailable, allowing request", "error", err)
		}
		c.Header("X-RateLimit-Limit", strconv.Itoa(perMinute))
		c.Header("X-RateLimit-Remaining", strconv.Itoa(res.Remaining))
		if !res.Allowed {
			c.Header("Retry-After", strconv.Itoa(int(math.Ceil(res.RetryAfter.Seconds()))))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"error": "rate_limited", "message": "too many requests, slow down",
			})
			return
		}
		c.Next()
	}
}
