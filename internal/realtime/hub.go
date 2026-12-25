// Package realtime pushes live board updates to browsers over WebSockets.
//
//	service ──Publish──▶ Redis channel "rt:board:<id>"
//	                          │ (every API instance is subscribed)
//	                          ▼
//	              Broker on each instance ──▶ Hub ──▶ WebSocket clients
//	                                                   viewing that board
//
// Going through Redis means a change made on instance A reaches users
// connected to instance B. With one instance it still works the same way.
package realtime

import (
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var connectedClients = promauto.NewGauge(prometheus.GaugeOpts{
	Name: "websocket_connections",
	Help: "Open WebSocket connections on this instance.",
})

// Hub tracks which local clients are watching which board ("rooms").
type Hub struct {
	mu    sync.RWMutex
	rooms map[uint]map[*Client]struct{}
}

func NewHub() *Hub {
	return &Hub{rooms: map[uint]map[*Client]struct{}{}}
}

func (h *Hub) join(c *Client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rooms[c.boardID] == nil {
		h.rooms[c.boardID] = map[*Client]struct{}{}
	}
	h.rooms[c.boardID][c] = struct{}{}
	connectedClients.Inc()
}

func (h *Hub) leave(c *Client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if room, ok := h.rooms[c.boardID]; ok {
		if _, ok := room[c]; ok {
			delete(room, c)
			connectedClients.Dec()
		}
		if len(room) == 0 {
			delete(h.rooms, c.boardID)
		}
	}
}

// broadcast sends a message to every local client in a board's room.
// A client whose buffer is full is too slow: it gets disconnected instead of
// slowing everyone else down.
func (h *Hub) broadcast(boardID uint, msg []byte) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.rooms[boardID] {
		select {
		case c.send <- msg:
		default:
			go c.close()
		}
	}
}
