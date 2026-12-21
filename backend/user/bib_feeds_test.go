package user

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

const (
	feedOwner    = "bib-feed-owner@example.com"
	feedStranger = "bib-feed-stranger@example.com"
)

// bibFeedRouter mounts the owner endpoints behind a stub session for userID,
// and the public endpoint with no session at all, as main.go does.
func bibFeedRouter(userID string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	authed := r.Group("/api/user")
	authed.Use(func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: userID})
		c.Next()
	})
	RegisterBibFeedRoutes(authed)
	RegisterPublicBibFeedRoutes(r.Group("/api"))
	return r
}

func doRequest(r *gin.Engine, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

// seedBibFeedFixture gives the owner a "Thesis" collection with two papers,
// an empty collection, and one unfiled paper; and gives a stranger a
// collection of their own. It returns the collection ids.
func seedBibFeedFixture(t *testing.T) (thesisID, emptyID, strangerColID string) {
	t.Helper()
	cleanup := func() {
		for _, u := range []string{feedOwner, feedStranger} {
			db.DB.Exec(`DELETE FROM document_collections WHERE document_id IN (SELECT id FROM documents WHERE user_id = $1)`, u)
			db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, u)
			db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, u)
			db.DB.Exec(`DELETE FROM users WHERE user_id = $1`, u)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	for _, u := range []string{feedOwner, feedStranger} {
		if _, err := db.DB.Exec(`INSERT INTO users (user_id, username, status) VALUES ($1, $1, $2)`, u, db.UserStatusApproved); err != nil {
			t.Fatalf("seeding user %s: %v", u, err)
		}
	}
	newCollection := func(owner, name string) string {
		var id string
		if err := db.DB.QueryRow(`INSERT INTO collections (owner_id, name) VALUES ($1, $2) RETURNING id`, owner, name).Scan(&id); err != nil {
			t.Fatalf("creating collection %q: %v", name, err)
		}
		return id
	}
	thesisID = newCollection(feedOwner, "Thesis")
	emptyID = newCollection(feedOwner, "Empty")
	strangerColID = newCollection(feedStranger, "Theirs")

	addDoc := func(id, title, collection, collectionID string) {
		var colID any
		if collectionID != "" {
			colID = collectionID
		}
		if _, err := db.DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, user_id, user_name, collection, collection_id, pub_year)
			VALUES ($1, $2, $3, 'Ada Lovelace', $4, 'Owner', $5, $6, '2021')`,
			id, title+".pdf", title, feedOwner, collection, colID); err != nil {
			t.Fatalf("seeding document %q: %v", title, err)
		}
		if collectionID != "" {
			if _, err := db.DB.Exec(`
				INSERT INTO document_collections (document_id, collection_id) VALUES ($1, $2)
				ON CONFLICT DO NOTHING`, id, collectionID); err != nil {
				t.Fatalf("filing document %q: %v", title, err)
			}
		}
	}
	addDoc("b1b1b1b1-0000-0000-0000-000000000001", "Analytical Engines Revisited", "Thesis", thesisID)
	addDoc("b1b1b1b1-0000-0000-0000-000000000002", "Notes on the Bernoulli Numbers", "Thesis", thesisID)
	addDoc("b1b1b1b1-0000-0000-0000-000000000003", "An Unfiled Aside", "", "")
	return thesisID, emptyID, strangerColID
}

func createFeed(t *testing.T, r *gin.Engine, scope string) string {
	t.Helper()
	w := doRequest(r, http.MethodPost, "/api/user/bib-feeds/"+scope)
	if w.Code != http.StatusOK {
		t.Fatalf("POST bib-feeds/%s = %d: %s", scope, w.Code, w.Body.String())
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decoding feed: %v", err)
	}
	if !strings.HasPrefix(body.Path, "/api/bib/") || !strings.HasSuffix(body.Path, ".bib") {
		t.Fatalf("feed path %q has the wrong shape", body.Path)
	}
	return body.Path
}

func TestBibFeedServesCollectionWithoutSession(t *testing.T) {
	requireTestDB(t)
	// The link is shown again from its sealed copy, keyed from JWT_SECRET.
	t.Setenv("JWT_SECRET", "bib-feed-test-secret-bib-feed-test-secret")
	thesisID, _, _ := seedBibFeedFixture(t)
	r := bibFeedRouter(feedOwner)

	if w := doRequest(r, http.MethodGet, "/api/user/bib-feeds/"+thesisID); w.Code != http.StatusNotFound {
		t.Fatalf("GET before any feed = %d, want 404", w.Code)
	}
	path := createFeed(t, r, thesisID)

	if w := doRequest(r, http.MethodGet, "/api/user/bib-feeds/"+thesisID); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), path) {
		t.Fatalf("GET after create = %d %s, want the same link back", w.Code, w.Body.String())
	}

	w := doRequest(r, http.MethodGet, path)
	if w.Code != http.StatusOK {
		t.Fatalf("public GET = %d: %s", w.Code, w.Body.String())
	}
	got := w.Body.String()
	for _, want := range []string{"Analytical Engines Revisited", "Notes on the Bernoulli Numbers", "@"} {
		if !strings.Contains(got, want) {
			t.Errorf("feed is missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "An Unfiled Aside") {
		t.Errorf("collection feed leaked a paper from outside the collection:\n%s", got)
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/x-bibtex") {
		t.Errorf("Content-Type = %q", ct)
	}
}

func TestBibFeedLibraryScopeCoversEverything(t *testing.T) {
	requireTestDB(t)
	seedBibFeedFixture(t)
	r := bibFeedRouter(feedOwner)

	got := doRequest(r, http.MethodGet, createFeed(t, r, "__all")).Body.String()
	for _, want := range []string{"Analytical Engines Revisited", "An Unfiled Aside"} {
		if !strings.Contains(got, want) {
			t.Errorf("library feed is missing %q", want)
		}
	}
}

func TestBibFeedRotationAndDeletionKillTheOldLink(t *testing.T) {
	requireTestDB(t)
	thesisID, _, _ := seedBibFeedFixture(t)
	r := bibFeedRouter(feedOwner)

	first := createFeed(t, r, thesisID)
	second := createFeed(t, r, thesisID)
	if first == second {
		t.Fatal("rotating a feed returned the same link")
	}
	if w := doRequest(r, http.MethodGet, first); w.Code != http.StatusNotFound {
		t.Errorf("rotated-out link = %d, want 404", w.Code)
	}
	if w := doRequest(r, http.MethodGet, second); w.Code != http.StatusOK {
		t.Errorf("new link = %d, want 200", w.Code)
	}

	if w := doRequest(r, http.MethodDelete, "/api/user/bib-feeds/"+thesisID); w.Code != http.StatusOK {
		t.Fatalf("DELETE = %d", w.Code)
	}
	if w := doRequest(r, http.MethodGet, second); w.Code != http.StatusNotFound {
		t.Errorf("deleted link = %d, want 404", w.Code)
	}
}

func TestBibFeedRefusesOtherPeoplesCollections(t *testing.T) {
	requireTestDB(t)
	_, _, strangerColID := seedBibFeedFixture(t)
	r := bibFeedRouter(feedOwner)

	if w := doRequest(r, http.MethodPost, "/api/user/bib-feeds/"+strangerColID); w.Code != http.StatusNotFound {
		t.Errorf("POST on someone else's collection = %d, want 404", w.Code)
	}
	if w := doRequest(r, http.MethodPost, "/api/user/bib-feeds/not-a-collection"); w.Code != http.StatusBadRequest {
		t.Errorf("POST on a malformed scope = %d, want 400", w.Code)
	}
}

func TestBibFeedEmptyCollectionStillAnswers(t *testing.T) {
	requireTestDB(t)
	_, emptyID, _ := seedBibFeedFixture(t)
	r := bibFeedRouter(feedOwner)

	w := doRequest(r, http.MethodGet, createFeed(t, r, emptyID))
	if w.Code != http.StatusOK {
		t.Fatalf("empty collection feed = %d, want 200 so Overleaf can link it", w.Code)
	}
	if strings.Contains(w.Body.String(), "@") {
		t.Errorf("empty collection produced entries: %s", w.Body.String())
	}
}

func TestBibFeedDiesWithTheOwnersAccess(t *testing.T) {
	requireTestDB(t)
	thesisID, _, _ := seedBibFeedFixture(t)
	r := bibFeedRouter(feedOwner)
	path := createFeed(t, r, thesisID)

	if _, err := db.DB.Exec(`UPDATE users SET status = $1 WHERE user_id = $2`, db.UserStatusPending, feedOwner); err != nil {
		t.Fatal(err)
	}
	if w := doRequest(r, http.MethodGet, path); w.Code != http.StatusNotFound {
		t.Errorf("feed of an unapproved owner = %d, want 404", w.Code)
	}
	if _, err := db.DB.Exec(`UPDATE users SET status = $1 WHERE user_id = $2`, db.UserStatusApproved, feedOwner); err != nil {
		t.Fatal(err)
	}

	if n, err := db.DeleteBibFeedsForUser(feedOwner); err != nil || n != 1 {
		t.Fatalf("DeleteBibFeedsForUser = %d, %v; want 1", n, err)
	}
	if w := doRequest(r, http.MethodGet, path); w.Code != http.StatusNotFound {
		t.Errorf("feed after revoke-all = %d, want 404", w.Code)
	}
}

func TestBibFeedRejectsMalformedTokensWithoutALookup(t *testing.T) {
	r := bibFeedRouter(feedOwner)
	for _, p := range []string{"/api/bib/short.bib", "/api/bib/" + strings.Repeat("a", 200)} {
		if w := doRequest(r, http.MethodGet, p); w.Code != http.StatusNotFound && w.Code != http.StatusTooManyRequests {
			t.Errorf("GET %s = %d, want 404", p, w.Code)
		}
	}
}

func TestBibFeedForATag(t *testing.T) {
	requireTestDB(t)
	seedBibFeedFixture(t)
	t.Cleanup(func() {
		db.DB.Exec(`DELETE FROM tags WHERE user_id IN ($1, $2)`, feedOwner, feedStranger)
	})
	chapter, err := db.GetOrCreateTag(feedOwner, "Chapter 2", "")
	if err != nil {
		t.Fatal(err)
	}
	theirs, _ := db.GetOrCreateTag(feedStranger, "Theirs", "")
	// One filed paper and the unfiled one: a tag cuts across collections.
	for _, id := range []string{"b1b1b1b1-0000-0000-0000-000000000001", "b1b1b1b1-0000-0000-0000-000000000003"} {
		if err := db.SetDocumentTags(id, []string{chapter.ID}); err != nil {
			t.Fatal(err)
		}
	}
	r := bibFeedRouter(feedOwner)

	path := createFeed(t, r, "tag:"+chapter.ID)
	libPath := createFeed(t, r, "__all")
	if path == libPath {
		t.Fatal("the tag's feed replaced the library's")
	}
	w := doRequest(r, http.MethodGet, path)
	if w.Code != http.StatusOK {
		t.Fatalf("public GET = %d: %s", w.Code, w.Body.String())
	}
	got := w.Body.String()
	if !strings.Contains(got, "Analytical Engines Revisited") || !strings.Contains(got, "An Unfiled Aside") || strings.Contains(got, "Bernoulli") {
		t.Errorf("tag feed should hold exactly the tagged papers:\n%s", got)
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), "Chapter_2.bib") {
		t.Errorf("feed file name = %q, want it named after the tag", w.Header().Get("Content-Disposition"))
	}

	if w := doRequest(r, http.MethodPost, "/api/user/bib-feeds/tag:"+theirs.ID); w.Code != http.StatusNotFound {
		t.Errorf("feed for someone else's tag = %d, want 404", w.Code)
	}
	if w := doRequest(r, http.MethodPost, "/api/user/bib-feeds/tag:nope"); w.Code != http.StatusBadRequest {
		t.Errorf("feed for a malformed tag = %d, want 400", w.Code)
	}

	// Deleting the tag takes its feed with it, and leaves the library's.
	if err := db.DeleteTag(feedOwner, chapter.ID); err != nil {
		t.Fatal(err)
	}
	if w := doRequest(r, http.MethodGet, path); w.Code != http.StatusNotFound {
		t.Errorf("feed after its tag was deleted = %d, want 404", w.Code)
	}
	if w := doRequest(r, http.MethodGet, libPath); w.Code != http.StatusOK {
		t.Errorf("library feed after deleting a tag = %d, want 200", w.Code)
	}
}
