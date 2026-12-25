package realtime

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const channelPrefix = "rt:board:"

// Event is what browsers receive.
type Event struct {
	Type    string `json:"type"` // e.g. "card.moved", "presence"
	BoardID uint   `json:"board_id"`
	ActorID uint   `json:"actor_id,omitempty"`
	Data    any    `json:"data,omitempty"`
}

// Publisher is what services depend on.
type Publisher interface {
	Publish(ctx context.Context, ev Event)
}

// UserLookup turns user IDs into display info for presence events.
type UserLookup func(ctx context.Context, ids []uint) ([]PresenceUser, error)

type PresenceUser struct {
	ID        uint   `json:"id"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
}

type Broker struct {
	rdb   *redis.Client
	hub   *Hub
	users UserLookup
}

func NewBroker(rdb *redis.Client, users UserLookup) *Broker {
	return &Broker{rdb: rdb, hub: NewHub(), users: users}
}

func (b *Broker) Publish(ctx context.Context, ev Event) {
	data, err := json.Marshal(ev)
	if err != nil {
		slog.Error("marshal realtime event", "error", err)
		return
	}
	if err := b.rdb.Publish(ctx, channelPrefix+strconv.Itoa(int(ev.BoardID)), data).Err(); err != nil {
		slog.Warn("publish realtime event failed", "error", err)
	}
}

// Run subscribes to every board channel and forwards messages to local
// clients. It reconnects automatically if Redis drops the connection.
func (b *Broker) Run(ctx context.Context) {
	sub := b.rdb.PSubscribe(ctx, channelPrefix+"*")
	defer func() { _ = sub.Close() }()
	ch := sub.Channel()
	slog.Info("realtime broker subscribed")
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			id, err := strconv.ParseUint(strings.TrimPrefix(msg.Channel, channelPrefix), 10, 64)
			if err != nil {
				continue
			}
			b.hub.broadcast(uint(id), []byte(msg.Payload))
		}
	}
}

// ---------- Presence ("who is viewing this board") ----------
// Stored in a Redis hash per board: field = user ID, value = number of open
// tabs. Shared by all instances, so everyone sees the same list.

func presenceKey(boardID uint) string { return fmt.Sprintf("presence:board:%d", boardID) }

func (b *Broker) presenceJoin(ctx context.Context, boardID, userID uint) {
	key := presenceKey(boardID)
	b.rdb.HIncrBy(ctx, key, strconv.Itoa(int(userID)), 1)
	b.rdb.Expire(ctx, key, 6*time.Hour) // clean up if an instance dies without leaving
	b.publishPresence(ctx, boardID)
}

func (b *Broker) presenceLeave(ctx context.Context, boardID, userID uint) {
	key := presenceKey(boardID)
	field := strconv.Itoa(int(userID))
	if n, err := b.rdb.HIncrBy(ctx, key, field, -1).Result(); err == nil && n <= 0 {
		b.rdb.HDel(ctx, key, field)
	}
	b.publishPresence(ctx, boardID)
}

func (b *Broker) publishPresence(ctx context.Context, boardID uint) {
	fields, err := b.rdb.HKeys(ctx, presenceKey(boardID)).Result()
	if err != nil {
		return
	}
	ids := make([]uint, 0, len(fields))
	for _, f := range fields {
		if id, err := strconv.ParseUint(f, 10, 64); err == nil {
			ids = append(ids, uint(id))
		}
	}
	users, err := b.users(ctx, ids)
	if err != nil {
		slog.Warn("presence user lookup failed", "error", err)
		return
	}
	b.Publish(ctx, Event{Type: "presence", BoardID: boardID, Data: map[string]any{"users": users}})
}
