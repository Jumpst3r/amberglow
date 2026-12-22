package conversation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func threePaperSources() []Source {
	return []Source{
		{DocID: "a", Description: "Spanner: Google's Globally Distributed Database", Text: "Spanner assigns commit timestamps."},
		{DocID: "b", Description: "Calvin: Fast Distributed Transactions", Text: "Calvin orders transactions first."},
		{DocID: "c", Description: "Bigtable: A Distributed Storage System for Structured Data", Text: "Bigtable stores sparse sorted maps."},
	}
}

func twoPaperBody(tldr string) *CitedAnswer {
	return &CitedAnswer{TLDR: tldr, Parts: []AnswerPart{
		{Markdown: "## Ordering\n\n**Timestamps.** Spanner assigns commit timestamps {cite:0}.", References: []AnswerReference{{SourceIndex: 1, Quote: "Spanner assigns commit timestamps."}}},
		{Markdown: "Calvin orders transactions first {cite:0}. More detail follows.", References: []AnswerReference{{SourceIndex: 2, Quote: "Calvin orders transactions first."}}},
	}}
}

func summaryKinds(c *summaryCheck, tldr string) string {
	return strings.Join(issueKinds(c.issues(tldr, true)), ",")
}

func TestSummaryMismatch(t *testing.T) {
	x := buildPaperIndex(threePaperSources(), nil)
	a := twoPaperBody("")
	c := newSummaryCheck("q", a, a, threePaperSources(), x)
	for tldr, want := range map[string]string{
		"Spanner and Calvin order transactions.":           "",
		"Spanner, Calvin and Bigtable order transactions.": "names",
		"Two papers order transactions.":                   "",
		"Three papers order transactions.":                 "count",
		"All 3 works order transactions.":                  "count",
		"One paper uses clocks; the other orders first.":   "",
		"The two papers differ.":                           "",
		"Two of the papers use clocks.":                    "",
		"Both approaches order transactions in 2 phases.":  "",
		"Five distributed database papers are compared.":   "count",
		"The one paper shows it.":                          "count",
		// The body has two sentences: a summary that only repeats one
		// of them is no summary.
		"Spanner assigns commit timestamps.": "copy",
	} {
		if got := summaryKinds(c, tldr); got != want {
			t.Errorf("%q: mismatch %q, want %q", tldr, got, want)
		}
	}
	// A paper the question names is its topic, not a paper the body lost.
	c = newSummaryCheck("What does Bigtable store?", a, a, threePaperSources(), x)
	if got := summaryKinds(c, "Unlike Bigtable, Spanner and Calvin order transactions."); got != "" {
		t.Errorf("a paper the question names: %q", got)
	}
}

// summaryListSources are six papers with short names and one author each.
func summaryListSources() []Source {
	names := []string{"Alpha", "Bravo", "Charlie", "Delta", "Echo", "Foxtrot"}
	var out []Source
	for i, n := range names {
		out = append(out, Source{
			DocID:       strings.ToLower(n),
			Description: n + ": A Synthetic System Number " + fmt.Sprint(i+1),
			Authors:     "Ann Author" + n,
			Text:        n + " does thing " + fmt.Sprint(i+1) + ".",
		})
	}
	return out
}

// summaryListBody is a list answer with one bullet per named paper, each citing
// that paper's passage.
func summaryListBody(tldr string, papers ...string) *CitedAnswer {
	idx := map[string]int{"Alpha": 1, "Bravo": 2, "Charlie": 3, "Delta": 4, "Echo": 5, "Foxtrot": 6}
	var md []string
	var refs []AnswerReference
	for i, p := range papers {
		md = append(md, fmt.Sprintf("- **%s:** It does thing number %d with a dedicated mechanism {cite:%d}.", p, idx[p], i))
		refs = append(refs, AnswerReference{SourceIndex: idx[p], Quote: fmt.Sprintf("%s does thing %d.", p, idx[p])})
	}
	return &CitedAnswer{TLDR: tldr, Parts: []AnswerPart{{Markdown: strings.Join(md, "\n"), References: refs}}}
}

func runSummary(t *testing.T, question string, before, after *CitedAnswer) (string, summaryOutcome) {
	t.Helper()
	x := buildPaperIndex(summaryListSources(), nil)
	return checkSummary(context.Background(), question, before, after, summaryListSources(), x)
}

// A removed paper's name goes from a list of names in the summary, in code.
func TestSummaryDropsRemovedNameFromList(t *testing.T) {
	noSummaryCall(t)
	before := summaryListBody("Alpha, Bravo, Charlie and Delta attack the scheme.", "Alpha", "Bravo", "Charlie", "Delta")
	after := summaryListBody(before.TLDR, "Alpha", "Bravo", "Delta")
	got, o := runSummary(t, "Which papers attack the scheme?", before, after)
	if o.status != summaryFixed || got != "Alpha, Bravo and Delta attack the scheme." {
		t.Fatalf("tldr = %q (%+v)", got, o)
	}
	if strings.Join(o.kinds, ",") != "names" {
		t.Fatalf("kinds = %v", o.kinds)
	}
	// The serial comma is kept, and two names left read "A and B".
	after = summaryListBody("", "Alpha", "Delta")
	got, o = runSummary(t, "q", summaryListBody("Alpha, Bravo, and Delta attack it.", "Alpha", "Bravo", "Delta"), withTLDR(after, "Alpha, Bravo, and Delta attack it."))
	if o.status != summaryFixed || got != "Alpha and Delta attack it." {
		t.Fatalf("tldr = %q (%+v)", got, o)
	}
}

func withTLDR(a *CitedAnswer, tldr string) *CitedAnswer {
	b := cloneAnswer(a)
	b.TLDR = tldr
	return b
}

// A count the body before the edits bore out is corrected to the final
// body's: of all its papers, or of all but those the summary names apart.
func TestSummaryCorrectsStaleCount(t *testing.T) {
	noSummaryCall(t)
	tldr := "Four papers attack the scheme. Echo and Foxtrot only analyse it."
	before := summaryListBody(tldr, "Alpha", "Bravo", "Charlie", "Delta", "Echo", "Foxtrot")
	after := summaryListBody(tldr, "Alpha", "Bravo", "Delta", "Echo", "Foxtrot")
	got, o := runSummary(t, "Which papers attack the scheme?", before, after)
	if o.status != summaryFixed || got != "Three papers attack the scheme. Echo and Foxtrot only analyse it." {
		t.Fatalf("tldr = %q (%+v)", got, o)
	}
	if strings.Join(o.kinds, ",") != "count" {
		t.Fatalf("kinds = %v", o.kinds)
	}
	// "five attacks": a list's items, counted as a whole.
	tldr = "The library describes 5 attacks on the scheme."
	got, o = runSummary(t, "q", summaryListBody(tldr, "Alpha", "Bravo", "Charlie", "Delta", "Echo"), summaryListBody(tldr, "Alpha", "Bravo", "Charlie", "Echo"))
	if o.status != summaryFixed || got != "The library describes 4 attacks on the scheme." {
		t.Fatalf("tldr = %q (%+v)", got, o)
	}
	// A count the edits did not touch stays.
	tldr = "Two papers attack the scheme."
	got, o = runSummary(t, "q", summaryListBody(tldr, "Alpha", "Bravo", "Charlie", "Delta"), summaryListBody(tldr, "Alpha", "Bravo", "Delta"))
	if o.status != summaryMatches || got != tldr {
		t.Fatalf("tldr = %q (%+v)", got, o)
	}
}

// Down to one, the sentence would no longer agree: the rewrite is asked.
func TestSummaryCountToOneIsRewritten(t *testing.T) {
	calls := fakeSummary(t, "Alpha attacks the scheme.", nil)
	tldr := "Two papers attack the scheme."
	got, o := runSummary(t, "q", summaryListBody(tldr, "Alpha", "Bravo"), summaryListBody(tldr, "Alpha"))
	if o.status != summaryRewritten || got != "Alpha attacks the scheme." || len(*calls) != 1 {
		t.Fatalf("tldr = %q (%+v)", got, o)
	}
}

// A sentence of the summary about text the edits removed goes when another
// sentence is left.
func TestSummaryDropsSentenceAboutRemovedText(t *testing.T) {
	noSummaryCall(t)
	before := summaryListBody("", "Alpha", "Bravo", "Charlie")
	before.Parts[0].Markdown = strings.Replace(before.Parts[0].Markdown,
		"- **Charlie:** It does thing number 3 with a dedicated mechanism {cite:2}.",
		"- **Charlie:** It is only mentioned in a bibliography, without a description of its method {cite:2}.", 1)
	after := summaryListBody("", "Alpha", "Bravo")
	tldr := "The papers attack the scheme with dedicated mechanisms. One further paper is only mentioned in a bibliography entry."
	before.TLDR, after.TLDR = tldr, tldr
	got, o := runSummary(t, "q", before, after)
	if o.status != summaryFixed || got != "The papers attack the scheme with dedicated mechanisms." {
		t.Fatalf("tldr = %q (%+v)", got, o)
	}
	if strings.Join(o.kinds, ",") != "removed" {
		t.Fatalf("kinds = %v", o.kinds)
	}
}

// When neither a fix nor the rewrite works, a list answer is summed up from
// its list, never by copying a body sentence.
func TestSummaryListFallback(t *testing.T) {
	fakeSummary(t, "", errors.New("down"))
	tldr := "Bravo and Charlie attack the scheme."
	got, o := runSummary(t, "q", summaryListBody(tldr, "Alpha", "Bravo", "Charlie"), summaryListBody(tldr, "Alpha", "Bravo"))
	if o.status != summaryFallback || got != "The answer covers two papers: Alpha and Bravo." {
		t.Fatalf("tldr = %q (%+v)", got, o)
	}
	// A rewrite that copies a body sentence is refused too.
	fakeSummary(t, "It does thing number 1 with a dedicated mechanism.", nil)
	got, o = runSummary(t, "q", summaryListBody(tldr, "Alpha", "Bravo", "Charlie"), summaryListBody(tldr, "Alpha", "Bravo"))
	if o.status != summaryFallback || got != "The answer covers two papers: Alpha and Bravo." {
		t.Fatalf("copying rewrite: tldr = %q (%+v)", got, o)
	}
}

// A table of papers is a list too: its header row is no item.
func TestSummaryTableFallback(t *testing.T) {
	fakeSummary(t, "", errors.New("down"))
	table := func(rows ...string) *CitedAnswer {
		idx := map[string]int{"Alpha": 1, "Bravo": 2, "Charlie": 3}
		md := []string{"| Paper | What it does |", "|---|---|"}
		var refs []AnswerReference
		for i, r := range rows {
			md = append(md, fmt.Sprintf("| **%s** | It does thing number %d for the scheme {cite:%d} |", r, idx[r], i))
			refs = append(refs, AnswerReference{SourceIndex: idx[r], Quote: fmt.Sprintf("%s does thing %d.", r, idx[r])})
		}
		return &CitedAnswer{TLDR: "Charlie leads the list.", Parts: []AnswerPart{{Markdown: strings.Join(md, "\n"), References: refs}}}
	}
	got, o := runSummary(t, "q", table("Alpha", "Bravo", "Charlie"), table("Alpha", "Bravo"))
	if o.status != summaryFallback || got != "The answer covers two papers: Alpha and Bravo." {
		t.Fatalf("tldr = %q (%+v)", got, o)
	}
}

// Any other answer keeps the sentences of its summary that match, or, with
// none, has no summary.
func TestSummaryProseFallback(t *testing.T) {
	x := buildPaperIndex(threePaperSources(), nil)
	for name, tc := range map[string]struct {
		tldr, want, status string
	}{
		"partly":  {"Spanner and Calvin order transactions differently. Bigtable stores maps.", "Spanner and Calvin order transactions differently.", summaryFallback},
		"nothing": {"Bigtable orders transactions.", "", summaryDropped},
	} {
		t.Run(name, func(t *testing.T) {
			for reply, err := range map[string]error{"": errors.New("down"), "Bigtable stores maps.": nil, "## Summary": nil} {
				fakeSummary(t, reply, err)
				a := twoPaperBody(tc.tldr)
				got, o := checkSummary(context.Background(), "q", a, a, threePaperSources(), x)
				if o.status != tc.status || got != tc.want {
					t.Fatalf("reply %q: tldr = %q (%+v), want %q", reply, got, o, tc.want)
				}
			}
		})
	}
}

func TestSummaryCheckRewritesOnMismatch(t *testing.T) {
	calls := fakeSummary(t, "Spanner and Calvin order transactions {cite:0}.", nil)
	x := buildPaperIndex(threePaperSources(), nil)
	a := twoPaperBody("Three papers, including Bigtable, order transactions.")
	got, o := checkSummary(context.Background(), "q", a, a, threePaperSources(), x)
	if o.status != summaryRewritten || got != "Spanner and Calvin order transactions." {
		t.Fatalf("tldr = %q (%+v)", got, o)
	}
	if len(*calls) != 1 || strings.Join(o.kinds, ",") != "names,count" {
		t.Fatalf("calls = %d, kinds = %v", len(*calls), o.kinds)
	}
}

func TestSummaryCheckLeavesMatchingSummary(t *testing.T) {
	noSummaryCall(t)
	x := buildPaperIndex(threePaperSources(), nil)
	a := twoPaperBody("Two papers order transactions.")
	if got, o := checkSummary(context.Background(), "q", a, a, threePaperSources(), x); o.status != summaryMatches || got != "Two papers order transactions." {
		t.Fatalf("tldr = %q (%+v)", got, o)
	}
	t.Setenv("SUMMARY_CHECK", "off")
	b := twoPaperBody("Bigtable.")
	if _, o := checkSummary(context.Background(), "q", b, b, threePaperSources(), x); o.status != summarySkipped {
		t.Fatalf("SUMMARY_CHECK=off: %s", o.status)
	}
}

func TestDropFromList(t *testing.T) {
	x := buildPaperIndex(summaryListSources(), nil)
	drop := map[int]bool{x.byDoc["bravo"]: true}
	for in, want := range map[string]string{
		"Alpha, Bravo and Charlie differ.":                    "Alpha and Charlie differ.",
		"Alpha, Bravo, Charlie, and Delta differ.":            "Alpha, Charlie, and Delta differ.",
		"Alpha (2020), Bravo (2021) or Charlie (2022) works.": "Alpha (2020) or Charlie (2022) works.",
		"AuthorAlpha et al., Bravo and Charlie are compared.": "AuthorAlpha et al. and Charlie are compared.",
		"Alpha and Bravo differ.":                             "", // one name left
		"Bravo differs from Alpha and Charlie.":               "", // not in the list
	} {
		got, ok := x.dropFromList(in, drop)
		if want == "" {
			if ok {
				t.Errorf("%q: dropped to %q", in, got)
			}
			continue
		}
		if !ok || got != want {
			t.Errorf("%q: %q (%v), want %q", in, got, ok, want)
		}
	}
}

// A sentence that leans on the one before it is made to stand on its own,
// or reported as not, when that one is left out.
func TestDetachSentence(t *testing.T) {
	const fivePapers = "Five retrieved papers are listed as 2026 publications."
	for _, c := range []struct {
		s, prev, want string
		ok            bool
	}{
		{"They cover storage, scheduling and replication.", fivePapers, "The retrieved papers cover storage, scheduling and replication.", true},
		{"They also cover storage.", fivePapers, "The retrieved papers also cover storage.", true},
		{"These papers cover storage.", "Nothing to go by here.", "The papers cover storage.", true},
		{"This mechanism protects the log.", "Nothing to go by here.", "The mechanism protects the log.", true},
		{"These cover storage.", "All three attacks need physical access.", "The attacks cover storage.", true},
		{"Both attack the scheme.", "Two recent papers appeared this year.", "The recent papers attack the scheme.", true},
		{"This shows a gap.", "One empirical study measured the cost.", "The empirical study shows a gap.", true},
		{"Two of them attack the scheme.", fivePapers, "Two of the retrieved papers attack the scheme.", true},
		{"However, the scheme holds.", fivePapers, "The scheme holds.", true},
		{"However, they cover storage.", fivePapers, "The retrieved papers cover storage.", true},
		{"Spanner orders writes.", fivePapers, "Spanner orders writes.", true},
		{"Such attacks need physical access.", fivePapers, "", false},
		{"Their method is fast.", fivePapers, "", false},
		{"The latter is faster.", fivePapers, "", false},
		{"They cover storage.", "Researchers found three attacks.", "", false},
		{"They cover storage.", "The answer lists five papers.", "", false},
		{"It covers storage.", fivePapers, "", false},
	} {
		got, ok := detachSentence(c.s, c.prev)
		if ok != c.ok || ok && got != c.want {
			t.Errorf("detachSentence(%q, %q) = %q, %v; want %q, %v", c.s, c.prev, got, ok, c.want, c.ok)
		}
	}
}

// q05's shape: the summary's first sentence restates removed text and the
// next one points back at it ("They …"). Dropping the first must not leave
// the second dangling: it takes the first one's subject, or goes too while
// something else remains, or the summary is built again.
func TestSummaryRemovedSentenceLeavesNoDanglingAnaphor(t *testing.T) {
	bodies := func(tldr string) (*CitedAnswer, *CitedAnswer) {
		before := summaryListBody(tldr, "Alpha", "Bravo", "Charlie")
		before.Parts[0].Markdown = strings.Replace(before.Parts[0].Markdown,
			"- **Charlie:** It does thing number 3 with a dedicated mechanism {cite:2}.",
			"- **Charlie:** It is only mentioned in a bibliography, without a description of its method {cite:2}.", 1)
		return before, summaryListBody(tldr, "Alpha", "Bravo")
	}
	noSummaryCall(t)
	before, after := bodies("Several cited papers are only mentioned in a bibliography entry. They attack the scheme with dedicated mechanisms.")
	got, o := runSummary(t, "q", before, after)
	if o.status != summaryFixed || got != "The cited papers attack the scheme with dedicated mechanisms." {
		t.Fatalf("replaced: tldr = %q (%+v)", got, o)
	}
	before, after = bodies("Alpha and Bravo attack the scheme. Several cited papers are only mentioned in a bibliography entry. Their titles are listed without details.")
	got, o = runSummary(t, "q", before, after)
	if o.status != summaryFixed || got != "Alpha and Bravo attack the scheme." {
		t.Fatalf("dropped too: tldr = %q (%+v)", got, o)
	}
	fakeSummary(t, "", errors.New("down"))
	before, after = bodies("Several cited papers are only mentioned in a bibliography entry. Their titles are listed without details.")
	got, o = runSummary(t, "q", before, after)
	if o.status != summaryFallback || got != "The answer covers two papers: Alpha and Bravo." {
		t.Fatalf("nothing left: tldr = %q (%+v)", got, o)
	}
}
