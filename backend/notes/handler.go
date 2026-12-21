package notes

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/Jumpst3r/amberglow/backend/authz"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// allowedWSOrigin reports whether the request's Origin header is one we accept
// for a WebSocket upgrade. The auth cookie (SameSite=Strict) is the primary
// control, but validating Origin is defense-in-depth against cross-site
// WebSocket hijacking should that policy ever be relaxed. Non-browser clients
// send no Origin and are allowed through (they still need a valid cookie/token).
func allowedWSOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	// Mirror the CORS allow-list used by the API (CORS_ORIGINS, comma-separated),
	// defaulting to the dev frontend origin.
	if middleware.OriginAllowed(origin, middleware.AllowedOrigins()) {
		return true
	}
	// Same-origin: Origin scheme+host matches the request Host.
	if host := r.Host; host != "" {
		if origin == "http://"+host || origin == "https://"+host {
			return true
		}
	}
	return false
}

var upgrader = websocket.Upgrader{
	CheckOrigin: allowedWSOrigin,
}

// RegisterRoutes adds notes endpoints to the user router group.
func RegisterRoutes(r *gin.RouterGroup, hub *Hub) {
	r.GET("/documents/:id/notes", getNotesHandler)
	// Notes are typed by a person, so the write budget is generous, but it
	// bounds how fast a client can push document bodies into storage.
	r.PUT("/documents/:id/notes",
		middleware.MaxBody(maxNotesBodyBytes),
		middleware.RateLimiter(middleware.WriteLimit()),
		putNotesHandler(hub))
	// A socket holds a connection and a document in memory for as long as it
	// lives, so opening one is both rate- and concurrency-limited.
	r.GET("/documents/:id/notes/ws",
		middleware.RateLimiter(middleware.NotesSessionLimit()),
		wsHandler(hub))
}

// canAccessNotes checks whether the user can access notes for a document.
// requiredPerm is "read" or "write". It goes through the same rules as every
// other document route (db.DocumentAccess): a trashed paper's notes are out of
// reach, and a paper shared through any of its collections, or one above
// them, is shared.
func canAccessNotes(userEmail, docID, requiredPerm string) bool {
	access := db.DocumentAccess(authz.Subject{UserID: userEmail}, docID)
	switch requiredPerm {
	case "write":
		return access == authz.Owner || access == authz.Write
	default:
		return access.CanRead()
	}
}

func getNotesHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	docID := c.Param("id")
	if !canAccessNotes(u.Email, docID, "read") {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}

	yjsState, markdown, _, _, err := db.GetDocumentNotes(docID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("notes: get error for %s: %v", docID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load notes"})
		return
	}

	encoded := ""
	if len(yjsState) > 0 {
		encoded = base64.StdEncoding.EncodeToString(yjsState)
	}
	c.JSON(http.StatusOK, gin.H{
		"yjs_state": encoded,
		"markdown":  markdown,
	})
}

// maxNotesBodyBytes caps one notes save request: the base64 Yjs state and
// the Markdown rendering of the same note, as JSON. The note itself is held
// to db.MaxNoteBytes (2 MiB) when it grows; the request ceiling stays at the
// 8 MiB that note sizes were once capped by, so a note saved larger before
// that can still be opened, trimmed and saved.
const maxNotesBodyBytes int64 = 8 << 20

func putNotesHandler(hub *Hub) gin.HandlerFunc {
	return func(c *gin.Context) {
		u := middleware.GetUser(c)
		if u == nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		docID := c.Param("id")
		if !canAccessNotes(u.Email, docID, "write") {
			c.JSON(http.StatusForbidden, gin.H{"error": "write access required"})
			return
		}

		var body struct {
			YjsState string `json:"yjs_state"`
			Markdown string `json:"markdown"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			if middleware.BodyTooLarge(err) {
				middleware.RespondBodyTooLarge(c)
				return
			}
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
			return
		}

		var yjsBytes []byte
		if body.YjsState != "" {
			var err error
			yjsBytes, err = base64.StdEncoding.DecodeString(body.YjsState)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid base64 yjs_state"})
				return
			}
		}

		if !noteFits(c, docID, int64(len(yjsBytes)+len(body.Markdown))) {
			return
		}

		if err := db.UpsertDocumentNotes(docID, u.Email, yjsBytes, body.Markdown); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("notes: upsert error for %s: %v", docID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save notes"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}

// noteFits refuses, writing the response, a save that grows a note past
// db.MaxNoteBytes (413 note_too_large) or grows it while the paper's owner,
// whose storage notes count against, has no room (413 with the storage-limit
// refusal). A save that keeps the note's size or shrinks it always passes,
// so a note over either limit can still be trimmed. A size or usage read
// that fails lets the save through below the cap: losing typed notes would
// be the worse failure, and the cap still bounds it.
func noteFits(c *gin.Context, docID string, newSize int64) bool {
	oldSize, err := db.DocumentNotesBytes(docID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Warnf("notes: read size of %s: %v", docID, err)
		oldSize = 0
	}
	growth := newSize - oldSize
	if growth <= 0 {
		return true
	}
	if newSize > db.MaxNoteBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{
			"error": fmt.Sprintf("These notes are too long to save: one paper's notes can be at most %s. Shorten them, or move part of them to another paper.", db.FormatBytes(db.MaxNoteBytes)),
			"code":  "note_too_large",
		})
		return false
	}
	owner, err := db.GetDocumentOwner(docID)
	if err != nil || owner == "" {
		return true
	}
	err = db.CheckDataGrowth(owner, growth)
	var limitErr *db.StorageLimitError
	if errors.As(err, &limitErr) {
		c.JSON(http.StatusRequestEntityTooLarge, limitErr.ResponseBody())
		return false
	}
	if err != nil {
		logging.Ctx(c.Request.Context()).Warnf("notes: storage check for %s: %v", docID, err)
	}
	return true
}

func wsHandler(hub *Hub) gin.HandlerFunc {
	return func(c *gin.Context) {
		u := middleware.GetUser(c)
		if u == nil {
			logging.Ctx(c.Request.Context()).Infof("notes: ws rejected – no auth for %s", c.Request.URL.Path)
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		docID := c.Param("id")
		if !canAccessNotes(u.Email, docID, "write") {
			logging.Ctx(c.Request.Context()).Infof("notes: ws rejected – %s has no write access to doc %s", logsafe.User(u.Email), docID)
			c.JSON(http.StatusForbidden, gin.H{"error": "write access required"})
			return
		}
		if !hub.reserve(u.Email) {
			logging.Ctx(c.Request.Context()).Infof("notes: ws refused – %s has too many notes sockets open", logsafe.User(u.Email))
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many notes open at once; close some and try again"})
			return
		}
		logging.Ctx(c.Request.Context()).Infof("notes: ws upgrading for %s on doc %s", logsafe.User(u.Email), docID)

		conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			hub.release(u.Email)
			logging.Ctx(c.Request.Context()).Errorf("notes: ws upgrade error for %s: %v", docID, err)
			return
		}

		// Drain the request body so Gin doesn't complain.
		io.Copy(io.Discard, c.Request.Body)

		client := &Client{
			hub:          hub,
			conn:         conn,
			room:         docID,
			userID:       u.Email,
			userName:     u.Name,
			tokenVersion: u.TokenVersion,
			send:         make(chan []byte, 256),
		}
		if u.ExpiresAt != nil {
			client.expiresAt = u.ExpiresAt.Time
		}
		if start := u.SessionStart(); !start.IsZero() {
			client.sessionEnd = start.Add(middleware.SessionMaxAge())
		}

		hub.Join(client)
		logging.Go("notes.writePump", func() { client.writePump() })
		logging.Go("notes.readPump", func() { client.readPump() })
	}
}
