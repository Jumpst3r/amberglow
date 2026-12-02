package notes

import (
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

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
	corsOrigins := os.Getenv("CORS_ORIGINS")
	if corsOrigins == "" {
		corsOrigins = "http://localhost:5173"
	}
	for _, o := range strings.Split(corsOrigins, ",") {
		if strings.TrimSpace(o) == origin {
			return true
		}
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
	// Notes are typed by a person, so the write budget is generous — but it
	// exists, because nothing else bounded how fast a client could push
	// document bodies into storage (TR-011).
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
// requiredPerm is "read" or "write".
func canAccessNotes(userEmail, docID, requiredPerm string) bool {
	doc, err := db.GetDocument(docID)
	if err != nil {
		return false
	}
	if doc.UserID == userEmail {
		return true
	}
	col, err := db.GetCollectionForDocument(docID)
	if err != nil || col == nil {
		return false
	}
	// Membership is resolved over the collection's ancestors too: a paper in a
	// sub-collection of a shared collection is shared.
	permission, err := db.EffectiveMemberPermission(userEmail, col.ID)
	if err != nil || permission == "" {
		return false
	}
	// "read" is satisfied by any membership; "write" requires write permission.
	if requiredPerm == "write" && permission != "write" {
		return false
	}
	return true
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

// maxNotesBodyBytes caps one notes save: the base64 Yjs state and the
// Markdown rendering of the same note. Typed notes are far smaller; the cap
// bounds what one document's notes can take in storage.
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

		if err := db.UpsertDocumentNotes(docID, u.Email, yjsBytes, body.Markdown); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("notes: upsert error for %s: %v", docID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save notes"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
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
		logging.Ctx(c.Request.Context()).Infof("notes: ws upgrading for %s on doc %s", logsafe.User(u.Email), docID)

		conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			logging.Ctx(c.Request.Context()).Errorf("notes: ws upgrade error for %s: %v", docID, err)
			return
		}

		// Drain the request body so Gin doesn't complain.
		io.Copy(io.Discard, c.Request.Body)

		client := &Client{
			hub:      hub,
			conn:     conn,
			room:     docID,
			userID:   u.Email,
			userName: u.Name,
			send:     make(chan []byte, 256),
		}

		hub.Join(client)
		logging.Go("notes.writePump", func() { client.writePump() })
		logging.Go("notes.readPump", func() { client.readPump() })
	}
}
