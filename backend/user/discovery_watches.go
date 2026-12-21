package user

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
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
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// ── Saved topic watches ─────────────────────────────────────────────────────
//
// Every other lane hangs off the reader's own papers, so a reader starting a
// topic with two papers filed gets almost nothing from them. A watch is a
// query kept for one collection ("open-vocabulary 3D segmentation"): recent
// work matching it is looked up when the watch is made and then daily, by the
// API tier's sweeper, and offered in that collection's feed as the watch lane.
// A match that was not there the day before is announced in the inbox.
//
// Full-text search always returns something, so a watch is guarded on four
// sides: a minimum relevance relative to the best hit, the collection's
// semantic floor (a "segmentation" paper from the wrong field is far from the
// collection's centres), at most db.WatchRankScale matches, and the query
// shown on every row so the reader can see why it is there.
//
//	GET    /api/user/discovery-watches                     the reader's watches
//	POST   /api/user/discovery-watches                     watch {collection, query}
//	PATCH  /api/user/discovery-watches/:id                 edit {query?, collection?, paused?}
//	DELETE /api/user/discovery-watches/:id                 stop watching
//	GET    /api/user/discovery-watch-suggestions?collection=X
//	                                                       up to three suggested queries

const (
	// maxTopicWatches caps watches per reader.
	maxTopicWatches = 20
	// watchCheckInterval is how often a watch is looked up.
	watchCheckInterval = 24 * time.Hour
	// watchWindow is how far back a watch looks: it exists to find new work.
	watchWindow = 365 * 24 * time.Hour
	// watchScan is how many search hits one lookup reads (one request).
	watchScan = 100
	// watchRelativeScore keeps hits scoring at least this fraction of the
	// best hit's relevance; watchMinScore is an absolute floor under it.
	watchRelativeScore = 0.25
	watchMinScore      = 1.0
	// watchSweepPerTick is how many watches one sweep looks up. The sweep runs
	// hourly, so a day's lookups are spread across it rather than landing on
	// OpenAlex at once.
	watchSweepPerTick = 40
	// watchNewsAge is how recently a new match must have been published to be
	// announced; watchQuietPeriod is how old a watch must be before its new
	// matches are news (its first day's catch-up is not).
	watchNewsAge     = 60 * 24 * time.Hour
	watchQuietPeriod = 24 * time.Hour
	// watchLookupTimeout bounds one watch's lookup in the sweep; a create or
	// an edit waits watchCreateTimeout at most, and the sweep catches up.
	watchLookupTimeout = 40 * time.Second
	watchCreateTimeout = 12 * time.Second
	// watchSuggestionTTL is how long suggested queries are cached.
	watchSuggestionTTL = 7 * 24 * time.Hour
)

// The calls behind watches. Tests replace or nil them.
var (
	searchRecentWorks   = openalex.DefaultClient.SearchRecentWorks
	suggestWatchQueries = discovery.SuggestWatchQueries
)

type watchesResponse struct {
	Watches []db.DiscoveryWatch `json:"watches"`
}

func watchesPayload(userID string) (watchesResponse, error) {
	ws, err := db.ListDiscoveryWatches(userID)
	if err != nil {
		return watchesResponse{}, err
	}
	return watchesResponse{Watches: ws}, nil
}

func respondWatches(c *gin.Context, userID string) {
	resp, err := watchesPayload(userID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery-watches] listing for %s: %v", logsafe.User(userID), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load your topic watches"})
		return
	}
	c.JSON(http.StatusOK, resp)
}

func listWatchesHandler(c *gin.Context) {
	respondWatches(c, middleware.GetUser(c).Email)
}

type createWatchRequest struct {
	// Collection is a pointer because "" (the unfiled bucket) is a real
	// collection, and an omitted field is a caller that forgot to say.
	Collection *string `json:"collection"`
	Query      string  `json:"query"`
}

// watchLookupContext is the context of a lookup made while the reader waits:
// its embedding calls are charged to the reader, held against their AI
// credits first like any model call, and traced on their consent. A reader
// out of credits gets the watch, looked up by the daily sweep once they
// have some again.
func watchLookupContext(c *gin.Context, userID, collection string) context.Context {
	ctx := aiusage.WithAttribution(c.Request.Context(), userID, "discovery_watch", collection)
	return tracing.WithContentConsent(ctx, db.TraceContentConsent(userID), userID)
}

func createWatchHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var req createWatchRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Collection == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "collection and query are required"})
		return
	}
	query := discovery.CleanWatchQuery(req.Query)
	if query == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("a topic is %d to %d characters", discovery.WatchQueryMin, discovery.WatchQueryMax)})
		return
	}
	collection := *req.Collection
	if meta, err := db.GetDiscoveryCollection(user.Email, collection); err != nil || meta == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "that collection is not in your library"})
		return
	}
	n, err := db.CountDiscoveryWatches(user.Email)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to watch that topic"})
		return
	}
	if n >= maxTopicWatches {
		c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf("you can watch up to %d topics", maxTopicWatches)})
		return
	}
	w, err := db.CreateDiscoveryWatchUpTo(user.Email, collection, query, maxTopicWatches)
	if errors.Is(err, db.ErrWatchLimit) {
		c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf("you can watch up to %d topics", maxTopicWatches)})
		return
	}
	if errors.Is(err, db.ErrWatchExists) {
		c.JSON(http.StatusConflict, gin.H{"error": "you already watch that topic for this collection"})
		return
	}
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery-watches] creating for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to watch that topic"})
		return
	}
	// Look it up now so its matches are in the feed when the reader returns
	// to it. Short and best-effort: the sweep catches up on anything missed.
	ctx, cancel := context.WithTimeout(watchLookupContext(c, user.Email, collection), watchCreateTimeout)
	if err := refreshWatch(ctx, *w, false); err != nil {
		logging.Ctx(ctx).Warnf("[discovery-watches] first lookup for %s: %v", logsafe.User(user.Email), err)
	}
	cancel()
	respondWatches(c, user.Email)
}

type updateWatchRequest struct {
	Query *string `json:"query"`
	// Collection moves the watch to another of the reader's collections.
	Collection *string `json:"collection"`
	Paused     *bool   `json:"paused"`
}

func watchID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	return id, err == nil && id > 0
}

func updateWatchHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id, ok := watchID(c)
	var req updateWatchRequest
	if !ok || c.ShouldBindJSON(&req) != nil || (req.Query == nil && req.Collection == nil && req.Paused == nil) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "send a query, a collection or a paused state"})
		return
	}
	if req.Query != nil {
		q := discovery.CleanWatchQuery(*req.Query)
		if q == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("a topic is %d to %d characters", discovery.WatchQueryMin, discovery.WatchQueryMax)})
			return
		}
		req.Query = &q
	}
	before, err := db.GetDiscoveryWatch(user.Email, id)
	if err != nil || before == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "no such topic watch"})
		return
	}
	if req.Collection != nil && *req.Collection != before.Collection {
		if meta, err := db.GetDiscoveryCollection(user.Email, *req.Collection); err != nil || meta == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "that collection is not in your library"})
			return
		}
	}
	found, err := db.UpdateDiscoveryWatch(user.Email, id, req.Query, req.Collection, req.Paused)
	switch {
	case errors.Is(err, db.ErrWatchExists):
		c.JSON(http.StatusConflict, gin.H{"error": "you already watch that topic for this collection"})
		return
	case err != nil:
		logging.Ctx(c.Request.Context()).Errorf("[discovery-watches] updating for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update that watch"})
		return
	case !found:
		c.JSON(http.StatusNotFound, gin.H{"error": "no such topic watch"})
		return
	}
	// A new query or collection, or a resumed watch that has gone unchecked,
	// is looked up now, as a new watch is.
	if after, err := db.GetDiscoveryWatch(user.Email, id); err == nil && after != nil && !after.Paused &&
		(after.CheckedAt == nil || time.Since(*after.CheckedAt) >= watchCheckInterval) {
		ctx, cancel := context.WithTimeout(watchLookupContext(c, user.Email, after.Collection), watchCreateTimeout)
		if err := refreshWatch(ctx, *after, false); err != nil {
			logging.Ctx(ctx).Warnf("[discovery-watches] lookup after an edit for %s: %v", logsafe.User(user.Email), err)
		}
		cancel()
	}
	respondWatches(c, user.Email)
}

func deleteWatchHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	id, ok := watchID(c)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid watch id"})
		return
	}
	// A watch already gone is the state the caller asked for.
	if _, err := db.DeleteDiscoveryWatch(user.Email, id); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery-watches] deleting for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to stop watching"})
		return
	}
	respondWatches(c, user.Email)
}

type watchSuggestionsResponse struct {
	Collection string   `json:"collection"`
	Queries    []string `json:"queries"`
}

// watchSuggestionsHandler offers up to three queries for a collection, from
// the light model and cached for a week, minus any already watched there.
func watchSuggestionsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	collection, ok := requestedCollection(c)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "pick a collection first"})
		return
	}
	if meta, err := db.GetDiscoveryCollection(user.Email, collection); err != nil || meta == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "that collection is not in your library"})
		return
	}
	queries, at, err := db.GetDiscoveryWatchSuggestions(user.Email, collection)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery-watches] reading suggestions for %s/%q: %v", logsafe.User(user.Email), collection, err)
	}
	if queries == nil || time.Since(at) >= watchSuggestionTTL {
		queries = generateWatchSuggestions(c.Request.Context(), user.Email, collection)
	}
	watched := map[string]bool{}
	if ws, err := db.ListDiscoveryWatches(user.Email); err == nil {
		for _, w := range ws {
			if w.Collection == collection {
				watched[strings.ToLower(w.Query)] = true
			}
		}
	}
	out := []string{}
	for _, q := range queries {
		if !watched[strings.ToLower(q)] {
			out = append(out, q)
		}
	}
	c.JSON(http.StatusOK, watchSuggestionsResponse{Collection: collection, Queries: out})
}

// generateWatchSuggestions asks the model and caches the answer. A failure is
// an empty list (not cached, so the next request tries again): suggestions
// are a convenience, and the reader can always type a topic.
func generateWatchSuggestions(ctx context.Context, userID, collection string) []string {
	if suggestWatchQueries == nil {
		return []string{}
	}
	profile, err := buildProfile(userID, collection)
	if err != nil {
		logging.Errorf("[discovery-watches] profile for %s/%q: %v", logsafe.User(userID), collection, err)
	}
	tagged := reqlog.WithTag(ctx, fmt.Sprintf("discovery-watch-suggest user=%s collection=%s", logsafe.User(userID), logsafe.Ref(collection)))
	usageCtx := aiusage.WithAttribution(tagged, userID, "discovery_watch_suggestions", collection)
	usageCtx = tracing.WithContentConsent(usageCtx, db.TraceContentConsent(userID), userID)
	sctx, cancel := context.WithTimeout(usageCtx, 25*time.Second)
	defer cancel()
	queries, err := suggestWatchQueries(sctx, profile)
	if err != nil {
		logging.Ctx(sctx).Warnf("[discovery-watches] suggesting for %s/%q: %v", logsafe.User(userID), collection, err)
		return []string{}
	}
	if err := db.SaveDiscoveryWatchSuggestions(userID, collection, queries); err != nil {
		logging.Errorf("[discovery-watches] caching suggestions for %s/%q: %v", logsafe.User(userID), collection, err)
	}
	return queries
}

// ── Looking a watch up ──────────────────────────────────────────────────────

// refreshWatch searches for one watch's recent matches, filters them, stores
// them and (with notify) announces the new ones. A failed search keeps the
// watch's previous matches.
func refreshWatch(ctx context.Context, w db.DiscoveryWatch, notify bool) error {
	if searchRecentWorks == nil {
		return nil
	}
	if _, _, _, disableOA, err := db.GetIntegrationPrefs(w.UserID); err == nil && disableOA {
		// Opted out of OpenAlex: nothing can be looked up, and asking daily
		// would only fill the log.
		return db.MarkDiscoveryWatchChecked(w.ID, "OpenAlex lookups are turned off in your settings")
	}
	from := time.Now().Add(-watchWindow).Format("2006-01-02")
	hits, err := searchRecentWorks(ctx, w.Query, from, watchScan)
	if err != nil {
		_ = db.MarkDiscoveryWatchChecked(w.ID, "the search could not be run")
		return err
	}

	items := rankWatchHits(ctx, w, hits)
	fresh, err := db.ReplaceDiscoveryWatchItems(w.ID, items)
	if err != nil {
		return err
	}
	if notify && w.CheckedAt != nil && time.Since(w.CreatedAt) >= watchQuietPeriod {
		announceWatchMatches(w, fresh)
	}
	return nil
}

// rankWatchHits turns search hits into the matches a watch keeps: relevant
// enough against the best hit, close enough to the collection when its
// vectors are known, best first, at most db.WatchRankScale.
func rankWatchHits(ctx context.Context, w db.DiscoveryWatch, hits []openalex.TopicMatch) []db.WatchItem {
	var top float64
	for _, h := range hits {
		if h.Score > top {
			top = h.Score
		}
	}
	floor := max(watchMinScore, top*watchRelativeScore)
	var kept []openalex.TopicMatch
	for _, h := range hits {
		if h.DOI != "" && h.Score >= floor {
			kept = append(kept, h)
		}
	}
	if len(kept) == 0 {
		return []db.WatchItem{}
	}

	sims, simFloor, haveFloor := watchSimilarities(ctx, w, kept)

	type scored struct {
		h   openalex.TopicMatch
		key float64
	}
	// Relevance position and similarity count equally when both are known; a
	// hit with no vector sits in the middle of the similarity half.
	var simVals []float64
	for _, s := range sims {
		simVals = append(simVals, s)
	}
	sort.Float64s(simVals)
	var out []scored
	for i, h := range kept {
		rel := 1 - float64(i)/float64(len(kept))
		simPart := 0.5
		if s, ok := sims[h.DOI]; ok {
			if haveFloor && s < simFloor {
				continue // the right words, the wrong subject
			}
			simPart = float64(sort.SearchFloat64s(simVals, s)) / float64(max(1, len(simVals)-1))
		}
		out = append(out, scored{h, 0.5*rel + 0.5*simPart})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].key > out[j].key })
	if len(out) > db.WatchRankScale {
		out = out[:db.WatchRankScale]
	}
	items := make([]db.WatchItem, 0, len(out))
	for i, s := range out {
		cited := -1
		if s.h.HasCitedBy {
			cited = s.h.CitedByCount
		}
		items = append(items, db.WatchItem{
			DOI: s.h.DOI, Title: s.h.Title, Authors: s.h.Authors, PubYear: s.h.PubYear, PubDate: s.h.PubDate,
			Venue: s.h.Venue, VenueType: s.h.VenueType, CitedBy: cited, Rank: i + 1,
		})
	}
	return items
}

// watchSimilarities embeds a watch's hits (their abstracts came with the
// search) and scores them against the watch's collection, storing the scores
// so the feed ranks the matches on them too. It also returns the collection's
// similarity floor, read from its candidates before the hits join them so
// they do not set their own bar. Empty when the collection has no centres yet
// or vectors cannot be made here.
func watchSimilarities(ctx context.Context, w db.DiscoveryWatch, hits []openalex.TopicMatch) (map[string]float64, float64, bool) {
	if !semanticReady() {
		return nil, 0, false
	}
	model := semanticModel()
	centres, err := db.GetCollectionCentres(w.UserID, w.Collection)
	if err != nil || centres == nil || centres.Model != model {
		return nil, 0, false
	}
	var floor float64
	var haveFloor bool
	if known, err := db.GetDiscoverySimilarities(w.UserID, w.Collection); err == nil {
		// A hit kept by an earlier lookup is already among them; that is the
		// collection's own feed now, and fair to measure against.
		floor, haveFloor = discovery.SimilarityFloor(known)
	}
	dois := make([]string, 0, len(hits))
	titles := make(map[string]string, len(hits))
	abstracts := make(map[string]string, len(hits))
	for _, h := range hits {
		dois = append(dois, h.DOI)
		titles[h.DOI], abstracts[h.DOI] = h.Title, h.Abstract
	}
	embedCandidates(ctx, w.UserID, dois, titles, abstracts, model)
	sims, err := similaritiesFor(dois, centres, model)
	if err != nil {
		logging.Errorf("[discovery-watches] scoring matches for %s: %v", logsafe.User(w.UserID), err)
		return nil, 0, false
	}
	if err := db.SaveDiscoverySimilarities(w.UserID, w.Collection, sims); err != nil {
		logging.Errorf("[discovery-watches] storing similarities for %s: %v", logsafe.User(w.UserID), err)
	}
	return sims, floor, haveFloor
}

// announceWatchMatches sends one inbox notification for a watch's new
// matches that can reach the feed and were published recently. At most
// discovery.MaxNotifiedPicks are named.
func announceWatchMatches(w db.DiscoveryWatch, fresh []db.WatchItem) {
	if len(fresh) == 0 {
		return
	}
	reachable := map[string]bool{}
	cands, err := db.GetWatchCandidates(w.UserID, w.Collection)
	if err != nil {
		return
	}
	for _, c := range cands {
		reachable[strings.ToLower(c.DOI)] = true
	}
	cutoff := time.Now().Add(-watchNewsAge).Format("2006-01-02")
	var dois, titles []string
	count := 0
	for _, it := range fresh {
		if !reachable[it.DOI] || (it.PubDate != "" && it.PubDate < cutoff) {
			continue
		}
		count++
		if len(titles) < discovery.MaxNotifiedPicks {
			dois = append(dois, it.DOI)
			titles = append(titles, it.Title)
		}
	}
	if count == 0 {
		return
	}
	if err := db.NotifyUser(w.UserID, db.NotifyDiscoveryWatch, map[string]any{
		"watch_id":   w.ID,
		"query":      w.Query,
		"collection": w.Collection,
		"title":      titles[0],
		"count":      strconv.Itoa(count),
		"titles":     titles,
		"dois":       dois,
	}); err != nil {
		logging.Errorf("[discovery-watches] notifying %s: %v", logsafe.User(w.UserID), err)
	}
}

// sweepTopicWatches looks up the watches due a check, for readers discovery
// currently serves. It runs in the API tier's hourly sweep.
func sweepTopicWatches() {
	if searchRecentWorks == nil {
		return
	}
	due, err := db.ListDueDiscoveryWatches(watchCheckInterval, watchSweepPerTick)
	if err != nil {
		logging.Errorf("[discovery-watches] listing due watches: %v", err)
		return
	}
	active := map[string]bool{}
	for _, w := range due {
		ok, seen := active[w.UserID]
		if !seen {
			a, err := db.IsDiscoveryActiveUser(w.UserID)
			ok = err == nil && a
			active[w.UserID] = ok
		}
		if !ok {
			continue
		}
		tagged := reqlog.WithTag(context.Background(), fmt.Sprintf("topic-watch user=%s watch=%d", logsafe.User(w.UserID), w.ID))
		usageCtx := aiusage.WithAttribution(tagged, w.UserID, "discovery_watch", w.Collection)
		ctx, cancel := context.WithTimeout(usageCtx, watchLookupTimeout)
		if err := refreshWatch(ctx, w, true); err != nil {
			logging.Ctx(ctx).Warnf("[discovery-watches] looking up watch %d for %s: %v", w.ID, logsafe.User(w.UserID), err)
		}
		cancel()
	}
}
