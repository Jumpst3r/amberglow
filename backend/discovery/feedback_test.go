package discovery

import (
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// TestFeedbackNudgesWithinATier pins what verdicts teach: an author the reader
// saved lifts their next paper, a venue hidden repeatedly sinks its next paper,
// one verdict on a venue teaches nothing, and no lesson lifts a paper over one
// that cites more of the collection.
func TestFeedbackNudgesWithinATier(t *testing.T) {
	fb := LearnFeedback([]db.DiscoveryFeedbackSignal{
		{Title: "Saved one", Authors: "Ada Lovelace; Bob", Venue: "ICRA", State: db.DiscoverySaved},
		{Title: "Hidden one", Authors: "Zed", Venue: "Spam Journal 2021", State: db.DiscoveryHidden},
		{Title: "Hidden two", Authors: "Yan", Venue: "Spam Journal", State: db.DiscoveryHidden},
		{Title: "Hidden three", Authors: "Xi", Venue: "Spam Journal", State: db.DiscoveryHidden},
		{Title: "Hidden once", Authors: "Wu", Venue: "Once Venue", State: db.DiscoveryHidden},
	})
	mk := func(doi, authors, venue string, overlap int) db.DiscoveryCandidate {
		c := candidate(doi, overlap, "2024")
		c.Authors, c.Venue = authors, venue
		return c
	}
	cands := []db.DiscoveryCandidate{
		mk("10.1/plain", "Nobody", "Neutral Venue", 1),
		mk("10.1/ada", "ada  lovelace", "Neutral Venue", 1),
		mk("10.1/spam", "Nobody", "Spam Journal", 1),
		mk("10.1/once", "Nobody", "Once Venue", 1),
		mk("10.1/strong", "Nobody", "Spam Journal", 3),
	}
	with := Rank(cands, Options{Now: testNow, Feedback: fb})
	without := Rank(cands, Options{Now: testNow})
	scores := func(items []Item) map[string]Item {
		m := map[string]Item{}
		for _, it := range items {
			m[it.DOI] = it
		}
		return m
	}
	w, wo := scores(with), scores(without)

	if w["10.1/ada"].Score <= w["10.1/plain"].Score {
		t.Error("a saved author's paper was not lifted")
	}
	if !strings.Contains(strings.Join(w["10.1/ada"].Signals, "|"), "author whose papers you saved") {
		t.Errorf("lift not explained: %v", w["10.1/ada"].Signals)
	}
	if w["10.1/spam"].Score >= w["10.1/plain"].Score {
		t.Error("a repeatedly hidden venue's paper was not sunk")
	}
	if w["10.1/once"].Score != wo["10.1/once"].Score {
		t.Error("a single hidden paper taught a venue lesson")
	}
	if w["10.1/strong"].Score <= w["10.1/ada"].Score {
		t.Error("feedback lifted a paper over one citing three times as much of the collection")
	}
	if len(fb.Saved) != 1 || len(fb.Hidden) != 4 {
		t.Errorf("prompt examples saved=%v hidden=%v", fb.Saved, fb.Hidden)
	}
	if LearnFeedback(nil) != nil {
		t.Error("no verdicts should teach no lesson")
	}
}

func TestBuildPromptCarriesVerdictExamples(t *testing.T) {
	prompt := buildPrompt(Profile{Collection: "Robotics", SavedTitles: []string{"Good One"}, HiddenTitles: []string{"Bad One"}}, feedFixture())
	if !strings.Contains(prompt, "already added to this collection") || !strings.Contains(prompt, "Good One") {
		t.Error("saved examples missing")
	}
	if !strings.Contains(prompt, "dismissed as not relevant here") || !strings.Contains(prompt, "Bad One") {
		t.Error("hidden examples missing")
	}
}
