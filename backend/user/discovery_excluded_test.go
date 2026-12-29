package user

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// exclusionCall runs one handler as feedUser and decodes its answer into out.
func exclusionCall(t *testing.T, h gin.HandlerFunc, method, target, body string, out any) int {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, strings.NewReader(body))
	c.Set("user", &middleware.UserClaims{Email: feedUser})
	h(c)
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s: %v in %q", method, target, err, w.Body.String())
		}
	}
	return w.Code
}

// TestExcludedCollectionLeavesDiscovery: once a collection is taken out, no
// surface shows it and no ranking is queued for it, while the others stay; and
// putting it back restores its picks.
func TestExcludedCollectionLeavesDiscovery(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()
	clean := func() {
		db.DB.Exec(`DELETE FROM discovery_excluded_collections WHERE user_id = $1`, feedUser)
		db.DB.Exec(`DELETE FROM discovery_ranking_queue WHERE user_id = $1`, feedUser)
		invalidateLibraryPicks(feedUser)
	}
	clean()
	defer clean()

	// A ranking with one confident pick in each collection.
	for _, col := range []string{"Mainline", "Fringe"} {
		feed, _, err := buildFeedWith(feedUser, col, false)
		if err != nil {
			t.Fatal(err)
		}
		r := discovery.Ranking{Picks: map[string]discovery.Pick{}}
		for _, it := range feed {
			r.Window = append(r.Window, strings.ToLower(it.DOI))
		}
		r.Picks[strings.ToLower(feed[0].DOI)] = discovery.Pick{Relevance: 95, Reason: "Close to your work"}
		payload, _ := json.Marshal(r)
		if err := db.SaveDiscoveryInsights(feedUser, col, payload, "gpt-test"); err != nil {
			t.Fatal(err)
		}
	}
	picksFor := func(target string) map[string]int {
		t.Helper()
		var resp libraryPicksResponse
		if code := exclusionCall(t, libraryPicksHandler, http.MethodGet, target, "", &resp); code != http.StatusOK {
			t.Fatalf("%s: %d", target, code)
		}
		out := map[string]int{}
		for _, p := range resp.Items {
			out[p.Collection]++
		}
		return out
	}
	const all, scoped = "/library-picks", "/library-picks?collection=Mainline"
	if got := picksFor(all); got["Mainline"] == 0 || got["Fringe"] == 0 {
		t.Fatalf("picks before = %v, want both collections", got)
	}
	if got := picksFor(scoped); got["Mainline"] == 0 {
		t.Fatalf("Mainline's own picks before = %v", got)
	}

	// Another replica's cached strip must not bring the picks back, so the one
	// built above is put back after the change invalidates it.
	stale, _ := cachedLibraryPicks(libraryPicksKey(feedUser, nil))
	var list discoveryExclusionsResponse
	if code := exclusionCall(t, putDiscoveryExclusionHandler, http.MethodPut, "/", `{"collection":"Mainline","excluded":true}`, &list); code != http.StatusOK {
		t.Fatalf("excluding: %d", code)
	}
	if len(list.Collections) != 1 || list.Collections[0] != "Mainline" {
		t.Errorf("exclusions = %v", list.Collections)
	}
	storeLibraryPicks(libraryPicksKey(feedUser, nil), stale.items, false)
	if got := picksFor(all); got["Mainline"] != 0 || got["Fringe"] == 0 {
		t.Errorf("picks after = %v, want Fringe only", got)
	}
	if got := picksFor(scoped); len(got) != 0 {
		t.Errorf("Mainline's own picks after = %v, want none", got)
	}

	var cols discoveryCollectionsResponse
	exclusionCall(t, discoveryCollectionsHandler, http.MethodGet, "/", "", &cols)
	if len(cols.Collections) != 1 || cols.Collections[0].Name != "Fringe" || len(cols.Excluded) != 1 || cols.Excluded[0] != "Mainline" {
		t.Errorf("collections = %+v", cols)
	}
	over, err := buildOverview(feedUser, time.Now())
	if err != nil || len(over.Collections) != 1 || over.Collections[0].Name != "Fringe" {
		t.Errorf("overview = %+v (err %v), want Fringe only", over.Collections, err)
	}
	digest, err := buildDigest(feedUser, time.Time{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range digest.Sections {
		if s.Collection == "Mainline" {
			t.Error("the digest still has a section for Mainline")
		}
	}
	var refused struct {
		Code string `json:"code"`
	}
	for name, h := range map[string]gin.HandlerFunc{"feed": discoveredPapersHandler, "insights": discoveryInsightsHandler} {
		if code := exclusionCall(t, h, http.MethodGet, "/?collection=Mainline", "", &refused); code != http.StatusNotFound || refused.Code != "excluded" {
			t.Errorf("%s = %d %+v, want 404 excluded", name, code, refused)
		}
	}
	enqueueDueCollections(feedUser, time.Now().Add(60*24*time.Hour))
	if q, _ := db.ListQueuedDiscoveryRankings(feedUser); q["Mainline"] {
		t.Error("a ranking was queued for the excluded collection")
	}

	if code := exclusionCall(t, putDiscoveryExclusionHandler, http.MethodPut, "/", `{"collection":"Mainline","excluded":false}`, nil); code != http.StatusOK {
		t.Fatalf("putting it back: %d", code)
	}
	if got := picksFor(scoped); got["Mainline"] == 0 {
		t.Errorf("Mainline's picks did not come back: %v", got)
	}

	for body, want := range map[string]int{
		`{"collection":"Nowhere","excluded":true}`: http.StatusNotFound,
		`{"collection":"","excluded":true}`:        http.StatusBadRequest,
		`{"collection":"Mainline"}`:                http.StatusBadRequest,
	} {
		if code := exclusionCall(t, putDiscoveryExclusionHandler, http.MethodPut, "/", body, nil); code != want {
			t.Errorf("PUT %s = %d, want %d", body, code, want)
		}
	}
}
