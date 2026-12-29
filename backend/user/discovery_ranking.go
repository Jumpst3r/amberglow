package user

import (
	"context"
	"encoding/json"
	"errors"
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
// Ranking a collection's feed costs a model call and up to a minute, so it runs
// on a schedule and the page reads what the schedule left behind:
//
//   - The sweeper (StartDiscoveryRankingScheduler) decides what is due and
//     writes it to a queue. It is cheap (counts and timestamps, no model) and
//     runs in the API process, so a library that has gone quiet still gets its
//     weekly refresh.
//   - The worker (StartDiscoveryRankingWorker) drains that queue and calls the
//     model, in the ingestion worker.
//   - A library change (EnqueueDiscoveryRankingForUser) queues the affected
//     user's due collections at once, rather than after the next sweep.
//
// The page can still ask for a pass (a collection it has no ranking for, or the
// reader pressing refresh); asking enqueues one and reports it pending rather
// than holding the request open until the model answers.

const (
	// rankingBatchSize is how many collections one worker tick ranks. Each is
	// an upstream call, so the queue is drained steadily rather than all at
	// once.
	rankingBatchSize = 3

	// rankingTickInterval is how often the worker looks for queued passes.
	rankingTickInterval = 20 * time.Second

	// rankingClaimTimeout is how long a claimed pass may be held before another
	// worker may take it: comfortably longer than insightsTimeout, so a slow
	// model is never mistaken for a dead worker.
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

	// sweepInterval is how often every library is checked for collections
	// that have become due. The weekly refresh and a collection crossing the
	// size bar are not urgent; urgent work arrives through
	// EnqueueDiscoveryRankingForUser.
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
			// Any worker may reclaim; the claim timestamp alone decides whether
			// a claim is still alive.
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
// A collection is enqueued because something *might* have changed the answer
// (a new paper, a week gone by). Only here, with the feed built, can that be
// judged: if the cached ranking still covers the top of the feed and is not
// stale, the model is not called, so a growing library does not cost one model
// call per uploaded paper.
func runRankingPass(req db.DiscoveryRankingRequest) {
	// The looked-up lanes are refreshed first, so the feed this pass ranks
	// includes what they found. Weekly at most; a failed lookup keeps the
	// lanes' previous rows.
	if lanesDue(req.UserID, req.Collection) {
		tagged := reqlog.WithTag(context.Background(),
			fmt.Sprintf("discovery-lanes user=%s collection=%s", logsafe.User(req.UserID), logsafe.Ref(req.Collection)))
		refreshCollectionLanes(tagged, req.UserID, req.Collection)
	}

	// Out of AI credits, the pass waits for them rather than fail three
	// times and give up: the page shows the feed in its own order and says
	// why (pauseRankingForCredits). The lanes above cost no credits.
	// An allowance that cannot be read is tried again later, like any
	// other failed pass, rather than parked as used up.
	fits, _, err := aiusage.Fits(context.Background(), req.UserID, aiusage.LightReserveMicros())
	if err != nil {
		retryRankingPass(req, err)
		return
	}
	if !fits {
		waitForCredits(req)
		return
	}

	// The semantic vectors come next, for the same reason: the feed this pass
	// ranks, and the window it shows the model, are ordered on them.
	prepareSemantics(req)

	feed, _, err := buildFeed(req.UserID, req.Collection)
	if err != nil {
		if noFeed(err) {
			// The collection was renamed away, emptied or taken out of discovery
			// between the sweep and now. Nothing will queue it again, so the row can go.
			finishRankingPass(req)
			return
		}
		retryRankingPass(req, fmt.Errorf("building feed: %w", err))
		return
	}
	if len(feed) == 0 {
		// Due, and nothing to rank. Parked rather than deleted, so the next
		// sweep does not queue the unchanged collection straight back.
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
	if errors.Is(err, aiusage.ErrAICreditsExhausted) {
		waitForCredits(req)
		return
	}
	// ErrAICreditsUnavailable falls through to a retry with the other errors.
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
// the current feed, in which case this pass costs no model call.
//
// It holds the ranking to the scheduler's refresh age (discovery.RankingMaxAge),
// not the page's longer insightsMaxAge: with the page's, a weekly refresh would
// judge the week-old ranking it was scheduled to replace still fine.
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

// creditsRecheck is how long a pass waiting for AI credits is parked before
// it looks again: an administrator may raise the allowance before it renews.
const creditsRecheck = 6 * time.Hour

// waitForCredits parks a pass its owner's AI credits cannot cover until they
// renew, or creditsRecheck if that is sooner, without counting it as a
// failure.
func waitForCredits(req db.DiscoveryRankingRequest) {
	wait := creditsRecheck
	if renew, err := time.Parse(time.RFC3339, db.AICreditsResetAt()); err == nil && time.Until(renew) < wait {
		wait = max(time.Until(renew), time.Minute)
	}
	logging.Infof("[discovery-rank] %s/%q waits for AI credits (%s)", logsafe.User(req.UserID), req.Collection, wait.Round(time.Minute))
	if err := db.HoldDiscoveryRanking(req.UserID, req.Collection, "waiting for AI credits", wait); err != nil {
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
// It runs in the API process rather than the worker because the worker may be
// idle or scaled down while its queue is empty, and a sweeper that only ran
// when there was already work would never fill it.
func StartDiscoveryRankingScheduler(stop <-chan struct{}) {
	interval := sweepInterval
	if v := os.Getenv("DISCOVERY_RANKING_SWEEP_MINUTES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			interval = time.Duration(n) * time.Minute
		}
	}

	logging.GoForever("user.StartDiscoveryRankingScheduler", func() {
		// A short delay before the first sweep so a restarting process serves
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
// away, e.g. when an import has just finished or a backfill has just given a
// collection its first citation data. It is best-effort and silent about
// finding nothing, which most calls will.
//
// Like the sweep, it only ranks for someone who has been active lately: an
// import can finish long after its owner has gone.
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

// windowAbstractTimeout bounds the lookup: one batched request on a cold
// cache, none on a warm one. A pass that runs out of time ranks on titles.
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
