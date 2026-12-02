package user

import (
	"encoding/json"
	"errors"
	"hash/fnv"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// ── The weekly discovery digest ─────────────────────────────────────────────
//
// Top picks and followed authors' papers used to reach only the in-app inbox,
// so discovery did nothing for a reader who did not open the app. The digest
// is one email a week, for readers who opt in, with the few papers worth their
// time across all their collections.
//
// It is built from what the scheduled work already left behind — the cached
// rankings, the feeds, the followed authors' works and the watches' matches —
// with no model call and no upstream lookup. A paper is never sent twice
// within digestMemory, a paper the reader already saw announced in the inbox
// is not repeated, and a week with nothing worth sending sends nothing.
//
//	GET /api/user/discovery-digest          the reader's digest settings
//	PUT /api/user/discovery-digest          {mode: "off"|"weekly", day: 0-6, timezone}
//	GET /api/user/discovery-digest/preview  what this week's digest would hold

const (
	// digestMinGap is the least time between two digests: a week, less a
	// margin so a sweep running a little early on the day still sends.
	digestMinGap = 6*24*time.Hour + 12*time.Hour
	// digestFirstLookback is how far back a reader's first digest reaches.
	digestFirstLookback = 7 * 24 * time.Hour
	// digestMemory is how long a paper a digest named stays named.
	digestMemory = 90 * 24 * time.Hour
	// digestInboxMemory is how far back an inbox announcement the reader saw
	// keeps a paper out of the digest.
	digestInboxMemory = 14 * 24 * time.Hour
	// digestSendHour is the local hour on the chosen day from which a digest
	// goes out.
	digestSendHour = 8
	// digestPerCollection, digestCollections, digestAuthors and digestWatches
	// bound what one digest holds.
	digestPerCollection = 3
	digestCollections   = 6
	digestAuthors       = 5
	digestWatches       = 5
	// digestInteractionWindow is how far back a reader's activity in a
	// collection decides its place in the digest.
	digestInteractionWindow = 30 * 24 * time.Hour
	// digestSweepUsers caps the digests one sweep builds.
	digestSweepUsers = 200
	// digestSpread spreads one sweep's sends across the hour.
	digestSpread = time.Hour
)

type digestSettingsResponse struct {
	db.DigestSettings
}

func digestSettingsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	s, err := db.GetDigestSettings(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery-digest] reading settings for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load digest settings"})
		return
	}
	c.JSON(http.StatusOK, digestSettingsResponse{s})
}

type digestSettingsRequest struct {
	Mode     string `json:"mode"`
	Day      *int   `json:"day"`
	Timezone string `json:"timezone"`
}

func setDigestSettingsHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var req digestSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	cur, err := db.GetDigestSettings(user.Email)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save digest settings"})
		return
	}
	day := cur.Day
	if req.Day != nil {
		day = *req.Day
	}
	tz := strings.TrimSpace(req.Timezone)
	if tz == "" {
		tz = cur.Timezone
	}
	if tz != "" {
		if _, err := time.LoadLocation(tz); err != nil || strings.EqualFold(tz, "local") {
			c.JSON(http.StatusBadRequest, gin.H{"error": "unknown time zone"})
			return
		}
	}
	if req.Mode == db.DigestWeekly && !cur.EmailReady {
		c.JSON(http.StatusUnprocessableEntity, gin.H{
			"error": "turn on email notifications with a verified address first",
			"code":  "email_not_ready",
		})
		return
	}
	err = db.SetDigestSettings(user.Email, req.Mode, day, tz)
	if errors.Is(err, db.ErrInvalidDigestSettings) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "mode is off or weekly, and day 0 (Sunday) to 6"})
		return
	}
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery-digest] saving settings for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save digest settings"})
		return
	}
	digestSettingsHandler(c)
}

type digestPreviewResponse struct {
	db.DigestDetail
	Count int `json:"count"`
}

// digestPreviewHandler shows what a digest built now would hold. It records
// nothing: the papers it names stay eligible for the real one.
func digestPreviewHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	s, err := db.GetDigestSettings(user.Email)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to build the preview"})
		return
	}
	d, err := buildDigest(user.Email, digestSince(s.SentAt, time.Now()), time.Now())
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[discovery-digest] previewing for %s: %v", logsafe.User(user.Email), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to build the preview"})
		return
	}
	c.JSON(http.StatusOK, digestPreviewResponse{DigestDetail: d, Count: len(d.Papers())})
}

// digestSince is the moment a digest reports news from: the previous digest,
// or a week back for a first one.
func digestSince(sentAt *time.Time, now time.Time) time.Time {
	if sentAt != nil && now.Sub(*sentAt) < 4*digestFirstLookback {
		return *sentAt
	}
	return now.Add(-digestFirstLookback)
}

// digestDue reports whether a reader's digest is due at now: their chosen
// weekday, from digestSendHour, in their time zone (UTC when unknown).
func digestDue(cand db.DigestCandidate, now time.Time) bool {
	loc := time.UTC
	if cand.Timezone != "" {
		if l, err := time.LoadLocation(cand.Timezone); err == nil {
			loc = l
		}
	}
	local := now.In(loc)
	if int(local.Weekday()) != cand.Day || local.Hour() < digestSendHour {
		return false
	}
	return cand.SentAt == nil || now.Sub(*cand.SentAt) >= digestMinGap
}

// digestDelay spreads sends over digestSpread, stably per reader.
func digestDelay(userID string) time.Duration {
	h := fnv.New32a()
	h.Write([]byte(userID))
	return time.Duration(h.Sum32()%uint32(digestSpread/time.Minute)) * time.Minute
}

// sweepDiscoveryDigests builds and queues the digests due this hour. It runs
// in the API tier's hourly sweep, after the follow and watch lookups.
func sweepDiscoveryDigests() {
	cands, err := db.ListDigestCandidates(digestMinGap, digestSweepUsers)
	if err != nil {
		logging.Errorf("[discovery-digest] listing candidates: %v", err)
		return
	}
	now := time.Now()
	sent := 0
	for _, cand := range cands {
		if !digestDue(cand, now) {
			continue
		}
		if sendDigest(cand, now) {
			sent++
		}
	}
	if sent > 0 {
		logging.Infof("[discovery-digest] queued %d digest(s)", sent)
	}
	if err := db.PruneLibraryPickImpressions(db.LibraryPickMaxAge + 30*24*time.Hour); err != nil {
		logging.Errorf("[library-picks] pruning impressions: %v", err)
	}
	if err := db.PruneDigestItems(digestMemory + 30*24*time.Hour); err != nil {
		logging.Errorf("[discovery-digest] pruning: %v", err)
	}
}

// sendDigest builds one reader's digest and queues it, or records that this
// week had nothing to send. It reports whether an email was queued.
func sendDigest(cand db.DigestCandidate, now time.Time) bool {
	d, err := buildDigest(cand.UserID, digestSince(cand.SentAt, now), now)
	if err != nil {
		// Not stamped: the next hourly sweep tries again.
		logging.Errorf("[discovery-digest] building for %s: %v", logsafe.User(cand.UserID), err)
		return false
	}
	papers := d.Papers()
	if len(papers) == 0 {
		if err := db.MarkDigestSkipped(cand.UserID); err != nil {
			logging.Errorf("[discovery-digest] stamping an empty week for %s: %v", logsafe.User(cand.UserID), err)
		}
		return false
	}
	detail, err := json.Marshal(d)
	if err != nil {
		return false
	}
	dois := make([]string, len(papers))
	for i, p := range papers {
		dois[i] = p.DOI
	}
	queued, err := db.QueueDigest(cand.UserID, detail, dois, digestDelay(cand.UserID))
	if err != nil {
		logging.Errorf("[discovery-digest] queueing for %s: %v", logsafe.User(cand.UserID), err)
		return false
	}
	return queued
}

// rankDigestCollections orders collections for the digest: the ones the reader
// works in most first, by their activity score; then, among collections with
// equal activity (none at all, usually), the one that most recently gained a
// paper; then by name, so the order is stable.
func rankDigestCollections(cols []db.DiscoveryCollection, activity map[string]float64) {
	sort.SliceStable(cols, func(i, j int) bool {
		a, b := activity[cols[i].Name], activity[cols[j].Name]
		if a != b {
			return a > b
		}
		if !cols[i].UpdatedAt.Equal(cols[j].UpdatedAt) {
			return cols[i].UpdatedAt.After(cols[j].UpdatedAt)
		}
		return strings.ToLower(cols[i].Name) < strings.ToLower(cols[j].Name)
	})
}

// buildDigest assembles one reader's digest of news since since: for the
// collections the reader works in most (rankDigestCollections), each with
// something worth it, up to digestPerCollection papers — top
// picks the model rated at least discovery.MinNotifiedRelevance first, then
// the best-placed papers that arrived since — then new work by followed
// authors and new topic-watch matches. Papers sent before, or already seen
// in the inbox, are left out, and no paper is named twice.
func buildDigest(userID string, since, now time.Time) (db.DigestDetail, error) {
	out := db.DigestDetail{Sections: []db.DigestSection{}}
	skip, err := db.DigestedDOIs(userID, now.Add(-digestMemory))
	if err != nil {
		return out, err
	}
	if seen, err := db.SeenInboxDiscoveryDOIs(userID, now.Add(-digestInboxMemory)); err == nil {
		for d := range seen {
			skip[d] = true
		}
	} else {
		logging.Errorf("[discovery-digest] reading seen announcements for %s: %v", logsafe.User(userID), err)
	}
	take := func(doi string) bool {
		k := strings.ToLower(strings.TrimSpace(doi))
		if k == "" || skip[k] {
			return false
		}
		skip[k] = true
		return true
	}

	cols, err := db.GetDiscoveryCollections(userID)
	if err != nil {
		return out, err
	}
	activity, err := db.CollectionInteraction(userID, now.Add(-digestInteractionWindow))
	if err != nil {
		// Still worth sending: the order falls back to recent additions.
		logging.Errorf("[discovery-digest] reading collection activity for %s: %v", logsafe.User(userID), err)
	}
	rankDigestCollections(cols, activity)
	for _, col := range cols {
		if len(out.Sections) >= digestCollections {
			break
		}
		papers := collectionDigestPapers(userID, col.Name, since, take)
		if len(papers) > 0 {
			out.Sections = append(out.Sections, db.DigestSection{Collection: col.Name, Papers: papers})
		}
	}

	if works, err := db.ListFollowedAuthorWorks(userID, followedWorksLimit); err == nil {
		for _, w := range works {
			if len(out.Authors) >= digestAuthors {
				break
			}
			if !w.FirstSeenAt.After(since) || !take(w.DOI) {
				continue
			}
			p := db.DigestPaper{
				DOI: w.DOI, Title: w.Title, Authors: w.Authors, Venue: w.Venue, Year: w.PubYear,
				Why: "New work by " + w.AuthorName, Unscoped: w.FollowCollection == nil,
			}
			if w.FollowCollection != nil {
				p.Collection = *w.FollowCollection
			}
			out.Authors = append(out.Authors, p)
		}
	} else {
		logging.Errorf("[discovery-digest] followed works for %s: %v", logsafe.User(userID), err)
	}

	if matches, err := db.ListRecentWatchMatches(userID, since, 4*digestWatches); err == nil {
		for _, m := range matches {
			if len(out.Watches) >= digestWatches {
				break
			}
			if !take(m.DOI) {
				continue
			}
			out.Watches = append(out.Watches, db.DigestPaper{
				DOI: m.DOI, Title: m.Title, Authors: m.Authors, Venue: m.Venue, Year: m.PubYear,
				Why: "Matches your watch “" + m.Query + "”", Collection: m.Collection,
			})
		}
	} else {
		logging.Errorf("[discovery-digest] watch matches for %s: %v", logsafe.User(userID), err)
	}
	return out, nil
}

// collectionDigestPapers picks one collection's digest papers from its feed
// as the reader would see it now: the cached ranking applied when it still
// stands, no lookups.
func collectionDigestPapers(userID, collection string, since time.Time, take func(string) bool) []db.DigestPaper {
	feed, resp, err := buildFeedWith(userID, collection, false)
	if err != nil || len(feed) == 0 {
		if err != nil && err != errUnknownCollection {
			logging.Errorf("[discovery-digest] feed for %s/%q: %v", logsafe.User(userID), collection, err)
		}
		return nil
	}
	cached, err := db.GetDiscoveryInsights(userID, collection)
	if err != nil {
		logging.Errorf("[discovery-digest] cached ranking for %s/%q: %v", logsafe.User(userID), collection, err)
	}
	if !applyCachedRanking(&resp, feed, cached) {
		resp.Items = feed
	}
	items := resp.Items

	var out []db.DigestPaper
	add := func(it discovery.Item) {
		if len(out) >= digestPerCollection || !take(it.DOI) {
			return
		}
		why := strings.TrimSpace(it.Reason)
		if why == "" && len(it.Signals) > 0 {
			why = it.Signals[0]
		}
		out = append(out, db.DigestPaper{
			DOI: strings.ToLower(it.DOI), Title: it.Title, Authors: it.Authors, Venue: it.Venue, Year: it.PubYear,
			Why: why, Collection: collection,
		})
	}
	// Top picks are news whenever they were found: the reader has not been
	// told (the digest memory and the seen inbox are already excluded).
	for _, it := range items {
		if it.Reason != "" && it.LLMRelevance >= discovery.MinNotifiedRelevance {
			add(it)
		}
	}
	for _, it := range items {
		if it.FirstSeenAt.After(since) {
			add(it)
		}
	}
	return out
}
