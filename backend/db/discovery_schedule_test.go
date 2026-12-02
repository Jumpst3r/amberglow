package db

import (
	"testing"
	"time"
)

const (
	schedUser  = "discovery-schedule@example.com"
	schedOther = "discovery-schedule-other@example.com"
)

// clearRankingQueue leaves the queue as the test found it.
func clearRankingQueue(t *testing.T) func() {
	t.Helper()
	drop := func() {
		DB.Exec(`DELETE FROM discovery_ranking_queue WHERE user_id IN ($1, $2)`, schedUser, schedOther)
		DB.Exec(`DELETE FROM discovery_insights WHERE user_id IN ($1, $2)`, schedUser, schedOther)
	}
	drop()
	return drop
}

// queueRow reads back the columns the scheduler reasons about.
func queueRow(t *testing.T, userID, collection string) (reason string, forced bool, attempts int, runAfter time.Time, claimed bool) {
	t.Helper()
	var claimedAt *time.Time
	err := DB.QueryRow(`
		SELECT reason, forced, attempts, run_after, claimed_at
		FROM discovery_ranking_queue WHERE user_id = $1 AND collection = $2
	`, userID, collection).Scan(&reason, &forced, &attempts, &runAfter, &claimedAt)
	if err != nil {
		t.Fatalf("reading the queue row for %q: %v", collection, err)
	}
	return reason, forced, attempts, runAfter, claimedAt != nil
}

// A collection is one pending question however many times something notices it
// is due: the sweeper runs hourly, an import finishes, the reader opens the
// page, and all three must add up to a single ranking pass.
func TestEnqueueDiscoveryRankingCollapsesRepeatedRequests(t *testing.T) {
	requireTestDB(t)
	defer clearRankingQueue(t)()

	for _, reason := range []string{"first", "grown", "visit"} {
		if err := EnqueueDiscoveryRanking(schedUser, "Robotics", reason, false); err != nil {
			t.Fatalf("EnqueueDiscoveryRanking(%q): %v", reason, err)
		}
	}

	var n int
	if err := DB.QueryRow(`
		SELECT COUNT(*) FROM discovery_ranking_queue WHERE user_id = $1
	`, schedUser).Scan(&n); err != nil {
		t.Fatalf("counting queue rows: %v", err)
	}
	if n != 1 {
		t.Fatalf("three requests left %d queue rows, want 1", n)
	}
	// The rule that noticed first is the one worth recording; the later ones
	// are the same question asked again.
	if reason, _, _, _, _ := queueRow(t, schedUser, "Robotics"); reason != "first" {
		t.Errorf("queued reason = %q, want the first one that noticed (%q)", reason, "first")
	}
}

// Pressing refresh must not be answered by a pass that was about to reuse the
// cache, and must not wait out a backoff a previous failure left behind.
func TestEnqueueDiscoveryRankingUpgradesToForced(t *testing.T) {
	requireTestDB(t)
	defer clearRankingQueue(t)()

	if err := EnqueueDiscoveryRanking(schedUser, "Robotics", "weekly", false); err != nil {
		t.Fatalf("EnqueueDiscoveryRanking: %v", err)
	}
	if err := RetryDiscoveryRanking(schedUser, "Robotics", "model unavailable", time.Hour); err != nil {
		t.Fatalf("RetryDiscoveryRanking: %v", err)
	}
	if due, err := CountDueDiscoveryRankings(); err != nil || due != 0 {
		t.Fatalf("a backed-off pass counts as due (%d, %v), want 0", due, err)
	}

	if err := EnqueueDiscoveryRanking(schedUser, "Robotics", "refresh", true); err != nil {
		t.Fatalf("EnqueueDiscoveryRanking(forced): %v", err)
	}

	reason, forced, attempts, runAfter, _ := queueRow(t, schedUser, "Robotics")
	if !forced {
		t.Error("the queued pass is not forced; a refresh would be answered from the cache")
	}
	if reason != "refresh" {
		t.Errorf("queued reason = %q, want %q", reason, "refresh")
	}
	if attempts != 0 {
		t.Errorf("attempts = %d, want the count reset for a pass someone is waiting on", attempts)
	}
	if runAfter.After(time.Now().Add(time.Minute)) {
		t.Errorf("run_after = %s, want the backoff cleared", runAfter)
	}

	// And a later unforced enqueue must not quietly demote it back.
	if err := EnqueueDiscoveryRanking(schedUser, "Robotics", "grown", false); err != nil {
		t.Fatalf("EnqueueDiscoveryRanking(after force): %v", err)
	}
	if _, forced, _, _, _ := queueRow(t, schedUser, "Robotics"); !forced {
		t.Error("an unforced enqueue cleared the forced flag")
	}
}

// Claiming is what keeps two worker replicas from spending two model calls on
// the same collection.
func TestClaimDiscoveryRankingBatchTakesEachPassOnce(t *testing.T) {
	requireTestDB(t)
	defer clearRankingQueue(t)()

	for _, name := range []string{"Robotics", "Vision"} {
		if err := EnqueueDiscoveryRanking(schedUser, name, "first", false); err != nil {
			t.Fatalf("EnqueueDiscoveryRanking(%q): %v", name, err)
		}
	}
	if err := EnqueueDiscoveryRanking(schedOther, "Theory", "first", false); err != nil {
		t.Fatalf("EnqueueDiscoveryRanking(other user): %v", err)
	}

	first, err := ClaimDiscoveryRankingBatch(10, "replica-a")
	if err != nil {
		t.Fatalf("ClaimDiscoveryRankingBatch: %v", err)
	}
	if len(first) != 3 {
		t.Fatalf("claimed %d passes, want all 3", len(first))
	}

	second, err := ClaimDiscoveryRankingBatch(10, "replica-b")
	if err != nil {
		t.Fatalf("ClaimDiscoveryRankingBatch (second replica): %v", err)
	}
	if len(second) != 0 {
		t.Fatalf("a second replica claimed %d already-claimed passes, want 0", len(second))
	}

	// A claimed pass is still "pending" as far as the page is concerned: the
	// reader is waiting on it either way.
	if queued, err := DiscoveryRankingQueued(schedUser, "Robotics"); err != nil || !queued {
		t.Errorf("DiscoveryRankingQueued on a claimed pass = (%v, %v), want true", queued, err)
	}

	if err := FinishDiscoveryRanking(schedUser, "Robotics"); err != nil {
		t.Fatalf("FinishDiscoveryRanking: %v", err)
	}
	if queued, err := DiscoveryRankingQueued(schedUser, "Robotics"); err != nil || queued {
		t.Errorf("DiscoveryRankingQueued after finishing = (%v, %v), want false", queued, err)
	}
}

// A failed pass keeps its row rather than being deleted. The row is what stops
// the next sweep queueing the same collection straight back past its backoff.
func TestRetryDiscoveryRankingHoldsTheRowThroughItsBackoff(t *testing.T) {
	requireTestDB(t)
	defer clearRankingQueue(t)()

	if err := EnqueueDiscoveryRanking(schedUser, "Robotics", "first", false); err != nil {
		t.Fatalf("EnqueueDiscoveryRanking: %v", err)
	}
	if _, err := ClaimDiscoveryRankingBatch(10, "replica-a"); err != nil {
		t.Fatalf("ClaimDiscoveryRankingBatch: %v", err)
	}
	if err := RetryDiscoveryRanking(schedUser, "Robotics", "model unavailable", 30*time.Minute); err != nil {
		t.Fatalf("RetryDiscoveryRanking: %v", err)
	}

	_, _, attempts, runAfter, claimed := queueRow(t, schedUser, "Robotics")
	if claimed {
		t.Error("a failed pass is still claimed; no replica can pick it up again")
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
	if !runAfter.After(time.Now().Add(20 * time.Minute)) {
		t.Errorf("run_after = %s, want it held out for its backoff", runAfter)
	}

	if batch, err := ClaimDiscoveryRankingBatch(10, "replica-b"); err != nil || len(batch) != 0 {
		t.Errorf("claimed %d passes still in backoff (%v), want 0", len(batch), err)
	}
	// The sweeper sees the row and leaves it alone.
	inQueue, err := ListQueuedDiscoveryRankings(schedUser)
	if err != nil {
		t.Fatalf("ListQueuedDiscoveryRankings: %v", err)
	}
	if !inQueue["Robotics"] {
		t.Error("a backed-off pass is invisible to the sweeper, which would re-enqueue it every hour")
	}
}

// A replica that dies mid-pass must not strand the collection it was holding.
func TestReclaimStaleDiscoveryRankings(t *testing.T) {
	requireTestDB(t)
	defer clearRankingQueue(t)()

	if err := EnqueueDiscoveryRanking(schedUser, "Robotics", "first", false); err != nil {
		t.Fatalf("EnqueueDiscoveryRanking: %v", err)
	}
	if _, err := ClaimDiscoveryRankingBatch(10, "doomed-replica"); err != nil {
		t.Fatalf("ClaimDiscoveryRankingBatch: %v", err)
	}
	if _, err := DB.Exec(`
		UPDATE discovery_ranking_queue SET claimed_at = NOW() - INTERVAL '2 hours'
		WHERE user_id = $1`, schedUser); err != nil {
		t.Fatalf("ageing the claim: %v", err)
	}

	n, err := ReclaimStaleDiscoveryRankings(30 * time.Minute)
	if err != nil {
		t.Fatalf("ReclaimStaleDiscoveryRankings: %v", err)
	}
	if n != 1 {
		t.Fatalf("reclaimed %d passes, want 1", n)
	}
	batch, err := ClaimDiscoveryRankingBatch(10, "replica-b")
	if err != nil || len(batch) != 1 {
		t.Fatalf("claimed %d reclaimed passes (%v), want 1", len(batch), err)
	}
}

// checked_at and created_at answer different questions: when a pass last
// looked at this collection, and when the ranking it is serving was written.
// Conflating them is what would make a cheap "nothing changed" check either
// reset the weekly refresh or fail to settle the collection.
func TestDiscoveryRankingTimesSeparateLookingFromRanking(t *testing.T) {
	requireTestDB(t)
	defer clearRankingQueue(t)()

	if err := SaveDiscoveryInsights(schedUser, "Robotics", []byte(`{"picks":{}}`), "gpt-test"); err != nil {
		t.Fatalf("SaveDiscoveryInsights: %v", err)
	}
	times, err := ListDiscoveryRankingTimes(schedUser)
	if err != nil {
		t.Fatalf("ListDiscoveryRankingTimes: %v", err)
	}
	got, ok := times["Robotics"]
	if !ok {
		t.Fatal("the saved ranking is missing from the scheduler's view of it")
	}
	if got.RankedAt.IsZero() || got.CheckedAt.IsZero() {
		t.Fatalf("times = %+v, want both stamped by a generated ranking", got)
	}

	// Age the row, then record a pass that reused it.
	if _, err := DB.Exec(`
		UPDATE discovery_insights SET created_at = NOW() - INTERVAL '3 days',
		                              checked_at = NOW() - INTERVAL '3 days'
		WHERE user_id = $1`, schedUser); err != nil {
		t.Fatalf("ageing the ranking: %v", err)
	}
	if err := TouchDiscoveryInsightsChecked(schedUser, "Robotics"); err != nil {
		t.Fatalf("TouchDiscoveryInsightsChecked: %v", err)
	}

	times, err = ListDiscoveryRankingTimes(schedUser)
	if err != nil {
		t.Fatalf("ListDiscoveryRankingTimes: %v", err)
	}
	after := times["Robotics"]
	if !after.CheckedAt.After(after.RankedAt) {
		t.Errorf("times = %+v, want the check newer than the ranking it reused", after)
	}
	if time.Since(after.RankedAt) < 2*24*time.Hour {
		t.Errorf("ranked_at = %s, want a reused ranking to keep its own age", after.RankedAt)
	}
}
