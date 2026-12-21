package user

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

const fieldSourcesOwner = "field-sources-owner@example.com"

func fieldSourcesRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/api/user")
	g.Use(func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: fieldSourcesOwner, Name: "Owner"})
		c.Next()
	})
	g.PATCH("/documents/:id/metadata", updateDocumentMetadataHandler)
	return r
}

// An owner's edit, and a fact the owner confirms, become the owner's: no
// later source replaces them. A value read off the pages that nobody looked
// at stays replaceable.
func TestMetadataPatchRecordsOwnerSources(t *testing.T) {
	requireTestDB(t)
	const id = "ffffffff-0000-0000-0000-000000000001"
	t.Cleanup(func() { db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, fieldSourcesOwner) })
	if _, err := db.DB.Exec(`
		INSERT INTO documents (id, file_name, description, user_id, user_name, item_type, publisher, number, csl_fields, field_sources)
		VALUES ($1, 'a.pdf', 'A', $2, 'Owner', 'report', 'Acme', 'TR-1', '{"genre": "Datasheet"}',
		        '{"publisher": "pdf", "number": "pdf", "genre": "pdf"}')`, id, fieldSourcesOwner); err != nil {
		t.Fatal(err)
	}
	patch := func(body string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPatch, "/api/user/documents/"+id+"/metadata", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		fieldSourcesRouter().ServeHTTP(w, req)
		return w.Code
	}

	if code := patch(`{"number": "TR-2", "work_fields": {"edition": "2nd"}}`); code != http.StatusOK {
		t.Fatalf("edit: %d", code)
	}
	if code := patch(`{"confirm_fields": ["publisher"]}`); code != http.StatusOK {
		t.Fatalf("confirm: %d", code)
	}
	if code := patch(`{"confirm_fields": ["title"]}`); code != http.StatusBadRequest {
		t.Errorf("an unknown field was confirmed: %d", code)
	}

	d, err := db.GetDocument(id)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"publisher": "user", "number": "user", "edition": "user", "genre": "pdf"}
	for k, v := range want {
		if d.FieldSources[k] != v {
			t.Errorf("%s: source %q, want %q (all: %v)", k, d.FieldSources[k], v, d.FieldSources)
		}
	}
	if d.Publisher != "Acme" || d.Number != "TR-2" {
		t.Errorf("values: publisher %q number %q", d.Publisher, d.Number)
	}
	if d.MachineMayWrite("publisher") || d.MachineMayWrite("number") || !d.MachineMayWrite("genre") || !d.MachineMayWrite("publisher-place") {
		t.Errorf("MachineMayWrite: %v", d.FieldSources)
	}
}

// Clearing a DOI that a title search got wrong takes the wrong record's facts
// with it (UI audit #11), so the owner can repair the paper from the pane.
// What the owner set, in the same edit or before, stays.
func TestMetadataPatchClearingDOIDropsItsRecord(t *testing.T) {
	requireTestDB(t)
	const id = "ffffffff-0000-0000-0000-000000000002"
	t.Cleanup(func() { db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, fieldSourcesOwner) })
	const record = `{"type":"article-journal","title":"Auto-Encoding Variational Bayes",
		"container-title":"Example Journal of Applied Sciences","publisher":"Example Publisher Ltd.",
		"volume":"2","issue":"1","page":"33-40","issued":{"date-parts":[[2024]]}}`
	if _, err := db.DB.Exec(`
		INSERT INTO documents (id, file_name, description, user_id, user_name, doi, raw_csl,
		                       venue, publisher, volume, number, pages, pub_year, citation_count, field_sources)
		VALUES ($1, 'vae.pdf', 'Auto-Encoding Variational Bayes', $2, 'Owner', '10.5555/example.v2i1.33', $3,
		        'Example Journal of Applied Sciences', 'Example Publisher Ltd.', '2', '1', '33-40', '2013', 187,
		        '{"pages": "user"}')`, id, fieldSourcesOwner, record); err != nil {
		t.Fatal(err)
	}
	patch := func(body string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPatch, "/api/user/documents/"+id+"/metadata", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		fieldSourcesRouter().ServeHTTP(w, req)
		return w.Code
	}
	if code := patch(`{"doi": "", "volume": "2"}`); code != http.StatusOK {
		t.Fatalf("clear DOI: %d", code)
	}
	d, err := db.GetDocument(id)
	if err != nil {
		t.Fatal(err)
	}
	if d.DOI != "" || d.RawCSL != "" || d.Venue != "" || d.Publisher != "" || d.Number != "" || d.CitationCount != nil {
		t.Errorf("old record kept: doi %q csl %q venue %q publisher %q number %q", d.DOI, d.RawCSL, d.Venue, d.Publisher, d.Number)
	}
	if d.Volume != "2" || d.Pages != "33-40" || d.PubYear != "2013" {
		t.Errorf("owner's values changed: volume %q pages %q year %q", d.Volume, d.Pages, d.PubYear)
	}

	// An edit that leaves the DOI alone leaves its data alone.
	if _, err := db.DB.Exec(`UPDATE documents SET doi = '10.5555/x', raw_csl = $2, venue = 'V' WHERE id = $1`, id, record); err != nil {
		t.Fatal(err)
	}
	if code := patch(`{"doi": "https://doi.org/10.5555/X", "number": "9"}`); code != http.StatusOK {
		t.Fatalf("same DOI: %d", code)
	}
	if d, _ := db.GetDocument(id); d.RawCSL == "" || d.Venue != "V" {
		t.Errorf("an unchanged DOI dropped data: csl %q venue %q", d.RawCSL, d.Venue)
	}
}
