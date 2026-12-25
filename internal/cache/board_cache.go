// Package cache implements cache-aside caching of board reads in Redis.
//
// Cache-aside: on read, try the cache; on a miss, load from Postgres and
// store the result. On any write to a board, delete its cache entry so the
// next read reloads fresh data.
package cache

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
)

type BoardCache struct {
	rdb *redis.Client
	ttl time.Duration
}

func NewBoardCache(rdb *redis.Client, ttl time.Duration) *BoardCache {
	return &BoardCache{rdb: rdb, ttl: ttl}
}

func key(boardID uint) string { return fmt.Sprintf("cache:board:%d", boardID) }

// Get returns the cached JSON for a board, or ok=false on a miss.
// Redis errors are treated as misses: the cache must never break reads.
func (c *BoardCache) Get(ctx context.Context, boardID uint) ([]byte, bool) {
	b, err := c.rdb.Get(ctx, key(boardID)).Bytes()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			slog.Warn("board cache get failed", "error", err)
		}
		return nil, false
	}
	return b, true
}

func (c *BoardCache) Set(ctx context.Context, boardID uint, data []byte) {
	if err := c.rdb.Set(ctx, key(boardID), data, c.ttl).Err(); err != nil {
		slog.Warn("board cache set failed", "error", err)
	}
}

func (c *BoardCache) Invalidate(ctx context.Context, boardID uint) {
	if err := c.rdb.Del(ctx, key(boardID)).Err(); err != nil {
		slog.Warn("board cache invalidate failed", "error", err)
	}
}
