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
	newConv := func(docs ...string) string {
		var sources []map[string]any
		for _, d := range docs {
			sources = append(sources, map[string]any{"doc_id": d, "page": 1})
		}
		raw, _ := json.Marshal(sources)
		var id string
		if err := db.DB.QueryRow(`INSERT INTO conversations (id, user_email, query, answer, sources) VALUES (gen_random_uuid(), $1, 'q', 'an answer', $2) RETURNING id`, owner, raw).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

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
