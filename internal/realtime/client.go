package realtime

import (
	"context"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	writeWait  = 10 * time.Second
	pongWait   = 60 * time.Second
	pingPeriod = 50 * time.Second // must be shorter than pongWait
)

// Client is one browser tab connected to one board.
type Client struct {
	conn    *websocket.Conn
	hub     *Hub
	broker  *Broker
	boardID uint
	userID  uint
	send    chan []byte
	once    sync.Once
}

// Serve registers the connection and blocks until it closes.
func (b *Broker) Serve(ctx context.Context, conn *websocket.Conn, boardID, userID uint) {
	c := &Client{
		conn: conn, hub: b.hub, broker: b,
		boardID: boardID, userID: userID,
		send: make(chan []byte, 64),
	}
	b.hub.join(c)
	b.presenceJoin(ctx, boardID, userID)

	go c.writePump()
	c.readPump() // blocks until the browser disconnects

	b.hub.leave(c)
	b.presenceLeave(context.WithoutCancel(ctx), boardID, userID)
}

// close is safe to call many times. It leaves the hub *before* closing the
// send channel, so a concurrent broadcast can never send on a closed channel.
func (c *Client) close() {
	c.once.Do(func() {
		c.hub.leave(c)
		close(c.send)
		_ = c.conn.Close()
	})
}

// readPump reads (and ignores) incoming messages. Its real job is to notice
// pongs and disconnects. The browser only listens on this socket.
func (c *Client) readPump() {
	defer c.close()
	c.conn.SetReadLimit(1024)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(pongWait))
	})
	for {
		if _, _, err := c.conn.ReadMessage(); err != nil {
			return
		}
	}
}

// writePump is the only goroutine that writes to the connection
// (gorilla/websocket allows one concurrent writer).
func (c *Client) writePump() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
	}()
	for {
		select {
		case msg, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
