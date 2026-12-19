package notes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// One account cannot hold more notes sockets open than maxSocketsPerUser; a
// slot comes back when a socket closes.
func TestNotesSocketsAreCappedPerAccount(t *testing.T) {
	requireTestDB(t)
	seedNotesFixture(t)
	prev := maxSocketsPerUser
	maxSocketsPerUser = 2
	t.Cleanup(func() { maxSocketsPerUser = prev })

	gin.SetMode(gin.TestMode)
	hub := NewHub()
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("user", &middleware.UserClaims{Email: notesOwner}); c.Next() })
	r.GET("/documents/:id/notes/ws", wsHandler(hub))
	srv := httptest.NewServer(r)
	defer srv.Close()
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/documents/" + notesDoc + "/notes/ws"
	dial := func() (*websocket.Conn, int) {
		t.Helper()
		conn, resp, err := websocket.DefaultDialer.Dial(url, nil)
		if err != nil {
			if resp == nil {
				t.Fatal(err)
			}
			return nil, resp.StatusCode
		}
		return conn, http.StatusSwitchingProtocols
	}

	first, code := dial()
	if first == nil {
		t.Fatalf("first socket: %d", code)
	}
	second, code := dial()
	if second == nil {
		t.Fatalf("second socket: %d", code)
	}
	defer second.Close()
	if conn, code := dial(); conn != nil || code != http.StatusTooManyRequests {
		if conn != nil {
			conn.Close()
		}
		t.Fatalf("a socket past the cap got %d, want 429", code)
	}

	first.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		conn, code := dial()
		if conn != nil {
			conn.Close()
			break
		}
		if code != http.StatusTooManyRequests || time.Now().After(deadline) {
			t.Fatalf("after closing one, a new socket got %d", code)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestReleaseWithoutReserveDoesNotUnderflow(t *testing.T) {
	h := NewHub()
	h.release("u")
	if h.openTotal != 0 || len(h.open) != 0 {
		t.Fatalf("open = %v, total = %d", h.open, h.openTotal)
	}
}
