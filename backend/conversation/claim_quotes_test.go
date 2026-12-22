package conversation

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// A generic consensus paper's passage, sentence by sentence.
const (
	passElection = "Each server waits for a randomized election timeout before it starts an election."
	passMajority = "A candidate wins the election when a majority of servers grant it their votes."
	passAppend   = "The leader appends client commands to its log and replicates them to every follower."
	passReject   = "Followers reject entries whose term does not match the term at the previous index."
)

func consensusSource() Source {
	return Source{DocID: "consensus", Description: "Consensus Made Understandable", Page: 4, ChunkIndex: -1, Role: roleBody,
		Text: passElection + "\n" + passMajority + " " + passAppend + "  " + passReject}
}

// quotesAdded lists the quotes out has that in does not.
func quotesAdded(in, out *CitedAnswer) []string {
	var added []string
	for pi := range out.Parts {
		old := map[string]bool{}
		for _, r := range in.Parts[pi].References {
			old[r.Quote] = true
		}
		for _, r := range out.Parts[pi].References {
			if !old[r.Quote] {
				added = append(added, r.Quote)
			}
		}
	}
	return added
}

// A paragraph of three claims with one marker at its end: the two claims
// before it get the passage's sentences that state them, verbatim, with
// the passage's page, and the references are numbered as they appear.
func TestClaimQuotesGiveEachClaimItsQuote(t *testing.T) {
	md := "Servers start an election after a randomized timeout. " +
		"A candidate becomes leader once a majority of the servers vote for it. " +
		"The leader replicates the commands in its log to every follower {cite:0}."
	in := &CitedAnswer{Parts: []AnswerPart{{Markdown: md, References: []AnswerReference{{SourceIndex: 1, Quote: passAppend, Page: 4}}}}}
	sources := []Source{consensusSource()}
	out, o := quoteClaims(in, sources, buildPaperIndex(sources, nil))
	if in.Parts[0].Markdown != md || len(in.Parts[0].References) != 1 {
		t.Fatal("quoteClaims modified its input")
	}
	p := out.Parts[0]
	wantQuotes(t, p, "start an election", passElection)
	wantQuotes(t, p, "majority of the servers", passMajority)
	wantQuotes(t, p, "replicates the commands", passAppend)
	if o.candidates != 2 || o.quoted != 2 || o.rejected != 0 || o.other != 0 {
		t.Errorf("outcome = %+v", o)
	}
	for i, r := range p.References {
		if !QuoteFoundIn(r.Quote, sources[0].Text) || r.SourceIndex != 1 || r.Page != 4 {
			t.Errorf("reference %d = %+v", i, r)
		}
	}
	if !strings.HasPrefix(p.Markdown, "Servers start an election after a randomized timeout {cite:0}.") || !strings.Contains(p.Markdown, "follower {cite:2}.") {
		t.Errorf("markdown: %s", p.Markdown)
	}
}

// A claim the paragraph's quote already states, or that no sentence of the
// passage clearly matches, keeps no quote of its own; a sentence summing up
// takes none either.
func TestClaimQuotesLeaveSupportedAndUnmatchedClaims(t *testing.T) {
	md := "A candidate becomes leader once a majority of the servers grant it votes. " +
		"Membership changes go through a joint configuration of old and new members. " +
		"Taken together, the election keeps one leader per term with a majority of votes. " +
		"Leaders then replicate entries {cite:0}."
	in := &CitedAnswer{Parts: []AnswerPart{{Markdown: md, References: []AnswerReference{{SourceIndex: 1, Quote: passMajority}}}}}
	sources := []Source{consensusSource()}
	out, o := quoteClaims(in, sources, nil)
	if out != in {
		t.Fatalf("quotes added: %q\n%s", quotesAdded(in, out), out.Parts[0].Markdown)
	}
	if o.candidates != 2 || o.rejected != 2 || o.quoted != 0 {
		t.Errorf("outcome = %+v", o)
	}
}

func twoPaperSources() []Source {
	return []Source{
		{DocID: "spanner", Description: "Spanner: Google's Globally Distributed Database", Authors: "James C. Corbett", ChunkIndex: -1, Role: roleBody,
			Text: "Spanner assigns globally meaningful commit timestamps to transactions. " +
				"The TrueTime API exposes clock uncertainty to the database. " +
				"Calvin has replicas agree on the order of transactions before executing them."},
		{DocID: "calvin", Description: "Calvin: Fast Distributed Transactions for Partitioned Database Systems", Authors: "Alexander Thomson", ChunkIndex: -1, Role: roleBody,
			Text: "Calvin uses a deterministic locking protocol so that replicas agree on the order of transactions before executing them."},
		{DocID: "calvin", Description: "Calvin: Fast Distributed Transactions for Partitioned Database Systems", Authors: "Alexander Thomson", ChunkIndex: -1, Role: roleReferences,
			Text: "[12] Replicas agree on the order of transactions before executing them in deterministic database systems. In VLDB, 2012."},
	}
}

// A claim about a paper its paragraph does not cite takes the quote from
// that paper's own passage in the context, at the higher bar; never from a
// passage of the cited paper that only mentions it, nor from a bibliography.
func TestClaimQuotesFromAnotherPassageOfTheNamedPaper(t *testing.T) {
	sources := twoPaperSources()
	x := buildPaperIndex(sources, nil)
	md := "Spanner assigns commit timestamps with TrueTime {cite:0}. " +
		"Calvin instead has replicas agree on the order of transactions before executing them."
	in := &CitedAnswer{Parts: []AnswerPart{{Markdown: md, References: []AnswerReference{
		{SourceIndex: 1, Quote: "Spanner assigns globally meaningful commit timestamps to transactions."},
	}}}}
	out, o := quoteClaims(in, sources, x)
	added := quotesAdded(in, out)
	if len(added) != 1 || o.other != 1 {
		t.Fatalf("added %q, outcome %+v\n%s", added, o, out.Parts[0].Markdown)
	}
	refs := out.Parts[0].References
	if r := refs[len(refs)-1]; r.SourceIndex != 2 || !strings.HasPrefix(r.Quote, "Calvin uses a deterministic locking protocol") {
		t.Errorf("reference %+v", r)
	}
}

// A sentence that names no paper, in a block that names none, takes no
// quote from a passage its block does not cite: no telling whose claim it
// is.
func TestClaimQuotesNoOtherPassageForAnUnnamedPaper(t *testing.T) {
	sources := twoPaperSources()[:2]
	sources[0].Text = "The first system assigns globally meaningful commit timestamps to transactions."
	x := buildPaperIndex(sources, nil)
	md := "The first system assigns commit timestamps to transactions {cite:0}. " +
		"Replicas then use a deterministic locking protocol to agree on the order of transactions before executing them."
	in := &CitedAnswer{Parts: []AnswerPart{{Markdown: md, References: []AnswerReference{
		{SourceIndex: 1, Quote: sources[0].Text},
	}}}}
	if out, o := quoteClaims(in, sources, x); out != in {
		t.Fatalf("added %q, outcome %+v", quotesAdded(in, out), o)
	}
}

// A passage the block cites is preferred to another one that fits about as
// well.
func TestClaimQuotesPreferTheCitedPassage(t *testing.T) {
	calvin := func(text string) Source {
		return Source{DocID: "calvin", Description: "Calvin: Fast Distributed Transactions for Partitioned Database Systems", ChunkIndex: -1, Role: roleBody, Text: text}
	}
	sources := []Source{
		calvin("Calvin schedules transactions in batches. Replicas agree on the order of the transactions before executing any of them."),
		calvin("Calvin uses a deterministic locking protocol so that replicas agree on the order of transactions before executing them."),
	}
	x := buildPaperIndex(sources, nil)
	md := "Calvin schedules transactions in batches {cite:0}. Replicas agree on the order of transactions before executing them."
	in := &CitedAnswer{Parts: []AnswerPart{{Markdown: md, References: []AnswerReference{{SourceIndex: 1, Quote: "Calvin schedules transactions in batches."}}}}}
	out, o := quoteClaims(in, sources, x)
	wantQuotes(t, out.Parts[0], "Replicas agree", "Replicas agree on the order of the transactions before executing any of them.")
	if o.quoted != 1 || o.other != 0 {
		t.Errorf("outcome %+v", o)
	}
}

// A sentence naming a paper takes no quote from another paper's passage,
// even one its paragraph cites.
func TestClaimQuotesKeepTheNamedPaper(t *testing.T) {
	sources := twoPaperSources()[:1]
	sources = append(sources, Source{DocID: "calvin", Description: "Calvin: Fast Distributed Transactions for Partitioned Database Systems", ChunkIndex: -1, Role: roleBody,
		Text: "Calvin schedules transactions in batches."})
	x := buildPaperIndex(sources, nil)
	md := "Calvin has replicas agree on the order of transactions before executing them. " +
		"Spanner assigns commit timestamps with TrueTime {cite:0}."
	in := &CitedAnswer{Parts: []AnswerPart{{Markdown: md, References: []AnswerReference{
		{SourceIndex: 1, Quote: "Spanner assigns globally meaningful commit timestamps to transactions."},
	}}}}
	if out, o := quoteClaims(in, sources, x); out != in {
		t.Fatalf("added %q, outcome %+v", quotesAdded(in, out), o)
	}
}

// Tables, headings and lead-ins are left alone.
func TestClaimQuotesSkipTablesAndHeadings(t *testing.T) {
	md := "## Servers start an election after a randomized timeout\n\n" +
		"| Step | What happens |\n|---|---|\n| Election | Servers start an election after a randomized timeout |\n\n" +
		"**A candidate becomes leader once a majority of the servers vote for it.** The leader replicates the commands in its log to every follower {cite:0}."
	in := &CitedAnswer{Parts: []AnswerPart{{Markdown: md, References: []AnswerReference{{SourceIndex: 1, Quote: passAppend}}}}}
	if out, o := quoteClaims(in, []Source{consensusSource()}, nil); out != in {
		t.Fatalf("added %q, outcome %+v\n%s", quotesAdded(in, out), o, out.Parts[0].Markdown)
	}
}

// At most maxClaimQuotes are added per answer, the best fits first.
func TestClaimQuotesCap(t *testing.T) {
	words := []string{"amber", "basalt", "cobalt", "dolomite", "emerald", "feldspar", "garnet", "hematite",
		"jasper", "kyanite", "lazurite", "malachite", "nephrite", "obsidian"}
	var text, md strings.Builder
	for i, w := range words {
		fmt.Fprintf(&text, "Shard %d stores %s records in sorted %s runs on local disks. ", 10+i, w, w)
		fmt.Fprintf(&md, "Shard %d keeps %s records in sorted runs on its disks. Writes reach a memory table first {cite:0}.\n\n", 10+i, w)
	}
	text.WriteString("Writes reach a memory table first and are flushed later.")
	sources := []Source{{DocID: "store", Description: "A Sharded Store", ChunkIndex: -1, Text: text.String()}}
	in := &CitedAnswer{Parts: []AnswerPart{{Markdown: md.String(), References: []AnswerReference{
		{SourceIndex: 1, Quote: "Writes reach a memory table first and are flushed later."},
	}}}}
	out, o := quoteClaims(in, sources, nil)
	if n := len(quotesAdded(in, out)); n != maxClaimQuotes || o.quoted != maxClaimQuotes || o.capped != len(words)-maxClaimQuotes {
		t.Fatalf("added %d, outcome %+v", n, o)
	}
}

// Candidate quotes are the passage's own sentences, whole and verbatim:
// not a fragment cut off mid-sentence, not a short heading-like line, not
// a bibliography.
func TestPassageSentences(t *testing.T) {
	s := Source{Text: "replicated to a majority. Each server waits for a randomized\nelection timeout before it starts an election. Results. " +
		"Fig. 3 shows that a candidate wins when a majority of servers grant it their votes."}
	got := passageSentences(s, 2)
	var texts []string
	for _, p := range got {
		texts = append(texts, p.text)
		if p.source != 2 || !QuoteFoundIn(p.text, s.Text) {
			t.Errorf("candidate %+v", p)
		}
	}
	want := []string{passElection, "Fig. 3 shows that a candidate wins when a majority of servers grant it their votes."}
	if strings.Join(texts, "|") != strings.Join(want, "|") {
		t.Errorf("candidates %q\nwant %q", texts, want)
	}
	s.Role = roleReferences
	if got := passageSentences(s, 1); len(got) != 0 {
		t.Errorf("bibliography candidates %d", len(got))
	}
}

// The integrity pass adds the quotes before its checks; CLAIM_QUOTES=off
// adds none.
func TestClaimQuotesInFinalizeAndSwitch(t *testing.T) {
	t.Setenv("ATTRIBUTION_CHECK", "off")
	t.Setenv("PROVENANCE_CHECK", "off")
	t.Setenv("SUMMARY_CHECK", "off")
	md := "Servers start an election after a randomized timeout. The leader replicates the commands in its log to every follower {cite:0}."
	answer := func() *CitedAnswer {
		return &CitedAnswer{Parts: []AnswerPart{{Markdown: md, References: []AnswerReference{{SourceIndex: 1, Quote: passAppend}}}}}
	}
	sources := []Source{consensusSource()}
	got := finalizeAnswer(context.Background(), "q", answer(), sources, map[string]db.DocumentOverview{}, nil)
	wantQuotes(t, got.Parts[0], "start an election", passElection)

	t.Setenv("CLAIM_QUOTES", "off")
	got = finalizeAnswer(context.Background(), "q", answer(), sources, map[string]db.DocumentOverview{}, nil)
	if len(got.Parts[0].References) != 1 {
		t.Fatalf("quotes added with CLAIM_QUOTES=off: %s", got.Parts[0].Markdown)
	}
}
