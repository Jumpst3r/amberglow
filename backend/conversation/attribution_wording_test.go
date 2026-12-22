package conversation

import (
	"context"
	"strings"
	"testing"
)

// How a paper's last mention reads once it is kept (attribution_keep.go):
// in its item's form, attributed, with short verbatim quotes.

// cedarSources put the paper whose text describes another first in the
// index, so that picking the lowest-numbered paper picks the wrong one.
func cedarSources() []Source {
	return []Source{
		{DocID: "birch", Description: "Birch: Replicated Log Storage on Persistent Memory", Authors: "Charles Babbage, Mary Somerville", Role: roleBody,
			Text: "The two-phase pattern, implemented in Alder (Lovelace et al., 2023), keeps votes off the critical path, thus allowing for faster commits."},
		{DocID: "alder", Description: "Alder: Fast Commit Protocols for Replicated Stores", Authors: "Ada Lovelace, Grace Hopper", Role: roleBody,
			Text: "Alder commits transactions in a single round trip by piggybacking votes on replication messages."},
		{DocID: "cedar", Description: "Cedar: Sharded Logs for Geo-Distributed Stores", Authors: "Emmy Noether", Role: roleBody,
			Text: "Cedar shards the log by key range across regions."},
	}
}

const (
	birchOnPattern = "The two-phase pattern, implemented in Alder (Lovelace et al., 2023), keeps votes off the critical path, thus allowing for faster commits."
	cedarShards    = "Cedar shards the log by key range across regions."
)

// A claim under a lead-in that names no paper, about a paper (Alder) as
// another paper (Birch) describes it, keeps the described paper, given as
// the describing paper's account: never the describing paper's own
// passage under a label meant for the other.
func TestKeptLastMentionKeepsTheDescribedPaper(t *testing.T) {
	fakeRecreditPass(t, []verdictReply{{ID: 0, Verdict: "supported"}, {ID: 1, Verdict: "unsupported"}}, nil)
	judged := fakeSecondJudge(t, nil, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "- **Cedar:** Shards the log by key range {cite:0}.\n\n**Two-phase commits:** Babbage et al. also identify the protocol of Lovelace et al. as the fastest implementation of the pattern {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 3, Quote: cedarShards},
			{SourceIndex: 1, Quote: birchOnPattern},
		},
	}}}
	sources := cedarSources()
	got, o := reviseAnswerBody(context.Background(), "Which designs speed up commits?", answer, sources, buildPaperIndex(sources, nil))
	want := "- **Cedar:** Shards the log by key range {cite:0}.\n\n**Two-phase commits:** According to Babbage et al., “The two-phase pattern, implemented in Alder (Lovelace et al., 2023), keeps votes off the critical path, thus allowing for faster commits” {cite:1}."
	if got.Parts[0].Markdown != want {
		t.Fatalf("markdown = %q\nwant %q", got.Parts[0].Markdown, want)
	}
	if it := (*judged)[0][0]; !strings.HasPrefix(it.LastMention, "P2 ") {
		t.Fatalf("the kept paper must be Alder (P2), the one described: %+v", it)
	}
	if o.keptReported != 1 || !answerGrounds(mustJSON(got), sources, nil) {
		t.Fatalf("outcome = %+v", o)
	}
}

// An item whose bold title is the claim's own first words (no lead-in of
// its own) keeps the title when its claim is rewritten; resting on nothing
// but another paper's bibliography for an unsupported claim, it says so,
// and quotes only the venue the title does not give.
func TestKeptLastMentionKeepsItemTitle(t *testing.T) {
	fakeRecreditPass(t, []verdictReply{{ID: 0, Verdict: "unsupported"}, {ID: 1, Verdict: "supported"}}, nil)
	fakeSecondJudge(t, nil, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "- **Lovelace and Hopper (2023), “Alder: Fast Commit Protocols for Replicated Stores.”** It commits transactions in one round trip {cite:0}.\n- **Birch:** Keeps its log on persistent memory {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 6, Quote: birchListsAlder},
			{SourceIndex: 3, Quote: birchStores},
		},
	}}}
	got, o := runKeep(t, context.Background(), answer)
	want := "- **Lovelace and Hopper (2023), “Alder: Fast Commit Protocols for Replicated Stores.”** Only listed in the references of Birch (“In Proceedings of the Symposium, 2023”); the cited entry says nothing about what it does {cite:0}.\n- **Birch:** Keeps its log on persistent memory {cite:1}."
	if got.Parts[0].Markdown != want {
		t.Fatalf("markdown = %q\nwant %q", got.Parts[0].Markdown, want)
	}
	if o.keptReported != 1 || !answerGrounds(mustJSON(got), keepSources(), nil) {
		t.Fatalf("outcome = %+v", o)
	}
}

// A bibliography entry that backs the item's claim (the question asks for
// a venue) is not a violation, and the item stays as written.
func TestVenueFromBibliographyIsBibliographic(t *testing.T) {
	x := buildPaperIndex(keepSources(), nil)
	for _, s := range []string{
		"The paper is listed in a retrieved bibliography as a Symposium 2023 publication.",
		"Alder appeared in the Proceedings of the Symposium in 2023.",
	} {
		if !isBibliographicClaim(x, s) {
			t.Errorf("isBibliographicClaim(%q) = false", s)
		}
	}
}

// The first pass's own weaker sentence for a paper's only mention is used
// when it holds to what keeping needs, even when it leaves out a paper the
// answer mentions elsewhere (which a correction may not); a paper id in it
// becomes the paper's name.
func TestKeptLastMentionUsesFirstPassSentence(t *testing.T) {
	sources := append(keepSources(), Source{DocID: "cedar", Description: "Cedar: Sharded Logs for Geo-Distributed Stores", Authors: "Emmy Noether", Role: roleBody, Text: cedarShards})
	fakeRecreditPass(t, []verdictReply{
		{ID: 0, Verdict: "unsupported", Corrected: "P2 notes that Alder commits transactions in one round trip {cite:0}."},
		{ID: 1, Verdict: "supported"},
		{ID: 2, Verdict: "supported"},
	}, nil)
	judged := fakeSecondJudge(t, nil, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "- **Alder:** Commits in one round trip, unlike Cedar {cite:0}.\n- **Birch:** Keeps its log on persistent memory {cite:1}.\n- **Cedar:** Shards the log by key range {cite:2}.",
		References: []AnswerReference{
			{SourceIndex: 4, Quote: birchOnAlder},
			{SourceIndex: 3, Quote: birchStores},
			{SourceIndex: 7, Quote: cedarShards},
		},
	}}}
	got, o := reviseAnswerBody(context.Background(), "Which designs commit in one round trip?", answer, sources, buildPaperIndex(sources, nil))
	want := "- **Alder:** Birch notes that Alder commits transactions in one round trip {cite:0}.\n- **Birch:** Keeps its log on persistent memory {cite:1}.\n- **Cedar:** Shards the log by key range {cite:2}."
	if got.Parts[0].Markdown != want {
		t.Fatalf("markdown = %q\nwant %q", got.Parts[0].Markdown, want)
	}
	if o.keptCorrected != 1 || o.correctionsRejected[rejectNamesChanged] != 1 || (*judged)[0][0].NewText != "Birch notes that Alder commits transactions in one round trip {cite:0}." {
		t.Fatalf("outcome = %+v, judged %+v", o, *judged)
	}
}

// A re-credit that leaves a paper's only mention with nothing but another
// paper's bibliography entry, for an unsupported claim, says that nothing
// shows more; the item keeps its bold title, the paper then called "it".
func TestBibliographyRecreditOfOnlyMentionSaysSo(t *testing.T) {
	fakeRecreditPass(t,
		[]verdictReply{{ID: 0, Verdict: "supported"}, {ID: 1, Verdict: "unsupported"}},
		[]recreditReply{{ID: 1, Quote: birchListsAlder, Corrected: "P2 lists Alder in its bibliography."}})
	fakeSecondJudge(t, nil, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "- **Birch:** Keeps its log on persistent memory {cite:0}.\n\n**Lovelace et al. (2023), Alder: Fast Commit Protocols for Replicated Stores** commits transactions in one round trip {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 3, Quote: birchStores},
			{SourceIndex: 6, Quote: "Alder: Fast commit protocols for replicated stores."},
		},
	}}}
	got, o := runKeep(t, context.Background(), answer)
	want := "- **Birch:** Keeps its log on persistent memory {cite:0}.\n\n**Lovelace et al. (2023), Alder: Fast Commit Protocols for Replicated Stores** — Birch lists it in its bibliography; the cited entry says nothing about what it does {cite:1}."
	if got.Parts[0].Markdown != want {
		t.Fatalf("markdown = %q\nwant %q", got.Parts[0].Markdown, want)
	}
	if o.reported != 1 || !answerGrounds(mustJSON(got), keepSources(), nil) {
		t.Fatalf("outcome = %+v", o)
	}
}

// A kept quote is whole sentences or clauses: a long sentence is cut at a
// clause boundary to a clause naming the paper, at most keepQuoteWords
// long when one is, never mid-word or mid-clause.
func TestKeepQuoteCutsAtClauses(t *testing.T) {
	x := buildPaperIndex(keepSources(), nil)
	alder := x.byDoc["alder"]
	long := "Recent replicated stores keep their logs on fast storage and batch their writes aggressively, while Alder commits transactions in a single round trip by piggybacking votes on replication messages, which removes the separate prepare phase that earlier protocols needed and shortens the critical path of every write considerably."
	for _, tc := range []struct {
		quote string
		about *int
		want  string
	}{
		{"Alder commits transactions in a single round trip. Its votes ride on replication messages.", nil, "Alder commits transactions in a single round trip"},
		{"Fir orders by clocks. Alder [7] commits in one round trip; Fir needs two.", &alder, "Alder [7] commits in one round trip; Fir needs two"},
		{long, &alder, "Alder commits transactions in a single round trip by piggybacking votes on replication messages"},
		{strings.Repeat("Alder keeps every vote and every message on the critical path of each write in the store ", 3), &alder, ""},
		{"Birch stores its log on persistent memory.", &alder, ""},
		{"It cites “Alder” as prior work.", &alder, "It cites \"Alder\" as prior work"},
	} {
		got := keepQuote(tc.quote, tc.about, x)
		if got != tc.want {
			t.Errorf("keepQuote(%q) = %q\nwant %q", tc.quote, got, tc.want)
		}
		if n := len(strings.Fields(got)); n > maxKeepQuoteWords {
			t.Errorf("quote of %d words: %q", n, got)
		}
		if got != "" && !strings.Contains(strings.Join(strings.Fields(strings.ReplaceAll(strings.ReplaceAll(tc.quote, "“", "\""), "”", "\"")), " "), got) {
			t.Errorf("quote %q is not verbatim", got)
		}
	}
	if got := bibliographyQuote(birchListsAlder, alder, x, false); got != "Alder: Fast commit protocols for replicated stores. In Proceedings of the Symposium, 2023" {
		t.Errorf("bibliographyQuote = %q", got)
	}
	if got := bibliographyQuote(birchListsAlder, alder, x, true); got != "In Proceedings of the Symposium, 2023" {
		t.Errorf("bibliographyQuote(venue only) = %q", got)
	}
}

// Paper ids from the papers table become the names the answer uses, but
// not a word the claim itself has.
func TestNamePaperIDs(t *testing.T) {
	x := buildPaperIndex(keepSources(), nil)
	c := attributionClaim{text: "Alder commits in one round trip {cite:0}."}
	part := "- **Alder:** Commits in one round trip {cite:0}.\n- **Birch:** Keeps its log on persistent memory {cite:1}."
	if got := namePaperIDs("P2 notes that P1 commits in one round trip.", c, part, x); got != "Birch notes that Alder commits in one round trip." {
		t.Errorf("namePaperIDs = %q", got)
	}
	c.text = "Alder runs on P2 hardware {cite:0}."
	if got := namePaperIDs("Alder runs on P2 hardware {cite:0}.", c, part, x); got != "Alder runs on P2 hardware {cite:0}." {
		t.Errorf("namePaperIDs = %q", got)
	}
}

// A rewritten item keeps its bold title in front, the paper then called
// "it" outside quotes; bold words that name no paper are not a title.
func TestWithItemLabel(t *testing.T) {
	x := buildPaperIndex(keepSources(), nil)
	label := "**Lovelace et al. (2023), Alder**"
	for _, tc := range []struct{ label, text, want string }{
		{label, "Birch lists Alder in its references {cite:0}.", label + " — Birch lists it in its references {cite:0}."},
		{label, "According to Birch, “Alder [7] commits in one round trip” {cite:0}.", label + " — according to Birch, “Alder [7] commits in one round trip” {cite:0}."},
		{"**Lovelace et al. (2023), “Alder.”**", "Only listed in the references of Birch {cite:0}.", "**Lovelace et al. (2023), “Alder.”** Only listed in the references of Birch {cite:0}."},
		{label, label + " — Birch lists it {cite:0}.", label + " — Birch lists it {cite:0}."},
		{"**Not all designs**", "Birch keeps its log on persistent memory {cite:0}.", "Birch keeps its log on persistent memory {cite:0}."},
	} {
		if got := withItemLabel(tc.label, tc.text, x); got != tc.want {
			t.Errorf("withItemLabel(%q, %q) = %q\nwant %q", tc.label, tc.text, got, tc.want)
		}
	}
}
