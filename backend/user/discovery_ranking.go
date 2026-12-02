package user

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/discovery"
	"github.com/Jumpst3r/amberglow/backend/jobevents"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/openalex"
	"github.com/Jumpst3r/amberglow/backend/reqlog"
	"github.com/Jumpst3r/amberglow/backend/tracing"
	"github.com/Jumpst3r/amberglow/backend/workerwake"
)

// ── Discovery ranking as a background job ───────────────────────────────────
//
// Ranking a collection's feed costs a model call and up to a minute. It used to
// be paid for by whoever opened the discovery page: the first visit after any
// library change sat on a spinner while the model was asked a question whose
// answer would have been identical five minutes earlier, and a collection
// nobody happened to open was never ranked at all.
//
// So the pass runs on a schedule instead, and the page reads what the schedule
// left behind. Three parts make that work, and they are deliberately in
// different tiers:
//
//   - The sweeper (StartDiscoveryRankingScheduler) decides what is due and
//     writes it to a queue. It is cheap — counts and timestamps, no model — and
//     it runs in the API tier, which is up whenever anything is, so a library
//     that has gone quiet still gets its weekly refresh.
//   - The worker (StartDiscoveryRankingWorker) drains that queue and calls the
//     model. It runs in the ingestion tier, which scales on queue depth, so a
//     burst of ranking work brings up a replica and then lets it go again.
//   - A library change (EnqueueDiscoveryRankingForUser) short-circuits the
//     sweep for the one user it affected: someone who has just finished
//     importing papers should not wait out a sweep interval to see them
//     reflected.
//
// The page can still ask for a pass (a collection it has no ranking for, or the
// reader pressing refresh), but asking now means enqueueing and being told a
// pass is pending — not holding the request open until the model answers.

const (
	// rankingBatchSize is how many collections one worker tick ranks. Each is
	// an upstream call, so the queue is drained steadily rather than all at
	// once.
	rankingBatchSize = 3

	// rankingTickInterval is how often the worker looks for queued passes.
	rankingTickInterval = 20 * time.Second

	// rankingClaimTimeout is how long a claimed pass may be held before another
	// replica may take it — comfortably longer than insightsTimeout, so a slow
	// model is never mistaken for a dead replica.
	rankingClaimTimeout = 10 * time.Minute

	// rankingMaxAttempts is how many failures a pass takes before it is left to
	// the weekly refresh. A model that is down stays down for a while, and
	// retrying one collection forever costs the whole queue its throughput.
	rankingMaxAttempts = 3

	// rankingGiveUpBackoff holds a repeatedly failing collection out of the
	// queue for a day. The row stays, so the sweeper does not re-enqueue it in
	// the meantime.
	rankingGiveUpBackoff = 24 * time.Hour

	// rankingIdleHold is how long a collection that turned out to have nothing
	// to rank waits before it is looked at again.
	rankingIdleHold = 24 * time.Hour

	// sweepInterval is how often the whole library is checked for collections
	// that have become due. It is measured in hours because the two schedules
	// it serves — the weekly refresh, and a collection crossing the size bar —
	// are not urgent; anything that is urgent arrives through
	// EnqueueDiscoveryRankingForUser instead.
	sweepInterval = time.Hour
)

// rankingBackoff is how long a failed pass waits before its next attempt.
func rankingBackoff(attempts int) time.Duration {
	switch {
	case attempts <= 1:
		return 5 * time.Minute
	case attempts == 2:
		return 20 * time.Minute
	default:
		return rankingGiveUpBackoff
	}
}

// ── The worker ──────────────────────────────────────────────────────────────

// StartDiscoveryRankingWorker begins draining the ranking queue in the
// background. It is called once, from the ingestion worker's main.
func StartDiscoveryRankingWorker() {
	host, _ := os.Hostname()
	claimedBy := fmt.Sprintf("%s-%d", host, os.Getpid())

	logging.GoForever("user.StartDiscoveryRankingWorker", func() {
		ticker := time.NewTicker(rankingTickInterval)
		defer ticker.Stop()
		for range ticker.C {
			// Any replica may reclaim; the claim timestamp is the only thing
			// that decides whether a claim is still alive.
			if n, err := db.ReclaimStaleDiscoveryRankings(rankingClaimTimeout); err != nil {
				logging.Errorf("[discovery-rank] reclaiming stale passes: %v", err)
			} else if n > 0 {
				logging.Infof("[discovery-rank] reclaimed %d stale pass(es)", n)
			}

			batch, err := db.ClaimDiscoveryRankingBatch(rankingBatchSize, claimedBy)
			if err != nil {
				logging.Errorf("[discovery-rank] claiming work: %v", err)
				continue
			}
			for _, req := range batch {
				runRankingPass(req)
			}
		}
	})
	logging.Infof("[discovery-rank] ranking worker started")
}

// runRankingPass ranks one collection and clears it from the queue.
//
// The pass is allowed to decide it has nothing to do. A collection is enqueued
// because something about it *might* have changed the answer — a new paper, a
// week gone by — and only here, with the feed built, can that be judged
// precisely: if the cached ranking still covers the top of the feed and is not
// yet stale, the model is not called at all. That check is the whole reason a
// growing library does not cost one model call per uploaded paper.
func runRankingPass(req db.DiscoveryRankingRequest) {
	// The looked-up lanes are refreshed first, so the feed this pass ranks
	// includes what they found. Weekly at most; a failed lookup keeps the
	// lanes' previous rows.
	if lanesDue(req.UserID, req.Collection) {
		tagged := reqlog.WithTag(context.Background(),
			fmt.Sprintf("discovery-lanes user=%s collection=%s", logsafe.User(req.UserID), logsafe.Ref(req.Collection)))
		refreshCollectionLanes(tagged, req.UserID, req.Collection)
	}

	// The semantic vectors come next, for the same reason: the feed this pass
	// ranks, and the window it shows the model, are ordered on them.
	prepareSemantics(req)

	feed, _, err := buildFeed(req.UserID, req.Collection)
	if err != nil {
		if err == errUnknownCollection {
			// The collection was renamed away or emptied between the sweep and
			// now. Nothing will queue it again, so the row can go.
			finishRankingPass(req)
			return
		}
		retryRankingPass(req, fmt.Errorf("building feed: %w", err))
		return
	}
	if len(feed) == 0 {
		// Due, and nothing to rank. Dropping the row here would let the next
		// sweep queue the same collection straight back — nothing about it has
		// changed — so it is parked instead of deleted.
		holdRankingPass(req, "no candidates to rank")
		return
	}

	if !req.Forced && cachedRankingStillStands(req.UserID, req.Collection, feed) {
		if err := db.TouchDiscoveryInsightsChecked(req.UserID, req.Collection); err != nil {
			logging.Errorf("[discovery-rank] stamping check for %s/%q: %v", logsafe.User(req.UserID), req.Collection, err)
		}
		finishRankingPass(req)
		return
	}

	profile, err := buildProfile(req.UserID, req.Collection)
	if err != nil {
		// A weak profile still ranks; a missing one is not worth a retry.
		logging.Errorf("[discovery-rank] building profile for %s/%q: %v", logsafe.User(req.UserID), req.Collection, err)
	}

	tagged := reqlog.WithTag(context.Background(),
		fmt.Sprintf("discovery-rank user=%s collection=%s reason=%s", logsafe.User(req.UserID), logsafe.Ref(req.Collection), req.Reason))
	usageCtx := aiusage.WithAttribution(tagged, req.UserID, "discovery_ranking", req.Collection)
	usageCtx = tracing.WithContentConsent(usageCtx, db.TraceContentConsent(req.UserID), req.UserID)
	ctx, cancel := context.WithTimeout(usageCtx, insightsTimeout)
	defer cancel()

	// What the reader had been shown before this pass, so the notification
	// below can tell a newly found paper from one they already know about.
	prev := cachedRanking(req.UserID, req.Collection)

	fillWindowAbstracts(ctx, req.UserID, feed)
	ranking, err := discovery.GenerateRanking(ctx, profile, feed)
	if err != nil {
		retryRankingPass(req, err)
		return
	}
	payload, err := json.Marshal(ranking)
	if err != nil {
		retryRankingPass(req, err)
		return
	}
	if err := db.SaveDiscoveryInsights(req.UserID, req.Collection, payload, ranking.Model); err != nil {
		// The ranking exists but nobody can read it, so this is worth retrying.
		retryRankingPass(req, fmt.Errorf("caching insights: %w", err))
		return
	}

	logging.Ctx(ctx).Infof("[discovery-rank] ranked %s/%q (%s): %d of %d picked",
		logsafe.User(req.UserID), req.Collection, req.Reason, len(ranking.Picks), len(feed))
	notifyNewTopPicks(req, feed, prev, ranking)
	// The library's strip of picks reads this ranking; tell the reader's
	// open tabs it changed so the next visit to the library picks it up.
	invalidateLibraryPicks(req.UserID)
	jobevents.PublishTopic(jobevents.TopicDiscoveryPicks, req.UserID)
	finishRankingPass(req)
}

// notifiedPicksMemory is how far back an announced paper stays announced. A
// paper that left the top of a feed and climbed back within it is not news.
const notifiedPicksMemory = 90 * 24 * time.Hour

// notifyNewTopPicks tells the reader about the best papers a scheduled pass
// found that they had not been shown before — at most a few, in one
// notification per collection.
//
// Only scheduled passes notify. A visit or a refresh is the reader already on
// the page, waiting for exactly these papers to appear in front of them.
func notifyNewTopPicks(req db.DiscoveryRankingRequest, feed []discovery.Item, prev, next *discovery.Ranking) {
	switch discovery.ScheduleReason(req.Reason) {
	case discovery.ReasonFirst, discovery.ReasonGrown, discovery.ReasonWeekly:
	default:
		return
	}
	already, err := db.NotifiedDiscoveryDOIs(req.UserID, time.Now().Add(-notifiedPicksMemory))
	if err != nil {
		// Without the memory a paper could be announced twice; skipping this
		// round is the quieter failure.
		logging.Errorf("[discovery-rank] reading announced picks for %s: %v", logsafe.User(req.UserID), err)
		return
	}
	picks := discovery.NewTopPicks(feed, prev, next, already)
	if len(picks) == 0 {
		return
	}
	dois := make([]string, len(picks))
	titles := make([]string, len(picks))
	for i, p := range picks {
		dois[i] = strings.ToLower(p.DOI)
		titles[i] = p.Title
	}
	if err := db.NotifyUser(req.UserID, db.NotifyDiscoveryPicks, map[string]any{
		"collection": req.Collection,
		"title":      titles[0],
		"count":      strconv.Itoa(len(picks)),
		"titles":     titles,
		"dois":       dois,
	}); err != nil {
		logging.Errorf("[discovery-rank] notifying %s of new picks: %v", logsafe.User(req.UserID), err)
		return
	}
	logging.Infof("[discovery-rank] told %s about %d new pick(s) in %q", logsafe.User(req.UserID), len(picks), req.Collection)
}

// cachedRanking is the ranking currently stored for a collection, nil when
// there is none or it cannot be read.
func cachedRanking(userID, collection string) *discovery.Ranking {
	cached, err := db.GetDiscoveryInsights(userID, collection)
	if err != nil || cached == nil {
		return nil
	}
	var r discovery.Ranking
	if err := json.Unmarshal(cached.Payload, &r); err != nil {
		return nil
	}
	return &r
}

// cachedRankingStillStands reports whether the stored ranking still answers for
// the current feed, in which case this pass costs no model call at all. It is
// what keeps a growing library from paying for a ranking per uploaded paper.
//
// The age it holds the ranking to is the scheduler's own refresh interval, not
// the longer one the page will still serve a ranking at. Those two numbers do
// different jobs: the page's is how stale a ranking may be before it is worth
// hiding, and would, if used here, let a weekly refresh conclude that the
// week-old ranking it was scheduled to replace was fine.
func cachedRankingStillStands(userID, collection string, feed []discovery.Item) bool {
	cached, err := db.GetDiscoveryInsights(userID, collection)
	if err != nil {
		logging.Errorf("[discovery-rank] reading cached insights for %s/%q: %v", logsafe.User(userID), collection, err)
		return false
	}
	if cached == nil || time.Since(cached.CreatedAt) >= discovery.RankingMaxAge {
		return false
	}
	var ranking discovery.Ranking
	if err := json.Unmarshal(cached.Payload, &ranking); err != nil {
		return false
	}
	return ranking.Covers(feed)
}

func finishRankingPass(req db.DiscoveryRankingRequest) {
	if err := db.FinishDiscoveryRanking(req.UserID, req.Collection); err != nil {
		logging.Errorf("[discovery-rank] clearing queue row for %s/%q: %v", logsafe.User(req.UserID), req.Collection, err)
	}
}

// holdRankingPass parks a pass that found nothing to do, so the sweeper and the
// worker do not trade the same non-answer every hour.
func holdRankingPass(req db.DiscoveryRankingRequest, note string) {
	if err := db.HoldDiscoveryRanking(req.UserID, req.Collection, note, rankingIdleHold); err != nil {
		logging.Errorf("[discovery-rank] parking %s/%q: %v", logsafe.User(req.UserID), req.Collection, err)
	}
}

func retryRankingPass(req db.DiscoveryRankingRequest, cause error) {
	attempts := req.Attempts + 1
	backoff := rankingBackoff(attempts)
	if attempts >= rankingMaxAttempts {
		backoff = rankingGiveUpBackoff
		logging.Errorf("[discovery-rank] giving up on %s/%q after %d attempts: %v",
			logsafe.User(req.UserID), req.Collection, attempts, cause)
	} else {
		logging.Warnf("[discovery-rank] pass failed for %s/%q (attempt %d, retry in %s): %v",
			logsafe.User(req.UserID), req.Collection, attempts, backoff, cause)
	}
	if err := db.RetryDiscoveryRanking(req.UserID, req.Collection, cause.Error(), backoff); err != nil {
		logging.Errorf("[discovery-rank] releasing queue row for %s/%q: %v", logsafe.User(req.UserID), req.Collection, err)
	}
}

// ── The sweeper ─────────────────────────────────────────────────────────────

// StartDiscoveryRankingScheduler begins the periodic sweep for collections that
// have become due, stopping when stop is closed.
//
// It lives in the API tier rather than the worker for the same reason the
// stalled-job sweep does: the worker scales to zero on an empty queue, and a
// sweeper that only ran when there was already work would never fill it.
func StartDiscoveryRankingScheduler(stop <-chan struct{}) {
	interval := sweepInterval
	if v := os.Getenv("DISCOVERY_RANKING_SWEEP_MINUTES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			interval = time.Duration(n) * time.Minute
		}
	}

	logging.GoForever("user.StartDiscoveryRankingScheduler", func() {
		// A short delay before the first sweep so a restarting replica serves
		// requests before it starts walking every library.
		first := time.NewTimer(2 * time.Minute)
		defer first.Stop()
		select {
		case <-first.C:
		case <-stop:
			return
		}

		for {
			sweepDiscoveryRankings()
			sweepFollowedAuthors()
			sweepTopicWatches()
			sweepDiscoveryDigests()
			ticker := time.NewTimer(interval)
			select {
			case <-ticker.C:
			case <-stop:
				ticker.Stop()
				return
			}
		}
	})
	logging.Infof("[discovery-rank] ranking scheduler started (sweeping every %s)", interval)
}

// sweepDiscoveryRankings enqueues every collection that is due for a pass,
// across the accounts that have been active within db.DiscoveryActiveWindow.
func sweepDiscoveryRankings() {
	users, err := db.ListDiscoveryRankingUsers()
	if err != nil {
		logging.Errorf("[discovery-rank] listing users to sweep: %v", err)
		return
	}

	started := time.Now()
	queued := 0
	for _, userID := range users {
		queued += enqueueDueCollections(userID, started)
	}
	took := time.Since(started)
	if queued > 0 {
		logging.Infof("[discovery-rank] sweep queued %d collection(s) across %d user(s) in %s", queued, len(users), took)
		workerwake.Notify()
	} else if took > 30*time.Second {
		// Nothing to queue should be the cheap case. When it stops being cheap
		// the sweep interval is the thing to revisit, so say so.
		logging.Infof("[discovery-rank] sweep over %d user(s) queued nothing but took %s", len(users), took)
	}
}

// EnqueueDiscoveryRankingForUser re-checks one user's collections straight
// away, for the moments when waiting for the next sweep would be obviously
// wrong: an import has just finished, or a backfill has just given a collection
// its first citation data.
//
// It is best-effort and silent about finding nothing — most calls will, because
// most library changes do not move a collection across any of the thresholds.
//
// Like the sweep, it only ranks for someone who has been around lately: an
// import or a sync can finish long after its owner has gone, and the pass will
// run for them when they are back.
func EnqueueDiscoveryRankingForUser(userID string) {
	if active, err := db.IsDiscoveryActiveUser(userID); err != nil || !active {
		if err != nil {
			logging.Errorf("[discovery-rank] checking activity for %s: %v", logsafe.User(userID), err)
		}
		return
	}
	if n := enqueueDueCollections(userID, time.Now()); n > 0 {
		logging.Infof("[discovery-rank] queued %d collection(s) for %s after a library change", n, logsafe.User(userID))
		workerwake.Notify()
	}
}

// enqueueDueCollections applies the scheduling rules to one user's collections
// and queues the ones that are due, returning how many it queued.
func enqueueDueCollections(userID string, now time.Time) int {
	cols, err := db.GetDiscoveryCollections(userID)
	if err != nil {
		logging.Errorf("[discovery-rank] listing collections for %s: %v", logsafe.User(userID), err)
		return 0
	}
	if len(cols) == 0 {
		return 0
	}
	times, err := db.ListDiscoveryRankingTimes(userID)
	if err != nil {
		logging.Errorf("[discovery-rank] reading ranking times for %s: %v", logsafe.User(userID), err)
		return 0
	}
	// A collection already in the queue is already answered for — including one
	// serving out a failure backoff, which must not be re-enqueued past it.
	inQueue, err := db.ListQueuedDiscoveryRankings(userID)
	if err != nil {
		logging.Errorf("[discovery-rank] reading queued passes for %s: %v", logsafe.User(userID), err)
		return 0
	}

	queued := 0
	for _, col := range cols {
		if inQueue[col.Name] {
			continue
		}
		t := times[col.Name]
		reason := discovery.DueForRanking(discovery.CollectionState{
			Documents:     col.Documents,
			WithCitations: col.WithCitations,
			Candidates:    col.Candidates,
			UpdatedAt:     col.UpdatedAt,
			RankedAt:      t.RankedAt,
			CheckedAt:     t.CheckedAt,
		}, now)
		if reason == discovery.ReasonNone {
			continue
		}
		if err := db.EnqueueDiscoveryRanking(userID, col.Name, string(reason), false); err != nil {
			logging.Errorf("[discovery-rank] queueing %s/%q: %v", logsafe.User(userID), col.Name, err)
			continue
		}
		queued++
	}
	return queued
}

// windowAbstractLookup is the OpenAlex call behind fillWindowAbstracts. Tests
// set it to nil so a ranking pass never leaves the process.
var windowAbstractLookup = openalex.DefaultClient.EnrichByDOIs

// windowAbstractTimeout bounds the lookup. The window is one batched request
// on a cold cache and none on a warm one, and a pass that runs out of time
// ranks on titles, as it always did.
const windowAbstractTimeout = 15 * time.Second

// fillWindowAbstracts sets the abstract of every paper the ranking pass is
// about to show the model, from the stored abstracts first and OpenAlex for the
// rest. Best-effort: a paper without an abstract is ranked on its title.
func fillWindowAbstracts(ctx context.Context, userID string, feed []discovery.Item) {
	win := feed[:min(len(feed), discovery.RerankWindow)]
	dois := make([]string, 0, len(win))
	for _, it := range win {
		if d := strings.TrimSpace(it.DOI); d != "" {
			dois = append(dois, d)
		}
	}
	lctx, cancel := context.WithTimeout(ctx, windowAbstractTimeout)
	found := lookupAbstracts(lctx, userID, dois)
	cancel()
	for i := range win {
		win[i].Abstract = found[strings.ToLower(strings.TrimSpace(win[i].DOI))]
	}
}

// semanticRankLimit is how deep into a collection's deterministic ranking the
// semantic pass looks for candidates to embed and score.
const semanticRankLimit = 2000

// prepareSemantics refreshes one collection's vectors and similarities before
// its ranking pass, and in shadow mode logs what the signal would change.
func prepareSemantics(req db.DiscoveryRankingRequest) {
	if !semanticReady() {
		return
	}
	in, err := feedInputs(req.UserID, req.Collection)
	if err != nil {
		return // buildFeed reports it
	}
	// Rank without the signal to choose what to embed first: the papers the
	// citation signals already place well are the ones worth the most.
	opts := in.opts
	opts.Limit = semanticRankLimit
	opts.Semantic = nil
	ranked := discovery.Rank(in.candidates, opts)
	tagged := reqlog.WithTag(context.Background(),
		fmt.Sprintf("discovery-semantic user=%s collection=%s", logsafe.User(req.UserID), logsafe.Ref(req.Collection)))
	usageCtx := aiusage.WithAttribution(tagged, req.UserID, "discovery_semantic", req.Collection)
	refreshCollectionSemantics(usageCtx, req.UserID, req.Collection, ranked)

	opts = in.opts
	opts.Semantic = collectionSemantic(req.UserID, req.Collection)
	logSemanticShadow(req.UserID, req.Collection, in.candidates, opts)
}
