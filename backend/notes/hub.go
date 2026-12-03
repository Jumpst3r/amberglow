package notes

import (
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	writeWait  = 10 * time.Second
	pongWait   = 60 * time.Second
	pingPeriod = (pongWait * 9) / 10
	maxMsgSize = 1 << 20 // 1 MB
)

// Client represents a single WebSocket connection in a room.
type Client struct {
	hub      *Hub
	conn     *websocket.Conn
	room     string
	userID   string
	userName string
	send     chan []byte
}

// Room holds the set of active clients for a document.
type Room struct {
	clients map[*Client]bool
	mu      sync.RWMutex
}

// Hub manages all active rooms.
type Hub struct {
	rooms map[string]*Room
	mu    sync.RWMutex
}

// NewHub creates a new Hub.
func NewHub() *Hub {
	return &Hub{rooms: make(map[string]*Room)}
}

// Join adds a client to its room, creating the room if needed.
func (h *Hub) Join(c *Client) {
	h.mu.Lock()
	r, ok := h.rooms[c.room]
	if !ok {
		r = &Room{clients: make(map[*Client]bool)}
		h.rooms[c.room] = r
	}
	h.mu.Unlock()

	r.mu.Lock()
	r.clients[c] = true
	r.mu.Unlock()
}

// Leave removes a client from its room, deleting the room if empty.
func (h *Hub) Leave(c *Client) {
	h.mu.RLock()
	r, ok := h.rooms[c.room]
	h.mu.RUnlock()
	if !ok {
		return
	}

	r.mu.Lock()
	delete(r.clients, c)
	empty := len(r.clients) == 0
	r.mu.Unlock()

	if empty {
		h.mu.Lock()
		// Re-check under write lock.
		if r2, ok := h.rooms[c.room]; ok {
			r2.mu.RLock()
			if len(r2.clients) == 0 {
				delete(h.rooms, c.room)
			}
			r2.mu.RUnlock()
		}
		h.mu.Unlock()
	}
}

// Broadcast sends a message to all clients in the room except the sender.
func (h *Hub) Broadcast(room string, sender *Client, msg []byte) {
	h.mu.RLock()
	r, ok := h.rooms[room]
	h.mu.RUnlock()
	if !ok {
		return
	}

	r.mu.RLock()
	defer r.mu.RUnlock()
	for c := range r.clients {
		if c == sender {
			continue
		}
		select {
		case c.send <- msg:
		default:
			// Client send buffer full — drop message.
			logging.Infof("notes: dropping message to slow client %s in room %s", logsafe.User(c.userID), room)
		}
	}
}

// readPump reads messages from the WebSocket and broadcasts them.
func (c *Client) readPump() {
	defer func() {
		c.hub.Leave(c)
		c.conn.Close()
	}()
	c.conn.SetReadLimit(maxMsgSize)
	c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		c.conn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})
	for {
		_, msg, err := c.conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure) {
				logging.Errorf("notes: ws read error in room %s: %v", c.room, err)
			}
			return
		}
		c.hub.Broadcast(c.room, c, msg)
	}
}

// writePump writes messages from the send channel to the WebSocket.
func (c *Client) writePump() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		c.conn.Close()
	}()
	for {
		select {
		case msg, ok := <-c.send:
			c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if !ok {
				c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.BinaryMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
