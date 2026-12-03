package rag

import (
	"testing"

	"github.com/Jumpst3r/amberglow/backend/openalex"
)

func TestNormalizeRefDOI(t *testing.T) {
	cases := map[string]string{
		"10.1145/3065386":                 "10.1145/3065386",
		"10.1145/AbC":                     "10.1145/abc",
		"doi:10.1145/3065386":             "10.1145/3065386",
		"DOI:10.1145/3065386":             "10.1145/3065386",
		"https://doi.org/10.1145/3065386": "10.1145/3065386",
		"http://dx.doi.org/10.1145/ABC":   "10.1145/abc",
		"  10.1145/3065386  ":             "10.1145/3065386",
		"":                                "",
	}
	for in, want := range cases {
		if got := normalizeRefDOI(in); got != want {
			t.Errorf("normalizeRefDOI(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestMergeReferenceDOIs is the heart of two-source enrichment: the union of
// both indexes, deduplicated across their differing DOI spellings.
func TestMergeReferenceDOIs(t *testing.T) {
	oc := []string{"10.1/aaa", "10.1/BBB", "10.1/aaa", ""}
	oa := []openalex.WorkRef{
		{DOI: "https://doi.org/10.1/bbb"}, // same paper as OC's 10.1/BBB
		{DOI: "10.1/ccc"},                 // only OpenAlex knows this one
		{DOI: "10.1/SELF"},                // the paper itself
		{DOI: ""},
	}

	got := mergeReferenceDOIs(oc, oa, "10.1/self")
	want := []string{"10.1/aaa", "10.1/bbb", "10.1/ccc"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d] = %q, want %q (OpenCitations order first, then OpenAlex extras)", i, got[i], want[i])
		}
	}
}

func TestMergeReferenceDOIsSingleSource(t *testing.T) {
	// OpenAlex alone still produces the full list — the merge must not depend on
	// OpenCitations having answered.
	got := mergeReferenceDOIs(nil, []openalex.WorkRef{{DOI: "10.1/aaa"}, {DOI: "10.1/bbb"}}, "10.1/self")
	if len(got) != 2 || got[0] != "10.1/aaa" || got[1] != "10.1/bbb" {
		t.Errorf("got %v, want both OpenAlex references", got)
	}
	if refs := mergeReferenceDOIs([]string{"10.1/aaa"}, nil, "10.1/self"); len(refs) != 1 {
		t.Errorf("got %v, want the single OpenCitations reference", refs)
	}
}

func TestMergeReferenceDOIsCaps(t *testing.T) {
	oc := make([]string, maxReferences+50)
	for i := range oc {
		oc[i] = "10.1/ref" + string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	if got := mergeReferenceDOIs(oc, []openalex.WorkRef{{DOI: "10.9/extra"}}, "10.1/self"); len(got) > maxReferences {
		t.Errorf("merged %d references, want at most %d", len(got), maxReferences)
	}
}

func TestReferenceMetaFromWorks(t *testing.T) {
	order := []string{"10.1/aaa", "10.1/bbb"}
	works := []openalex.WorkRef{
		{DOI: "https://doi.org/10.1/AAA", Title: "Paper A", Authors: "Ada Lovelace", PubYear: "2015"},
		{DOI: "10.1/bbb"}, // DOI only — leave it for the OpenCitations lookup
		{DOI: "10.1/zzz", Title: "Not in the merged set"},
	}

	meta := referenceMetaFromWorks(works, order)
	if len(meta) != 1 {
		t.Fatalf("meta = %+v, want only the entry with metadata", meta)
	}
	m, ok := meta["10.1/aaa"]
	if !ok {
		t.Fatalf("meta not keyed by the bare lower-cased DOI: %+v", meta)
	}
	if m.Title != "Paper A" || m.Authors != "Ada Lovelace" || m.Year != "2015" {
		t.Errorf("meta[10.1/aaa] = %+v", m)
	}
}

func TestBuildCitationRows(t *testing.T) {
	order := []string{"10.1/aaa", "10.1/bbb"}
	meta := map[string]refMeta{
		"10.1/aaa": {Title: "Paper A", Authors: "Ada Lovelace", Year: "2015"},
	}
	lib := map[string]string{"10.1/bbb": "doc-uuid-1"}

	rows := buildCitationRows(order, meta, lib)
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(rows))
	}

	if rows[0].ParsedTitle != "Paper A" || rows[0].ParsedYear != "2015" {
		t.Errorf("rows[0] = %+v", rows[0])
	}
	if rows[0].RawReference != "Ada Lovelace. Paper A (2015). doi:10.1/aaa" {
		t.Errorf("rows[0].RawReference = %q", rows[0].RawReference)
	}
	if rows[0].MatchedDocID != nil {
		t.Errorf("rows[0] matched a library document it should not: %v", *rows[0].MatchedDocID)
	}

	// A reference with no metadata is still recorded, with its DOI as the raw
	// reference, and is linked to the library copy the user already has.
	if rows[1].RawReference != "10.1/bbb" || rows[1].ParsedTitle != "" {
		t.Errorf("rows[1] = %+v", rows[1])
	}
	if rows[1].MatchedDocID == nil || *rows[1].MatchedDocID != "doc-uuid-1" {
		t.Errorf("rows[1].MatchedDocID = %v, want doc-uuid-1", rows[1].MatchedDocID)
	}
}

func TestReferenceResultAnySourceAnswered(t *testing.T) {
	var none ReferenceResult
	if none.AnySourceAnswered() {
		t.Error("a result with no source queried must not count as answered")
	}

	bothFailed := ReferenceResult{
		OpenCitations: SourceResult{Queried: true, Err: errStub},
		OpenAlex:      SourceResult{Queried: true, Err: errStub},
	}
	if bothFailed.AnySourceAnswered() {
		t.Error("both sources failing must not count as answered")
	}

	oneAnswered := ReferenceResult{
		OpenCitations: SourceResult{Queried: true, Err: errStub},
		OpenAlex:      SourceResult{Queried: true, Count: 12},
	}
	if !oneAnswered.AnySourceAnswered() {
		t.Error("one source answering is enough to trust the merged list")
	}
	if oneAnswered.firstErr() != errStub {
		t.Error("firstErr should surface the failing source's error")
	}
}

func TestReferenceResultAllSourcesAnswered(t *testing.T) {
	both := ReferenceResult{
		OpenCitations: SourceResult{Queried: true, Count: 30},
		OpenAlex:      SourceResult{Queried: true, Count: 42},
	}
	if !both.AllSourcesAnswered() {
		t.Error("both sources answering must count as complete")
	}

	// One source down makes the merged list partial, so the stored rows are
	// topped up rather than replaced — this is the flag that decides which.
	partial := ReferenceResult{
		OpenCitations: SourceResult{Queried: true, Err: errStub},
		OpenAlex:      SourceResult{Queried: true, Count: 42},
	}
	if partial.AllSourcesAnswered() {
		t.Error("a failed source must make the result incomplete")
	}
	if !partial.AnySourceAnswered() {
		t.Error("the surviving source still makes the result usable")
	}

	// A source the user opted out of is not a failure: the other source alone
	// is the complete picture available.
	optedOut := ReferenceResult{OpenAlex: SourceResult{Queried: true, Count: 42}}
	if !optedOut.AllSourcesAnswered() {
		t.Error("a disabled source must not count as a failure")
	}

	var none ReferenceResult
	if none.AllSourcesAnswered() {
		t.Error("a result with no source queried must not count as complete")
	}
}

// errStub is a sentinel error for the source-result tests.
var errStub = stubError("upstream unavailable")

type stubError string

func (e stubError) Error() string { return string(e) }
