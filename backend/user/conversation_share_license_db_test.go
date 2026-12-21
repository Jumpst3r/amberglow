package user

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/gin-gonic/gin"
)

func TestConversationShareRefusedForRestrictedSources(t *testing.T) {
	requireTestDB(t)
	const (
		owner     = "license-share-owner@example.com"
		openDoc   = "1c0e0002-0002-4000-8000-000000000001"
		closedDoc = "1c0e0002-0002-4000-8000-000000000002"
	)
	cleanup := func() {
		db.DB.Exec(`DELETE FROM conversations WHERE user_email = $1`, owner)
		db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, owner)
	}
	cleanup()
	t.Cleanup(cleanup)
	for _, id := range []string{openDoc, closedDoc} {
		if _, err := db.DB.Exec(`INSERT INTO documents (id, file_name, description, user_id, user_name) VALUES ($1, 'p.pdf', $2, $3, 'O')`, id, "Paper "+id, owner); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SetDocumentLicense(openDoc, "cc-by", "", "arxiv"); err != nil {
		t.Fatal(err)
	}
	newCitingConv := func(structured string, docs ...string) string {
		var sources []map[string]any
		for _, d := range docs {
			sources = append(sources, map[string]any{"doc_id": d, "page": 1})
		}
		raw, _ := json.Marshal(sources)
		var id string
		if err := db.DB.QueryRow(`INSERT INTO conversations (id, user_email, query, answer, structured_answer, sources) VALUES (gen_random_uuid(), $1, 'q', 'an answer', $3, $2) RETURNING id`, owner, raw, structured).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	newConv := func(docs ...string) string { return newCitingConv("", docs...) }

	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/api/user")
	g.Use(func(c *gin.Context) { c.Set("user", &middleware.UserClaims{Email: owner}); c.Next() })
	RegisterShareRoutes(g)
	do := func(method, path string) (int, map[string]any) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}

	// Only permissive sources: shareable.
	ok := newConv(openDoc, openDoc)
	if code, body := do(http.MethodGet, "/api/user/conversations/"+ok+"/share-links"); code != 200 || body["shareable"] != true {
		t.Errorf("list: %d %v", code, body)
	}
	if code, body := do(http.MethodPost, "/api/user/conversations/"+ok+"/share-links"); code != http.StatusCreated {
		t.Errorf("create: %d %v", code, body)
	}

	// One source with an unchecked (so unknown) licence: refused.
	mixed := newConv(openDoc, closedDoc)
	code, body := do(http.MethodPost, "/api/user/conversations/"+mixed+"/share-links")
	if code != http.StatusForbidden || body["code"] != "license_restricted" {
		t.Fatalf("create with restricted source: %d %v", code, body)
	}
	restricted, _ := body["restricted_sources"].([]any)
	if len(restricted) != 1 || restricted[0].(map[string]any)["doc_id"] != closedDoc || restricted[0].(map[string]any)["pending"] != true {
		t.Errorf("restricted = %v", restricted)
	}
	if code, body := do(http.MethodGet, "/api/user/conversations/"+mixed+"/share-links"); code != 200 || body["shareable"] != false {
		t.Errorf("list: %d %v", code, body)
	}

	// A paper research only read, which the answer does not cite, does not
	// hold the link back (UI audit #55): a public link neither shows nor
	// serves it.
	citesOpen := newCitingConv(`{"tldr":"t","parts":[{"markdown":"m","references":[{"source_index":1,"quote":"q"}]}]}`, openDoc, closedDoc)
	if code, body := do(http.MethodGet, "/api/user/conversations/"+citesOpen+"/share-links"); code != 200 || body["shareable"] != true {
		t.Errorf("an uncited unchecked paper blocked sharing: %d %v", code, body)
	}
	// Cited, it does, and the sharer is told the paper needs a DOI before
	// its licence can be checked (it has none, nor an address).
	citesClosed := newCitingConv(`{"tldr":"t","markdown":"See [^2 | q]."}`, openDoc, closedDoc)
	code, body = do(http.MethodPost, "/api/user/conversations/"+citesClosed+"/share-links")
	restricted, _ = body["restricted_sources"].([]any)
	if code != http.StatusForbidden || len(restricted) != 1 || restricted[0].(map[string]any)["doc_id"] != closedDoc ||
		restricted[0].(map[string]any)["needs_identifier"] != true {
		t.Errorf("cited unchecked paper: %d %v", code, body)
	}
	// With a DOI it will be looked up, so it is only waiting.
	if _, err := db.DB.Exec(`UPDATE documents SET doi = '10.5555/closed' WHERE id = $1`, closedDoc); err != nil {
		t.Fatal(err)
	}
	_, body = do(http.MethodPost, "/api/user/conversations/"+citesClosed+"/share-links")
	restricted, _ = body["restricted_sources"].([]any)
	if len(restricted) != 1 || restricted[0].(map[string]any)["pending"] != true || restricted[0].(map[string]any)["needs_identifier"] != nil {
		t.Errorf("cited paper with a DOI: %v", restricted)
	}

	// Its licence found and still restrictive: still refused, now named.
	if err := db.SetDocumentLicense(closedDoc, "arxiv-nonexclusive", "", "arxiv"); err != nil {
		t.Fatal(err)
	}
	_, body = do(http.MethodPost, "/api/user/conversations/"+mixed+"/share-links")
	restricted, _ = body["restricted_sources"].([]any)
	if len(restricted) != 1 || restricted[0].(map[string]any)["pending"] != false || restricted[0].(map[string]any)["license"] != "arxiv-nonexclusive" {
		t.Errorf("restricted = %v", restricted)
	}
}

// A public link draws on its creator's authority over every cited paper: a
// paper that is trashed, deleted or no longer readable by them restricts it
// just as a restrictive licence does.
func TestConversationRestrictedSourcesRequiresSharerAccess(t *testing.T) {
	requireTestDB(t)
	const (
		sharer   = "license-access-sharer@example.com"
		colOwner = "license-access-owner@example.com"
		ownDoc   = "1c0e0003-0003-4000-8000-000000000001"
		sharedDc = "1c0e0003-0003-4000-8000-000000000002"
		goneDoc  = "1c0e0003-0003-4000-8000-000000000003"
	)
	cleanup := func() {
		db.DB.Exec(`DELETE FROM documents WHERE user_id IN ($1, $2)`, sharer, colOwner)
		db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, colOwner)
	}
	cleanup()
	t.Cleanup(cleanup)
	var colID string
	if err := db.DB.QueryRow(`INSERT INTO collections (owner_id, name) VALUES ($1, 'Shared') RETURNING id`, colOwner).Scan(&colID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO documents (id, file_name, description, user_id, user_name) VALUES ($1, 'p.pdf', 'Own', $2, 'S')`, ownDoc, sharer); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO documents (id, file_name, description, user_id, user_name, collection, collection_id) VALUES ($1, 'q.pdf', 'Shared', $2, 'O', 'Shared', $3)`, sharedDc, colOwner, colID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO document_collections (document_id, collection_id) VALUES ($1, $2)`, sharedDc, colID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO collection_members (collection_id, user_id, permission) VALUES ($1, $2, 'read')`, colID, sharer); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{ownDoc, sharedDc} {
		if err := db.SetDocumentLicense(id, "cc-by", "", "arxiv"); err != nil {
			t.Fatal(err)
		}
	}
	conv := func(docs ...string) *db.Conversation {
		var sources []map[string]any
		for _, d := range docs {
			sources = append(sources, map[string]any{"doc_id": d, "description": "Title of " + d})
		}
		sources = append(sources, map[string]any{"doc_id": "external:10.1/x", "external": true})
		raw, _ := json.Marshal(sources)
		return &db.Conversation{Sources: raw}
	}
	restrictedIDs := func(c *db.Conversation) []string {
		t.Helper()
		got, err := ConversationRestrictedSources(c, sharer)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range got {
			if !r.Unavailable || r.Title != "Title of "+r.DocID {
				t.Errorf("restricted source %+v: want unavailable, named from the conversation", r)
			}
			ids = append(ids, r.DocID)
		}
		return ids
	}

	if got := restrictedIDs(conv(ownDoc, sharedDc)); len(got) != 0 {
		t.Fatalf("readable permissive sources restricted: %v", got)
	}
	// A paper that does not exist (deleted for good) restricts the link.
	if got := restrictedIDs(conv(ownDoc, goneDoc)); len(got) != 1 || got[0] != goneDoc {
		t.Errorf("missing paper: restricted = %v", got)
	}
	// So does leaving the collection a cited paper came from.
	if _, err := db.DB.Exec(`DELETE FROM collection_members WHERE user_id = $1`, sharer); err != nil {
		t.Fatal(err)
	}
	if got := restrictedIDs(conv(ownDoc, sharedDc)); len(got) != 1 || got[0] != sharedDc {
		t.Errorf("unreadable paper: restricted = %v", got)
	}
	// And trashing one, even with a permissive licence.
	if _, err := db.DB.Exec(`UPDATE documents SET deleted_at = NOW() WHERE id = $1`, ownDoc); err != nil {
		t.Fatal(err)
	}
	if got := restrictedIDs(conv(ownDoc)); len(got) != 1 || got[0] != ownDoc {
		t.Errorf("trashed paper: restricted = %v", got)
	}
}
