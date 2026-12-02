package user

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// TestMergeCitingPapers covers the cited-by union: the same citer found by both
// indexes collapses to one row, each source's exclusive finds survive, and the
// gaps one source leaves are filled from the other.
func TestMergeCitingPapers(t *testing.T) {
	oc := []db.CitingPaper{
		// OpenCitations knows the edge but not the paper behind it.
		{CitingDOI: "10.1/AAA"},
		{CitingDOI: "10.1/bbb", Title: "Only OpenCitations Has This", PubYear: "2021"},
		{CitingDOI: ""}, // no DOI to dedupe on — dropped
	}
	oa := []db.CitingPaper{
		{CitingDOI: "10.1/aaa", Title: "Paper A", Authors: "Ada Lovelace", PubYear: "2024", Venue: "NeurIPS"},
		{CitingDOI: "10.1/ccc", Title: "Only OpenAlex Has This", Authors: "Grace Hopper"},
	}

	merged := mergeCitingPapers(oc, oa)
	if len(merged) != 3 {
		t.Fatalf("got %d papers, want 3: %+v", len(merged), merged)
	}

	// Same paper, different spelling of the DOI: one row, filled from OpenAlex.
	if merged[0].CitingDOI != "10.1/AAA" {
		t.Errorf("merged[0].CitingDOI = %q, want the first-seen spelling", merged[0].CitingDOI)
	}
	if merged[0].Title != "Paper A" || merged[0].Authors != "Ada Lovelace" ||
		merged[0].PubYear != "2024" || merged[0].Venue != "NeurIPS" {
		t.Errorf("merged[0] = %+v, want the OpenAlex metadata filled in", merged[0])
	}

	// Fields the first source already had are not overwritten.
	if merged[1].Title != "Only OpenCitations Has This" || merged[1].PubYear != "2021" {
		t.Errorf("merged[1] = %+v", merged[1])
	}

	// The citer only OpenAlex knows about is kept — this is what the old
	// OpenCitations-first fallback dropped whenever OpenCitations answered.
	if merged[2].CitingDOI != "10.1/ccc" || merged[2].Title != "Only OpenAlex Has This" {
		t.Errorf("merged[2] = %+v", merged[2])
	}
}

func TestMergeCitingPapersEmpty(t *testing.T) {
	if got := mergeCitingPapers(nil, nil); got != nil {
		t.Errorf("got %v, want nil for two empty lists", got)
	}
	if got := mergeCitingPapers([]db.CitingPaper{{CitingDOI: ""}}); got != nil {
		t.Errorf("got %v, want nil when no row has a DOI", got)
	}
}

func TestMergeCitingPapersCaps(t *testing.T) {
	big := make([]db.CitingPaper, maxMergedCitingPapers+25)
	for i := range big {
		big[i] = db.CitingPaper{CitingDOI: "10.1/ref" + string(rune('a'+i%26)) + string(rune('a'+i/26))}
	}
	merged := mergeCitingPapers(big, []db.CitingPaper{{CitingDOI: "10.9/extra"}})
	if len(merged) != maxMergedCitingPapers {
		t.Errorf("merged %d papers, want the cap of %d", len(merged), maxMergedCitingPapers)
	}
}

func TestFillCitingGaps(t *testing.T) {
	dst := db.CitingPaper{CitingDOI: "10.1/aaa", Title: "Kept"}
	fillCitingGaps(&dst, db.CitingPaper{Title: "Ignored", Authors: "Ada Lovelace", PubYear: "2024", Venue: "ICML"})
	if dst.Title != "Kept" {
		t.Errorf("title = %q, want the existing value preserved", dst.Title)
	}
	if dst.Authors != "Ada Lovelace" || dst.PubYear != "2024" || dst.Venue != "ICML" {
		t.Errorf("gaps not filled: %+v", dst)
	}
}

func TestMergeCitingPapersFillsImpact(t *testing.T) {
	n := 42
	oc := []db.CitingPaper{{CitingDOI: "10.1/a", Title: "A"}}
	oa := []db.CitingPaper{{CitingDOI: "10.1/A", CitedByCount: &n, VenueType: "journal"}}
	got := mergeCitingPapers(oc, oa)
	if len(got) != 1 || got[0].CitedByCount == nil || *got[0].CitedByCount != 42 || got[0].VenueType != "journal" {
		t.Fatalf("merged = %+v, want the OpenAlex count and venue type on the OpenCitations row", got)
	}
}
