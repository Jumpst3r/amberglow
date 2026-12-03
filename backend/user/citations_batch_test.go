package user

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

func citationsRouter(userID string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/api/user")
	g.Use(func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: userID})
		c.Next()
	})
	g.POST("/citations/csl", citationsCSLHandler)
	return r
}

func postIDs(r *gin.Engine, ids []string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]any{"ids": ids})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/user/citations/csl", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func TestCitationsCSLReturnsOwnPapersAndNamesTheRest(t *testing.T) {
	requireTestDB(t)
	seedBibFeedFixture(t) // the owner's Thesis papers and an unfiled one

	const (
		owned   = "b1b1b1b1-0000-0000-0000-000000000001"
		trashed = "b1b1b1b1-0000-0000-0000-000000000002"
		unknown = "b1b1b1b1-0000-0000-0000-00000000ffff"
	)
	if _, err := db.DB.Exec(`UPDATE documents SET deleted_at = now(), abstract = '' WHERE id = $1`, trashed); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE documents SET abstract = 'A long abstract.' WHERE id = $1`, owned); err != nil {
		t.Fatal(err)
	}

	w := postIDs(citationsRouter(feedOwner), []string{owned, owned, trashed, unknown})
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var got struct {
		Items []struct {
			DocID string         `json:"doc_id"`
			CSL   map[string]any `json:"csl"`
		} `json:"items"`
		Missing []string `json:"missing"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 1 || got.Items[0].DocID != owned {
		t.Fatalf("items = %+v, want just the owned paper once", got.Items)
	}
	if got.Items[0].CSL["title"] != "Analytical Engines Revisited" {
		t.Errorf("csl title = %v", got.Items[0].CSL["title"])
	}
	if _, ok := got.Items[0].CSL["abstract"]; ok {
		t.Error("abstract should be left out of add-in CSL")
	}
	if len(got.Missing) != 2 {
		t.Errorf("missing = %v, want the trashed and the unknown id", got.Missing)
	}

	// Someone else asking for the owner's paper learns only that it is missing.
	w = postIDs(citationsRouter(feedStranger), []string{owned})
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 0 || len(got.Missing) != 1 {
		t.Errorf("stranger got items=%d missing=%v", len(got.Items), got.Missing)
	}
}

func TestCitationNoticesReachTheAddins(t *testing.T) {
	requireTestDB(t)
	seedBibFeedFixture(t)

	const (
		retracted = "b1b1b1b1-0000-0000-0000-000000000001"
		preprint  = "b1b1b1b1-0000-0000-0000-000000000003"
	)
	if _, err := db.DB.Exec(`UPDATE documents SET doi = '10.1000/ae', retraction_status = 'retraction',
		retraction_notice_doi = '10.1000/ae.notice', retraction_date = '2024-03', retraction_source = 'publisher',
		retraction_checked_doi = '10.1000/ae' WHERE id = $1`, retracted); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`UPDATE documents SET published_version_rec = 'conf/icml/X24',
		published_version_venue = 'ICML', published_version_year = '2024' WHERE id = $1`, preprint); err != nil {
		t.Fatal(err)
	}

	type notices struct {
		Retraction *struct {
			Status    string `json:"status"`
			NoticeDOI string `json:"notice_doi"`
			Date      string `json:"date"`
		} `json:"retraction"`
		PublishedVersion *struct {
			Venue string `json:"venue"`
			Year  string `json:"year"`
		} `json:"published_version"`
	}
	check := func(where string, byID map[string]notices) {
		t.Helper()
		r := byID[retracted].Retraction
		if r == nil || r.Status != "retraction" || r.NoticeDOI != "10.1000/ae.notice" || r.Date != "2024-03" {
			t.Errorf("%s: retraction = %+v", where, r)
		}
		if byID[retracted].PublishedVersion != nil {
			t.Errorf("%s: a published version on the retracted paper", where)
		}
		p := byID[preprint].PublishedVersion
		if p == nil || p.Venue != "ICML" || p.Year != "2024" {
			t.Errorf("%s: published version = %+v", where, p)
		}
		if byID[preprint].Retraction != nil {
			t.Errorf("%s: a retraction on the preprint", where)
		}
	}

	// The CSL the add-ins fetch for cited papers.
	w := postIDs(citationsRouter(feedOwner), []string{retracted, preprint})
	var csl struct {
		Items []struct {
			DocID string `json:"doc_id"`
			notices
		} `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &csl); err != nil {
		t.Fatal(err)
	}
	byID := map[string]notices{}
	for _, it := range csl.Items {
		byID[it.DocID] = it.notices
	}
	check("csl", byID)

	// The index the panes search before citing.
	idx, err := db.CitableIndex(feedOwner, 100)
	if err != nil {
		t.Fatal(err)
	}
	byID = map[string]notices{}
	for _, e := range idx {
		raw, _ := json.Marshal(e)
		var n notices
		_ = json.Unmarshal(raw, &n)
		byID[e.ID] = n
	}
	check("index", byID)

	// A notice found for a DOI the paper no longer carries is about another work.
	if _, err := db.DB.Exec(`UPDATE documents SET doi = '10.1000/corrected' WHERE id = $1`, retracted); err != nil {
		t.Fatal(err)
	}
	got, err := db.CitationNotices([]string{retracted})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got[retracted]; ok {
		t.Errorf("notice for the old DOI still shown: %+v", got[retracted])
	}
}

func TestCitationsCSLRejectsOversizedBatches(t *testing.T) {
	ids := make([]string, maxCitationBatch+1)
	if w := postIDs(citationsRouter(feedOwner), ids); w.Code != http.StatusBadRequest {
		t.Errorf("oversized batch = %d, want 400", w.Code)
	}
}
