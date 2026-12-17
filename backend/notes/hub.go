package notes

import (
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
)

const (
	writeWait  = 10 * time.Second
	pongWait   = 60 * time.Second
	pingPeriod = (pongWait * 9) / 10
	maxMsgSize = 1 << 20 // 1 MB
)

// recheckPeriod is how often an open socket re-checks that its user may still
// edit the document. Access is checked at the upgrade, but a socket can stay
// open for hours: without this, a collaborator removed from the collection, a
// paper moved to the trash, a suspended account or a "sign out everywhere"
// would leave an open editor broadcasting until the tab closed. A variable so
// tests can shorten it.
var recheckPeriod = 30 * time.Second

// stillAllowed reports whether c's user may keep the socket open: the session
// is still valid the way middleware.Auth validates one on every request (the
// account exists, is approved and is on the same token generation), and the
// user still has write access to the document. The session state is cached
// for a few seconds per process (db.GetStatusAndTokenVersionCached), so the
// cost is one access query per socket per recheckPeriod. A variable so tests
// can replace it.
var stillAllowed = func(c *Client) bool {
	status, tv, err := db.GetStatusAndTokenVersionCached(c.userID)
	if err != nil || tv != c.tokenVersion || status != db.UserStatusApproved {
		return false
	}
	return canAccessNotes(c.userID, c.room, "write")
}

// Client represents a single WebSocket connection in a room.
type Client struct {
	hub      *Hub
	conn     *websocket.Conn
	room     string
	userID   string
	userName string
	// tokenVersion is the session's token generation at the upgrade
	// (middleware.UserClaims.TokenVersion), re-checked by stillAllowed.
	tokenVersion int
	send         chan []byte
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
	recheck := time.NewTicker(recheckPeriod)
	defer func() {
		ticker.Stop()
		recheck.Stop()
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
		case <-recheck.C:
			if !stillAllowed(c) {
				// Closing the connection ends readPump too, which leaves
				// the room, so nothing more is broadcast to or from it.
				logging.Infof("notes: closing socket of %s in room %s: access no longer held", logsafe.User(c.userID), c.room)
				c.conn.SetWriteDeadline(time.Now().Add(writeWait))
				c.conn.WriteMessage(websocket.CloseMessage,
					websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "access revoked"))
				return
			}
		}
	}
}
