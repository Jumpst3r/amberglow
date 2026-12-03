package user

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/openalex"
)

func watchRouter(userID string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/api/user")
	g.Use(func(c *gin.Context) { c.Set("user", &middleware.UserClaims{Email: userID}); c.Next() })
	g.GET("/discovery-watches", listWatchesHandler)
	g.POST("/discovery-watches", createWatchHandler)
	g.PATCH("/discovery-watches/:id", updateWatchHandler)
	g.DELETE("/discovery-watches/:id", deleteWatchHandler)
	g.GET("/discovery-watch-suggestions", watchSuggestionsHandler)
	return r
}

func doJSON(t *testing.T, r http.Handler, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// TestWatchLookupAnnouncesOnlyNews pins a watch's lifecycle: creating it looks
// it up at once without announcing its catch-up, weak hits are dropped, a
// later sweep announces what is new and recent, the matches reach the
// collection's feed with the query on the row, and deleting the watch takes
// them away.
func TestWatchLookupAnnouncesOnlyNews(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()
	if _, err := db.DB.Exec(`INSERT INTO users (user_id, username, status, last_seen_at) VALUES ($1, 'Feed', 'approved', NOW())
		ON CONFLICT (user_id) DO UPDATE SET last_seen_at = NOW()`, feedUser); err != nil {
		t.Fatal(err)
	}
	defer db.DB.Exec(`DELETE FROM users WHERE user_id = $1`, feedUser)
	defer db.DB.Exec(`DELETE FROM discovery_watches WHERE user_id = $1`, feedUser)
	defer db.DB.Exec(`DELETE FROM user_notifications WHERE user_id = $1`, feedUser)

	today := time.Now().Format("2006-01-02")
	hits := []openalex.TopicMatch{
		{WorkRef: openalex.WorkRef{DOI: "10.4/top", Title: "Scene graphs, the best match"}, PubDate: "2026-01-02", Score: 80},
		{WorkRef: openalex.WorkRef{DOI: "10.4/ok", Title: "A decent match"}, PubDate: "2026-01-03", Score: 30},
		{WorkRef: openalex.WorkRef{DOI: "10.4/weak", Title: "Barely related"}, PubDate: today, Score: 5},
	}
	var searched []string
	searchRecentWorks = func(_ context.Context, q, from string, limit int) ([]openalex.TopicMatch, error) {
		if from == "" || limit != watchScan {
			t.Errorf("search from=%q limit=%d", from, limit)
		}
		searched = append(searched, q)
		return hits, nil
	}
	defer func() { searchRecentWorks = nil }()

	r := watchRouter(feedUser)
	code, body := doJSON(t, r, http.MethodPost, "/api/user/discovery-watches", map[string]any{"collection": "Mainline", "query": "  scene   graphs "})
	if code != http.StatusOK {
		t.Fatalf("create = %d %v", code, body)
	}
	ws := body["watches"].([]any)
	w0 := ws[0].(map[string]any)
	if len(ws) != 1 || w0["query"] != "scene graphs" || w0["matches"].(float64) != 2 {
		t.Fatalf("watches = %v", ws)
	}
	if len(searched) != 1 || countNotifications(t, feedUser) != 0 {
		t.Fatalf("first lookup: searched %v, %d notification(s)", searched, countNotifications(t, feedUser))
	}
	if code, _ := doJSON(t, r, http.MethodPost, "/api/user/discovery-watches", map[string]any{"collection": "Mainline", "query": "Scene graphs"}); code != http.StatusConflict {
		t.Errorf("duplicate = %d", code)
	}
	if code, _ := doJSON(t, r, http.MethodPost, "/api/user/discovery-watches", map[string]any{"collection": "Nope", "query": "scene graphs"}); code != http.StatusNotFound {
		t.Errorf("unknown collection = %d", code)
	}
	if code, _ := doJSON(t, r, http.MethodPost, "/api/user/discovery-watches", map[string]any{"query": "scene graphs"}); code != http.StatusBadRequest {
		t.Errorf("missing collection = %d", code)
	}
	if code, _ := doJSON(t, r, http.MethodPost, "/api/user/discovery-watches", map[string]any{"collection": "Mainline", "query": "ab"}); code != http.StatusBadRequest {
		t.Errorf("short query = %d", code)
	}

	// A day later, a new recent match appears.
	id := int64(w0["id"].(float64))
	db.DB.Exec(`UPDATE discovery_watches SET checked_at = NOW() - INTERVAL '2 days', created_at = NOW() - INTERVAL '3 days' WHERE id = $1`, id)
	hits = append(hits, openalex.TopicMatch{WorkRef: openalex.WorkRef{DOI: "10.4/fresh", Title: "Fresh scene graphs"}, PubDate: today, Score: 60})
	sweepTopicWatches()

	var detail []byte
	if err := db.DB.QueryRow(`SELECT detail FROM user_notifications WHERE user_id = $1 AND kind = $2`,
		feedUser, db.NotifyDiscoveryWatch).Scan(&detail); err != nil {
		t.Fatalf("no announcement: %v", err)
	}
	var d map[string]any
	json.Unmarshal(detail, &d)
	if d["title"] != "Fresh scene graphs" || d["count"] != "1" || d["query"] != "scene graphs" || d["collection"] != "Mainline" {
		t.Errorf("announcement = %v", d)
	}

	feed, _, err := buildFeed(feedUser, "Mainline")
	if err != nil {
		t.Fatal(err)
	}
	var watchRows int
	for _, it := range feed {
		if it.Lane != db.LaneWatch {
			continue
		}
		watchRows++
		if !strings.Contains(strings.Join(it.Signals, "|"), "“scene graphs”") {
			t.Errorf("%s does not name its watch: %v", it.DOI, it.Signals)
		}
		if it.DOI == "10.4/weak" {
			t.Error("a weak hit reached the feed")
		}
	}
	if watchRows != 3 {
		t.Errorf("feed has %d watch rows, want 3", watchRows)
	}

	// Pausing hides them; deleting removes them.
	if code, _ := doJSON(t, r, http.MethodPatch, "/api/user/discovery-watches/"+strconv.FormatInt(id, 10), map[string]any{"paused": true}); code != http.StatusOK {
		t.Fatalf("pause = %d", code)
	}
	if code, _ := doJSON(t, watchRouter("someone-else@example.com"), http.MethodPatch, "/api/user/discovery-watches/"+strconv.FormatInt(id, 10), map[string]any{"paused": false}); code != http.StatusNotFound {
		t.Errorf("another reader's edit = %d", code)
	}
	if code, _ := doJSON(t, r, http.MethodDelete, "/api/user/discovery-watches/"+strconv.FormatInt(id, 10), nil); code != http.StatusOK {
		t.Fatalf("delete = %d", code)
	}
	feed, _, _ = buildFeed(feedUser, "Mainline")
	for _, it := range feed {
		if it.Lane == db.LaneWatch {
			t.Fatalf("a deleted watch's match is in the feed: %s", it.DOI)
		}
	}
}

// TestWatchSuggestionsAreCached pins the suggestion endpoint: the model is
// asked once per collection a week, and queries already watched are left out.
func TestWatchSuggestionsAreCached(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()
	defer db.DB.Exec(`DELETE FROM discovery_watch_suggestions WHERE user_id = $1`, feedUser)
	defer db.DB.Exec(`DELETE FROM discovery_watches WHERE user_id = $1`, feedUser)

	calls := 0
	suggestWatchQueries = func(_ context.Context, p discovery.Profile) ([]string, error) {
		calls++
		if p.Collection != "Mainline" || len(p.RecentTitles) == 0 {
			t.Errorf("profile = %+v", p)
		}
		return []string{"scene graphs", "grasp planning"}, nil
	}
	defer func() { suggestWatchQueries = nil }()

	r := watchRouter(feedUser)
	for i := 0; i < 2; i++ {
		code, body := doJSON(t, r, http.MethodGet, "/api/user/discovery-watch-suggestions?collection=Mainline", nil)
		if code != http.StatusOK || len(body["queries"].([]any)) != 2 {
			t.Fatalf("suggestions = %d %v", code, body)
		}
	}
	if calls != 1 {
		t.Errorf("the model was asked %d times", calls)
	}
	if _, err := db.CreateDiscoveryWatch(feedUser, "Mainline", "Scene graphs"); err != nil {
		t.Fatal(err)
	}
	_, body := doJSON(t, r, http.MethodGet, "/api/user/discovery-watch-suggestions?collection=Mainline", nil)
	if qs := body["queries"].([]any); len(qs) != 1 || qs[0] != "grasp planning" {
		t.Errorf("after watching one = %v", qs)
	}
	if code, _ := doJSON(t, r, http.MethodGet, "/api/user/discovery-watch-suggestions", nil); code != http.StatusBadRequest {
		t.Errorf("no collection = %d", code)
	}
}

// TestWatchDropsOffSubjectHits pins the semantic guard on watches: once the
// collection has centres and enough scored candidates, a hit using the
// query's words but far from the collection's subject is not kept, and the
// kept hits' similarities are stored for the feed.
func TestWatchDropsOffSubjectHits(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()
	defer db.DB.Exec(`DELETE FROM discovery_watches WHERE user_id = $1`, feedUser)
	defer db.DB.Exec(`DELETE FROM discovery_similarity WHERE user_id = $1`, feedUser)
	defer db.DB.Exec(`DELETE FROM discovery_collection_centres WHERE user_id = $1`, feedUser)
	defer db.DB.Exec(`DELETE FROM discovery_embeddings WHERE doi LIKE '10.5/%'`)

	semanticEmbed = func(_ context.Context, texts []string) ([][]float32, error) { return stubVectors(texts), nil }
	defer func() { semanticEmbed = nil }()
	if err := db.SaveCollectionCentres(feedUser, "Mainline", db.CollectionCentres{
		Model: semanticModel(), Centres: [][]float32{{1, 0, 0}}, Documents: 2, Fingerprint: "fp",
	}); err != nil {
		t.Fatal(err)
	}
	// The collection's candidates: mostly on subject, so its floor is high.
	known := map[string]float64{}
	for i := 0; i < 20; i++ {
		known["10.5/known-"+strconv.Itoa(i)] = 0.8 + float64(i)/100
	}
	if err := db.SaveDiscoverySimilarities(feedUser, "Mainline", known); err != nil {
		t.Fatal(err)
	}

	searchRecentWorks = func(context.Context, string, string, int) ([]openalex.TopicMatch, error) {
		return []openalex.TopicMatch{
			{WorkRef: openalex.WorkRef{DOI: "10.5/on", Title: "On subject"}, Abstract: "We grasp objects.", Score: 50},
			{WorkRef: openalex.WorkRef{DOI: "10.5/off", Title: "Off subject"}, Abstract: "Image segment labels.", Score: 60},
		}, nil
	}
	defer func() { searchRecentWorks = nil }()

	w, err := db.CreateDiscoveryWatch(feedUser, "Mainline", "grasp segmentation")
	if err != nil {
		t.Fatal(err)
	}
	if err := refreshWatch(context.Background(), *w, false); err != nil {
		t.Fatal(err)
	}
	cands, err := db.GetWatchCandidates(feedUser, "Mainline")
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 || cands[0].DOI != "10.5/on" {
		t.Fatalf("kept %+v, want only the on-subject hit", cands)
	}
	sims, _ := db.GetDiscoverySimilarities(feedUser, "Mainline")
	if sims["10.5/on"] < 0.99 {
		t.Errorf("the kept hit's similarity was not stored: %v", sims["10.5/on"])
	}
}

func watchlistRouter(userID string) *gin.Engine {
	r := watchRouter(userID)
	g := r.Group("/api/user")
	g.Use(func(c *gin.Context) { c.Set("user", &middleware.UserClaims{Email: userID}); c.Next() })
	g.GET("/watchlist", watchlistHandler)
	g.GET("/watchlist/unseen", watchlistUnseenHandler)
	g.POST("/watchlist/visit", watchlistVisitHandler)
	return r
}

// TestWatchlistMergesSourcesAndMarksNew pins the watching page's payload: a
// paper matched by a watch and written by a followed author is one row with
// both sources, "new" is drawn at the previous visit, the unseen count at the
// last one, answered-for papers leave, an author's paper names no collection,
// and a watch can be moved to another collection.
func TestWatchlistMergesSourcesAndMarksNew(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()
	defer db.DB.Exec(`DELETE FROM discovery_watches WHERE user_id = $1`, feedUser)
	defer db.DB.Exec(`DELETE FROM followed_authors WHERE user_id = $1`, feedUser)
	defer db.DB.Exec(`DELETE FROM watchlist_visits WHERE user_id = $1`, feedUser)
	defer db.DB.Exec(`DELETE FROM discovery_feedback WHERE user_id = $1`, feedUser)

	w, err := db.CreateDiscoveryWatch(feedUser, "Mainline", "scene graphs")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ReplaceDiscoveryWatchItems(w.ID, []db.WatchItem{
		{DOI: "10.5/both", Title: "Both", CitedBy: -1, Rank: 1},
		{DOI: "10.5/topic", Title: "Topic only", CitedBy: 4, Rank: 2},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.FollowAuthor(feedUser, "A123", "Ada Author", "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.StoreFollowedAuthorWorks(feedUser, []string{"A123"}, []db.AuthorWork{
		{AuthorID: "A123", DOI: "10.5/both", Title: "Both", CitedBy: 9},
		{AuthorID: "A123", DOI: "10.5/author", Title: "Author only", CitedBy: -1},
	}); err != nil {
		t.Fatal(err)
	}

	r := watchlistRouter(feedUser)
	list := func() map[string]any {
		t.Helper()
		code, body := doJSON(t, r, http.MethodGet, "/api/user/watchlist", nil)
		if code != http.StatusOK {
			t.Fatalf("watchlist = %d %v", code, body)
		}
		return body
	}
	byDOI := func(body map[string]any) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, it := range body["items"].([]any) {
			m := it.(map[string]any)
			out[m["doi"].(string)] = m
		}
		return out
	}

	// Never visited: nothing is new and nothing is unseen.
	body := list()
	items := byDOI(body)
	if len(items) != 3 || len(items["10.5/both"]["sources"].([]any)) != 2 || items["10.5/both"]["cited_by"].(float64) != 9 {
		t.Fatalf("items = %v", body["items"])
	}
	if body["unseen"].(float64) != 0 || body["since"] != nil || items["10.5/topic"]["is_new"] != false {
		t.Errorf("first visit: unseen=%v since=%v", body["unseen"], body["since"])
	}

	// A visit long ago, then one now: what arrived in between is new.
	if code, _ := doJSON(t, r, http.MethodPost, "/api/user/watchlist/visit", nil); code != http.StatusNoContent {
		t.Fatalf("visit = %d", code)
	}
	db.DB.Exec(`UPDATE watchlist_visits SET seen_at = NOW() - INTERVAL '3 days' WHERE user_id = $1`, feedUser)
	db.DB.Exec(`UPDATE discovery_watch_items SET first_seen_at = NOW() - INTERVAL '9 days' WHERE watch_id = $1 AND doi = '10.5/topic'`, w.ID)
	if _, body := doJSON(t, r, http.MethodGet, "/api/user/watchlist/unseen", nil); body["unseen"].(float64) != 2 {
		t.Errorf("unseen before the visit = %v", body["unseen"])
	}
	doJSON(t, r, http.MethodPost, "/api/user/watchlist/visit", nil)
	body = list()
	items = byDOI(body)
	if items["10.5/both"]["is_new"] != true || items["10.5/author"]["is_new"] != true || items["10.5/topic"]["is_new"] != false {
		t.Errorf("new marks = %v", body["items"])
	}
	w0 := body["watches"].([]any)[0].(map[string]any)
	a0 := body["authors"].([]any)[0].(map[string]any)
	if w0["new"].(float64) != 1 || a0["works"].(float64) != 2 || a0["new"].(float64) != 2 || body["unseen"].(float64) != 0 {
		t.Errorf("counts: watch %v author %v unseen %v", w0, a0, body["unseen"])
	}

	// Hidden in the watch's collection: the topic match goes; hidden
	// anywhere: the author's work goes.
	db.SetDiscoveryFeedback(feedUser, "Mainline", "10.5/topic", "", db.DiscoveryVerdict("hidden"))
	db.SetDiscoveryFeedback(feedUser, "Fringe", "10.5/author", "", db.DiscoveryVerdict("hidden"))
	if items = byDOI(list()); len(items) != 1 || items["10.5/both"] == nil {
		t.Errorf("after hiding = %v", items)
	}

	// An author's source carries no collection.
	for _, s := range items["10.5/both"]["sources"].([]any) {
		if m := s.(map[string]any); m["kind"] == "author" && m["collection"] != nil {
			t.Errorf("an author source names a collection: %v", m)
		}
	}

	// Moving the watch drops its matches and looks it up again.
	searches := 0
	searchRecentWorks = func(context.Context, string, string, int) ([]openalex.TopicMatch, error) {
		searches++
		return []openalex.TopicMatch{{WorkRef: openalex.WorkRef{DOI: "10.5/moved", Title: "Moved"}, Score: 50}}, nil
	}
	defer func() { searchRecentWorks = nil }()
	path := "/api/user/discovery-watches/" + strconv.FormatInt(w.ID, 10)
	if code, _ := doJSON(t, r, http.MethodPatch, path, map[string]any{"collection": "Nope"}); code != http.StatusNotFound {
		t.Errorf("moving to an unknown collection = %d", code)
	}
	code, moved := doJSON(t, r, http.MethodPatch, path, map[string]any{"collection": "Fringe"})
	m0 := moved["watches"].([]any)[0].(map[string]any)
	if code != http.StatusOK || m0["collection"] != "Fringe" || m0["matches"].(float64) != 1 || searches != 1 {
		t.Fatalf("move = %d %v (searches %d)", code, moved, searches)
	}
}
