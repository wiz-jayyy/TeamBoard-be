// Package ratelimit implements a token-bucket rate limiter stored in Redis,
// so the limit is shared by every API instance.
//
// Token bucket: each key has a bucket holding up to `burst` tokens. Tokens
// refill continuously at `perMinute / 60` per second. Each request takes one
// token; with no tokens left, the request is rejected.
package ratelimit

import (
	"context"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// The whole read-refill-take-write cycle runs as one Lua script, which Redis
// executes atomically: two concurrent requests cannot both take the last token.
var script = redis.NewScript(`
local key      = KEYS[1]
local rate     = tonumber(ARGV[1]) -- tokens per millisecond
local capacity = tonumber(ARGV[2])
local now      = tonumber(ARGV[3]) -- milliseconds

local data   = redis.call('HMGET', key, 'tokens', 'ts')
local tokens = tonumber(data[1]) or capacity
local ts     = tonumber(data[2]) or now

tokens = math.min(capacity, tokens + math.max(0, now - ts) * rate)

local allowed = 0
if tokens >= 1 then
  tokens = tokens - 1
  allowed = 1
end

redis.call('HSET', key, 'tokens', tokens, 'ts', now)
redis.call('PEXPIRE', key, math.ceil(capacity / rate) + 1000)

local wait = 0
if allowed == 0 then wait = math.ceil((1 - tokens) / rate) end
return {allowed, math.floor(tokens), wait}
`)

type Limiter struct {
	rdb *redis.Client
}

func New(rdb *redis.Client) *Limiter { return &Limiter{rdb: rdb} }

type Result struct {
	Allowed    bool
	Remaining  int
	RetryAfter time.Duration
}

// Allow takes one token from the bucket identified by key.
func (l *Limiter) Allow(ctx context.Context, key string, perMinute, burst int) (Result, error) {
	rate := float64(perMinute) / 60000.0
	res, err := script.Run(ctx, l.rdb, []string{"ratelimit:" + key},
		strconv.FormatFloat(rate, 'f', -1, 64), burst, time.Now().UnixMilli()).Int64Slice()
	if err != nil {
		return Result{Allowed: true}, err // fail open: a Redis outage should not take the API down
	}
	return Result{
		Allowed:    res[0] == 1,
		Remaining:  int(res[1]),
		RetryAfter: time.Duration(res[2]) * time.Millisecond,
	}, nil
}
