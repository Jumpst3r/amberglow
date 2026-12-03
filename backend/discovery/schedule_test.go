package discovery

import (
	"testing"
	"time"
)

// now is a fixed clock so every case reads as an offset from one instant.
var now = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

// ready is a collection comfortably over every size bar, never ranked. Cases
// below start from it and change the one thing they are about.
func ready() CollectionState {
	return CollectionState{
		Documents:     10,
		WithCitations: 8,
		Candidates:    40,
		UpdatedAt:     now.Add(-48 * time.Hour),
	}
}

func TestDueForRankingSchedulesTheFirstPassOnlyWhenTheCollectionIsWorthOne(t *testing.T) {
	cases := []struct {
		name  string
		state func(CollectionState) CollectionState
		want  ScheduleReason
	}{
		{
			name:  "a collection over every bar",
			state: func(s CollectionState) CollectionState { return s },
			want:  ReasonFirst,
		},
		{
			// The model is asked to judge fit against "the most-cited papers in
			// this collection". Two of them is not a subject.
			name: "too few papers to describe a subject",
			state: func(s CollectionState) CollectionState {
				s.Documents = MinDocumentsToRank - 1
				return s
			},
			want: ReasonNone,
		},
		{
			// A handful of recommendations do not need reordering: the reader
			// sees all of them at once either way.
			name: "too few candidates to be worth ordering",
			state: func(s CollectionState) CollectionState {
				s.Candidates = MinCandidatesToRank - 1
				return s
			},
			want: ReasonNone,
		},
		{
			name: "no candidates at all",
			state: func(s CollectionState) CollectionState {
				s.Candidates = 0
				return s
			},
			want: ReasonNone,
		},
		{
			// Papers whose citation data has never been fetched cannot produce
			// candidates, so there is nothing to rank however big the
			// collection is.
			name: "citation data has not arrived yet",
			state: func(s CollectionState) CollectionState {
				s.WithCitations = 0
				return s
			},
			want: ReasonNone,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DueForRanking(tc.state(ready()), now); got != tc.want {
				t.Errorf("DueForRanking = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDueForRankingRefreshesWeekly(t *testing.T) {
	s := ready()
	s.RankedAt = now.Add(-RankingMaxAge - time.Hour)
	s.CheckedAt = s.RankedAt

	if got := DueForRanking(s, now); got != ReasonWeekly {
		t.Errorf("a ranking older than %s: DueForRanking = %q, want %q", RankingMaxAge, got, ReasonWeekly)
	}

	// A day short of the interval, with nothing else moving, is not due — the
	// weekly refresh is the floor on how often a dormant collection is redone,
	// not a licence to redo it on every sweep.
	s.RankedAt = now.Add(-RankingMaxAge + 24*time.Hour)
	s.CheckedAt = s.RankedAt
	s.UpdatedAt = s.RankedAt.Add(-time.Hour) // nothing has arrived since
	if got := DueForRanking(s, now); got != ReasonNone {
		t.Errorf("a ranking younger than %s: DueForRanking = %q, want %q", RankingMaxAge, got, ReasonNone)
	}
}

func TestDueForRankingFollowsTheCollectionGrowing(t *testing.T) {
	s := ready()
	s.RankedAt = now.Add(-72 * time.Hour)
	s.CheckedAt = s.RankedAt
	s.UpdatedAt = now.Add(-time.Hour) // a paper arrived after the last pass

	if got := DueForRanking(s, now); got != ReasonGrown {
		t.Errorf("a collection that gained a paper: DueForRanking = %q, want %q", got, ReasonGrown)
	}
}

// A pass that concludes the cached ranking still stands does not write a new
// ranking — it only records that it looked. That record has to be enough to
// settle the collection, or every sweep for the rest of the week would rebuild
// the same feed to reach the same conclusion.
func TestDueForRankingSettlesAfterAPassThatChangedNothing(t *testing.T) {
	s := ready()
	s.RankedAt = now.Add(-72 * time.Hour)
	s.UpdatedAt = now.Add(-2 * time.Hour)
	s.CheckedAt = now.Add(-time.Hour) // the pass looked, and left the ranking alone

	if got := DueForRanking(s, now); got != ReasonNone {
		t.Errorf("after a pass that reused the ranking: DueForRanking = %q, want %q", got, ReasonNone)
	}

	// …and the weekly refresh still comes for it. Checking a collection is not
	// the same as ranking it, so a run of cheap checks must not hold off the
	// pass that rewrites stale wording.
	s.RankedAt = now.Add(-RankingMaxAge - time.Hour)
	if got := DueForRanking(s, now); got != ReasonWeekly {
		t.Errorf("a checked-but-stale ranking: DueForRanking = %q, want %q", got, ReasonWeekly)
	}
}

// Rows written before checked_at existed have it defaulted, but a zero value
// must not make a long-ranked collection look permanently grown.
func TestDueForRankingToleratesAMissingCheckTime(t *testing.T) {
	s := ready()
	s.RankedAt = now.Add(-24 * time.Hour)
	s.UpdatedAt = now.Add(-48 * time.Hour) // older than the ranking
	s.CheckedAt = time.Time{}

	if got := DueForRanking(s, now); got != ReasonNone {
		t.Errorf("no check time and no growth since the ranking: DueForRanking = %q, want %q", got, ReasonNone)
	}
}

// The size bars gate the *first* pass only. Once a collection has been ranked,
// papers leaving it must not strand a ranking that can never be refreshed.
func TestDueForRankingKeepsRefreshingACollectionThatHasShrunk(t *testing.T) {
	s := ready()
	s.Documents = 1
	s.Candidates = 2
	s.RankedAt = now.Add(-RankingMaxAge - time.Hour)
	s.CheckedAt = s.RankedAt

	if got := DueForRanking(s, now); got != ReasonWeekly {
		t.Errorf("a shrunken but previously ranked collection: DueForRanking = %q, want %q", got, ReasonWeekly)
	}
}
