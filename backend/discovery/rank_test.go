package discovery

import (
	"strconv"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
)

var testNow = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

// candidate builds a candidate citing `overlap` papers of the one collection
// being explored. A candidate carries no collection: every item a ranking pass
// sees belongs to the same collection by construction.
func candidate(doi string, overlap int, year string) db.DiscoveryCandidate {
	seeds := make([]db.DiscoverySeed, 0, overlap)
	for i := 0; i < overlap; i++ {
		seeds = append(seeds, db.DiscoverySeed{
			DocID: doi + "-seed-" + strconv.Itoa(i),
			Title: "Seed " + strconv.Itoa(i),
		})
	}
	return db.DiscoveryCandidate{
		DOI:     doi,
		Title:   "Paper " + doi,
		Authors: "A. Author",
		PubYear: year,
		Venue:   "Some Venue",
		Seeds:   seeds,
		Overlap: overlap,
	}
}

// TestSingleOverlapCandidatesAreRanked: a paper citing exactly one of the
// collection's documents is a real discovery. Requiring two would erase every
// collection whose work is only ever cited one paper at a time.
func TestSingleOverlapCandidatesAreRanked(t *testing.T) {
	got := Rank([]db.DiscoveryCandidate{candidate("10.1/a", 1, "2025")}, Options{Now: testNow})
	if len(got) != 1 {
		t.Fatalf("Rank returned %d items, want 1", len(got))
	}
	if got[0].Score <= 0 {
		t.Errorf("score = %v, want a positive score for a single-overlap candidate", got[0].Score)
	}
	if len(got[0].Signals) == 0 {
		t.Error("a ranked item carries no signals; every row must be able to explain itself")
	}
}

// TestOverlapAndRecencyOrdering checks the two signals that dominate the feed:
// more shared citations rank higher, and among equals the newer paper wins.
func TestOverlapAndRecencyOrdering(t *testing.T) {
	feed := Rank([]db.DiscoveryCandidate{
		candidate("10.1/old-single", 1, "2005"),
		candidate("10.1/new-single", 1, "2026"),
		candidate("10.1/old-triple", 3, "2005"),
	}, Options{Now: testNow})

	order := make([]string, len(feed))
	for i, it := range feed {
		order[i] = it.DOI
	}
	if order[0] != "10.1/old-triple" {
		t.Errorf("feed[0] = %q, want the three-overlap paper first (order: %v)", order[0], order)
	}
	if order[1] != "10.1/new-single" {
		t.Errorf("feed[1] = %q, want the recent paper ahead of the old one (order: %v)", order[1], order)
	}
}

// TestRankIsPureScoreOrder: every candidate cites the same collection, so
// nothing has to be balanced against anything: the best `Limit` papers, in
// score order, are the answer.
func TestRankIsPureScoreOrder(t *testing.T) {
	var candidates []db.DiscoveryCandidate
	for i := 0; i < 50; i++ {
		candidates = append(candidates, candidate("10.1/strong-"+strconv.Itoa(i), 6, "2026"))
	}
	for i := 0; i < 10; i++ {
		candidates = append(candidates, candidate("10.1/weak-"+strconv.Itoa(i), 1, "2009"))
	}

	feed := Rank(candidates, Options{Now: testNow, Limit: 20})
	if len(feed) != 20 {
		t.Fatalf("feed has %d items, want exactly the limit of 20", len(feed))
	}
	for i := 1; i < len(feed); i++ {
		if feed[i-1].Score < feed[i].Score {
			t.Fatalf("feed is not in score order at %d: %v then %v", i, feed[i-1].Score, feed[i].Score)
		}
	}
	for _, it := range feed {
		if it.Overlap == 1 {
			t.Errorf("%s displaced a stronger candidate; nothing is guaranteed a slot any more", it.DOI)
		}
	}
}

// TestReadingSignalsLiftScore checks that what the user actually reads moves
// the ranking.
func TestReadingSignalsLiftScore(t *testing.T) {
	base := candidate("10.1/base", 2, "2024")

	hot := candidate("10.1/hot", 2, "2024")
	hot.SeedReadLater = true
	hot.SeedOpened = true
	hot.NewestSeedAt = testNow.Add(-5 * 24 * time.Hour)

	feed := Rank([]db.DiscoveryCandidate{base, hot}, Options{Now: testNow})
	if feed[0].DOI != "10.1/hot" {
		t.Errorf("feed[0] = %q, want the paper building on active reading first", feed[0].DOI)
	}
	if len(feed[0].Signals) <= len(feed[1].Signals) {
		t.Errorf("signals = %v, want more explanation than the baseline %v", feed[0].Signals, feed[1].Signals)
	}
}

// TestSignalsSpeakAboutTheCollection guards the wording: a reader is inside one
// collection, so a row explaining itself against "your library" is describing a
// set the page is not showing them.
func TestSignalsSpeakAboutTheCollection(t *testing.T) {
	feed := Rank([]db.DiscoveryCandidate{candidate("10.1/a", 3, "2025")}, Options{Now: testNow})
	want := "Cites 3 papers in this collection"
	for _, s := range feed[0].Signals {
		if s == want {
			return
		}
	}
	t.Errorf("signals = %v, want one reading %q", feed[0].Signals, want)
}

func TestRankOnNoCandidatesReturnsAnEmptyFeed(t *testing.T) {
	if got := Rank(nil, Options{Now: testNow}); got == nil || len(got) != 0 {
		t.Errorf("Rank(nil) = %v, want an empty, non-nil feed", got)
	}
}

func TestPaperAgeRejectsImplausibleYears(t *testing.T) {
	cases := []struct {
		in    string
		age   int
		known bool
	}{
		{"2026", 0, true},
		{"2016", 10, true},
		{"", 0, false},
		{"n.d.", 0, false},
		{"0202", 0, false},
		{"2999", 0, false},
	}
	for _, tc := range cases {
		age, known := paperAge(tc.in, testNow)
		if known != tc.known || (known && age != tc.age) {
			t.Errorf("paperAge(%q) = (%d, %v), want (%d, %v)", tc.in, age, known, tc.age, tc.known)
		}
	}
}

// A paper dated to a journal issue not out yet is shown in the current year,
// with the issue's year kept, rather than as a paper from the future.
func TestFutureIssueYearShownAsThisYear(t *testing.T) {
	got := Rank([]db.DiscoveryCandidate{
		candidate("10.1/next", 1, "2027"),
		candidate("10.1/now", 1, "2026"),
		candidate("10.1/far", 1, "2031"),
	}, Options{Now: testNow})
	by := map[string]Item{}
	for _, it := range got {
		by[it.DOI] = it
	}
	if it := by["10.1/next"]; it.PubYear != "2026" || it.IssueYear != "2027" {
		t.Errorf("next: pub_year %q issue_year %q, want 2026 and 2027", it.PubYear, it.IssueYear)
	}
	if it := by["10.1/now"]; it.PubYear != "2026" || it.IssueYear != "" {
		t.Errorf("now: pub_year %q issue_year %q, want 2026 and none", it.PubYear, it.IssueYear)
	}
	if it := by["10.1/far"]; it.PubYear != "2031" || it.IssueYear != "" {
		t.Errorf("far: pub_year %q issue_year %q, want it left alone", it.PubYear, it.IssueYear)
	}
}

func intPtr(n int) *int { return &n }

// Citing two of the field's most cited papers is weak evidence a paper is
// about this collection: a zero-citation paper from this year whose only tie
// is two 100k-citation classics now ranks below a well-cited paper building on
// one of the collection's niche papers. Before seed weighting it scored about
// 71 against about 56.
func TestCitingFamousPapersCountsLessThanANicheOne(t *testing.T) {
	survey := candidate("10.1/survey", 2, "2026")
	survey.CitedBy = 0
	survey.Seeds[0].Citations = intPtr(100_000)
	survey.Seeds[1].Citations = intPtr(120_000)

	followUp := candidate("10.1/follow-up", 1, "2019")
	followUp.CitedBy = 3500
	followUp.Seeds[0].Citations = intPtr(50)

	got := Rank([]db.DiscoveryCandidate{survey, followUp}, Options{Now: testNow})
	if len(got) != 2 {
		t.Fatalf("got %d items, want 2", len(got))
	}
	if got[0].DOI != "10.1/follow-up" {
		t.Fatalf("order = %s, %s (scores %.1f, %.1f); want the well-cited follow-up first",
			got[0].DOI, got[1].DOI, got[0].Score, got[1].Score)
	}
	// The row still says how many of the collection's papers it cites.
	if s := got[1].Signals; len(s) == 0 || s[0] != "Cites 2 papers in this collection" {
		t.Errorf("survey signals = %v, want the plain count first", s)
	}
}

// A seed whose citation count is unknown, or that is a niche paper, counts in
// full; a classic counts about a sixth.
func TestSeedWeight(t *testing.T) {
	cases := []struct {
		citations *int
		lo, hi    float64
	}{
		{nil, 1, 1},
		{intPtr(0), 1, 1},
		{intPtr(50), 0.95, 1},
		{intPtr(1000), 0.6, 0.65},
		{intPtr(100_000), 0.14, 0.16},
	}
	for _, c := range cases {
		if w := seedWeight(c.citations); w < c.lo || w > c.hi {
			n := "nil"
			if c.citations != nil {
				n = strconv.Itoa(*c.citations)
			}
			t.Errorf("seedWeight(%s) = %.3f, want in [%.2f, %.2f]", n, w, c.lo, c.hi)
		}
	}
}

// Without citation counts on the seeds, the overlap scores as before.
func TestUnweightedSeedsScoreAsBefore(t *testing.T) {
	c := candidate("10.1/a", 3, "2020")
	if got := specificOverlap(c); got != 3 {
		t.Errorf("specificOverlap = %v, want 3", got)
	}
}
