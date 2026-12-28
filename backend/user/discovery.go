package user

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/openalex"
	"github.com/Jumpst3r/amberglow/backend/reqlog"
	"github.com/Jumpst3r/amberglow/backend/workerwake"
)

// Discovery answers, per collection: of everything citing *this* collection,
// what should the user read next? A collection is a thematic segment of a
// library, and a feed across several would rank unrelated fields against each
// other, so every route below takes one collection and answers only for it.
//
//	GET  /api/user/discovery-collections
//	                                   the collections that can be explored,
//	                                   with enough counts to choose between
//	                                   them. No upstream calls.
//	GET  /api/user/discovered-papers?collection=X
//	                                   the deterministic feed for X, plus any
//	                                   cached LLM reasons that still match it.
//	                                   No LLM call; the only upstream call is a
//	                                   bounded OpenAlex lookup of citation
//	                                   counts the feed has never seen.
//	GET  /api/user/discovery-insights?collection=X
//	                                   the same feed with the LLM ranking
//	                                   applied, queueing a background pass when
//	                                   the cache is cold or stale. It never
//	                                   waits for the model.
//	POST /api/user/discovery-insights/refresh?collection=X
//	                                   queue a fresh pass over X, ignoring the
//	                                   cached one.
//	GET  /api/user/discovery-feedback?collection=X
//	                                   what the reader has already hidden or
//	                                   sent to the library from X's feed.
//	POST /api/user/discovery-feedback  record one of those two verdicts.
//	DEL  /api/user/discovery-feedback?collection=X&doi=Y
//	                                   undo one, returning the paper to X.
//
// The two feed stages return the same response shape, so the frontend renders
// the first and swaps in the second.
//
// Neither calls the model. Ranking is a background job (discovery_ranking.go):
// the endpoints read the last ranking, and when there is none they queue one
// and say so rather than hold the request open for the minute a pass can take.

const (
	// feedLimit is how many recommendations one collection's feed carries. The
	// count of what was considered is reported separately.
	feedLimit = 120

	// insightsTimeout bounds one ranking call in the background worker. No
	// request waits on it, so it is generous enough that a slow model produces
	// a ranking rather than a retry.
	insightsTimeout = 45 * time.Second

	// insightsMaxAge is how old a ranking may be and still be shown. It is
	// looser than the scheduler's refresh age (discovery.RankingMaxAge), so a
	// ranking that is due for a refresh keeps its reasons on the page until
	// the new one lands.
	insightsMaxAge = 14 * 24 * time.Hour

	// feedbackTitleLimit bounds the title stored with a verdict, which only
	// names the paper in the undo list.
	feedbackTitleLimit = 300
	// feedbackDOILimit and feedbackCollectionLimit bound what one feedback
	// row stores (bytes).
	feedbackDOILimit        = 300
	feedbackCollectionLimit = 4096
)

// discoveryCollection is one collection as the picker shows it. It reports
// both what the collection can offer and why it might offer nothing: no
// citers, or papers whose citations have not been looked up yet.
type discoveryCollection struct {
	Name string `json:"name"`
	// Documents is how many accessible papers the collection holds.
	Documents int `json:"documents"`
	// WithCitations is how many of them have citation data cached yet.
	WithCitations int `json:"with_citations"`
	// Candidates is how many distinct papers cite this collection without
	// already being in the library.
	Candidates int `json:"candidates"`
	// UpdatedAt is when the collection last gained a paper.
	UpdatedAt time.Time `json:"updated_at"`
	// OtherCandidates is roughly how many papers the other lanes (missing
	// foundations, shared references, related work) offer the collection.
	OtherCandidates int `json:"other_candidates"`
}

func toDiscoveryCollection(c db.DiscoveryCollection) discoveryCollection {
	return discoveryCollection{
		Name:          c.Name,
		Documents:     c.Documents,
		WithCitations: c.WithCitations,
		Candidates:    c.Candidates,
		UpdatedAt:     c.UpdatedAt,
	}
}

// discoveryCollectionsResponse is the picker's payload.
type discoveryCollectionsResponse struct {
	Collections []discoveryCollection `json:"collections"`
	// Excluded names the collections the reader took out of discovery, nested
	// ones included, so a page that lists every collection still can.
	Excluded []string `json:"excluded"`
}

// discoveryResponse is the payload both feed endpoints return, always for one
// collection.
type discoveryResponse struct {
	// Collection is the collection this feed belongs to, carried back so the
	// page can title itself without a second request.
	Collection discoveryCollection `json:"collection"`
	Items      []discovery.Item    `json:"items"`
	// TotalCandidates is how many distinct papers cite this collection at all —
	// the pool the feed was drawn from.
	TotalCandidates int `json:"total_candidates"`
	// Handled is how many papers the reader has already hidden or sent to the
	// library from this collection. They are absent from Items by design; the
	// count is what lets the page offer them back rather than swallow them.
	Handled int `json:"handled"`

	// Ranked reports whether the LLM pass is reflected in this payload.
	Ranked   bool       `json:"ranked"`
	Model    string     `json:"model,omitempty"`
	RankedAt *time.Time `json:"ranked_at,omitempty"`
	// RankingPending reports that a ranking pass for this collection is queued
	// or running, telling the page to check back rather than conclude the
	// collection has no reasons.
	RankingPending bool `json:"ranking_pending"`
	// RankingError explains a failed ranking attempt. The feed is still valid
	// when it is set; the UI shows a quiet retry rather than an error page.
	RankingError string `json:"ranking_error,omitempty"`
	// RankingPaused says why the model's ranking is not being made: "" while
	// it can be, ai_credits_exhausted while the reader's AI credits cannot
	// cover it. The feed is served in its own order meanwhile (or under the
	// last ranking made), and RankingNote is the sentence the page shows.
	RankingPaused string `json:"ranking_paused,omitempty"`
	RankingNote   string `json:"ranking_note,omitempty"`

	// NewCount is how many papers in Items arrived since the reader's previous
	// visit to this collection (each is marked is_new). PreviousVisitAt is that
	// visit, absent on a first visit, when nothing can be called new yet.
	NewCount        int        `json:"new_count"`
	PreviousVisitAt *time.Time `json:"previous_visit_at,omitempty"`
}

// markNewSince flags every paper discovery first learnt of after since, the
// reader's previous visit, and counts them onto resp. A zero since is a first
// visit: everything is new, so nothing is marked.
func markNewSince(feed []discovery.Item, resp *discoveryResponse, since time.Time) {
	if since.IsZero() {
		return
	}
	at := since
	resp.PreviousVisitAt = &at
	for i := range feed {
		if feed[i].FirstSeenAt.After(since) {
			feed[i].IsNew = true
			resp.NewCount++
		}
	}
}

// discoveryCollectionsHandler serves the picker: every collection the user can
// explore, including the ones that would currently come back empty.
//
// Collections nest, but a parent is ranked on its own documents' citers, not
// its children's: pooling a subtree is the cross-topic ranking discovery
// avoids.
func discoveryCollectionsHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	cols, excluded, err := db.SplitDiscoveryCollections(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery] listing collections for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load collections"})
		return
	}

	// Best-effort: without the lane counts the picker still shows what cites
	// each collection.
	other, err := db.GetDiscoveryLaneCounts(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery] counting lanes for %s: %v", logsafe.User(user.Email), err)
	}
	out := make([]discoveryCollection, 0, len(cols))
	for _, col := range cols {
		dc := toDiscoveryCollection(col)
		dc.OtherCandidates = other[col.Name]
		out = append(out, dc)
	}
	names := make([]string, 0, len(excluded))
	for _, col := range excluded {
		names = append(names, col.Name)
	}
	c.JSON(http.StatusOK, discoveryCollectionsResponse{Collections: out, Excluded: names})
}

// requestedCollection reads the collection a feed request is scoped to.
//
// The parameter must be present but may be empty: "" is the unfiled bucket, a
// real group of papers with real citers, and an absent parameter is a caller
// that has not picked yet — a distinction a plain c.Query() would erase.
func requestedCollection(c *gin.Context) (string, bool) {
	name, ok := c.GetQuery("collection")
	return name, ok
}

// discoveredPapersHandler serves one collection's deterministic feed, merged
// with a cached ranking when one still speaks for it. It never calls the
// model.
func discoveredPapersHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	collection, ok := requestedCollection(c)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "pick a collection first"})
		return
	}

	feed, resp, err := buildFeed(user.Email, collection)
	if err != nil {
		if respondNoFeed(c, err) {
			return
		}
		logging.Ctx(c.Request.Context()).Errorf("[discovery] building feed for %s/%q: %v", logsafe.User(user.Email), collection, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load discoveries"})
		return
	}

	// Opening the feed is the visit. Marking happens before the ranking is
	// applied, which copies the flags along with every other field.
	since, err := db.RecordDiscoveryVisit(user.Email, collection)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery] recording a visit for %s/%q: %v", logsafe.User(user.Email), collection, err)
	}
	markNewSince(feed, &resp, since)

	cached, err := db.GetDiscoveryInsights(user.Email, collection)
	if err != nil {
		// A cache read failure costs the reasons, not the feed.
		logging.Ctx(c.Request.Context()).Errorf("[discovery] reading cached insights for %s/%q: %v", logsafe.User(user.Email), collection, err)
	}
	// The same reuse rule as the insights endpoint, so a ranking served here is
	// one that endpoint would not regenerate. Otherwise a stale cache would be
	// shown forever: the client only asks for a ranking when this says it has
	// none.
	if !applyCachedRanking(&resp, feed, cached) {
		resp.Items = feed
	}
	// Whether a pass is already queued decides whether the page waits for it
	// or asks for one.
	if len(feed) > 0 {
		resp.RankingPending = rankingQueued(user.Email, collection)
		if !resp.Ranked && pauseRankingForCredits(c.Request.Context(), user.Email, &resp) {
			resp.RankingPending = false
		}
	}
	// A collection whose looked-up lanes are due gets a pass queued, which
	// refreshes them first: otherwise a collection under the scheduler's size
	// bar, or one nobody has cited yet, would never have them looked up.
	if !resp.RankingPending && lanesDue(user.Email, collection) {
		if err := db.EnqueueDiscoveryRanking(user.Email, collection, string(discovery.ReasonVisit), false); err != nil {
			logging.Ctx(c.Request.Context()).Errorf("[discovery] queueing a lane refresh for %s/%q: %v", logsafe.User(user.Email), collection, err)
		} else {
			workerwake.Notify()
			resp.RankingPending = len(feed) > 0
		}
	}

	c.JSON(http.StatusOK, resp)
}

// discoveryInsightsHandler returns one collection's feed with the LLM ranking
// applied, queueing a ranking pass when the cache is cold, stale, or no longer
// covers what is at the top of the feed.
func discoveryInsightsHandler(c *gin.Context) {
	serveInsights(c, false)
}

// discoveryInsightsRefreshHandler forces a fresh ranking pass.
func discoveryInsightsRefreshHandler(c *gin.Context) {
	serveInsights(c, true)
}

func serveInsights(c *gin.Context, force bool) {
	user := middleware.GetUser(c)

	collection, ok := requestedCollection(c)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "pick a collection first"})
		return
	}

	feed, resp, err := buildFeed(user.Email, collection)
	if err != nil {
		if respondNoFeed(c, err) {
			return
		}
		logging.Ctx(c.Request.Context()).Errorf("[discovery] building feed for %s/%q: %v", logsafe.User(user.Email), collection, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load discoveries"})
		return
	}
	resp.Items = feed
	// The page asks for this after loading the feed, so it marks against the
	// visit that load recorded rather than recording another.
	if since, err := db.GetDiscoveryPreviousVisit(user.Email, collection); err == nil {
		markNewSince(feed, &resp, since)
	}
	if len(feed) == 0 {
		c.JSON(http.StatusOK, resp)
		return
	}

	cached, err := db.GetDiscoveryInsights(user.Email, collection)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery] reading cached insights for %s/%q: %v", logsafe.User(user.Email), collection, err)
	}
	// A cached ranking is served either way. On a plain request it is the
	// answer; on a forced one it is what the reader keeps looking at while the
	// new pass runs, which beats emptying the page of every reason they had.
	served := applyCachedRanking(&resp, feed, cached)
	if served && !force {
		// Still report a pass the scheduler has queued behind this ranking, so
		// a page showing a week-old one knows a newer answer is coming.
		resp.RankingPending = rankingQueued(user.Email, collection)
		c.JSON(http.StatusOK, resp)
		return
	}

	// Out of AI credits, no pass is queued: the reader keeps the feed in its
	// citation order (or the last ranking), told why, rather than a spinner
	// waiting for a pass that will be refused.
	if pauseRankingForCredits(c.Request.Context(), user.Email, &resp) {
		c.JSON(http.StatusOK, resp)
		return
	}

	// Queueing here is the reader asking for this collection's reasons now,
	// which the scheduler's size heuristics do not predict. The request still
	// returns immediately.
	reason := discovery.ReasonVisit
	if force {
		reason = discovery.ReasonRefresh
	}
	if err := db.EnqueueDiscoveryRanking(user.Email, collection, string(reason), force); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery] queueing a ranking for %s/%q: %v", logsafe.User(user.Email), collection, err)
		if !served {
			resp.RankingError = "Recommendations could not be generated right now."
		}
		c.JSON(http.StatusOK, resp)
		return
	}
	// Wake the worker rather than wait for its next poll.
	workerwake.Notify()

	resp.RankingPending = true
	c.JSON(http.StatusOK, resp)
}

// rankingQueued reports whether a background pass is pending for this
// collection. A failed lookup reports false: the page then keeps the
// deterministic feed rather than showing a spinner that never resolves.
func rankingQueued(userID, collection string) bool {
	queued, err := db.DiscoveryRankingQueued(userID, collection)
	if err != nil {
		logging.Errorf("[discovery] checking the ranking queue for %s/%q: %v", logsafe.User(userID), collection, err)
		return false
	}
	return queued
}

// errUnknownCollection is returned when the requested collection holds no
// document the user can see — either it does not exist or it is not theirs.
// Both answer the same way, so the endpoint never confirms the existence of
// someone else's collection.
var errUnknownCollection = &collectionNotFound{}

type collectionNotFound struct{}

func (*collectionNotFound) Error() string { return "discovery: unknown collection" }

// errExcludedCollection is returned for a collection the reader took out of
// discovery (db/discovery_excluded.go).
var errExcludedCollection = errors.New("discovery: collection excluded")

// noFeed reports whether err only says the collection has no feed to build,
// which is not a failure.
func noFeed(err error) bool {
	return err == errUnknownCollection || err == errExcludedCollection
}

// feedInput is everything a collection's deterministic ranking is computed
// from: its picker row, its candidates across every lane, and the options.
type feedInput struct {
	meta       *db.DiscoveryCollection
	candidates []db.DiscoveryCandidate
	opts       discovery.Options
}

// feedInputs reads what one collection's feed is ranked from. The collection
// lookup doubles as the check that this collection is the user's.
func feedInputs(userID, collection string) (feedInput, error) {
	meta, err := db.GetDiscoveryCollection(userID, collection)
	if err != nil {
		return feedInput{}, err
	}
	if meta == nil {
		return feedInput{}, errUnknownCollection
	}
	exclusions, err := db.GetDiscoveryExclusions(userID)
	if err != nil {
		return feedInput{}, err
	}
	if exclusions.Covers(collection) {
		return feedInput{}, errExcludedCollection
	}

	candidates, err := db.GetDiscoveryCandidates(userID, collection, db.DiscoveryQueryOptions{
		// One shared citation is a real signal; requiring two hides small
		// collections entirely.
		MinOverlap: 1,
	})
	if err != nil {
		return feedInput{}, err
	}
	candidates = withOtherLanes(userID, collection, candidates)
	// The lanes match the library by DOI; a paper the reader brought in by
	// hand may only match by title.
	candidates = dropHeldCandidates(loadHeldPapers(userID), candidates)

	followed, inCollection := rankingVenues(userID, collection)
	return feedInput{
		meta:       meta,
		candidates: candidates,
		opts: discovery.Options{
			Limit:            feedLimit,
			FollowedVenues:   followed,
			CollectionVenues: inCollection,
			Feedback:         collectionFeedback(userID, collection),
			Semantic:         collectionSemantic(userID, collection),
		},
	}, nil
}

// buildFeed runs one collection's candidate query and the deterministic
// ranking, returning the feed alongside a response pre-filled with everything
// that does not depend on the LLM pass.
func buildFeed(userID, collection string) ([]discovery.Item, discoveryResponse, error) {
	return buildFeedWith(userID, collection, true)
}

// buildFeedWith is buildFeed, optionally without the inline citation-count
// lookup (the weekly digest reads feeds offline and does not wait on
// OpenAlex).
func buildFeedWith(userID, collection string, lookupImpact bool) ([]discovery.Item, discoveryResponse, error) {
	in, err := feedInputs(userID, collection)
	if err != nil {
		return nil, discoveryResponse{}, err
	}
	meta, candidates, opts := in.meta, in.candidates, in.opts

	feed := discovery.Rank(candidates, opts)
	// Citation counts the feed is about to show but has never looked up are
	// filled now, so the reader sees them on this visit rather than after the
	// background heal has worked its way to them. Re-rank only when something
	// changed: the counts feed the score.
	if lookupImpact && fillFeedImpact(userID, candidates, feed) {
		feed = discovery.Rank(candidates, opts)
	}

	// Best-effort: an unreadable count hides the undo list for a request, it
	// does not cost the reader their feed.
	handled, err := db.CountDiscoveryFeedback(userID, collection)
	if err != nil {
		logging.Errorf("[discovery] counting handled papers for %s/%q: %v", logsafe.User(userID), collection, err)
	}

	col := toDiscoveryCollection(*meta)
	for _, it := range candidates {
		if it.Lane != db.LaneCites {
			col.OtherCandidates++
		}
	}
	resp := discoveryResponse{
		Collection:      col,
		Items:           feed,
		TotalCandidates: meta.Candidates,
		Handled:         handled,
	}
	return feed, resp, nil
}

// laneFoundationLimit caps how many missing foundations one feed considers.
const laneFoundationLimit = 60

// followedWorksLimit caps how many followed authors' works the author lane
// reads per feed.
const followedWorksLimit = 400

// withOtherLanes adds every lane beyond "cites this collection" to the
// citing-paper candidates: the collection's missing foundations, the
// looked-up coupling and related papers, new work by followed authors, and
// matches of the collection's topic watches.
// Each lane is best-effort: one that cannot be read costs its rows, never the
// feed.
func withOtherLanes(userID, collection string, cites []db.DiscoveryCandidate) []db.DiscoveryCandidate {
	lists := [][]db.DiscoveryCandidate{cites}
	if f, err := db.GetFoundationCandidates(userID, collection, laneFoundationLimit); err != nil {
		logging.Errorf("[discovery] foundations for %s/%q: %v", logsafe.User(userID), collection, err)
	} else {
		lists = append(lists, f)
	}
	if items, err := db.GetLaneItemCandidates(userID, collection); err != nil {
		logging.Errorf("[discovery] lane items for %s/%q: %v", logsafe.User(userID), collection, err)
	} else {
		lists = append(lists, items)
	}
	if works, err := db.ListFollowedAuthorWorks(userID, followedWorksLimit); err != nil {
		logging.Errorf("[discovery] followed works for %s: %v", logsafe.User(userID), err)
	} else if len(works) > 0 {
		papers, err := db.ListCollectionPapers(userID, collection)
		if err != nil {
			logging.Errorf("[discovery] collection papers for %s/%q: %v", logsafe.User(userID), collection, err)
		} else {
			lists = append(lists, discovery.AuthorLane(collection, works, papers))
		}
	}
	if w, err := db.GetWatchCandidates(userID, collection); err != nil {
		logging.Errorf("[discovery] watch matches for %s/%q: %v", logsafe.User(userID), collection, err)
	} else {
		lists = append(lists, w)
	}
	merged := discovery.MergeLanes(lists...)

	// Every lane query already drops what the reader answered for here; the
	// author lane is read for the whole library, so it is filtered now, and
	// doing it for all of them costs one small read.
	handled, err := db.ListDiscoveryFeedback(userID, collection)
	if err != nil || len(handled) == 0 {
		return merged
	}
	skip := make(map[string]bool, len(handled))
	for _, h := range handled {
		skip[strings.ToLower(h.DOI)] = true
	}
	out := merged[:0]
	for _, c := range merged {
		if !skip[strings.ToLower(c.DOI)] {
			out = append(out, c)
		}
	}
	return out
}

// collectionFeedback is what the reader's verdicts in one collection teach the
// ranking, nil when there are none or they cannot be read.
func collectionFeedback(userID, collection string) *discovery.Feedback {
	signals, err := db.GetDiscoveryFeedbackSignals(userID, collection, discovery.FeedbackSignalLimit)
	if err != nil {
		logging.Errorf("[discovery] reading verdicts for %s/%q: %v", logsafe.User(userID), collection, err)
		return nil
	}
	return discovery.LearnFeedback(signals)
}

// feedImpactLookup is the OpenAlex call behind fillFeedImpact. Tests set it to
// nil so building a feed never leaves the process.
var feedImpactLookup = openalex.DefaultClient.ImpactByDOIs

// feedImpactTimeout bounds the inline lookup. A feed is at most feedLimit
// papers, so this is three batched requests at worst, and only on the first
// visit after those papers arrived: the results are stored.
const feedImpactTimeout = 4 * time.Second

// fillFeedImpact looks up, stores and patches into candidates the global
// citation count of every paper in feed whose count is unknown and due for a
// lookup. It reports whether any candidate changed. Best-effort throughout: a
// slow or failing OpenAlex costs the counts for one visit, never the feed.
//
// Without it, counts arrive only through the background heal, which walks a
// whole library's citing DOIs a few hundred at a time in DOI order: a large
// library would show "—" in every row for dozens of visits.
func fillFeedImpact(userID string, candidates []db.DiscoveryCandidate, feed []discovery.Item) bool {
	if feedImpactLookup == nil {
		return false
	}
	var unknown []string
	for _, it := range feed {
		if it.CitedBy < 0 && strings.TrimSpace(it.DOI) != "" {
			unknown = append(unknown, it.DOI)
		}
	}
	if len(unknown) == 0 {
		return false
	}
	if _, _, _, disableOA, err := db.GetIntegrationPrefs(userID); err == nil && disableOA {
		return false
	}
	due, err := db.FilterCitingDOIsNeedingCounts(unknown)
	if err != nil {
		logging.Errorf("[discovery] listing feed DOIs needing counts for %s: %v", logsafe.User(userID), err)
		return false
	}
	if len(due) == 0 {
		return false
	}

	tagged := reqlog.WithTag(context.Background(), fmt.Sprintf("discovery user=%s feed-impact", logsafe.User(userID)))
	ctx, cancel := context.WithTimeout(tagged, feedImpactTimeout)
	defer cancel()
	impact, err := feedImpactLookup(ctx, due)
	attempted := due
	if err != nil {
		// Keep what arrived; stamp nothing, so an outage does not push the
		// rest of the feed out by a month.
		logging.Ctx(ctx).Warnf("[discovery] openalex impact lookup for %s (%d DOIs, %d answered): %v", logsafe.User(userID), len(due), len(impact), err)
		attempted = nil
	}
	if len(impact) == 0 && len(attempted) == 0 {
		return false
	}

	found := make(map[string]db.CitingImpact, len(impact))
	for doi, imp := range impact {
		found[strings.ToLower(doi)] = db.CitingImpact{CitedByCount: imp.CitedByCount, VenueType: imp.VenueType}
	}
	if err := db.FillCitingPaperImpact(found, attempted); err != nil {
		logging.Errorf("[discovery] storing feed citation counts for %s: %v", logsafe.User(userID), err)
		// The lookup still answered: show it this visit, store it next time.
	}

	changed := false
	for i := range candidates {
		imp, ok := found[strings.ToLower(strings.TrimSpace(candidates[i].DOI))]
		if !ok {
			continue
		}
		candidates[i].CitedBy = imp.CitedByCount
		if candidates[i].VenueType == "" {
			candidates[i].VenueType = imp.VenueType
		}
		changed = true
	}
	return changed
}

// rankingVenues returns the venues the researcher follows and the venues this
// collection's own papers appeared in, for the ranker's venue signal. Both are
// best-effort and database-only: a failure costs the venue signal for one
// request, never the feed.
func rankingVenues(userID, collection string) (followed, inCollection []string) {
	if docs, err := db.ListCollectionDocuments(userID, collection); err == nil {
		seen := map[string]bool{}
		for _, d := range docs {
			v := strings.TrimSpace(d.Venue)
			if v == "" || seen[strings.ToLower(v)] {
				continue
			}
			seen[strings.ToLower(v)] = true
			inCollection = append(inCollection, v)
		}
	} else {
		logging.Errorf("[discovery] listing collection venues for %s/%q: %v", logsafe.User(userID), collection, err)
	}
	profile, err := db.GetUserProfile(userID)
	if err != nil || profile == nil || len(profile.FollowedVenueIDs) == 0 {
		return followed, inCollection
	}
	venues, err := db.GetVenuesByIDs(profile.FollowedVenueIDs)
	if err != nil {
		return followed, inCollection
	}
	for _, v := range venues {
		for _, name := range []string{v.Abbreviation, v.Name} {
			if name = strings.TrimSpace(name); name != "" {
				followed = append(followed, name)
			}
		}
	}
	return followed, inCollection
}

// applyCachedRanking merges a stored ranking into the response when that
// ranking still speaks for the current feed, reporting whether it did.
//
// A cached pass is disqualified when it is too old, or when the feed has moved
// on far enough that the model has not seen what is now at its top. Papers
// merely leaving the feed (hidden, imported, filed by a collaborator) do not
// disqualify it: the verdict on the papers that remain still holds.
func applyCachedRanking(resp *discoveryResponse, feed []discovery.Item, cached *db.DiscoveryInsightCache) bool {
	if cached == nil || time.Since(cached.CreatedAt) >= insightsMaxAge {
		return false
	}
	var ranking discovery.Ranking
	if err := json.Unmarshal(cached.Payload, &ranking); err != nil {
		return false
	}
	if !ranking.Covers(feed) {
		return false
	}
	applyRanking(resp, feed, &ranking, cached.CreatedAt, cached.Model)
	return true
}

func applyRanking(resp *discoveryResponse, feed []discovery.Item, ranking *discovery.Ranking, at time.Time, model string) {
	resp.Items = discovery.Apply(feed, ranking)
	resp.Ranked = len(ranking.Picks) > 0
	resp.Model = model
	if !at.IsZero() {
		t := at
		resp.RankedAt = &t
	}
}

// buildProfile assembles the description of ONE collection that the ranking
// prompt is grounded in. Every piece is best-effort: a missing profile or
// taxonomy row weakens the prompt but never fails the request.
//
// Nothing from another collection may enter here: the model judges fit with
// this collection's subject alone.
func buildProfile(userID, collection string) (discovery.Profile, error) {
	p := discovery.Profile{Collection: collection}

	// The same document set the candidates were drawn from, including papers
	// in collections the user has joined, so a shared collection is not
	// described as empty.
	inCollection, err := db.ListCollectionDocuments(userID, collection)
	if err != nil {
		return p, err
	}

	// Recent titles: the query already returns newest-first.
	for _, d := range inCollection {
		if t := strings.TrimSpace(d.Title); t != "" && len(p.RecentTitles) < 8 {
			p.RecentTitles = append(p.RecentTitles, t)
		}
	}

	// Top titles: the collection's most-cited papers stand in for what it is
	// about.
	byCitations := make([]db.CollectionDocument, len(inCollection))
	copy(byCitations, inCollection)
	sort.SliceStable(byCitations, func(i, j int) bool {
		return byCitations[i].Citations > byCitations[j].Citations
	})
	for _, d := range byCitations {
		if t := strings.TrimSpace(d.Title); t != "" && len(p.TopTitles) < 10 {
			p.TopTitles = append(p.TopTitles, t)
		}
	}

	// Key papers: the most recently added papers that have an abstract, then
	// the most cited, which between them say what the collection is about now
	// and what it has always been about.
	keyed := map[string]bool{}
	addKey := func(d db.CollectionDocument) {
		t := strings.TrimSpace(d.Title)
		if t == "" || strings.TrimSpace(d.Abstract) == "" || keyed[t] || len(p.KeyPapers) >= 5 {
			return
		}
		keyed[t] = true
		p.KeyPapers = append(p.KeyPapers, discovery.ProfilePaper{Title: t, Abstract: d.Abstract})
	}
	for _, d := range inCollection[:min(len(inCollection), 3)] {
		addKey(d)
	}
	for _, d := range byCitations {
		addKey(d)
	}

	if fb := collectionFeedback(userID, collection); fb != nil {
		p.SavedTitles, p.HiddenTitles = fb.Saved, fb.Hidden
	}

	profile, err := db.GetUserProfile(userID)
	if err != nil || profile == nil {
		return p, err
	}
	if profile.AcademicFieldID != nil {
		if fields, err := db.GetAcademicFields(); err == nil {
			for _, f := range fields {
				if f.ID == *profile.AcademicFieldID {
					p.Field = f.Name
					break
				}
			}
		}
		if profile.FieldSubcategoryID != nil {
			if subs, err := db.GetSubcategoriesForField(*profile.AcademicFieldID); err == nil {
				for _, s := range subs {
					if s.ID == *profile.FieldSubcategoryID {
						p.Subcategory = s.Name
						break
					}
				}
			}
		}
	}
	if len(profile.FollowedVenueIDs) > 0 {
		if venues, err := db.GetVenuesByIDs(profile.FollowedVenueIDs); err == nil {
			for _, v := range venues {
				name := v.Abbreviation
				if name == "" {
					name = v.Name
				}
				if name != "" {
					p.Venues = append(p.Venues, name)
				}
			}
		}
	}

	return p, nil
}

// ── What the reader has already decided ─────────────────────────────────────
//
// The reader can answer a recommendation: hide it, or send it to the library.
// Either takes the paper off the feed at once, without waiting for an import.
// Answers are recorded per collection: a paper that is noise beside one
// reading list can be exactly right beside another.

// discoveryFeedbackRequest records one verdict.
//
// Collection is a pointer for the same reason the feed's query parameter is
// checked for presence: "" is the unfiled bucket, a real collection with real
// citers, and an omitted field is a caller that forgot to say.
type discoveryFeedbackRequest struct {
	Collection *string `json:"collection"`
	DOI        string  `json:"doi"`
	State      string  `json:"state"`
	// Title is a copy kept so the undo list can still name the paper once it
	// has left the candidate set. Optional.
	Title string `json:"title"`
}

// discoveryFeedbackResponse is what every write returns: the new size of the
// undo list, so the page never has to guess at it or refetch the feed.
type discoveryFeedbackResponse struct {
	Handled int `json:"handled"`
}

// discoveryFeedbackListResponse is the undo list itself.
type discoveryFeedbackListResponse struct {
	Items []db.DiscoveryFeedback `json:"items"`
}

// discoveryFeedbackHandler records "hide this" or "I've sent this to my
// library" for one paper in one collection.
func discoveryFeedbackHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	var req discoveryFeedbackRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Collection == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "collection, doi and state are required"})
		return
	}
	doi := strings.TrimSpace(req.DOI)
	state := db.DiscoveryVerdict(strings.TrimSpace(req.State))
	if doi == "" || !db.ValidDiscoveryVerdict(state) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "collection, doi and state are required"})
		return
	}
	// Both are stored and logged as given; no DOI or collection path comes
	// near these lengths.
	if len(doi) > feedbackDOILimit || len(*req.Collection) > feedbackCollectionLimit {
		c.JSON(http.StatusBadRequest, gin.H{"error": "doi or collection is too long"})
		return
	}

	collection := *req.Collection
	title := strings.TrimSpace(req.Title)
	if len(title) > feedbackTitleLimit {
		title = strings.TrimSpace(title[:feedbackTitleLimit])
	}

	if err := db.SetDiscoveryFeedback(user.Email, collection, doi, title, state); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery] recording %s for %s/%q/%s: %v", state, logsafe.User(user.Email), collection, doi, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to record that"})
		return
	}
	invalidateLibraryPicks(user.Email)
	c.JSON(http.StatusOK, discoveryFeedbackResponse{Handled: countHandled(user.Email, collection)})
}

// discoveryFeedbackDeleteHandler undoes a verdict, returning the paper to the
// collection's feed.
func discoveryFeedbackDeleteHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	collection, ok := requestedCollection(c)
	doi := strings.TrimSpace(c.Query("doi"))
	if !ok || doi == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "collection and doi are required"})
		return
	}

	// A verdict that was already gone is the state the caller asked for, so it
	// is not an error — two tabs undoing the same row both succeed.
	if _, err := db.ClearDiscoveryFeedback(user.Email, collection, doi); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery] clearing feedback for %s/%q/%s: %v", logsafe.User(user.Email), collection, doi, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to undo that"})
		return
	}
	invalidateLibraryPicks(user.Email)
	c.JSON(http.StatusOK, discoveryFeedbackResponse{Handled: countHandled(user.Email, collection)})
}

// discoveryFeedbackListHandler serves the undo list for one collection.
func discoveryFeedbackListHandler(c *gin.Context) {
	user := middleware.GetUser(c)

	collection, ok := requestedCollection(c)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "pick a collection first"})
		return
	}

	items, err := db.ListDiscoveryFeedback(user.Email, collection)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery] listing feedback for %s/%q: %v", logsafe.User(user.Email), collection, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load what you've handled"})
		return
	}
	c.JSON(http.StatusOK, discoveryFeedbackListResponse{Items: items})
}

// countHandled is the post-write count, best-effort: a failed count is
// reported as zero rather than turning a write that succeeded into an error.
func countHandled(userID, collection string) int {
	n, err := db.CountDiscoveryFeedback(userID, collection)
	if err != nil {
		logging.Errorf("[discovery] counting handled papers for %s/%q: %v", logsafe.User(userID), collection, err)
		return 0
	}
	return n
}

// pauseRankingForCredits marks resp as served without the model's ranking
// when userID's AI credits cannot cover a ranking pass, and reports whether
// it did.
func pauseRankingForCredits(ctx context.Context, userID string, resp *discoveryResponse) bool {
	// An allowance that cannot be read leaves the page as it is: the pass
	// itself retries, and "used up" would be untrue.
	if fits, _, err := aiusage.Fits(ctx, userID, aiusage.LightReserveMicros()); fits || err != nil {
		return false
	}
	resp.RankingPending = false
	resp.RankingPaused = middleware.AICreditsExhaustedCode
	resp.RankingNote = rankingPausedNote(resp.Ranked)
	return true
}

// rankingPausedNote is what the page says while ranking waits for credits.
func rankingPausedNote(ranked bool) string {
	order := "These are ordered by how many of your papers each builds on and how recent it is."
	if ranked {
		order = "This is the last ranking made."
	}
	return "AI ranking is paused until your AI credits renew on " + db.AICreditsRenewalDay() + ". " + order
}
