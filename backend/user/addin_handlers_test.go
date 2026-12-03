package user

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

func TestRevokeOwnAddinKeyRefusesCookieSessions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.DELETE("/api/user/addin-key", func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: "someone@example.org"})
		revokeOwnAddinKeyHandler(c)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/user/addin-key", nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", w.Code)
	}
}

func TestRecentCitableListsNewestFirst(t *testing.T) {
	requireTestDB(t)
	seedBibFeedFixture(t)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/user/citations/recent", func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: feedOwner})
		recentCitableHandler(c)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/user/citations/recent?limit=2", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var got struct {
		Hits []db.SearchHit `json:"hits"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Hits) != 2 {
		t.Fatalf("got %d hits, want 2 (the limit)", len(got.Hits))
	}
	for _, h := range got.Hits {
		if h.Snippet != "" {
			t.Errorf("recent hit carries a snippet: %q", h.Snippet)
		}
	}
}

func TestCitableIndexCarriesMetadataOnly(t *testing.T) {
	requireTestDB(t)
	seedBibFeedFixture(t)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/user/citations/index", func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: feedOwner})
		citableIndexHandler(c)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/user/citations/index", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var got struct {
		Entries   []map[string]any `json:"entries"`
		Truncated bool             `json:"truncated"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Entries) == 0 || got.Truncated {
		t.Fatalf("got %d entries (truncated %v), want the fixture's papers", len(got.Entries), got.Truncated)
	}
	// Notices about the work (retracted, published since) are bibliographic too.
	allowed := map[string]bool{"id": true, "description": true, "authors": true, "venue": true, "pub_year": true, "doi": true, "retraction": true, "published_version": true}
	for _, e := range got.Entries {
		for k := range e {
			if !allowed[k] {
				t.Errorf("index entry carries %q, beyond bibliographic metadata", k)
			}
		}
	}
}

func TestRevokeOwnAddinKeyDeletesOnlyItself(t *testing.T) {
	requireTestDB(t)
	const owner = "addin-revoke@example.test"
	const self = "a1a1a1a1-0000-4000-8000-000000000001"
	const other = "a1a1a1a1-0000-4000-8000-000000000002"
	cleanup := func() {
		db.DB.Exec(`DELETE FROM extension_tokens WHERE user_id = $1`, owner)
		db.DB.Exec(`DELETE FROM users WHERE user_id = $1`, owner)
	}
	cleanup()
	defer cleanup()
	if _, err := db.DB.Exec(`INSERT INTO users (user_id, username, status) VALUES ($1, 'Revoke Test', 'approved')`, owner); err != nil {
		t.Fatalf("seeding user: %v", err)
	}
	expires := time.Now().Add(time.Hour)
	for _, id := range []string{self, other} {
		if err := db.InsertExtensionToken(id, owner, "hash-"+id, "Word", []string{middleware.ScopeCitationsRead}, expires, 0); err != nil {
			t.Fatalf("seeding token: %v", err)
		}
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.DELETE("/api/user/addin-key", func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: owner})
		c.Set("extension_auth", &middleware.ExtensionAuth{TokenID: self, Scopes: []string{middleware.ScopeCitationsRead}})
		revokeOwnAddinKeyHandler(c)
	})
	for i := range 2 { // the second call finds the key gone, which is still success
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/user/addin-key", nil))
		if w.Code != http.StatusNoContent {
			t.Fatalf("call %d: status %d: %s", i+1, w.Code, w.Body.String())
		}
	}

	tokens, err := db.ListExtensionTokens(owner)
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0].ID != other {
		t.Errorf("tokens left = %+v, want only %s", tokens, other)
	}
}
