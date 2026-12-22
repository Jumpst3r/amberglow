package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/llm"
)

// Two invented papers. Birch's related work describes Alder and a third
// work, Fir, that is not in the library; its bibliography lists Fir.
func recreditSources() []Source {
	alder := func(text string) Source {
		return Source{DocID: "alder", Description: "Alder: Fast Commit Protocols for Replicated Stores", Authors: "Ada Lovelace, Grace Hopper", Role: roleBody, Text: text}
	}
	birch := func(role, text string) Source {
		return Source{DocID: "birch", Description: "Birch: Replicated Log Storage on Persistent Memory", Authors: "Charles Babbage, Mary Somerville", Role: role, Text: text}
	}
	return []Source{
		alder("Alder commits transactions in a single round trip by piggybacking votes on replication messages."),
		alder("Alder batches client requests to amortise the cost of each consensus instance."),
		birch(roleBody, "Birch stores the replicated log on persistent memory and recovers in under a second."),
		birch(roleRelatedWork, "Alder [7] commits transactions in one round trip, while Fir [9] relies on synchronized clocks to order transactions."),
		birch(roleReferences, "[9] E. Noether et al. Fir: Ordering with clocks. In Proceedings of the Symposium, 2019."),
	}
}

const (
	alderRoundTrip = "Alder commits transactions in a single round trip"
	alderVotes     = "by piggybacking votes on replication messages"
	birchStores    = "Birch stores the replicated log on persistent memory"
	birchOnAlder   = "Alder [7] commits transactions in one round trip"
	birchOnFir     = "Fir [9] relies on synchronized clocks to order transactions"
)

type recreditReply struct {
	ID        int    `json:"id"`
	Quote     string `json:"quote"`
	Corrected string `json:"corrected"`
}

// fakeRecreditPass is the first pass answering verdicts and recredits.
func fakeRecreditPass(t *testing.T, verdicts []verdictReply, recredits []recreditReply) *[]claimInput {
	t.Helper()
	var sent []claimInput
	prev := attributionChat
	attributionChat = func(_ context.Context, messages []llm.Message, _ string, _ ...llm.Option) (string, llm.Usage, error) {
		_, payload, _ := strings.Cut(messages[1].Content, "Claims (JSON):\n")
		var in struct {
			Claims []claimInput `json:"claims"`
		}
		if err := json.Unmarshal([]byte(payload), &in); err != nil {
			t.Errorf("first pass input: %v", err)
		}
		sent = in.Claims
		if recredits == nil {
			recredits = []recreditReply{}
		}
		b, _ := json.Marshal(map[string]any{"verdicts": verdicts, "moves": []any{}, "recite": []any{}, "recredit": recredits})
		return string(b), llm.Usage{}, nil
	}
	t.Cleanup(func() { attributionChat = prev })
	return &sent
}

func runRecredit(t *testing.T, answer *CitedAnswer) (*CitedAnswer, attributionOutcome) {
	t.Helper()
	x := buildPaperIndex(recreditSources(), nil)
	return reviseAnswerBody(context.Background(), "How do replicated stores commit?", answer, recreditSources(), x)
}

// A claim credited to the wrong paper is re-cited to the paper whose text
// states it, reworded to name that paper, instead of being removed.
func TestRecreditMovesClaimToStatingPaper(t *testing.T) {
	fakeRecreditPass(t,
		[]verdictReply{{ID: 0, Verdict: "contradicted"}, {ID: 1, Verdict: "supported"}},
		[]recreditReply{{ID: 0, Quote: alderRoundTrip, Corrected: "Alder commits transactions in a single round trip {cite:0}."}})
	judged := fakeSecondJudge(t, nil, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "Birch commits transactions in a single round trip {cite:0}. Alder piggybacks votes on replication messages {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 3, Quote: birchStores},
			{SourceIndex: 1, Quote: alderVotes},
		},
	}}}
	got, o := runRecredit(t, answer)
	if len(*judged) != 1 || (*judged)[0][0].Edit != "recite" || (*judged)[0][0].NewText == "" || (*judged)[0][0].NewEvidence == nil || (*judged)[0][0].NewEvidence.Paper == "" {
		t.Fatalf("the recredit must be re-judged as a re-citation with its new text: %+v", *judged)
	}
	p := got.Parts[0]
	want := "Alder commits transactions in a single round trip {cite:1}. Alder piggybacks votes on replication messages {cite:0}."
	if p.Markdown != want {
		t.Fatalf("markdown = %q\nwant %q", p.Markdown, want)
	}
	if len(p.References) != 2 || p.References[1].SourceIndex != 1 || p.References[1].Quote != alderRoundTrip {
		t.Fatalf("references = %+v", p.References)
	}
	if o.recredited != 1 || o.removed != 0 || o.rewritten != 0 {
		t.Fatalf("outcome = %+v", o)
	}
	if !answerGrounds(mustJSON(got), recreditSources(), nil) {
		t.Fatal("the re-credited answer must verify")
	}
}

// A claim that names no paper keeps its wording; the marker is swapped in
// place.
func TestRecreditKeepsUnnamedClaimWording(t *testing.T) {
	fakeRecreditPass(t,
		[]verdictReply{{ID: 0, Verdict: "unsupported"}, {ID: 1, Verdict: "supported"}},
		[]recreditReply{{ID: 0, Quote: alderRoundTrip}})
	fakeSecondJudge(t, nil, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "One design commits in a single round trip {cite:0}. Alder piggybacks votes on replication messages {cite:1}.",
		References: []AnswerReference{
			{SourceIndex: 3, Quote: birchStores},
			{SourceIndex: 1, Quote: alderVotes},
		},
	}}}
	got, o := runRecredit(t, answer)
	want := "One design commits in a single round trip {cite:1}. Alder piggybacks votes on replication messages {cite:0}."
	if got.Parts[0].Markdown != want || o.recredited != 1 {
		t.Fatalf("markdown = %q (outcome %+v)\nwant %q", got.Parts[0].Markdown, o, want)
	}
}

// A recredit that would leave the claim crediting its old subject, or that
// is not in any shown passage, is turned down; the claim then goes as
// before.
func TestRecreditTurnedDown(t *testing.T) {
	answer := func() *CitedAnswer {
		return &CitedAnswer{Parts: []AnswerPart{{
			Markdown: "- **Birch:** Commits transactions in a single round trip {cite:0}.\n- **Alder:** Piggybacks votes on replication messages {cite:1}.",
			References: []AnswerReference{
				{SourceIndex: 3, Quote: birchStores},
				{SourceIndex: 1, Quote: alderVotes},
			},
		}}}
	}
	for name, tc := range map[string]struct {
		r      recreditReply
		reason string
	}{
		// Unreworded, the lead-in still credits Birch.
		"subject": {recreditReply{ID: 0, Quote: alderRoundTrip}, rejectRecreditSubject},
		// Not copied from any passage shown.
		"unverified": {recreditReply{ID: 0, Quote: "Alder commits every transaction in exactly one round trip", Corrected: "Alder commits in one round trip."}, rejectRecreditUnverified},
		// Its own quote's source.
		"same": {recreditReply{ID: 0, Quote: birchStores, Corrected: "Birch stores its log on persistent memory."}, rejectRecreditSame},
	} {
		t.Run(name, func(t *testing.T) {
			fakeRecreditPass(t, []verdictReply{{ID: 0, Verdict: "contradicted"}, {ID: 1, Verdict: "supported"}}, []recreditReply{tc.r})
			fakeJudge(t, removeLastMentions, nil)
			got, o := runRecredit(t, answer())
			if o.correctionsRejected[tc.reason] != 1 || o.recredited != 0 || o.removed != 1 {
				t.Fatalf("outcome = %+v", o)
			}
			if got.Parts[0].Markdown != "- **Alder:** Piggybacks votes on replication messages {cite:0}." {
				t.Fatalf("markdown = %q", got.Parts[0].Markdown)
			}
		})
	}
}

// A claim stated only in another paper's related work is re-cited to it
// as that paper's account ("Birch notes that Fir …"), never as a fact
// about the work it describes.
func TestRecreditToRelatedWorkIsReported(t *testing.T) {
	answer := func() *CitedAnswer {
		return &CitedAnswer{Parts: []AnswerPart{{
			Markdown: "Fir orders transactions with synchronized clocks {cite:0}. Birch notes that Alder commits in one round trip {cite:1}.",
			References: []AnswerReference{
				{SourceIndex: 3, Quote: birchStores},
				{SourceIndex: 4, Quote: birchOnAlder},
			},
		}}}
	}
	fakeRecreditPass(t,
		[]verdictReply{{ID: 0, Verdict: "unsupported"}, {ID: 1, Verdict: "supported"}},
		[]recreditReply{{ID: 0, Quote: birchOnFir}})
	fakeSecondJudge(t, nil, nil)
	_, o := runRecredit(t, answer())
	if o.correctionsRejected[rejectRecreditSubject] != 1 || o.reported != 0 {
		t.Fatalf("an unreworded claim must not be re-cited to related work: %+v", o)
	}

	fakeRecreditPass(t,
		[]verdictReply{{ID: 0, Verdict: "unsupported"}, {ID: 1, Verdict: "supported"}},
		[]recreditReply{{ID: 0, Quote: birchOnFir, Corrected: "Birch notes that Fir relies on synchronized clocks to order transactions."}})
	fakeSecondJudge(t, nil, nil)
	got, o := runRecredit(t, answer())
	want := "Birch notes that Fir relies on synchronized clocks to order transactions {cite:1}. Birch notes that Alder commits in one round trip {cite:0}."
	if got.Parts[0].Markdown != want || o.reported != 1 || o.recredited != 0 {
		t.Fatalf("markdown = %q (outcome %+v)\nwant %q", got.Parts[0].Markdown, o, want)
	}
}

// A table row that nothing cited supports keeps its place: its cited cells
// say so instead of the row going, and no cell is left empty.
func TestTableRowFilledInsteadOfRemoved(t *testing.T) {
	fakeRecreditPass(t, []verdictReply{{ID: 0, Verdict: "unsupported"}, {ID: 1, Verdict: "supported"}}, nil)
	judged := fakeSecondJudge(t, nil, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "| System | Commit | Year |\n|---|---|---|\n| Birch | single round trip {cite:0} | 2024 |\n| Alder | piggybacked votes {cite:1} | 2023 |",
		References: []AnswerReference{
			{SourceIndex: 3, Quote: birchStores},
			{SourceIndex: 1, Quote: alderVotes},
		},
	}}}
	got, o := runRecredit(t, answer)
	want := "| System | Commit | Year |\n|---|---|---|\n| Birch | " + tableFiller + " | 2024 |\n| Alder | piggybacked votes {cite:0} | 2023 |"
	if got.Parts[0].Markdown != want {
		t.Fatalf("table = %q\nwant %q", got.Parts[0].Markdown, want)
	}
	if o.tableFilled != 1 || o.removed != 0 || len(*judged) != 1 || (*judged)[0][0].Edit != "fill" {
		t.Fatalf("outcome = %+v, judged %+v", o, *judged)
	}
}

// A table row is re-credited in place, its marker where it was.
func TestTableRowRecredited(t *testing.T) {
	fakeRecreditPass(t,
		[]verdictReply{{ID: 0, Verdict: "unsupported"}, {ID: 1, Verdict: "supported"}},
		[]recreditReply{{ID: 0, Quote: alderRoundTrip}})
	fakeSecondJudge(t, nil, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "| System | Commit |\n|---|---|\n| Alder | single round trip {cite:0} |\n| Alder | piggybacked votes {cite:1} |",
		References: []AnswerReference{
			{SourceIndex: 3, Quote: birchStores},
			{SourceIndex: 1, Quote: alderVotes},
		},
	}}}
	got, o := runRecredit(t, answer)
	want := "| System | Commit |\n|---|---|\n| Alder | single round trip {cite:1} |\n| Alder | piggybacked votes {cite:0} |"
	if got.Parts[0].Markdown != want || o.recredited != 1 {
		t.Fatalf("table = %q (outcome %+v)\nwant %q", got.Parts[0].Markdown, o, want)
	}
}

func TestFillTableCells(t *testing.T) {
	for _, tc := range []struct {
		row   string
		cites []int
		want  string
		ok    bool
	}{
		{"| A | x {cite:0} | y {cite:1} |", []int{0}, "| A | " + tableFiller + " | y {cite:1} |", true},
		{"| A | x {cite:0} | y {cite:1} |", []int{0, 1}, "| A | " + tableFiller + " | " + tableFiller + " |", true},
		// The first cell says what the row is about: never filled.
		{"| A {cite:0} | x |", []int{0}, "| A {cite:0} | x |", false},
		// A pipe inside inline code or escaped is no cell edge.
		{"| A | `a|b` {cite:0} | c \\| d |", []int{0}, "| A | " + tableFiller + " | c \\| d |", true},
		{"| A | x |", []int{0}, "| A | x |", false},
	} {
		got, ok := fillTableCells(tc.row, tc.cites)
		if got != tc.want || ok != tc.ok {
			t.Errorf("fillTableCells(%q, %v) = %q, %v; want %q, %v", tc.row, tc.cites, got, ok, tc.want, tc.ok)
		}
	}
}

// Bibliography and related-work text never credit the work it describes:
// a claim presenting another work (by authors and year) through only such
// a passage is a violation, unless it gives it as the citing paper's
// account or the work is the citing paper itself.
func TestProvenanceOtherWorkThroughRelatedWork(t *testing.T) {
	refs := []AnswerReference{{SourceIndex: 4, Quote: birchOnFir}, {SourceIndex: 1, Quote: alderVotes}}
	for _, tc := range []struct {
		markdown string
		want     string
	}{
		{"- **Noether et al. (2019), Fir:** Orders transactions with synchronized clocks {cite:0}.\n- **Alder:** Piggybacks votes {cite:1}.", provenanceOtherWork},
		{"Noether et al. (2019) order transactions with synchronized clocks {cite:0}. Alder piggybacks votes {cite:1}.", provenanceOtherWork},
		// Given as Birch's account.
		{"- **Noether et al. (2019), Fir:** Birch describes it as relying on synchronized clocks {cite:0}.\n- **Alder:** Piggybacks votes {cite:1}.", ""},
		// Birch's own authors: the passage is that paper's, not another work.
		{"- **Babbage et al. (2024):** Fir relies on synchronized clocks {cite:0}.\n- **Alder:** Piggybacks votes {cite:1}.", ""},
		// No work presented: background stays as it is.
		{"Clock-based ordering is one option {cite:0}. Alder piggybacks votes {cite:1}.", ""},
	} {
		sent := fakeRecreditPass(t, []verdictReply{{ID: 0, Verdict: "supported"}, {ID: 1, Verdict: "supported"}}, nil)
		fakeSecondJudge(t, func(judgeItem) bool { return false }, nil)
		runRecredit(t, &CitedAnswer{Parts: []AnswerPart{{Markdown: tc.markdown, References: refs}}})
		in := *sent
		got := ""
		if in[0].Provenance != "" {
			got = provenanceOtherWork
			if !strings.Contains(in[0].Provenance, "account") {
				got = in[0].Provenance
			}
		}
		if got != tc.want || in[1].Provenance != "" {
			t.Errorf("%q: provenance = %q / %q, want %q", tc.markdown, in[0].Provenance, in[1].Provenance, tc.want)
		}
	}
}

// A bare bibliography entry backs only that the citing paper cites the
// work; a claim saying more about it goes unless reworded so.
func TestProvenanceBibliographyEntryBacksOnlyCiting(t *testing.T) {
	x := buildPaperIndex(recreditSources(), nil)
	for text, want := range map[string]bool{
		"Birch cites Fir {cite:0}.": true,
		"Fir is also listed in another library paper's bibliography {cite:0}.": true,
		"Fir orders transactions with clocks {cite:0}.":                        false,
		"Birch lists Fir as ordering transactions with clocks {cite:0}.":       false,
	} {
		if got := isBibliographicClaim(x, text); got != want {
			t.Errorf("isBibliographicClaim(%q) = %v, want %v", text, got, want)
		}
	}
}
