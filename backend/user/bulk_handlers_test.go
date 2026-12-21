package user

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

const (
	bulkOwner    = "bulk-owner@example.com"
	bulkStranger = "bulk-stranger@example.com"
)

func bulkRouter(userID string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/api/user")
	g.Use(func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: userID})
		c.Next()
	})
	RegisterBulkRoutes(g)
	return r
}

func postJSON(r *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func seedBulkDoc(t *testing.T, owner, title, year string) string {
	t.Helper()
	var id string
	if err := db.DB.QueryRow(`
		INSERT INTO documents (file_name, description, authors, user_id, user_name, pub_year, is_research_paper)
		VALUES ('x.pdf', $1, 'Ada Lovelace', $2, 'Test', $3, TRUE) RETURNING id::text`, title, owner, year).Scan(&id); err != nil {
		t.Fatalf("seed doc: %v", err)
	}
	return id
}

func tagNames(t *testing.T, docID string) []string {
	t.Helper()
	doc, err := db.GetDocument(docID)
	if err != nil {
		t.Fatal(err)
	}
	tags, err := db.ListTagsForDocument(doc.UserID, docID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, tg := range tags {
		out = append(out, tg.Name)
	}
	sort.Strings(out)
	return out
}

func TestBulkTagsAndSelectionExport(t *testing.T) {
	requireTestDB(t)
	cleanup := func() {
		for _, u := range []string{bulkOwner, bulkStranger} {
			db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, u)
			db.DB.Exec(`DELETE FROM tags WHERE user_id = $1`, u)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	a := seedBulkDoc(t, bulkOwner, "Analytical engines", "1843")
	b := seedBulkDoc(t, bulkOwner, "Notes on the engine", "1842")
	theirs := seedBulkDoc(t, bulkStranger, "Someone else's paper", "2020")

	keep, _ := db.GetOrCreateTag(bulkOwner, "keep", "")
	thesis, _ := db.GetOrCreateTag(bulkOwner, "thesis", "")
	stale, _ := db.GetOrCreateTag(bulkOwner, "stale", "")
	foreign, _ := db.GetOrCreateTag(bulkStranger, "foreign", "")
	if err := db.SetDocumentTags(a, []string{keep.ID, stale.ID}); err != nil {
		t.Fatal(err)
	}

	r := bulkRouter(bulkOwner)
	w := postJSON(r, http.MethodPost, "/api/user/documents/tags/bulk", map[string]any{
		"doc_ids": []string{a, b, theirs},
		"add":     []string{thesis.ID, foreign.ID},
		"remove":  []string{stale.ID},
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"updated":2`) {
		t.Fatalf("bulk tags = %d %s, want 2 updated", w.Code, w.Body.String())
	}
	if got := tagNames(t, a); strings.Join(got, ",") != "keep,thesis" {
		t.Errorf("paper a tags = %v, want keep kept, thesis added, stale removed", got)
	}
	if got := tagNames(t, b); strings.Join(got, ",") != "thesis" {
		t.Errorf("paper b tags = %v, want just thesis", got)
	}
	if got := tagNames(t, theirs); len(got) != 0 {
		t.Errorf("another user's paper was tagged: %v", got)
	}

	w = postJSON(r, http.MethodPost, "/api/user/documents/bib?format=bibtex", map[string]any{"doc_ids": []string{a, b, theirs}})
	if w.Code != http.StatusOK {
		t.Fatalf("selection bib = %d %s", w.Code, w.Body.String())
	}
	out := w.Body.String()
	if strings.Count(out, "@") != 2 || !strings.Contains(out, "Analytical engines") || strings.Contains(out, "Someone else") {
		t.Errorf("selection bib exported the wrong papers:\n%s", out)
	}

	w = postJSON(r, http.MethodPut, "/api/user/documents/read-later/bulk", map[string]any{"doc_ids": []string{a, theirs}, "read_later": true})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"updated":1`) {
		t.Fatalf("bulk read later = %d %s, want 1 updated", w.Code, w.Body.String())
	}

	w = postJSON(bulkRouter(bulkStranger), http.MethodPost, "/api/user/documents/bib", map[string]any{"doc_ids": []string{a, b}})
	if w.Code != http.StatusNotFound {
		t.Errorf("a stranger exporting someone's papers got %d, want 404", w.Code)
	}
}
