package conversation

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/llm"
)

// repairStub answers its call with reply; it returns
// the user messages it was sent.
func repairStub(t *testing.T, reply func(user string) (string, error)) *[]string {
	t.Helper()
	var mu sync.Mutex
	var sent []string
	prev := quoteRepairChat
	quoteRepairChat = func(_ context.Context, m []llm.Message, model string, _ ...llm.Option) (string, llm.Usage, error) {
		if model != "light" {
			t.Errorf("model = %q", model)
		}
		mu.Lock()
		sent = append(sent, m[1].Content)
		mu.Unlock()
		raw, err := reply(m[1].Content)
		return raw, llm.Usage{}, err
	}
	t.Cleanup(func() { quoteRepairChat = prev })
	return &sent
}

// sentenceNumber is the number the prompt gives a sentence.
func sentenceNumber(t *testing.T, prompt, sentence string) string {
	t.Helper()
	for _, l := range strings.Split(prompt, "\n") {
		if n, s, ok := strings.Cut(strings.TrimPrefix(l, "["), "] "); ok && s == sentence {
			return n
		}
	}
	t.Fatalf("%q is not offered in:\n%s", sentence, prompt)
	return ""
}

func repairReply(entries ...string) string { return `{"claims":[` + strings.Join(entries, ",") + `]}` }

func repairEntry(id, current string, add ...string) string {
	return `{"id":` + id + `,"missing":"x","current":"` + current + `","add":[` + strings.Join(add, ",") + `],"left":""}`
}

func runRepair(t *testing.T, in *CitedAnswer, sources []Source) *CitedAnswer {
	t.Helper()
	before := mustJSON(in)
	r := startQuoteRepair(context.Background(), in, sources)
	out := r.apply(context.Background(), in, sources)
	if mustJSON(in) != before {
		t.Fatal("quote repair modified its input")
	}
	for i := range in.Parts {
		if plainClaim(in.Parts[i].Markdown) != plainClaim(out.Parts[i].Markdown) {
			t.Fatalf("prose changed:\n%s\n%s", in.Parts[i].Markdown, out.Parts[i].Markdown)
		}
		for _, ref := range out.Parts[i].References {
			if !QuoteFoundIn(ref.Quote, sources[ref.SourceIndex-1].Text) {
				t.Errorf("quote not in its passage: %q", ref.Quote)
			}
		}
	}
	return out
}

func onePart(md string, refs ...AnswerReference) *CitedAnswer {
	return &CitedAnswer{TLDR: "Short.", Parts: []AnswerPart{{Markdown: md, References: refs}}}
}

// The sentence next to the quote widens it: no new marker.
func TestQuoteRepairWidensAnAdjacentQuote(t *testing.T) {
	sources := []Source{consensusSource()}
	in := onePart("A candidate with a majority of votes becomes leader, which replicates commands to all followers {cite:0}.",
		AnswerReference{SourceIndex: 1, Quote: "a majority of servers grant it their votes", Page: 4})
	repairStub(t, func(u string) (string, error) {
		return repairReply(repairEntry("0", "part", sentenceNumber(t, u, passAppend))), nil
	})
	out := runRepair(t, in, sources)
	p := out.Parts[0]
	if p.Markdown != in.Parts[0].Markdown || len(p.References) != 1 || p.References[0].Quote != passMajority+" "+passAppend {
		t.Fatalf("got %+v", p)
	}
}

// A sentence elsewhere becomes a second reference, and one that a cited
// quote states nothing of loses that quote.
func TestQuoteRepairAddsAndReplaces(t *testing.T) {
	sources := []Source{consensusSource()}
	for _, tc := range []struct {
		current string
		want    []string
	}{
		{"part", []string{passReject, passElection}},
		{"none", []string{passElection}},
	} {
		in := onePart("Servers wait for a randomized timeout before an election {cite:0}.", AnswerReference{SourceIndex: 1, Quote: passReject, Page: 4})
		repairStub(t, func(u string) (string, error) {
			return repairReply(repairEntry("0", tc.current, sentenceNumber(t, u, passElection))), nil
		})
		p := runRepair(t, in, sources).Parts[0]
		if len(p.References) != len(tc.want) {
			t.Fatalf("%s: references = %+v", tc.current, p.References)
		}
		for i, q := range tc.want {
			if p.References[i].Quote != q || p.References[i].Page != 4 {
				t.Errorf("%s: reference %d = %+v, want %q", tc.current, i, p.References[i], q)
			}
		}
	}
}

// An uncited sentence gets its own marker, and one before it that the
// paragraph's quote still states is not left to the new one.
func TestQuoteRepairKeepsUncitedSentencesVouchedFor(t *testing.T) {
	sources := []Source{consensusSource()}
	in := onePart("The leader appends commands to its log. Servers wait for a randomized timeout. Followers get every log entry from the leader {cite:0}.",
		AnswerReference{SourceIndex: 1, Quote: passAppend, Page: 4})
	repairStub(t, func(u string) (string, error) {
		return repairReply(repairEntry("0", "all"), repairEntry("1", "none", sentenceNumber(t, u, passElection)), repairEntry("2", "all")), nil
	})
	p := runRepair(t, in, sources).Parts[0]
	want := "The leader appends commands to its log {cite:0}. Servers wait for a randomized timeout {cite:1}. Followers get every log entry from the leader {cite:0}."
	if p.Markdown != want || p.References[0].Quote != passAppend || p.References[1].Quote != passElection {
		t.Errorf("got %q %+v", p.Markdown, p.References)
	}
}

// A table cell is repaired on its own; the row keeps its shape.
func TestQuoteRepairTableCell(t *testing.T) {
	sources := []Source{consensusSource()}
	in := onePart("| Step | Rule |\n|---|---|\n| Election | Waits for a randomized timeout {cite:0} |\n| Log | Entries go to every follower {cite:1} |",
		AnswerReference{SourceIndex: 1, Quote: passReject}, AnswerReference{SourceIndex: 1, Quote: passAppend})
	sent := repairStub(t, func(u string) (string, error) {
		return repairReply(repairEntry("0", "part", sentenceNumber(t, u, passElection)), repairEntry("1", "all")), nil
	})
	p := runRepair(t, in, sources).Parts[0]
	if want := "| Election | Waits for a randomized timeout {cite:0}{cite:1} |\n| Log | Entries go to every follower {cite:2} |"; !strings.HasSuffix(p.Markdown, want) {
		t.Errorf("got %q", p.Markdown)
	}
	if !strings.Contains((*sent)[0], `"row":"Election","column":"Rule"`) {
		t.Errorf("the cell was sent without its row and column:\n%s", (*sent)[0])
	}
}

// Only the claim's own papers, in their own words about themselves.
func TestQuoteRepairKeepsToTheClaimsPapers(t *testing.T) {
	const other = "Another protocol waits for a fixed timeout before it starts an election."
	const related = "Earlier work waits for a fixed timeout before it starts an election."
	sources := []Source{
		consensusSource(),
		{DocID: "other", Description: "Other", Text: other},
		{DocID: "consensus", Description: "Consensus Made Understandable", Role: roleRelatedWork, Text: related},
		{DocID: "consensus", Description: "Consensus Made Understandable", Role: roleReferences, Text: "A. Author. The timeout paper we cite in this work. 2020."},
	}
	in := onePart("Servers wait for a randomized timeout {cite:0}.\n\nThe other protocol waits for a fixed one {cite:1}.",
		AnswerReference{SourceIndex: 1, Quote: passReject}, AnswerReference{SourceIndex: 2, Quote: other})
	sent := repairStub(t, func(u string) (string, error) {
		return repairReply(repairEntry("0", "part", sentenceNumber(t, u, other), "99", "-1"), repairEntry("1", "all")), nil
	})
	if out := runRepair(t, in, sources); out != in {
		t.Errorf("a quote of another paper was added: %+v", out.Parts[0])
	}
	if strings.Contains((*sent)[0], related) || strings.Contains((*sent)[0], "A. Author") {
		t.Error("related work or bibliography was offered for a claim that does not cite it")
	}
}

// A claim another check changed meanwhile keeps what that check gave it.
func TestQuoteRepairSkipsChangedClaims(t *testing.T) {
	sources := []Source{consensusSource()}
	in := onePart("Servers wait for a randomized timeout {cite:0}.", AnswerReference{SourceIndex: 1, Quote: passReject})
	repairStub(t, func(u string) (string, error) {
		return repairReply(repairEntry("0", "part", sentenceNumber(t, u, passElection))), nil
	})
	reworded := onePart("Servers wait for a timeout {cite:0}.", in.Parts[0].References...)
	if out := startQuoteRepair(context.Background(), in, sources).apply(context.Background(), reworded, sources); out != reworded {
		t.Errorf("a reworded claim was repaired: %+v", out.Parts[0])
	}
	recited := onePart(in.Parts[0].Markdown, AnswerReference{SourceIndex: 1, Quote: passElection})
	if out := startQuoteRepair(context.Background(), in, sources).apply(context.Background(), recited, sources); out != recited {
		t.Errorf("a re-cited claim was repaired: %+v", out.Parts[0])
	}
}

func TestQuoteRepairFailuresKeepTheAnswer(t *testing.T) {
	sources := []Source{consensusSource()}
	in := onePart("Servers wait for a randomized timeout {cite:0}.", AnswerReference{SourceIndex: 1, Quote: passReject})
	for name, reply := range map[string]string{"error": "", "unreadable": "{", "unknown ids": repairReply(repairEntry("7", "part", "1"))} {
		repairStub(t, func(string) (string, error) {
			if reply == "" {
				return "", errors.New("down")
			}
			return reply, nil
		})
		if out := runRepair(t, in, sources); out != in {
			t.Errorf("%s: answer changed", name)
		}
	}
	// Late: the answer does not wait for it.
	grace := quoteRepairGrace
	quoteRepairGrace = 10 * time.Millisecond
	defer func() { quoteRepairGrace = grace }()
	release := make(chan struct{})
	repairStub(t, func(string) (string, error) { <-release; return "", errors.New("late") })
	r := startQuoteRepair(context.Background(), in, sources)
	if out := r.apply(context.Background(), in, sources); out != in {
		t.Error("late: answer changed")
	}
	close(release)
	<-r.done
	// Off: no call.
	t.Setenv("QUOTE_REPAIR", "off")
	if startQuoteRepair(context.Background(), in, sources) != nil {
		t.Error("ran while off")
	}
}

// Many claims are asked about in several calls at once; a failed one leaves
// the others' repairs.
func TestQuoteRepairBatches(t *testing.T) {
	if got := []int{repairBatch(1), repairBatch(8), repairBatch(9), repairBatch(17)}; got[0] != 1 || got[1] != 8 || got[2] != 5 || got[3] != 6 {
		t.Errorf("batches = %v", got)
	}
	sources := []Source{consensusSource()}
	var md strings.Builder
	for _, w := range []string{"one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"} {
		md.WriteString("- Servers wait for randomized timeout number " + w + " {cite:0}.\n")
	}
	in := onePart(strings.TrimSpace(md.String()), AnswerReference{SourceIndex: 1, Quote: passReject})
	repairStub(t, func(u string) (string, error) {
		if strings.Contains(u, "number one") {
			return "", errors.New("down")
		}
		return repairReply(repairEntry("0", "part", sentenceNumber(t, u, passElection))), nil
	})
	p := runRepair(t, in, sources).Parts[0]
	if len(p.References) != 2 || strings.Count(p.Markdown, "{cite:1}") != 1 || !strings.Contains(p.Markdown, "number six {cite:0}{cite:1}.") {
		t.Errorf("got %q", p.Markdown)
	}
}

func TestQuoteSpan(t *testing.T) {
	s := consensusSource()
	sents := repairSentences(0, s)
	if len(sents) != 4 {
		t.Fatalf("sentences = %+v", sents)
	}
	if lo, hi, ok := quoteSpan("grant it their votes. The leader appends client commands", sents); !ok || lo != 1 || hi != 2 {
		t.Errorf("span = %d %d %v", lo, hi, ok)
	}
	if _, _, ok := quoteSpan("not in the passage", sents); ok {
		t.Error("found a quote that is not there")
	}
	tail := repairSentences(0, Source{Text: "of a sentence that began on the page before this one. " + passElection})
	if tail[0].usable || !tail[1].usable {
		t.Errorf("a cut-off sentence is offered: %+v", tail)
	}
}
