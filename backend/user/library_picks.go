package user

import (
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/workerwake"
)

// ── Discovery picks in the library ──────────────────────────────────────────
//
// The library shows a few of discovery's top picks as rows pinned above the
// reader's own papers: in "All papers" the best across their collections, in
// one collection that collection's own. It is the inbox's bar, not the feed's:
// a paper the model wrote a case for, rated at least
// discovery.MinNotifiedRelevance, near the top of its ranked feed.
//
// It is built only from what the scheduled ranking already left behind —
// cached rankings over feeds — with no model call and no upstream lookup, and
// only for collections whose ranking is still fresh. A pick retires from the
// library after it has been on screen for a few days (see
// db.LibraryPickShownDays); the reader's answers (hidden / saved) go through
// the ordinary discovery feedback, so the Discover feed and the library never
// disagree about a paper.
//
//	GET  /api/user/library-picks?collection=   the picks for "All papers" (no
//	                                           collection) or one collection
//	POST /api/user/library-picks/impressions  {dois: [...]} shown today
//	GET  /api/user/preferences/library-picks   {enabled}
//	PUT  /api/user/preferences/library-picks   {enabled}

const (
	// libraryPicksAll and libraryPicksScoped cap the strip. Three is a glance;
	// inside one collection two leave the shelf's own papers in view.
	libraryPicksAll    = 3
	libraryPicksScoped = 2

	// libraryPicksCollections bounds how many collections one "All papers"
	// request builds feeds for: the most recently active ones.
	libraryPicksCollections = 12

	// libraryPicksTTL is how long one reader's picks are reused. The library
	// is loaded far more often than a ranking changes, and a ranking that does
	// change invalidates the entry on the replica that ran it.
	libraryPicksTTL = 5 * time.Minute

	// libraryPicksPendingTTL is how long a strip is reused while a ranking
	// pass it is waiting on is queued. The pass invalidates the entry only on
	// the replica that ran it, so a long TTL would keep serving the empty
	// strip from the others well after the picks exist.
	libraryPicksPendingTTL = 30 * time.Second

	// libraryPicksSpare is how many picks past the strip's cap are built and
	// cached, so a pick the reader imports by hand can be replaced from the
	// cached strip without rebuilding every feed.
	libraryPicksSpare = 3

	// libraryPickSourceTTL is how long one collection's top-of-feed is reused
	// once built. Building it is the whole Discover feed (a dozen queries), and
	// what makes it go out of date — a new ranking, an answer to a paper — is
	// checked on every read through its fingerprint, so this only bounds how
	// long new citers take to reach the strip.
	libraryPickSourceTTL = 30 * time.Minute

	// libraryPicksBuilders is how many collections' feeds are built at once.
	libraryPicksBuilders = 4

	// libraryPicksWarmLimit bounds how many collections past the strip's own
	// an "All papers" visit warms in the background, so opening one of them
	// next finds its picks ready.
	libraryPicksWarmLimit = 40

	// maxImpressionsPerCall bounds one impressions request.
	maxImpressionsPerCall = 10
)

// libraryPick is a discovery item with the collection it was picked for: the
// shelf an import from the library files it on.
type libraryPick struct {
	discovery.Item
	Collection string `json:"collection"`
}

type libraryPicksResponse struct {
	Enabled bool          `json:"enabled"`
	Items   []libraryPick `json:"items"`
	// Pending says a ranking pass for one of these shelves is queued: the
	// strip may be short now and fill once it lands.
	Pending bool `json:"pending,omitempty"`
}

// pickCandidates is one collection's ranked feed, best first.
type pickCandidates struct {
	Collection string
	Items      []discovery.Item
}

// selectLibraryPicks chooses the strip from ranked feeds. From each feed only
// the first discovery.TopPickWindow papers are eligible, and of those only the
// ones the model made a confident case for. A paper retired from the library
// or already chosen for another collection is skipped. The best of each
// collection is taken first, so one busy shelf does not fill the strip, then
// the rest by the model's rating.
func selectLibraryPicks(feeds []pickCandidates, retired map[string]bool, limit int) []libraryPick {
	if limit <= 0 {
		return nil
	}
	var perCol [][]libraryPick
	for _, f := range feeds {
		var eligible []libraryPick
		for i, it := range f.Items {
			if i >= discovery.TopPickWindow {
				break
			}
			doi := strings.ToLower(strings.TrimSpace(it.DOI))
			if doi == "" || strings.TrimSpace(it.Reason) == "" || it.LLMRelevance < discovery.MinNotifiedRelevance || retired[doi] {
				continue
			}
			eligible = append(eligible, libraryPick{Item: it, Collection: f.Collection})
		}
		if len(eligible) > 0 {
			perCol = append(perCol, eligible)
		}
	}

	better := func(a, b libraryPick) bool {
		if a.LLMRelevance != b.LLMRelevance {
			return a.LLMRelevance > b.LLMRelevance
		}
		return a.Score > b.Score
	}

	taken := map[string]bool{}
	var out []libraryPick
	take := func(p libraryPick) bool {
		k := strings.ToLower(strings.TrimSpace(p.DOI))
		if taken[k] {
			return false
		}
		taken[k] = true
		out = append(out, p)
		return true
	}

	// First pass: each collection's best.
	var firsts, rest []libraryPick
	for _, c := range perCol {
		firsts = append(firsts, c[0])
		rest = append(rest, c[1:]...)
	}
	sort.SliceStable(firsts, func(i, j int) bool { return better(firsts[i], firsts[j]) })
	for _, p := range firsts {
		if len(out) >= limit {
			return out
		}
		take(p)
	}
	sort.SliceStable(rest, func(i, j int) bool { return better(rest[i], rest[j]) })
	for _, p := range rest {
		if len(out) >= limit {
			break
		}
		take(p)
	}
	return out
}

// ── Cache ────────────────────────────────────────────────────────────────

type libraryPicksEntry struct {
	items   []libraryPick
	pending bool
	at      time.Time
}

var libraryPicksCache = struct {
	sync.Mutex
	m map[string]libraryPicksEntry
}{m: map[string]libraryPicksEntry{}}

func libraryPicksKey(userID string, collection *string) string {
	if collection == nil {
		return userID + "\x00*"
	}
	return userID + "\x00=" + *collection
}

// invalidateLibraryPicks drops every cached strip for the reader: after an
// answer to a paper, a new ranking, or a change of mind about the strip.
func invalidateLibraryPicks(userID string) {
	prefix := userID + "\x00"
	libraryPicksCache.Lock()
	for k := range libraryPicksCache.m {
		if strings.HasPrefix(k, prefix) {
			delete(libraryPicksCache.m, k)
		}
	}
	libraryPicksCache.Unlock()
	pickSourceCache.Lock()
	for k := range pickSourceCache.m {
		if strings.HasPrefix(k, prefix) {
			delete(pickSourceCache.m, k)
		}
	}
	pickSourceCache.Unlock()
}

// pickSource is one collection's contribution to a strip: the top of its
// ranked feed, before the reader-wide filters (retired, held) that are cheap
// enough to apply on every read.
type pickSource struct {
	items []discovery.Item
	stale bool
	fp    db.LibraryPickFingerprint
	at    time.Time
}

// pickSourceCache holds pickSources per reader and collection. A strip is
// short-lived (libraryPicksTTL) and per scope; its sources outlive it and are
// shared between scopes, so "All papers" builds each collection's once and
// opening that collection afterwards reuses it.
var pickSourceCache = struct {
	sync.Mutex
	m map[string]pickSource
}{m: map[string]pickSource{}}

func pickSourceKey(userID, collection string) string {
	return userID + "\x00" + collection
}

func cachedPickSource(key string, fp db.LibraryPickFingerprint) (pickSource, bool) {
	pickSourceCache.Lock()
	defer pickSourceCache.Unlock()
	e, ok := pickSourceCache.m[key]
	if !ok || time.Since(e.at) >= libraryPickSourceTTL || e.fp != fp {
		return pickSource{}, false
	}
	return e, true
}

func storePickSource(key string, src pickSource) {
	pickSourceCache.Lock()
	defer pickSourceCache.Unlock()
	if len(pickSourceCache.m) > 20000 {
		pickSourceCache.m = map[string]pickSource{}
	}
	pickSourceCache.m[key] = src
}

// pickSourceFor is rankedFeedFor behind the source cache: the top
// discovery.TopPickWindow of a collection's ranked feed, and whether its
// ranking no longer stands. The fingerprint read is one round trip; the feed
// is rebuilt only when it moved or the entry aged out.
func pickSourceFor(userID, collection string) ([]discovery.Item, bool) {
	key := pickSourceKey(userID, collection)
	fp, err := db.GetLibraryPickFingerprint(userID, collection)
	if err != nil {
		logging.Errorf("[library-picks] fingerprint for %s/%q: %v", logsafe.User(userID), collection, err)
		items, stale := rankedFeedFor(userID, collection)
		return topOfFeed(items), stale
	}
	if fp.RankedAt.IsZero() {
		// Never ranked: nothing to build, and nothing worth caching.
		return nil, false
	}
	if src, ok := cachedPickSource(key, fp); ok {
		return src.items, src.stale
	}
	items, stale := rankedFeedFor(userID, collection)
	top := topOfFeed(items)
	storePickSource(key, pickSource{items: top, stale: stale, fp: fp, at: time.Now()})
	return top, stale
}

// topOfFeed is the part of a ranked feed a pick can come from, copied so the
// cache does not pin the whole feed.
func topOfFeed(items []discovery.Item) []discovery.Item {
	if len(items) > discovery.TopPickWindow {
		items = items[:discovery.TopPickWindow]
	}
	if len(items) == 0 {
		return nil
	}
	return append([]discovery.Item(nil), items...)
}

// pickSources reads the sources of several collections, a few at a time, in
// the order given.
func pickSources(userID string, names []string) (feeds []pickCandidates, stale []string) {
	type result struct {
		items []discovery.Item
		stale bool
	}
	results := make([]result, len(names))
	sem := make(chan struct{}, libraryPicksBuilders)
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, name string) {
			defer wg.Done()
			defer func() { <-sem }()
			defer func() {
				if r := recover(); r != nil {
					logging.Errorf("[library-picks] building %s/%q panicked: %v", logsafe.User(userID), name, r)
				}
			}()
			items, st := pickSourceFor(userID, name)
			results[i] = result{items: items, stale: st}
		}(i, name)
	}
	wg.Wait()
	for i, r := range results {
		if r.stale {
			stale = append(stale, names[i])
		}
		if len(r.items) > 0 {
			feeds = append(feeds, pickCandidates{Collection: names[i], Items: r.items})
		}
	}
	return feeds, stale
}

// warmPickSources builds, in the background and one at a time, the sources of
// collections a visit did not need, so opening one of them next is a cache
// hit rather than a skeleton.
func warmPickSources(userID string, names []string) {
	if len(names) == 0 {
		return
	}
	if len(names) > libraryPicksWarmLimit {
		names = names[:libraryPicksWarmLimit]
	}
	logging.Go("user.warmPickSources", func() {
		for _, name := range names {
			pickSourceFor(userID, name)
		}
	})
}

func cachedLibraryPicks(key string) (libraryPicksEntry, bool) {
	libraryPicksCache.Lock()
	defer libraryPicksCache.Unlock()
	e, ok := libraryPicksCache.m[key]
	ttl := libraryPicksTTL
	if e.pending {
		ttl = libraryPicksPendingTTL
	}
	if !ok || time.Since(e.at) >= ttl {
		return libraryPicksEntry{}, false
	}
	return e, true
}

func storeLibraryPicks(key string, items []libraryPick, pending bool) {
	libraryPicksCache.Lock()
	defer libraryPicksCache.Unlock()
	// A crude bound: the cache is a convenience, and starting it over is cheap.
	if len(libraryPicksCache.m) > 5000 {
		libraryPicksCache.m = map[string]libraryPicksEntry{}
	}
	libraryPicksCache.m[key] = libraryPicksEntry{items: items, pending: pending, at: time.Now()}
}

// ── Building ─────────────────────────────────────────────────────────────

// rankedFeedFor returns one collection's feed with its cached ranking
// applied, or nil when the collection has no ranking that still stands: a
// pick is the model's, so without one there is nothing to surface.
//
// stale reports a collection that was ranked before but whose ranking no
// longer stands — too old, or its window has turned over as new citers
// arrived. Nothing else asks for a new pass until the weekly sweep (and the
// sweep skips a reader who was away for a few days), so without one the strip
// would stay blank until the reader opened the collection in Discover.
func rankedFeedFor(userID, collection string) (items []discovery.Item, stale bool) {
	cached, err := db.GetDiscoveryInsights(userID, collection)
	if err != nil {
		logging.Errorf("[library-picks] cached ranking for %s/%q: %v", logsafe.User(userID), collection, err)
		return nil, false
	}
	if cached == nil {
		// Never ranked: the scheduler's size bar decides that, not a library
		// visit.
		return nil, false
	}
	feed, resp, err := buildFeedWith(userID, collection, false)
	if err != nil || len(feed) == 0 {
		if err != nil && !noFeed(err) {
			logging.Errorf("[library-picks] feed for %s/%q: %v", logsafe.User(userID), collection, err)
		}
		return nil, false
	}
	if !applyCachedRanking(&resp, feed, cached) {
		return nil, true
	}
	return resp.Items, false
}

// requestLibraryPicksRanking queues a pass for collections whose ranking no
// longer stands, the same visit-driven pass the Discover feed queues, and
// reports whether any pass for them is queued.
func requestLibraryPicksRanking(userID string, stale []string) bool {
	if len(stale) == 0 {
		return false
	}
	queued, err := db.ListQueuedDiscoveryRankings(userID)
	if err != nil {
		logging.Errorf("[library-picks] reading the ranking queue for %s: %v", logsafe.User(userID), err)
		queued = map[string]bool{}
	}
	pending, added := false, false
	for _, name := range stale {
		if queued[name] {
			pending = true
			continue
		}
		if err := db.EnqueueDiscoveryRanking(userID, name, string(discovery.ReasonVisit), false); err != nil {
			logging.Errorf("[library-picks] queueing a ranking for %s/%q: %v", logsafe.User(userID), name, err)
			continue
		}
		pending, added = true, true
	}
	if added {
		workerwake.Notify()
	}
	return pending
}

func buildLibraryPicks(userID string, collection *string) ([]libraryPick, bool, error) {
	var names, rest []string
	limit := libraryPicksAll
	if collection != nil {
		names = []string{*collection}
		limit = libraryPicksScoped
	} else {
		cols, err := db.GetDiscoveryCollections(userID)
		if err != nil {
			return nil, false, err
		}
		sort.SliceStable(cols, func(i, j int) bool { return cols[i].UpdatedAt.After(cols[j].UpdatedAt) })
		for _, c := range cols {
			if len(names) < libraryPicksCollections {
				names = append(names, c.Name)
			} else {
				rest = append(rest, c.Name)
			}
		}
	}

	feeds, stale := pickSources(userID, names)
	// "All papers" is usually where a visit starts; the shelves past its own
	// dozen are the ones opened next.
	warmPickSources(userID, rest)
	pending := requestLibraryPicksRanking(userID, stale)
	if len(feeds) == 0 {
		return []libraryPick{}, pending, nil
	}
	retired, err := db.RetiredLibraryPicks(userID)
	if err != nil {
		// Best-effort: without the rotation the strip only rotates slower.
		logging.Errorf("[library-picks] retired picks for %s: %v", logsafe.User(userID), err)
		retired = map[string]bool{}
	}
	out := selectLibraryPicks(feeds, retired, limit+libraryPicksSpare)
	if out == nil {
		out = []libraryPick{}
	}
	return out, pending, nil
}

// ── Handlers ─────────────────────────────────────────────────────────────

func libraryPicksHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	enabled, err := db.GetLibraryPicksEnabled(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[library-picks] preference for %s: %v", logsafe.User(user.Email), err)
	}
	if !enabled {
		c.JSON(http.StatusOK, libraryPicksResponse{Enabled: false, Items: []libraryPick{}})
		return
	}

	var collection *string
	if v, ok := c.GetQuery("collection"); ok {
		collection = &v
	}
	// Checked on every read, not only when a strip is built: another replica
	// may hold one from before the reader took a collection out of discovery.
	excluded, err := db.GetDiscoveryExclusions(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[library-picks] exclusions for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load discovery picks"})
		return
	}
	if collection != nil && excluded.Covers(*collection) {
		c.JSON(http.StatusOK, libraryPicksResponse{Enabled: true, Items: []libraryPick{}})
		return
	}
	key := libraryPicksKey(user.Email, collection)
	entry, ok := cachedLibraryPicks(key)
	if !ok {
		items, pending, err := buildLibraryPicks(user.Email, collection)
		if err != nil {
			logging.Ctx(c.Request.Context()).Errorf("[library-picks] building for %s: %v", logsafe.User(user.Email), err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load discovery picks"})
			return
		}
		storeLibraryPicks(key, items, pending)
		entry = libraryPicksEntry{items: items, pending: pending}
	}
	c.JSON(http.StatusOK, libraryPicksResponse{
		Enabled: true,
		Items:   servedLibraryPicks(user.Email, collection, dropExcludedPicks(excluded, entry.items)),
		Pending: entry.pending,
	})
}

// dropExcludedPicks leaves out the picks made for a collection the reader has
// taken out of discovery.
func dropExcludedPicks(excluded db.DiscoveryExclusions, items []libraryPick) []libraryPick {
	if len(excluded) == 0 {
		return items
	}
	out := make([]libraryPick, 0, len(items))
	for _, p := range items {
		if !excluded.Covers(p.Collection) {
			out = append(out, p)
		}
	}
	return out
}

// servedLibraryPicks cuts a built strip (with its spares) down to what is
// shown. A paper the reader imported since the strip was built — by hand, from
// the upload page, the extension or an agent, none of which answer for the
// pick — comes off it here, and the next spare takes its place.
func servedLibraryPicks(userID string, collection *string, items []libraryPick) []libraryPick {
	limit := libraryPicksAll
	if collection != nil {
		limit = libraryPicksScoped
	}
	if len(items) > 0 {
		items = dropHeldPicks(loadHeldPapers(userID), items)
	}
	if len(items) > limit {
		items = items[:limit]
	}
	if items == nil {
		items = []libraryPick{}
	}
	return items
}

func libraryPickImpressionsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		DOIs []string `json:"dois"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}
	if len(body.DOIs) > maxImpressionsPerCall {
		body.DOIs = body.DOIs[:maxImpressionsPerCall]
	}
	if err := db.RecordLibraryPickImpressions(user.Email, body.DOIs); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[library-picks] impressions for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to record that"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func getLibraryPicksPrefHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	on, err := db.GetLibraryPicksEnabled(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[library-picks] preference for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load the setting"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"enabled": on})
}

func putLibraryPicksPrefHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Enabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enabled is required"})
		return
	}
	if err := db.SetLibraryPicksEnabled(user.Email, *body.Enabled); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[library-picks] saving preference for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the setting"})
		return
	}
	invalidateLibraryPicks(user.Email)
	c.JSON(http.StatusOK, gin.H{"enabled": *body.Enabled})
}
