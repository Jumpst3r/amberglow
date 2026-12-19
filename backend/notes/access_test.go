package notes

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func requireTestDB(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatalf("connecting to the test database: %v", err)
		}
	}
}

const (
	notesOwner   = "notes-acl-owner@example.com"
	notesReader  = "notes-acl-reader@example.com"
	notesWriter  = "notes-acl-writer@example.com"
	notesSideRdr = "notes-acl-side@example.com"
	notesOther   = "notes-acl-other@example.com"
	notesDoc     = "5e7e0001-0000-4000-8000-000000000001"
)

// seedNotesFixture files one paper in two of the owner's collections: the
// primary one is shared with a reader and a writer, the second only with
// notesSideRdr.
func seedNotesFixture(t *testing.T) {
	t.Helper()
	cleanup := func() {
		db.DB.Exec(`DELETE FROM documents WHERE id = $1`, notesDoc)
		db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, notesOwner)
		db.DB.Exec(`DELETE FROM users WHERE user_id = ANY($1)`, "{"+strings.Join([]string{notesOwner, notesReader, notesWriter, notesSideRdr, notesOther}, ",")+"}")
	}
	cleanup()
	t.Cleanup(cleanup)
	for _, u := range []string{notesOwner, notesReader, notesWriter, notesSideRdr, notesOther} {
		if _, err := db.DB.Exec(`INSERT INTO users (user_id, username, status) VALUES ($1, $1, $2)`, u, db.UserStatusApproved); err != nil {
			t.Fatal(err)
		}
	}
	var primary, side string
	if err := db.DB.QueryRow(`INSERT INTO collections (owner_id, name) VALUES ($1, 'Primary') RETURNING id`, notesOwner).Scan(&primary); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.QueryRow(`INSERT INTO collections (owner_id, name) VALUES ($1, 'Side') RETURNING id`, notesOwner).Scan(&side); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`
		INSERT INTO documents (id, file_name, description, user_id, user_name, collection, collection_id)
		VALUES ($1, 'n.pdf', 'Notes paper', $2, 'O', 'Primary', $3)`, notesDoc, notesOwner, primary); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO document_collections (document_id, collection_id) VALUES ($1, $2), ($1, $3)`, notesDoc, primary, side); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`
		INSERT INTO collection_members (collection_id, user_id, permission)
		VALUES ($1, $2, 'read'), ($1, $3, 'write'), ($4, $5, 'read')`,
		primary, notesReader, notesWriter, side, notesSideRdr); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertDocumentNotes(notesDoc, notesOwner, []byte{1, 2, 3}, "# notes"); err != nil {
		t.Fatal(err)
	}
}

func TestCanAccessNotesFollowsDocumentAccess(t *testing.T) {
	requireTestDB(t)
	seedNotesFixture(t)

	cases := []struct {
		user, perm string
		want       bool
	}{
		{notesOwner, "write", true},
		{notesWriter, "write", true},
		{notesReader, "read", true},
		{notesReader, "write", false},
		// Shared through a collection other than the paper's primary one.
		{notesSideRdr, "read", true},
		{notesOther, "read", false},
	}
	for _, tc := range cases {
		if got := canAccessNotes(tc.user, notesDoc, tc.perm); got != tc.want {
			t.Errorf("canAccessNotes(%s, %s) = %v, want %v", tc.user, tc.perm, got, tc.want)
		}
	}

	if _, md, _, _, err := db.GetDocumentNotes(notesDoc); err != nil || md != "# notes" {
		t.Fatalf("notes before trashing: %q, %v", md, err)
	}
	if _, err := db.DB.Exec(`UPDATE documents SET deleted_at = NOW() WHERE id = $1`, notesDoc); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{notesOwner, notesWriter, notesReader} {
		if canAccessNotes(u, notesDoc, "read") {
			t.Errorf("%s can still read the notes of a trashed paper", u)
		}
	}
	if state, md, _, _, err := db.GetDocumentNotes(notesDoc); err != nil || md != "" || len(state) != 0 {
		t.Errorf("GetDocumentNotes on a trashed paper = %q, %v; want empty", md, err)
	}
}

func TestStillAllowedRechecksSessionAndAccess(t *testing.T) {
	requireTestDB(t)
	seedNotesFixture(t)

	c := &Client{userID: notesWriter, room: notesDoc}
	if !stillAllowed(c) {
		t.Fatal("writer with a current session should keep the socket")
	}

	// Signing out everywhere bumps the token generation.
	if err := db.BumpTokenVersion(notesWriter); err != nil {
		t.Fatal(err)
	}
	if stillAllowed(c) {
		t.Error("socket kept after the session's token version changed")
	}
	tv, err := db.GetTokenVersion(notesWriter)
	if err != nil {
		t.Fatal(err)
	}
	c.tokenVersion = tv
	if !stillAllowed(c) {
		t.Fatal("socket on the current token version refused")
	}

	// The token the socket opened with has expired, or the session has
	// reached its maximum age.
	c.expiresAt = time.Now().Add(-time.Second)
	if stillAllowed(c) {
		t.Error("socket kept after its session token expired")
	}
	c.expiresAt = time.Now().Add(time.Hour)
	c.sessionEnd = time.Now().Add(-time.Second)
	if stillAllowed(c) {
		t.Error("socket kept after its session reached its maximum age")
	}
	c.sessionEnd = time.Now().Add(time.Hour)
	if !stillAllowed(c) {
		t.Fatal("socket within its token's and session's lifetime refused")
	}

	// Removed from the collection.
	if _, err := db.DB.Exec(`DELETE FROM collection_members WHERE user_id = $1`, notesWriter); err != nil {
		t.Fatal(err)
	}
	if stillAllowed(c) {
		t.Error("socket kept after write access was removed")
	}

	// An owner whose account is no longer approved.
	o := &Client{userID: notesOwner, room: notesDoc}
	if !stillAllowed(o) {
		t.Fatal("owner refused")
	}
	if _, err := db.DB.Exec(`UPDATE users SET status = 'suspended' WHERE user_id = $1`, notesOwner); err != nil {
		t.Fatal(err)
	}
	// The session state is cached for a few seconds (sessionStateTTL), as it
	// is for every request.
	deadline := time.Now().Add(7 * time.Second)
	for stillAllowed(o) {
		if time.Now().After(deadline) {
			t.Fatal("socket kept after the account lost approval")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// An open socket is closed once its user no longer passes the re-check.
func TestSocketClosedWhenAccessLost(t *testing.T) {
	var allowed atomic.Bool
	allowed.Store(true)
	prevCheck, prevPeriod := stillAllowed, recheckPeriod
	stillAllowed = func(*Client) bool { return allowed.Load() }
	recheckPeriod = 20 * time.Millisecond
	t.Cleanup(func() { stillAllowed, recheckPeriod = prevCheck, prevPeriod })

	hub := NewHub()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		c := &Client{hub: hub, conn: conn, room: "room", userID: "u", send: make(chan []byte, 8)}
		hub.Join(c)
		go c.writePump()
		go c.readPump()
	}))
	defer srv.Close()

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// Still allowed: the socket stays open across several re-checks.
	conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if _, _, err := conn.ReadMessage(); err == nil || websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
		t.Fatalf("socket closed while access was held: %v", err)
	}
	conn.Close()

	conn, _, err = websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	allowed.Store(false)
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, _, err = conn.ReadMessage()
	if !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
		t.Fatalf("read after access was lost: %v, want a policy-violation close", err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		hub.mu.RLock()
		n := len(hub.rooms)
		hub.mu.RUnlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("closed client still in its room")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
