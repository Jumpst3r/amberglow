package discovery

import (
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func withImpact(c db.DiscoveryCandidate, citedBy int, venue, venueType string) db.DiscoveryCandidate {
	c.CitedBy = citedBy
	c.Venue = venue
	c.VenueType = venueType
	return c
}

func scoreOf(items []Item, doi string) float64 {
	for _, it := range items {
		if it.DOI == doi {
			return it.Score
		}
	}
	return -1
}

// Impact lifts a paper within its overlap tier.
func TestImpactLiftsWithinTier(t *testing.T) {
	famous := withImpact(candidate("10.1/famous", 1, "2022"), 400, "Some Venue", "")
	quiet := withImpact(candidate("10.1/quiet", 1, "2022"), 2, "Some Venue", "")
	got := Rank([]db.DiscoveryCandidate{quiet, famous}, Options{Now: testNow})
	if got[0].DOI != "10.1/famous" {
		t.Fatalf("order = %s, %s; want the widely cited paper first", got[0].DOI, got[1].DOI)
	}
	if !containsSignal(got[0].Signals, "Widely cited") {
		t.Errorf("signals = %v, want a widely-cited label", got[0].Signals)
	}
}

// Fame alone cannot outrank a paper that is much more about the collection.
func TestImpactDoesNotJumpAStrongOverlapTier(t *testing.T) {
	famous := withImpact(candidate("10.1/famous", 1, "2022"), 50000, "Some Venue", "")
	central := withImpact(candidate("10.1/central", 4, "2022"), 0, "Some Venue", "")
	got := Rank([]db.DiscoveryCandidate{famous, central}, Options{Now: testNow})
	if got[0].DOI != "10.1/central" {
		t.Fatalf("a famous one-overlap paper outranked a four-overlap one: %v", got[0].DOI)
	}
}

// Citations are judged per year, so a young paper is not buried by an old
// one's lifetime total.
func TestImpactIsPerYear(t *testing.T) {
	young := withImpact(candidate("10.1/young", 1, "2025"), 60, "V", "") // 60/yr
	old := withImpact(candidate("10.1/old", 1, "2006"), 200, "V", "")    // 10/yr
	items := Rank([]db.DiscoveryCandidate{young, old}, Options{Now: testNow})
	var y, o Item
	for _, it := range items {
		if it.DOI == young.DOI {
			y = it
		} else {
			o = it
		}
	}
	if y.CitationsPerYear <= o.CitationsPerYear {
		t.Errorf("per-year: young %v, old %v", y.CitationsPerYear, o.CitationsPerYear)
	}
}

// An unknown count earns nothing and is reported as unknown, not as zero.
func TestUnknownCitationCount(t *testing.T) {
	c := withImpact(candidate("10.1/u", 1, "2024"), -1, "V", "")
	got := Rank([]db.DiscoveryCandidate{c}, Options{Now: testNow})
	if got[0].CitationsPerYear != -1 {
		t.Errorf("CitationsPerYear = %v, want -1", got[0].CitationsPerYear)
	}
}

func TestVenueSignals(t *testing.T) {
	followed := withImpact(candidate("10.1/f", 1, "2024"),
		0, "Proceedings of the IEEE/CVF Conference on Computer Vision and Pattern Recognition (CVPR) 2024", "conference")
	shared := withImpact(candidate("10.1/s", 1, "2024"), 0, "Journal of Machine Learning Research", "journal")
	preprint := withImpact(candidate("10.48550/arxiv.2401.1", 1, "2024"), 0, "arXiv (Cornell University)", "")
	plain := withImpact(candidate("10.1/p", 1, "2024"), 0, "Some Workshop", "")

	got := Rank([]db.DiscoveryCandidate{plain, preprint, shared, followed}, Options{
		Now:              testNow,
		FollowedVenues:   []string{"CVPR"},
		CollectionVenues: []string{"Journal of Machine Learning Research"},
	})
	byDOI := map[string]Item{}
	for _, it := range got {
		byDOI[it.DOI] = it
	}
	if byDOI["10.1/f"].VenueMatch != VenueMatchFollowed {
		t.Errorf("CVPR acronym did not match the long venue name: %+v", byDOI["10.1/f"])
	}
	if byDOI["10.1/s"].VenueMatch != VenueMatchCollection || !byDOI["10.1/s"].PeerReviewed {
		t.Errorf("shared venue: %+v", byDOI["10.1/s"])
	}
	if !byDOI["10.48550/arxiv.2401.1"].Preprint {
		t.Errorf("arXiv DOI not recognised as a preprint")
	}
	if !(scoreOf(got, "10.1/f") > scoreOf(got, "10.1/p") && scoreOf(got, "10.1/s") > scoreOf(got, "10.1/p")) {
		t.Errorf("venue matches should outrank an unmatched venue: %v", got)
	}
}

func TestVenueSetDoesNotMatchSubstrings(t *testing.T) {
	vs := newVenueSet([]string{"ICML"})
	if vs.matches("Proceedings of ICMLA") {
		t.Error("ICML matched ICMLA")
	}
	if !vs.matches("ICML 2023") {
		t.Error("ICML did not match ICML 2023")
	}
}

func TestPromptCarriesImpact(t *testing.T) {
	c := withImpact(candidate("10.1/a", 2, "2024"), 1234, "CVPR", "conference")
	items := Rank([]db.DiscoveryCandidate{c}, Options{Now: testNow, FollowedVenues: []string{"CVPR"}})
	prompt := buildPrompt(Profile{Collection: "Vision"}, items)
	for _, want := range []string{"cited 1,234 times", "/yr)", "peer-reviewed", "venue the researcher follows"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt is missing %q:\n%s", want, prompt)
		}
	}
	if !strings.Contains(systemPrompt, "citations per year") {
		t.Error("system prompt no longer explains how to weigh impact")
	}
}

func TestFormatCount(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567"} {
		if got := formatCount(n); got != want {
			t.Errorf("formatCount(%d) = %q, want %q", n, got, want)
		}
	}
}

func containsSignal(signals []string, prefix string) bool {
	for _, s := range signals {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}
