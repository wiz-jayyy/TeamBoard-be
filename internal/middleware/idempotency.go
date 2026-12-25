package middleware

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// Idempotency makes POST requests safe to retry.
//
// If the client sends an "Idempotency-Key" header, the first response for
// that key is stored in Redis for 24 hours. Repeating the request (say,
// after a network timeout) replays the stored response instead of creating
// a second card. A request with the same key that is still running gets 409.
func Idempotency(rdb *redis.Client) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := c.GetHeader("Idempotency-Key")
		if c.Request.Method != http.MethodPost || key == "" {
			c.Next()
			return
		}
		if len(key) > 100 {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "validation_error", "message": "Idempotency-Key is too long"})
			return
		}
		ctx := c.Request.Context()
		redisKey := fmt.Sprintf("idem:%d:%s:%s", c.GetUint(UserIDKey), c.FullPath(), key)

		// SET NX: only the first request with this key gets to run.
		won, err := rdb.SetNX(ctx, redisKey, "processing", time.Minute).Result()
		if err != nil {
			c.Next() // fail open
			return
		}
		if !won {
			replay(c, rdb, redisKey)
			return
		}

		rec := &recorder{ResponseWriter: c.Writer}
		c.Writer = rec
		c.Next()

		if c.Writer.Status() >= 500 {
			rdb.Del(ctx, redisKey) // let the client retry a server error
			return
		}
		stored, _ := json.Marshal(storedResponse{Status: c.Writer.Status(), Body: rec.body.Bytes()})
		rdb.Set(ctx, redisKey, stored, 24*time.Hour)
	}
}

type storedResponse struct {
	Status int    `json:"status"`
	Body   []byte `json:"body"`
}

func replay(c *gin.Context, rdb *redis.Client, redisKey string) {
	val, err := rdb.Get(c.Request.Context(), redisKey).Result()
	if err != nil || val == "processing" {
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{
			"error": "conflict", "message": "a request with this Idempotency-Key is still being processed",
		})
		return
	}
	var s storedResponse
	if json.Unmarshal([]byte(val), &s) != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	c.Header("Idempotent-Replayed", "true")
	c.Data(s.Status, "application/json; charset=utf-8", s.Body)
	c.Abort()
}

// recorder copies everything written to the response into a buffer.
type recorder struct {
	gin.ResponseWriter
	body bytes.Buffer
}

func (r *recorder) Write(b []byte) (int, error) {
	r.body.Write(b)
	return r.ResponseWriter.Write(b)
}

func (r *recorder) WriteString(s string) (int, error) {
	r.body.WriteString(s)
	return r.ResponseWriter.WriteString(s)
}
