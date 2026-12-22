package conversation

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Birch's bibliography lists Alder.
const birchListsAlder = "A. Lovelace and G. Hopper. Alder: Fast commit protocols for replicated stores. In Proceedings of the Symposium, 2023."

func keepSources() []Source {
	return append(recreditSources(), Source{DocID: "birch", Description: "Birch: Replicated Log Storage on Persistent Memory", Authors: "Charles Babbage, Mary Somerville", Role: roleReferences, Text: "[7] " + birchListsAlder})
}

func runKeep(t *testing.T, ctx context.Context, answer *CitedAnswer) (*CitedAnswer, attributionOutcome) {
	t.Helper()
	x := buildPaperIndex(keepSources(), nil)
	return reviseAnswerBody(ctx, "Which designs commit in one round trip?", answer, keepSources(), x)
}

// A list item about Alder credited only through Birch's text.
func alderThroughBirch(ref AnswerReference) *CitedAnswer {
	return &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "- **Alder:** Commits transactions in one round trip {cite:0}.\n- **Birch:** Keeps its log on persistent memory {cite:1}.",
		References: []AnswerReference{
			ref,
			{SourceIndex: 3, Quote: birchStores},
		},
	}}}
}

// A list answer whose only item about a paper is flagged, with nothing to
// re-credit it to, keeps the paper as the citing paper's account; only a
// second judge that says the paper does not belong removes it, and a judge
// that times out removes nothing.
func TestLastMentionKeptAsReportedForm(t *testing.T) {
	for _, tc := range []struct {
		name string
		ref  AnswerReference
		want string
	}{
		{"related work", AnswerReference{SourceIndex: 4, Quote: birchOnAlder},
			"- **Alder:** According to Birch, “Alder [7] commits transactions in one round trip” {cite:0}.\n- **Birch:** Keeps its log on persistent memory {cite:1}."},
		{"bibliography", AnswerReference{SourceIndex: 6, Quote: birchListsAlder},
			"- **Alder:** Only listed in the references of Birch (“In Proceedings of the Symposium, 2023”); the cited entry says nothing about what it does {cite:0}.\n- **Birch:** Keeps its log on persistent memory {cite:1}."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sent := fakeRecreditPass(t, []verdictReply{{ID: 0, Verdict: "unsupported"}, {ID: 1, Verdict: "supported"}}, nil)
			judged := fakeSecondJudge(t, nil, nil)
			got, o := runKeep(t, context.Background(), alderThroughBirch(tc.ref))
			if (*sent)[0].OnlyMention != "P1" || (*sent)[0].Provenance == "" {
				t.Fatalf("the first pass must be told the claim is Alder's only mention: %+v", (*sent)[0])
			}
			if got.Parts[0].Markdown != tc.want {
				t.Fatalf("markdown = %q\nwant %q", got.Parts[0].Markdown, tc.want)
			}
			if len(*judged) != 1 || (*judged)[0][0].LastMention == "" || (*judged)[0][0].NewText == "" {
				t.Fatalf("the kept form must be judged as a last mention: %+v", *judged)
			}
			if o.keptReported != 1 || o.provRemoved != 0 || o.removedUnconfirmed != 0 {
				t.Fatalf("outcome = %+v", o)
			}
			if !answerGrounds(mustJSON(got), keepSources(), nil) {
				t.Fatal("the kept answer must verify")
			}
		})
	}

	t.Run("judge confirms the removal", func(t *testing.T) {
		fakeRecreditPass(t, []verdictReply{{ID: 0, Verdict: "unsupported"}, {ID: 1, Verdict: "supported"}}, nil)
		fakeJudge(t, removeLastMentions, nil)
		got, o := runKeep(t, context.Background(), alderThroughBirch(AnswerReference{SourceIndex: 4, Quote: birchOnAlder}))
		if got.Parts[0].Markdown != "- **Birch:** Keeps its log on persistent memory {cite:0}." {
			t.Fatalf("markdown = %q", got.Parts[0].Markdown)
		}
		if o.removedConfirmed != 1 || o.removedUnconfirmed != 0 || o.provRemoved != 1 {
			t.Fatalf("outcome = %+v", o)
		}
	})

	t.Run("judge times out", func(t *testing.T) {
		prevD, prevF := attributionDeadline, attributionFirstPassDeadline
		attributionDeadline, attributionFirstPassDeadline = 300*time.Millisecond, 100*time.Millisecond
		t.Cleanup(func() { attributionDeadline, attributionFirstPassDeadline = prevD, prevF })
		fakeRecreditPass(t, []verdictReply{{ID: 0, Verdict: "unsupported"}, {ID: 1, Verdict: "supported"}}, nil)
		fakeSecondJudge(t, nil, context.DeadlineExceeded)
		got, o := runKeep(t, context.Background(), alderThroughBirch(AnswerReference{SourceIndex: 4, Quote: birchOnAlder}))
		if !o.judgeTimedOut || o.keptReported != 1 || o.provRemoved != 0 || !strings.Contains(got.Parts[0].Markdown, "According to Birch, “Alder") {
			t.Fatalf("markdown = %q, outcome %+v", got.Parts[0].Markdown, o)
		}
	})

	for _, env := range []string{"ATTRIBUTION_SECOND_JUDGE", "ATTRIBUTION_CHECK"} {
		t.Run(env+" off", func(t *testing.T) {
			t.Setenv(env, "off")
			fakeRecreditPass(t, []verdictReply{{ID: 0, Verdict: "unsupported"}, {ID: 1, Verdict: "supported"}}, nil)
			judged := fakeJudge(t, removeLastMentions, nil)
			got, o := runKeep(t, context.Background(), alderThroughBirch(AnswerReference{SourceIndex: 4, Quote: birchOnAlder}))
			if len(*judged) != 0 {
				t.Fatalf("a switched-off judge must not be called: %+v", *judged)
			}
			if o.keptReported != 1 || o.provRemoved != 0 || o.removedConfirmed+o.removedUnconfirmed != 0 || !strings.Contains(got.Parts[0].Markdown, "According to Birch, “Alder") {
				t.Fatalf("markdown = %q, outcome %+v", got.Parts[0].Markdown, o)
			}
		})
	}

	t.Run("judge rejects the weaker form", func(t *testing.T) {
		fakeRecreditPass(t, []verdictReply{{ID: 0, Verdict: "unsupported"}, {ID: 1, Verdict: "supported"}}, nil)
		fakeSecondJudge(t, func(judgeItem) bool { return false }, nil)
		answer := alderThroughBirch(AnswerReference{SourceIndex: 4, Quote: birchOnAlder})
		got, o := runKeep(t, context.Background(), answer)
		if got != answer || o.keptAsWritten != 1 {
			t.Fatalf("markdown = %q, outcome %+v", got.Parts[0].Markdown, o)
		}
	})
}

// A paper whose only item its own text does not support is kept with what
// that text says, quoted, rather than dropped.
func TestLastMentionKeptHedged(t *testing.T) {
	fakeRecreditPass(t, []verdictReply{{ID: 0, Verdict: "contradicted"}, {ID: 1, Verdict: "supported"}}, nil)
	fakeSecondJudge(t, nil, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "- **Alder:** Needs two round trips per commit {cite:0}.\n- **Birch:** Keeps its log on persistent memory {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 1, Quote: alderRoundTrip},
			{SourceIndex: 3, Quote: birchStores},
		},
	}}}
	got, o := runKeep(t, context.Background(), answer)
	want := "- **Alder:** The paper states: “Alder commits transactions in a single round trip” {cite:0}.\n- **Birch:** Keeps its log on persistent memory {cite:1}."
	if got.Parts[0].Markdown != want || o.keptHedged != 1 || o.removed != 0 {
		t.Fatalf("markdown = %q (outcome %+v)\nwant %q", got.Parts[0].Markdown, o, want)
	}
}

// A paper the answer mentions elsewhere is not guarded: its flagged claim
// goes as before.
func TestRemovalKeepsGoingWhenPaperStays(t *testing.T) {
	fakeRecreditPass(t, []verdictReply{{ID: 0, Verdict: "contradicted"}, {ID: 1, Verdict: "supported"}}, nil)
	judged := fakeSecondJudge(t, nil, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "Alder needs two round trips per commit {cite:0}. Alder piggybacks votes on replication messages {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 1, Quote: alderRoundTrip},
			{SourceIndex: 1, Quote: alderVotes},
		},
	}}}
	got, o := runKeep(t, context.Background(), answer)
	if got.Parts[0].Markdown != "Alder piggybacks votes on replication messages {cite:0}." || o.removed != 1 || (*judged)[0][0].LastMention != "" {
		t.Fatalf("markdown = %q, outcome %+v", got.Parts[0].Markdown, o)
	}
}

// In a reformat follow-up a table row about a paper is never dropped:
// even contradicted, and even when the second judge would remove it, its
// cited cells are filled in instead. Outside one, the judge's word removes
// it.
func TestReformatTableRowKeptFilled(t *testing.T) {
	table := func() *CitedAnswer {
		return &CitedAnswer{Parts: []AnswerPart{{
			Markdown: "| Paper | Commit |\n|---|---|\n| Alder | two round trips {cite:0} |\n| Birch | log on persistent memory {cite:1} |",
			References: []AnswerReference{
				{SourceIndex: 1, Quote: alderRoundTrip},
				{SourceIndex: 3, Quote: birchStores},
			},
		}}}
	}
	ctx, stats := withStats(context.Background())
	stats.FollowUp = string(followUpReformat)
	fakeRecreditPass(t, []verdictReply{{ID: 0, Verdict: "contradicted"}, {ID: 1, Verdict: "supported"}}, nil)
	judged := fakeJudge(t, removeLastMentions, nil)
	got, o := runKeep(t, ctx, table())
	want := "| Paper | Commit |\n|---|---|\n| Alder | " + tableFiller + " |\n| Birch | log on persistent memory {cite:0} |"
	if got.Parts[0].Markdown != want {
		t.Fatalf("table = %q\nwant %q", got.Parts[0].Markdown, want)
	}
	if o.keptFilled != 1 || o.tableFilled != 1 || o.removed != 0 || (*judged)[0][0].Edit != "fill" {
		t.Fatalf("outcome = %+v, judged %+v", o, *judged)
	}

	fakeRecreditPass(t, []verdictReply{{ID: 0, Verdict: "contradicted"}, {ID: 1, Verdict: "supported"}}, nil)
	fakeJudge(t, removeLastMentions, nil)
	got, o = runKeep(t, context.Background(), table())
	if strings.Contains(got.Parts[0].Markdown, "Alder") || o.removedConfirmed != 1 {
		t.Fatalf("table = %q, outcome %+v", got.Parts[0].Markdown, o)
	}
}

// A re-credit to the claim's own source, when that source is another
// paper's text about its subject, is taken once reworded as that paper's
// account.
func TestRecreditSameSourceAsReportedAccount(t *testing.T) {
	fakeRecreditPass(t,
		[]verdictReply{{ID: 0, Verdict: "unsupported"}, {ID: 1, Verdict: "supported"}},
		[]recreditReply{{ID: 0, Quote: birchOnAlder, Corrected: "Birch notes that Alder commits transactions in one round trip."}})
	judged := fakeSecondJudge(t, nil, nil)
	got, o := runKeep(t, context.Background(), alderThroughBirch(AnswerReference{SourceIndex: 4, Quote: "Fir [9] relies on synchronized clocks"}))
	want := "- **Alder:** Birch notes that Alder commits transactions in one round trip {cite:1}.\n- **Birch:** Keeps its log on persistent memory {cite:0}."
	if got.Parts[0].Markdown != want {
		t.Fatalf("markdown = %q\nwant %q", got.Parts[0].Markdown, want)
	}
	if o.reported != 1 || o.recreditOffered != 1 || len(o.recreditRejected) != 0 || (*judged)[0][0].Edit != "recite" {
		t.Fatalf("outcome = %+v", o)
	}
}

// A correction citing another reference of the answer, which states the
// claim, is a re-credit: held to the correction rules with that reference
// as its own, and applied.
func TestCorrectionCitingAnotherReferenceRecredits(t *testing.T) {
	fakeRecreditPass(t, []verdictReply{
		{ID: 0, Verdict: "supported"},
		{ID: 1, Verdict: "unsupported", Corrected: "Alder piggybacks votes on replication messages {cite:2}."},
		{ID: 2, Verdict: "supported"},
	}, nil)
	judged := fakeSecondJudge(t, nil, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "Alder commits transactions in a single round trip {cite:0}. Alder writes votes to its log {cite:1}. Votes ride on replication messages {cite:2}.",
		References: []AnswerReference{
			{SourceIndex: 1, Quote: alderRoundTrip},
			{SourceIndex: 3, Quote: birchStores},
			{SourceIndex: 1, Quote: alderVotes},
		},
	}}}
	got, o := runKeep(t, context.Background(), answer)
	if o.recredited != 1 || o.correctionsRejected[rejectForeignMarker] != 0 {
		t.Fatalf("outcome = %+v", o)
	}
	it := (*judged)[0][0]
	if it.Edit != "recite" || it.NewEvidence == nil || it.NewEvidence.Quote != alderVotes || it.NewText == "" {
		t.Fatalf("judged %+v", it)
	}
	if !strings.Contains(got.Parts[0].Markdown, "Alder piggybacks votes on replication messages {cite:1}.") || len(got.Parts[0].References) != 2 {
		t.Fatalf("markdown = %q, refs %+v", got.Parts[0].Markdown, got.Parts[0].References)
	}
}

// A reporting passive gives what follows as someone's account of the paper.
func TestAttributesToReportingPassive(t *testing.T) {
	x := buildPaperIndex(integritySources(), nil)
	spanner, calvin := x.byDoc["spanner"], x.byDoc["calvin"]
	quoted, uncovered := map[int]bool{calvin: true}, map[int]bool{spanner: true}
	for text, want := range map[string]bool{
		"Spanner is described as ordering transactions with atomic clocks {cite:0}.":                               true,
		"Spanner is listed in the Calvin bibliography {cite:0}.":                                                   true,
		"Spanner was also identified as a clock-based design {cite:0}.":                                            true,
		"Spanner has been characterized as clock-based {cite:0}.":                                                  true,
		"Spanner orders transactions with atomic clocks {cite:0}.":                                                 false,
		"Spanner is a database that orders transactions with clocks {cite:0}.":                                     false,
		"Calvin: Fast Distributed Transactions for Partitioned Database Systems reports that Spanner uses clocks.": true,
	} {
		if got := attributesTo(text, x.named(text), quoted, uncovered); got != want {
			t.Errorf("attributesTo(%q) = %v, want %v", text, got, want)
		}
	}
}

// A re-citation may quote the paper's text from a passage other than the
// one it names, when that passage is the paper's own.
func TestReciteFoundInAnotherOwnPassage(t *testing.T) {
	spanner := func(text string) Source {
		return Source{DocID: "spanner", Description: "Spanner: Google's Globally Distributed Database", Authors: "James C. Corbett, Jeffrey Dean", Role: roleBody, Text: text}
	}
	sources := append(integritySources(),
		spanner("Spanner shards data across many sets of Paxos state machines."),
		spanner("Spanner orders transactions by commit timestamps drawn from synchronized clocks."))
	x := buildPaperIndex(sources, nil)
	fakeFirstPass(t, firstPassReply{
		Verdicts: []verdictReply{{ID: 0, Verdict: "supported"}, {ID: 1, Verdict: "supported"}},
		Recite:   []map[string]any{{"id": 0, "passage": 0, "quote": "Spanner orders transactions by commit timestamps drawn from synchronized clocks"}},
	})
	fakeSecondJudge(t, nil, nil)
	got, o := reviseAnswerBody(context.Background(), "q", creditedThroughOther(), sources, x)
	if o.provRecited != 1 || len(got.Parts[0].References) != 2 || got.Parts[0].References[1].SourceIndex != 6 {
		t.Fatalf("outcome = %+v, refs %+v", o, got.Parts[0].References)
	}
}
