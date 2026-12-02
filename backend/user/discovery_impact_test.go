package user

import (
	"context"
	"sort"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/openalex"
)

// TestBuildFeedFillsUnknownCitationCounts is the regression for an
// established library whose discovery feed showed no citation counts at all:
// they arrived only through a background heal that walked every citing DOI in
// DOI order. The feed now looks up its own unknown counts, stores them, and
// asks again only for DOIs still due.
func TestBuildFeedFillsUnknownCitationCounts(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()

	var asked [][]string
	feedImpactLookup = func(_ context.Context, dois []string) (map[string]openalex.Impact, error) {
		got := append([]string(nil), dois...)
		sort.Strings(got)
		asked = append(asked, got)
		// OpenAlex knows the fringe citer but not the one citing both.
		out := map[string]openalex.Impact{}
		for _, d := range dois {
			if d == "10.9/fringe" {
				out[d] = openalex.Impact{CitedByCount: 42, VenueType: "journal"}
			}
		}
		return out, nil
	}
	defer func() { feedImpactLookup = nil }()

	feed, _, err := buildFeed(feedUser, "Fringe")
	if err != nil {
		t.Fatalf("buildFeed(Fringe): %v", err)
	}
	if len(asked) != 1 || len(asked[0]) != 2 {
		t.Fatalf("lookups = %v, want one call for both unknown citers", asked)
	}
	byDOI := map[string]int{}
	for _, it := range feed {
		byDOI[it.DOI] = it.CitedBy
	}
	if byDOI["10.9/fringe"] != 42 {
		t.Errorf("fringe citer CitedBy = %d, want 42 on the same visit", byDOI["10.9/fringe"])
	}
	if byDOI["10.9/both"] != -1 {
		t.Errorf("an unresolved citer reads %d, want -1", byDOI["10.9/both"])
	}

	// Second visit: the count is stored and the miss is stamped, so nothing
	// on this page is asked for again.
	feed, _, err = buildFeed(feedUser, "Fringe")
	if err != nil {
		t.Fatalf("buildFeed(Fringe) again: %v", err)
	}
	if len(asked) != 1 {
		t.Errorf("second visit re-queried OpenAlex: %v", asked[1:])
	}
	for _, it := range feed {
		if it.DOI == "10.9/fringe" && it.CitedBy != 42 {
			t.Errorf("stored count not read back: %d", it.CitedBy)
		}
	}
}
