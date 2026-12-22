package conversation

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// Quotes from three generic systems papers, one per topic.
const (
	quoteElection  = "Each server waits for a randomized election timeout before it starts an election and asks the others for votes."
	quoteReplicate = "The leader appends the command to its log and replicates the entry to every follower before applying it."
	quoteSnapshot  = "Servers take snapshots of their state to compact the log and discard the entries the snapshot covers."
	quoteOptimizer = "The optimizer rewrites nested subqueries into joins and chooses a join order with dynamic programming."
	quoteVacuum    = "A background vacuum process reclaims the space of tuples deleted by committed transactions."
	quoteRegisters = "Linear-scan register allocation assigns registers in a single pass over live intervals sorted by start point."
)

func placed(t *testing.T, md string, quotes ...string) (*CitedAnswer, *CitedAnswer, placementOutcome) {
	t.Helper()
	var refs []AnswerReference
	for i, q := range quotes {
		refs = append(refs, AnswerReference{SourceIndex: i + 1, Quote: q})
	}
	in := &CitedAnswer{Parts: []AnswerPart{{Markdown: md, References: refs}}}
	out, o := placeCitations(in, nil, nil)
	if in.Parts[0].Markdown != md {
		t.Fatal("placement modified its input")
	}
	return in, out, o
}

// quotesOn lists the quotes the markers of the sentence holding needle
// point at.
func quotesOn(p AnswerPart, needle string) []string {
	for _, l := range splitAnswerLines(p.Markdown) {
		for _, s := range l.segs {
			if strings.Contains(s.text, needle) {
				var qs []string
				for _, n := range citedIndices(s.text, len(p.References)) {
					qs = append(qs, p.References[n].Quote)
				}
				sort.Strings(qs)
				return qs
			}
		}
	}
	return nil
}

func wantQuotes(t *testing.T, p AnswerPart, needle string, want ...string) {
	t.Helper()
	sort.Strings(want)
	got := quotesOn(p, needle)
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("sentence %q cites %q\nwant %q\nmarkdown: %s", needle, got, want, p.Markdown)
	}
}

// checkNumbering: every marker in range, the references the same set as
// before, numbered in the order their markers first appear.
func checkNumbering(t *testing.T, in, out AnswerPart) {
	t.Helper()
	if len(in.References) != len(out.References) {
		t.Fatalf("references %d → %d", len(in.References), len(out.References))
	}
	a, b := map[string]int{}, map[string]int{}
	for _, r := range in.References {
		a[r.Quote]++
	}
	for _, r := range out.References {
		b[r.Quote]++
	}
	for q, n := range a {
		if b[q] != n {
			t.Fatalf("reference %q lost", q)
		}
	}
	next := 0
	for _, n := range citedIndices(out.Markdown, 1<<20) {
		if n >= len(out.References) {
			t.Fatalf("marker {cite:%d} out of range", n)
		}
		if n > next {
			t.Fatalf("markers out of order in %q", out.Markdown)
		}
		if n == next {
			next++
		}
	}
}

func checkIdempotent(t *testing.T, out *CitedAnswer) {
	t.Helper()
	again, o := placeCitations(out, nil, nil)
	if again != out || o.changed() {
		t.Fatalf("second pass changed the answer: %+v\n%s", o, again.Parts[0].Markdown)
	}
}

func TestPlacementSpreadsStackedMarkers(t *testing.T) {
	md := "Raft servers wait for a randomized election timeout and then ask the others for votes. " +
		"The leader appends each command to its log and replicates the entry to every follower. " +
		"Snapshots compact the log by discarding the entries they cover. " +
		"Together these mechanisms keep the cluster consistent. {cite:0} {cite:1} {cite:2}"
	in, out, o := placed(t, md, quoteElection, quoteReplicate, quoteSnapshot)
	p := out.Parts[0]
	wantQuotes(t, p, "randomized election timeout", quoteElection)
	wantQuotes(t, p, "replicates the entry", quoteReplicate)
	wantQuotes(t, p, "Snapshots compact", quoteSnapshot)
	wantQuotes(t, p, "Together these")
	if o.moved != 3 || o.placed != 0 {
		t.Errorf("outcome = %+v", o)
	}
	checkNumbering(t, in.Parts[0], p)
	checkIdempotent(t, out)
}

func TestPlacementGivesUnmarkedReferencesTheirSentence(t *testing.T) {
	// The model marked one quote and listed three: the other two would be
	// shown stacked at the end of the part.
	md := "Raft servers wait for a randomized election timeout and then ask the others for votes. {cite:0} " +
		"The leader appends each command to its log and replicates the entry to every follower. " +
		"Snapshots compact the log by discarding the entries they cover."
	in, out, o := placed(t, md, quoteElection, quoteSnapshot, quoteReplicate)
	p := out.Parts[0]
	wantQuotes(t, p, "randomized election timeout", quoteElection)
	wantQuotes(t, p, "replicates the entry", quoteReplicate)
	wantQuotes(t, p, "Snapshots compact", quoteSnapshot)
	if o.placed != 2 || o.left != 0 {
		t.Errorf("outcome = %+v", o)
	}
	checkNumbering(t, in.Parts[0], p)
	checkIdempotent(t, out)
}

func TestPlacementMovesQuoteToTheBulletItSupports(t *testing.T) {
	// The first bullet keeps its own quote and hands over the second one,
	// which is about the other system.
	md := "- **Postgres** reclaims the space of deleted tuples with a background vacuum process. {cite:0} {cite:1}\n" +
		"- **The query planner** rewrites nested subqueries into joins and picks a join order by dynamic programming. {cite:2}"
	in, out, o := placed(t, md, quoteVacuum, quoteOptimizer, "The planner estimates the cost of each candidate plan from table statistics.")
	p := out.Parts[0]
	wantQuotes(t, p, "background vacuum", quoteVacuum)
	wantQuotes(t, p, "nested subqueries", quoteOptimizer, "The planner estimates the cost of each candidate plan from table statistics.")
	if o.moved != 1 {
		t.Errorf("outcome = %+v", o)
	}
	checkNumbering(t, in.Parts[0], p)
	checkIdempotent(t, out)
}

func TestPlacementLeavesAmbiguousMarkers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		md     string
		quotes []string
	}{{
		// The quote fits both sentences about as well.
		name:   "two sentences fit",
		md:     "The leader replicates each log entry to every follower. Every follower appends the replicated entry to its own log. {cite:0}",
		quotes: []string{quoteReplicate},
	}, {
		// The marker vouches for the sentence before it already: moving it
		// there would leave its own sentence bare.
		name:   "earlier sentence in its span",
		md:     "The leader appends each command to its log and replicates the entry to every follower. Followers acknowledge once the write is durable. {cite:0}",
		quotes: []string{quoteReplicate},
	}, {
		// No sentence clearly matches the unmarked quote.
		name:   "unmarked quote matches nothing",
		md:     "Raft servers wait for a randomized election timeout before asking for votes. {cite:0}",
		quotes: []string{quoteElection, quoteRegisters},
	}, {
		// An unmarked quote that fits two bullets equally well.
		name:   "unmarked quote fits two bullets",
		md:     "- Postgres runs a background vacuum process for deleted tuples. {cite:0}\n- Its fork also runs a background vacuum process for deleted tuples. {cite:1}",
		quotes: []string{"Postgres vacuums tables.", "The fork vacuums tables too.", quoteVacuum},
	}} {
		t.Run(tc.name, func(t *testing.T) {
			in, out, o := placed(t, tc.md, tc.quotes...)
			if out != in || o.changed() {
				t.Fatalf("changed (%+v):\n%s", o, out.Parts[0].Markdown)
			}
		})
	}
}

func TestPlacementNeverEntersCodeTablesOrMath(t *testing.T) {
	for _, tc := range []struct {
		name, md string
	}{{
		name: "fenced code",
		md: "The allocator is described below. {cite:0}\n\n```\n" +
			"linear-scan register allocation assigns registers in a single pass over live intervals sorted by start point\n```",
	}, {
		name: "table row",
		md: "Register allocators differ in cost. {cite:0}\n\n| Allocator | Method |\n|---|---|\n" +
			"| Linear scan | assigns registers in a single pass over live intervals sorted by start point |",
	}, {
		name: "display math",
		md: "The allocator is described below. {cite:0}\n\n$$\n" +
			"linear scan register allocation assigns registers single pass live intervals sorted start point\n$$",
	}, {
		name: "heading",
		md:   "## Linear-scan register allocation assigns registers in a single pass over live intervals\n\nThe allocator is described here. {cite:0}",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			in, out, o := placed(t, tc.md, "The allocator is fast.", quoteRegisters)
			if out != in || o.changed() {
				t.Fatalf("changed (%+v):\n%s", o, out.Parts[0].Markdown)
			}
			if o.left != 1 {
				t.Errorf("left = %d, want the unmarked quote counted", o.left)
			}
		})
	}
}

func TestPlacementStaysUnderItsHeading(t *testing.T) {
	md := "## Consensus\n\nRaft servers wait for a randomized election timeout before asking for votes. {cite:0} {cite:1}\n\n" +
		"## Storage\n\nA background vacuum process reclaims the space of deleted tuples."
	in, out, o := placed(t, md, quoteElection, quoteVacuum)
	if out != in || o.moved != 0 {
		t.Fatalf("moved across a heading (%+v):\n%s", o, out.Parts[0].Markdown)
	}
	// The other section is out of scope, so nothing was refused either.
	if o.left != 0 {
		t.Errorf("left = %d", o.left)
	}
}

func TestPlacementRepeatsMarkerOnTrailingClaim(t *testing.T) {
	// The quote supports the sentence after its marker too, which no
	// marker vouches for.
	md := "The optimizer rewrites nested subqueries into joins. {cite:0} It chooses the join order with dynamic programming over candidate plans."
	in, out, o := placed(t, md, quoteOptimizer)
	p := out.Parts[0]
	wantQuotes(t, p, "rewrites nested", quoteOptimizer)
	wantQuotes(t, p, "dynamic programming", quoteOptimizer)
	if o.added != 1 {
		t.Errorf("outcome = %+v", o)
	}
	checkNumbering(t, in.Parts[0], p)
	checkIdempotent(t, out)
}

func TestPlacementCountsUnmarkedClaims(t *testing.T) {
	md := "Raft servers wait for a randomized election timeout before asking for votes. {cite:0}\n\n" +
		"Compilers translate source programs into machine code for a target processor."
	_, _, o := placed(t, md, quoteElection)
	if o.unmarked != 1 || o.uncovered != 1 {
		t.Errorf("outcome = %+v", o)
	}
}

func TestPlacementInFinalizeAndSwitch(t *testing.T) {
	t.Setenv("ATTRIBUTION_CHECK", "off")
	t.Setenv("PROVENANCE_CHECK", "off")
	t.Setenv("SUMMARY_CHECK", "off")
	md := "Raft servers wait for a randomized election timeout and then ask the others for votes. " +
		"Snapshots compact the log by discarding the entries they cover. {cite:0} {cite:1}"
	answer := func() *CitedAnswer {
		return &CitedAnswer{Parts: []AnswerPart{{Markdown: md, References: []AnswerReference{
			{SourceIndex: 1, Quote: quoteElection}, {SourceIndex: 2, Quote: quoteSnapshot},
		}}}}
	}
	got := finalizeAnswer(context.Background(), "q", answer(), nil, map[string]db.DocumentOverview{}, nil)
	wantQuotes(t, got.Parts[0], "randomized election", quoteElection)
	wantQuotes(t, got.Parts[0], "Snapshots compact", quoteSnapshot)

	t.Setenv("CITE_PLACEMENT", "off")
	in := answer()
	if got := finalizeAnswer(context.Background(), "q", in, nil, map[string]db.DocumentOverview{}, nil); got != in {
		t.Fatalf("placement ran with CITE_PLACEMENT=off:\n%s", got.Parts[0].Markdown)
	}
}

func TestPlacementPrefersSentenceNamingTheQuotedPaper(t *testing.T) {
	sources := []Source{
		{DocID: "a", Description: "Zebra: Log-Structured Storage for Replicated Logs", Authors: "Ann Smith"},
		{DocID: "b", Description: "Okapi: Snapshot Shipping for Replicated Logs", Authors: "Bo Jones"},
	}
	x := buildPaperIndex(sources, nil)
	// Both bullets say much the same; the unmarked quote is Okapi's.
	md := "- **Zebra** compacts the log with periodic snapshots of the state. {cite:0}\n" +
		"- **Okapi** compacts the log with periodic snapshots of the state. {cite:1}"
	in := &CitedAnswer{Parts: []AnswerPart{{Markdown: md, References: []AnswerReference{
		{SourceIndex: 1, Quote: "Zebra keeps its log on disk."},
		{SourceIndex: 2, Quote: "Okapi ships its log."},
		{SourceIndex: 2, Quote: quoteSnapshot},
	}}}}
	out, o := placeCitations(in, sources, x)
	if o.placed != 1 {
		t.Fatalf("outcome = %+v\n%s", o, out.Parts[0].Markdown)
	}
	wantQuotes(t, out.Parts[0], "**Okapi**", "Okapi ships its log.", quoteSnapshot)
}

func TestPlacementStem(t *testing.T) {
	for _, tc := range [][2]string{
		{"execution", "executed"}, {"stepping", "step"}, {"replicates", "replication"},
		{"recovery", "recovering"}, {"mappings", "mapping"}, {"verifies", "verify"},
	} {
		if a, b := placementStem(tc[0]), placementStem(tc[1]); a != b {
			t.Errorf("stem(%s) = %s, stem(%s) = %s", tc[0], a, tc[1], b)
		}
	}
	if placementStem("interrupt") == placementStem("interference") {
		t.Error("interrupt and interference meet")
	}
}

func deduped(t *testing.T, md string, quotes ...string) (*CitedAnswer, *CitedAnswer, int) {
	t.Helper()
	var refs []AnswerReference
	for i, q := range quotes {
		refs = append(refs, AnswerReference{SourceIndex: i + 1, Quote: q})
	}
	in := &CitedAnswer{Parts: []AnswerPart{{Markdown: md, References: refs}}}
	out, n := dedupeMarkers(in, nil, nil)
	if in.Parts[0].Markdown != md {
		t.Fatal("dedupe modified its input")
	}
	checkNumbering(t, in.Parts[0], out.Parts[0])
	return in, out, n
}

// The same marker twice in one sentence is kept once, at its end.
func TestDedupeWithinSentence(t *testing.T) {
	_, out, n := deduped(t, "The leader appends the command to its log {cite:0} and replicates the entry to every follower {cite:0}.", quoteReplicate)
	if n != 1 || out.Parts[0].Markdown != "The leader appends the command to its log and replicates the entry to every follower {cite:0}." {
		t.Fatalf("n = %d: %s", n, out.Parts[0].Markdown)
	}
}

// The same marker on two sentences in a row, the second without a marker of
// its own: kept on the second only, which vouches for both.
func TestDedupeConsecutiveKeepsCoveringMarker(t *testing.T) {
	md := "Each server waits for a randomized election timeout before an election {cite:0}. It then asks the others for votes {cite:0}."
	_, out, n := deduped(t, md, quoteElection)
	want := "Each server waits for a randomized election timeout before an election. It then asks the others for votes {cite:0}."
	if n != 1 || out.Parts[0].Markdown != want {
		t.Fatalf("n = %d: %s", n, out.Parts[0].Markdown)
	}
}

// When the later sentence keeps another marker whose quote fits it, the
// repeated marker stays on the sentence its quote fits best.
func TestDedupeConsecutiveKeepsBestFit(t *testing.T) {
	md := "- The leader appends the command to its log and replicates the entry to every follower {cite:0}. Servers then take snapshots of their state to compact the log {cite:0}{cite:1}."
	_, out, n := deduped(t, md, quoteReplicate, quoteSnapshot)
	if n != 1 {
		t.Fatalf("n = %d: %s", n, out.Parts[0].Markdown)
	}
	p := out.Parts[0]
	wantQuotes(t, p, "replicates the entry", quoteReplicate)
	wantQuotes(t, p, "take snapshots", quoteSnapshot)
}

// Not merged: sentences in different paragraphs or list items, table rows,
// and two sentences whose other markers' quotes do not fit them while the
// repeated one clearly fits both.
func TestDedupeLeavesDistinctPlaces(t *testing.T) {
	for _, md := range []string{
		"- The leader appends the command to its log {cite:0}.\n- It replicates the entry to every follower before applying it {cite:0}.",
		"The leader appends the command to its log {cite:0}.\n\nIt replicates the entry to every follower before applying it {cite:0}.",
		"| Leader | appends the command to its log {cite:0} |\n|---|---|\n| Follower | receives the replicated entry {cite:0} |",
		"The leader appends the command to its log and replicates the entry to every follower {cite:0}{cite:1}. Followers apply the replicated entry after the leader appends it to the log {cite:0}{cite:2}.",
	} {
		_, out, n := deduped(t, md, quoteReplicate, quoteOptimizer, quoteVacuum)
		if n != 0 || out.Parts[0].Markdown != md {
			t.Errorf("n = %d:\n%s\n→\n%s", n, md, out.Parts[0].Markdown)
		}
	}
}

// Merging can change which marker comes first: the references are
// renumbered by appearance, and none is lost.
func TestDedupeRenumbers(t *testing.T) {
	md := "Each server waits for a randomized election timeout {cite:1}. It asks the others for votes before an election {cite:1}{cite:0}."
	_, out, n := deduped(t, md, quoteVacuum, quoteElection)
	p := out.Parts[0]
	if n != 1 || !strings.HasPrefix(p.References[0].Quote, "Each server") {
		t.Fatalf("n = %d: %s %v", n, p.Markdown, p.References)
	}
}

// The integrity pass merges repeated markers after its edits and counts them.
func TestFinalizeDedupesMarkers(t *testing.T) {
	t.Setenv("ATTRIBUTION_CHECK", "off")
	t.Setenv("PROVENANCE_CHECK", "off")
	noSummaryCall(t)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown:   "Each server waits for a randomized election timeout before an election {cite:0}. It then asks the others for votes {cite:0}.",
		References: []AnswerReference{{SourceIndex: 1, Quote: quoteElection}},
	}}}
	got := finalizeAnswer(context.Background(), "q", answer, nil, map[string]db.DocumentOverview{}, nil)
	if strings.Count(got.Parts[0].Markdown, "{cite:0}") != 1 {
		t.Fatalf("markdown: %s", got.Parts[0].Markdown)
	}
}
