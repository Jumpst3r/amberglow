package user

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/oafetch"
)

func TestLinkDOI(t *testing.T) {
	cases := map[string]string{
		"https://arxiv.org/abs/1512.03385":                                     "10.48550/arXiv.1512.03385",
		"https://arxiv.org/pdf/1512.03385v2":                                   "10.48550/arXiv.1512.03385",
		"https://www.biorxiv.org/content/10.1101/2020.03.04.977314v1":          "10.1101/2020.03.04.977314",
		"https://www.medrxiv.org/content/10.1101/2021.01.02.123456v3.full.pdf": "10.1101/2021.01.02.123456",
		"https://example.org/paper.pdf":                                        "",
	}
	for link, want := range cases {
		if got := linkDOI(link); got != want {
			t.Errorf("linkDOI(%q) = %q, want %q", link, got, want)
		}
	}
}

// stubOutsideLookups replaces the licence check and the open-access resolver
// with ones that count their calls and fail as a source that is down would.
func stubOutsideLookups(t *testing.T) *int {
	t.Helper()
	calls := 0
	prevCheck, prevResolve := checkImportable, resolveOA
	checkImportable = func(context.Context, string) (oafetch.License, error) {
		calls++
		return oafetch.License{}, oafetch.ErrLicenseLookup
	}
	resolveOA = func(context.Context, string) (oafetch.Location, error) {
		calls++
		return oafetch.Location{}, oafetch.ErrLicenseLookup
	}
	t.Cleanup(func() { checkImportable, resolveOA = prevCheck, prevResolve })
	return &calls
}

func seedLinkDoc(t *testing.T, owner, title, authors, doi, sourceURL, bibtex string) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := db.DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, user_id, user_name, is_research_paper, doi, source_url, raw_bibtex)
		VALUES ($1, $2, $3, $4, $5, 'Reader', TRUE, $6, $7, $8)`,
		id, id+".pdf", title, authors, owner, doi, sourceURL, bibtex); err != nil {
		t.Fatalf("seeding document: %v", err)
	}
	return id
}

func postImportFromURL(t *testing.T, owner string, body map[string]string) (int, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/user/import-from-url", func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: owner, Name: "Reader"})
		importFromURLHandler(c)
	})
	raw, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/user/import-from-url", bytes.NewReader(raw)))
	var got map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	return w.Code, got
}

// A link to a paper the library already has is answered from the library,
// before the licence lookup that would otherwise fail while the source is
// down.
func TestImportFromURLChecksTheLibraryBeforeTheLicence(t *testing.T) {
	requireTestDB(t)
	const owner = "link-dup-owner@example.com"
	t.Cleanup(func() { _, _ = db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, owner) })
	calls := stubOutsideLookups(t)

	byDOI := seedLinkDoc(t, owner, "Seeded paper one", "Ada Lovelace", "10.48550/arxiv.1512.03385", "", "")
	bySource := seedLinkDoc(t, owner, "Seeded paper two", "Ada Lovelace", "", "https://arxiv.org/pdf/1706.03762v5", "")
	byBibtex := seedLinkDoc(t, owner, "Seeded paper three", "Ada Lovelace", "10.1109/example.2016.90", "",
		"@article{x, journal = {CoRR}, volume = {abs/1409.0473}, eprint = {1409.0473}, eprinttype = {arXiv}}")
	byTitle := seedLinkDoc(t, owner, "A Carefully Generated Title For Duplicate Tests", "Grace Hopper and Alan Turing", "", "", "")

	for _, tc := range []struct {
		name string
		body map[string]string
		want string
	}{
		{"arXiv DOI", map[string]string{"url": "https://arxiv.org/pdf/1512.03385"}, byDOI},
		{"imported from arXiv", map[string]string{"url": "https://arxiv.org/pdf/1706.03762"}, bySource},
		{"BibTeX eprint", map[string]string{"url": "https://arxiv.org/pdf/1409.0473v7"}, byBibtex},
		{"title and author", map[string]string{
			"url": "https://arxiv.org/pdf/2101.00001", "description": "A carefully generated title for duplicate tests",
			"authors": "Grace Hopper, Alan Turing",
		}, byTitle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			*calls = 0
			code, got := postImportFromURL(t, owner, tc.body)
			if code != http.StatusOK || got["is_duplicate"] != true || got["document_id"] != tc.want {
				t.Fatalf("status %d, body %v; want 200 duplicate of %s", code, got, tc.want)
			}
			if *calls != 0 {
				t.Fatalf("the licence lookup ran %d times for a paper already in the library", *calls)
			}
		})
	}

	// 1512.0338 is another paper than 1512.03385: no match on a prefix.
	*calls = 0
	code, got := postImportFromURL(t, owner, map[string]string{"url": "https://arxiv.org/pdf/1512.0338"})
	if got["is_duplicate"] == true {
		t.Fatalf("matched a different arXiv id: %v", got)
	}
	if *calls != 1 {
		t.Fatalf("the licence lookup ran %d times for a new paper, want 1", *calls)
	}
	// The lookup failing leaves the reader a way on: the paper's DOI, to add
	// it without its PDF.
	if code != http.StatusServiceUnavailable || got["code"] != "license_unchecked" || got["doi"] != "10.48550/arXiv.1512.0338" {
		t.Fatalf("status %d, body %v; want 503 license_unchecked with the arXiv DOI", code, got)
	}

	// A paper in the trash is not in the library.
	if _, err := db.DB.Exec(`UPDATE documents SET deleted_at = NOW() WHERE id = $1`, byDOI); err != nil {
		t.Fatal(err)
	}
	if _, got := postImportFromURL(t, owner, map[string]string{"url": "https://arxiv.org/abs/1512.03385"}); got["is_duplicate"] == true {
		t.Fatalf("a trashed paper counted as a duplicate: %v", got)
	}
}

// A DOI the library holds is answered before the open-access lookup.
func TestResolveUnpaywallChecksTheLibraryFirst(t *testing.T) {
	requireTestDB(t)
	const owner = "resolve-dup-owner@example.com"
	t.Cleanup(func() { _, _ = db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, owner) })
	calls := stubOutsideLookups(t)
	id := seedLinkDoc(t, owner, "Seeded paper four", "Ada Lovelace", "10.1145/1234567.7654321", "", "")

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/user/resolve-unpaywall", func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: owner})
		resolveUnpaywallHandler(c)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/user/resolve-unpaywall?doi="+url.QueryEscape("10.1145/1234567.7654321"), nil))
	var got map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got["is_duplicate"] != true || got["document_id"] != id {
		t.Fatalf("status %d, body %v; want 200 duplicate of %s", w.Code, got, id)
	}
	if *calls != 0 {
		t.Fatalf("the open-access lookup ran %d times for a DOI already in the library", *calls)
	}
}

func TestLinkAuthors(t *testing.T) {
	cases := map[string][]string{
		"Grace Hopper, Alan Turing":      {"Grace Hopper", "Alan Turing"},
		"Hopper, Grace":                  {"Hopper, Grace"},
		"Hopper, Grace and Turing, Alan": {"Hopper, Grace", "Turing, Alan"},
		"Hopper et al.":                  {"Hopper"},
		"Grace Hopper; Alan Turing":      {"Grace Hopper", "Alan Turing"},
	}
	for raw, want := range cases {
		got := linkAuthors(raw)
		if len(got) != len(want) {
			t.Errorf("linkAuthors(%q) = %q, want %q", raw, got, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("linkAuthors(%q) = %q, want %q", raw, got, want)
			}
		}
	}
}
