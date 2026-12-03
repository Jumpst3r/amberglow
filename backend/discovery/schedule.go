package discovery

import "time"

// ── When a collection is ranked ─────────────────────────────────────────────
//
// The LLM pass is not something a page visit should pay for. It costs an
// upstream call and up to a minute, and it answers a question that barely
// changes between visits — so it belongs on a schedule, with the page reading
// whatever the schedule has already produced.
//
// Scheduling it well is mostly about not running it when it would say the same
// thing again. Three occasions are worth a pass:
//
//   - The first one, once the collection is actually big enough to rank. A
//     collection with two papers and one citer has no ordering worth arguing
//     about, and ranking it would spend a model call to reproduce the
//     deterministic feed.
//   - After it grows. New papers bring new citers, and the ones at the top of
//     the feed may be papers the model has never seen. Whether that is true is
//     a question the *worker* answers precisely (Ranking.Covers) after building
//     the feed; all this rule does is decide the question is worth asking.
//   - Weekly. Nothing about a dormant collection changes, but the recency
//     signal underneath it does, and a reason written eight months ago reads
//     like it.
//
// Everything here is pure: it takes counts and timestamps and returns a
// verdict, so the whole policy is testable without a database, a model, or a
// clock.

const (
	// MinDocumentsToRank is how many papers a collection needs before it is
	// ranked unprompted. Below this the deterministic feed is the whole answer:
	// there is not enough of a subject there for the model to judge fit
	// against, and its "most-cited papers in this collection" context would be
	// one or two rows.
	MinDocumentsToRank = 3

	// MinCandidatesToRank is how many unowned citers a collection needs. A
	// handful of recommendations do not need reordering, and the reader can see
	// all of them at once anyway.
	MinCandidatesToRank = 5

	// RankingMaxAge is the weekly refresh: a ranking older than this is redone
	// even when nothing about the collection has moved.
	RankingMaxAge = 7 * 24 * time.Hour
)

// ScheduleReason is why a ranking pass was scheduled. It is carried into the
// queue and the logs so an unexpected run can be traced back to the rule that
// asked for it.
type ScheduleReason string

const (
	// ReasonNone means no pass is due.
	ReasonNone ScheduleReason = ""
	// ReasonFirst is a collection that has crossed the size bar and has never
	// been ranked.
	ReasonFirst ScheduleReason = "first"
	// ReasonGrown is a collection that has gained papers since the last pass
	// looked at it.
	ReasonGrown ScheduleReason = "grown"
	// ReasonWeekly is the periodic refresh of a ranking nothing else disturbed.
	ReasonWeekly ScheduleReason = "weekly"
	// ReasonVisit is a reader opening a collection that has no ranking to show
	// them — not a schedule at all, but the same work, so it travels through
	// the same queue.
	ReasonVisit ScheduleReason = "visit"
	// ReasonRefresh is the reader asking for a new pass by hand.
	ReasonRefresh ScheduleReason = "refresh"
)

// CollectionState is everything the scheduler knows about one collection: what
// it holds, and what the last ranking pass over it did.
type CollectionState struct {
	// Documents is how many papers the collection holds.
	Documents int
	// WithCitations is how many of them have citation data cached. Without it
	// there are no citers to rank, however many papers the collection has.
	WithCitations int
	// Candidates is how many unowned papers cite the collection — the pool the
	// feed is drawn from.
	Candidates int

	// UpdatedAt is when the collection last gained a paper.
	UpdatedAt time.Time
	// RankedAt is when the cached ranking was generated, zero when there is
	// none.
	RankedAt time.Time
	// CheckedAt is when a pass last concluded over this collection, which is
	// not the same thing: a pass that found the cached ranking still valid
	// updates this and leaves RankedAt alone.
	CheckedAt time.Time
}

// DueForRanking reports why a collection should be ranked now, or ReasonNone
// when it should not.
//
// It deliberately does not consider whether a pass is already queued or in
// flight — that is the queue's job, and the queue is what makes a repeated
// "yes" from this function cost nothing.
func DueForRanking(s CollectionState, now time.Time) ScheduleReason {
	// Nothing to rank. This is the common case for most collections in most
	// libraries and it is checked first so the rest never runs for them.
	if s.Candidates <= 0 || s.WithCitations <= 0 {
		return ReasonNone
	}

	if s.RankedAt.IsZero() {
		if s.Documents < MinDocumentsToRank || s.Candidates < MinCandidatesToRank {
			return ReasonNone
		}
		return ReasonFirst
	}

	if now.Sub(s.RankedAt) >= RankingMaxAge {
		return ReasonWeekly
	}

	// Growth is measured against the last *check*, not the last ranking: a
	// collection whose new papers a pass already looked at and declined to
	// re-rank must not look due again on the next sweep.
	if s.UpdatedAt.After(lastLook(s)) {
		return ReasonGrown
	}

	return ReasonNone
}

// lastLook is when this collection was last considered, falling back to the
// ranking's own timestamp for rows written before checked_at existed.
func lastLook(s CollectionState) time.Time {
	if s.CheckedAt.After(s.RankedAt) {
		return s.CheckedAt
	}
	return s.RankedAt
}
