package user

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/crossref"
	"github.com/Jumpst3r/amberglow/backend/openalex"
)

type papersByAuthorResponse struct {
	Identity *openalex.Author `json:"identity"`
	Total    int              `json:"total"`
	Items    []authorPaper    `json:"items"`
}

func getPapersByAuthor(t *testing.T, query string) (int, papersByAuthorResponse) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/papers-by-author?"+query, nil)
	papersByAuthorHandler(c)
	var out papersByAuthorResponse
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode: %v", err)
		}
	}
	return w.Code, out
}

// stubAuthorLookups replaces the three upstream calls and records which ran.
func stubAuthorLookups(t *testing.T, resolved *openalex.Author, worksErr error) (calls *[]string) {
	t.Helper()
	calls = &[]string{}
	origResolve, origWorks, origCrossref := resolveAuthorOnPaper, worksByAuthorID, crossrefByAuthorName
	t.Cleanup(func() {
		resolveAuthorOnPaper, worksByAuthorID, crossrefByAuthorName = origResolve, origWorks, origCrossref
	})
	resolveAuthorOnPaper = func(_ context.Context, doi, name string) (*openalex.Author, error) {
		*calls = append(*calls, "resolve:"+doi+":"+name)
		return resolved, nil
	}
	worksByAuthorID = func(_ context.Context, id string, offset, rows int) ([]openalex.AuthorWork, int, error) {
		*calls = append(*calls, "works:"+id)
		if worksErr != nil {
			return nil, 0, worksErr
		}
		return []openalex.AuthorWork{{DOI: "10.1/a", Title: "Theirs", Authors: []string{"Wei Zhang"}, Year: 2020, CitedByCount: 7}}, 42, nil
	}
	crossrefByAuthorName = func(_ context.Context, author string, offset, rows int) ([]crossref.Work, int, error) {
		*calls = append(*calls, "crossref:"+author)
		return []crossref.Work{
			{DOI: "10.1/b", Title: "Same name", Authors: []string{"Wei Zhang"}},
			{DOI: "10.1/c", Title: "Similar name", Authors: []string{"Weiwei Zhang"}},
		}, 104233, nil
	}
	return calls
}

func TestPapersByAuthorIdentifiesTheAuthorOfThePaper(t *testing.T) {
	calls := stubAuthorLookups(t, &openalex.Author{ID: "A123", Name: "Wei Zhang", Affiliation: "ETH Zurich"}, nil)

	code, got := getPapersByAuthor(t, "author=Wei+Zhang&doi=10.1/paper")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if got.Identity == nil || got.Identity.ID != "A123" || got.Identity.Affiliation != "ETH Zurich" {
		t.Fatalf("identity = %+v", got.Identity)
	}
	if got.Total != 42 || len(got.Items) != 1 || got.Items[0].DOI != "10.1/a" || got.Items[0].CitedByCount == nil || *got.Items[0].CitedByCount != 7 {
		t.Fatalf("unexpected list: total=%d items=%+v", got.Total, got.Items)
	}
	if len(*calls) != 2 || (*calls)[0] != "resolve:10.1/paper:Wei Zhang" || (*calls)[1] != "works:A123" {
		t.Errorf("calls = %v", *calls)
	}
}

func TestPapersByAuthorLaterPagesReuseTheAuthorID(t *testing.T) {
	calls := stubAuthorLookups(t, nil, nil)
	code, got := getPapersByAuthor(t, "author=Wei+Zhang&author_id=A123&offset=20")
	if code != http.StatusOK || got.Identity == nil || got.Identity.ID != "A123" {
		t.Fatalf("status %d identity %+v", code, got.Identity)
	}
	if len(*calls) != 1 || (*calls)[0] != "works:A123" {
		t.Errorf("calls = %v", *calls)
	}

	if code, _ := getPapersByAuthor(t, "author=Wei+Zhang&author_id=A1,has_doi:false"); code != http.StatusBadRequest {
		t.Errorf("malformed author_id: status %d", code)
	}
}

func TestPapersByAuthorFallsBackToTheNameSearch(t *testing.T) {
	// No paper given: the name is all there is.
	calls := stubAuthorLookups(t, nil, nil)
	code, got := getPapersByAuthor(t, "author=Wei+Zhang")
	if code != http.StatusOK || got.Identity != nil || got.Total != 104233 {
		t.Fatalf("status %d identity %+v total %d", code, got.Identity, got.Total)
	}
	if len(got.Items) != 1 || got.Items[0].DOI != "10.1/b" || got.Items[0].CitedByCount != nil {
		t.Errorf("items = %+v", got.Items)
	}
	if len(*calls) != 1 || (*calls)[0] != "crossref:Wei Zhang" {
		t.Errorf("calls = %v", *calls)
	}

	// A paper whose authors the name cannot be placed among.
	calls = stubAuthorLookups(t, nil, nil)
	if code, got := getPapersByAuthor(t, "author=Wei+Zhang&doi=10.1/paper"); code != http.StatusOK || got.Identity != nil {
		t.Fatalf("status %d identity %+v", code, got.Identity)
	}
	if len(*calls) != 2 || (*calls)[1] != "crossref:Wei Zhang" {
		t.Errorf("calls = %v", *calls)
	}
}

func TestPapersByAuthorDoesNotWidenAnIdentifiedAuthorOnFailure(t *testing.T) {
	calls := stubAuthorLookups(t, nil, errors.New("boom"))
	if code, _ := getPapersByAuthor(t, "author=Wei+Zhang&author_id=A123&offset=20"); code != http.StatusBadGateway {
		t.Errorf("status %d", code)
	}
	for _, call := range *calls {
		if call == "crossref:Wei Zhang" {
			t.Error("fell back to the name search for an identified author")
		}
	}
}
