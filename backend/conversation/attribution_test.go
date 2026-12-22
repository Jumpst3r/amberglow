package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/llm"
)

func TestSplitSentencesKeepsMarkersAndAbbreviations(t *testing.T) {
	line := "Raft elects one leader per term {cite:0}. Followers replicate the log. {cite:1} See Ongaro et al. for the proof, e.g. its safety argument."
	segs := splitSentences(line)
	want := []string{
		"Raft elects one leader per term {cite:0}.",
		"Followers replicate the log. {cite:1}",
		"See Ongaro et al. for the proof, e.g. its safety argument.",
	}
	if len(segs) != len(want) {
		t.Fatalf("got %d sentences %+v, want %d", len(segs), segs, len(want))
	}
	for i, w := range want {
		if segs[i].text != w {
			t.Errorf("sentence %d = %q, want %q", i, segs[i].text, w)
		}
	}
}

func TestAnswerLinesRoundTrip(t *testing.T) {
	md := "Intro sentence {cite:0}. Second one.\n\n- **BERT** pre-trains a bidirectional encoder {cite:1}.\n  1. nested item\n\n| A | B |\n|---|---|\n| x {cite:0} | y |\n\n```\ncode. Here.\n```\n## Heading\n> quoted {cite:0}. More."
	if got := renderAnswerLines(splitAnswerLines(md)); got != md {
		t.Fatalf("round trip changed the markdown:\n%q\nwant\n%q", got, md)
	}
}

func attributionTestSources() []Source {
	return []Source{
		{DocID: "d1", Description: "Replicated logs", Text: "In our design the leader appends the entry to its log and then replicates it to the followers. We assume crash faults are handled by the underlying replication layer, which we do not modify."},
		{DocID: "d2", Description: "Write-optimised storage", Text: "An LSM tree buffers writes in memory before flushing them to sorted runs on disk."},
	}
}

// attributionTestAnswer: claim 0 and 1 in part 0, claim 2 in part 1.
func attributionTestAnswer() *CitedAnswer {
	return &CitedAnswer{TLDR: "tl;dr", Parts: []AnswerPart{
		{
			Markdown: "The leader replicates each entry to the followers {cite:0}. The protocol itself tolerates crash faults {cite:1}.",
			References: []AnswerReference{
				{SourceIndex: 1, Quote: "the leader appends the entry to its log and then replicates it to the followers."},
				{SourceIndex: 1, Quote: "We assume crash faults are handled by the underlying replication layer"},
			},
		},
		{
			Markdown:   "An LSM tree compacts runs in the background {cite:0}.",
			References: []AnswerReference{{SourceIndex: 2, Quote: "An LSM tree buffers writes in memory before flushing them to sorted runs on disk."}},
		},
	}}
}

type verdictReply struct {
	ID        int    `json:"id"`
	Verdict   string `json:"verdict"`
	Corrected string `json:"corrected"`
	Relevance string `json:"relevance,omitempty"`
}

// fakeAttribution replaces the checker's model call with one returning
// verdicts (or err), and records the messages it was sent.
func fakeAttribution(t *testing.T, verdicts []verdictReply, err error) *[][]llm.Message {
	t.Helper()
	var calls [][]llm.Message
	prev := attributionChat
	attributionChat = func(_ context.Context, messages []llm.Message, model string, _ ...llm.Option) (string, llm.Usage, error) {
		if model != attributionModel {
			t.Errorf("model = %q, want %q", model, attributionModel)
		}
		calls = append(calls, messages)
		if err != nil {
			return "", llm.Usage{}, err
		}
		b, _ := json.Marshal(map[string]any{"verdicts": verdicts})
		return string(b), llm.Usage{PromptTokens: 100, CompletionTokens: 10}, nil
	}
	t.Cleanup(func() { attributionChat = prev })
	fakeSecondJudge(t, nil, nil)
	return &calls
}

// fakeSecondJudge replaces the second judge's model call with one that
// decides each item by decide (nil confirms every edit), or fails with err,
// and records the items it was sent.
func fakeSecondJudge(t *testing.T, decide func(judgeItem) bool, err error) *[][]judgeItem {
	t.Helper()
	return fakeJudge(t, func(it judgeItem) (bool, bool) { return decide == nil || decide(it), false }, err)
}

// removeLastMentions is a second judge that confirms every edit and says
// every last mention's paper does not belong in the answer.
func removeLastMentions(it judgeItem) (bool, bool) { return true, it.LastMention != "" }

// fakeJudge is fakeSecondJudge whose decide also says "remove".
func fakeJudge(t *testing.T, decide func(judgeItem) (confirm, remove bool), err error) *[][]judgeItem {
	t.Helper()
	var calls [][]judgeItem
	prev := secondJudgeChat
	secondJudgeChat = func(ctx context.Context, messages []llm.Message, model string, _ ...llm.Option) (string, llm.Usage, error) {
		_, payload, _ := strings.Cut(messages[1].Content, "Edits (JSON):\n")
		var in struct {
			Items []judgeItem `json:"items"`
		}
		if jerr := json.Unmarshal([]byte(payload), &in); jerr != nil {
			t.Errorf("second judge input: %v", jerr)
		}
		calls = append(calls, in.Items)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				<-ctx.Done()
				return "", llm.Usage{}, ctx.Err()
			}
			return "", llm.Usage{}, err
		}
		var out []map[string]any
		for _, it := range in.Items {
			ok, remove := decide(it)
			out = append(out, map[string]any{"id": it.ID, "confirm": ok, "remove": remove, "reason": "test"})
		}
		b, _ := json.Marshal(map[string]any{"decisions": out})
		return string(b), llm.Usage{}, nil
	}
	t.Cleanup(func() { secondJudgeChat = prev })
	return &calls
}

func TestClaimSupportKeepsSupportedAnswer(t *testing.T) {
	calls := fakeAttribution(t, []verdictReply{
		{ID: 0, Verdict: "supported"}, {ID: 1, Verdict: "partial"}, {ID: 2, Verdict: "supported"},
	}, nil)
	answer := attributionTestAnswer()
	got := checkClaimSupport(context.Background(), "q", answer, attributionTestSources())
	if got != answer {
		t.Fatalf("a supported answer must come back as it is, got %+v", got)
	}
	if len(*calls) != 1 {
		t.Fatalf("calls = %d, want one batched call", len(*calls))
	}
	user := (*calls)[0][1].Content
	for _, want := range []string{
		"The protocol itself tolerates crash faults {cite:1}.",
		"Replicated logs",
		"which we do not modify", // the text after the quote
		"In our design",          // and before it
		"An LSM tree compacts runs in the background {cite:0}.",
	} {
		if !strings.Contains(user, want) {
			t.Errorf("checker input lacks %q:\n%s", want, user)
		}
	}
}

func TestClaimSupportRewritesContradictedClaim(t *testing.T) {
	fakeAttribution(t, []verdictReply{
		{ID: 0, Verdict: "supported"},
		{ID: 1, Verdict: "contradicted", Corrected: "It assumes crash faults are handled by an underlying replication layer {cite:1}{cite:7}."},
		{ID: 2, Verdict: "supported"},
	}, nil)
	answer := attributionTestAnswer()
	before := answer.Parts[0].Markdown
	got := checkClaimSupport(context.Background(), "q", answer, attributionTestSources())
	if got == answer {
		t.Fatal("a contradicted claim must change the answer")
	}
	if answer.Parts[0].Markdown != before {
		t.Fatal("the original answer must not be modified")
	}
	want := "The leader replicates each entry to the followers {cite:0}. It assumes crash faults are handled by an underlying replication layer {cite:1}."
	if got.Parts[0].Markdown != want {
		t.Fatalf("part 0 = %q\nwant %q", got.Parts[0].Markdown, want)
	}
	if len(got.Parts) != 2 || len(got.Parts[0].References) != 2 {
		t.Fatalf("parts/refs changed: %+v", got.Parts)
	}
}

func TestClaimSupportRemovesUnsupportedClaim(t *testing.T) {
	fakeAttribution(t, []verdictReply{
		{ID: 0, Verdict: "supported"},
		// A rewrite that cites nothing of the claim's own is no rewrite.
		{ID: 1, Verdict: "contradicted", Corrected: "The protocol relies on another layer."},
		{ID: 2, Verdict: "unsupported"},
	}, nil)
	got := checkClaimSupport(context.Background(), "q", attributionTestAnswer(), attributionTestSources())
	if len(got.Parts) != 1 {
		t.Fatalf("the part left without cited content must be dropped, got %d parts", len(got.Parts))
	}
	p := got.Parts[0]
	if p.Markdown != "The leader replicates each entry to the followers {cite:0}." {
		t.Fatalf("markdown = %q", p.Markdown)
	}
	if len(p.References) != 1 || !strings.Contains(p.References[0].Quote, "replicates it") {
		t.Fatalf("the removed sentence's reference must go: %+v", p.References)
	}
}

func TestClaimSupportRenumbersReferences(t *testing.T) {
	fakeAttribution(t, []verdictReply{{ID: 0, Verdict: "unsupported"}, {ID: 1, Verdict: "supported"}, {ID: 2, Verdict: "supported"}}, nil)
	got := checkClaimSupport(context.Background(), "q", attributionTestAnswer(), attributionTestSources())
	p := got.Parts[0]
	if p.Markdown != "The protocol itself tolerates crash faults {cite:0}." || len(p.References) != 1 {
		t.Fatalf("part 0 = %q with %d refs", p.Markdown, len(p.References))
	}
	if !answerGrounds(mustJSON(got), attributionTestSources(), nil) {
		t.Fatal("the checked answer must still verify")
	}
}

func TestClaimSupportKeepsOriginalWhenEverythingWouldGo(t *testing.T) {
	fakeAttribution(t, []verdictReply{
		{ID: 0, Verdict: "unsupported"}, {ID: 1, Verdict: "contradicted"}, {ID: 2, Verdict: "unsupported"},
	}, nil)
	answer := attributionTestAnswer()
	work := cloneAnswer(answer)
	lines, blocks := layoutParts(work)
	claims, _ := collectClaims(work, lines, blocks, attributionTestSources(), nil, false)
	verdicts := []claimVerdict{{verdict: verdictUnsupported}, {verdict: verdictContradicted}, {verdict: verdictUnsupported}}
	got, outcome := applyClaimVerdicts(answer, work, lines, blocks, claims, verdicts)
	if got != answer || !outcome.keptOriginal {
		t.Fatalf("an answer the check would empty must be kept: kept_original=%v", outcome.keptOriginal)
	}
	if got := checkClaimSupport(context.Background(), "q", answer, attributionTestSources()); got != answer {
		t.Fatal("checkClaimSupport must return the original answer")
	}
}

func TestClaimSupportFailureKeepsAnswer(t *testing.T) {
	calls := fakeAttribution(t, nil, errors.New("provider down"))
	answer := attributionTestAnswer()
	if got := checkClaimSupport(context.Background(), "q", answer, attributionTestSources()); got != answer {
		t.Fatal("a failed check must keep the answer")
	}
	if len(*calls) != 1 {
		t.Fatalf("calls = %d", len(*calls))
	}

	prev := attributionChat
	attributionChat = func(context.Context, []llm.Message, string, ...llm.Option) (string, llm.Usage, error) {
		return "not json", llm.Usage{}, nil
	}
	defer func() { attributionChat = prev }()
	if got := checkClaimSupport(context.Background(), "q", answer, attributionTestSources()); got != answer {
		t.Fatal("an unreadable reply must keep the answer")
	}
}

func TestClaimSupportMissingVerdictCountsAsSupported(t *testing.T) {
	fakeAttribution(t, []verdictReply{{ID: 1, Verdict: "supported"}, {ID: 99, Verdict: "unsupported"}}, nil)
	answer := attributionTestAnswer()
	if got := checkClaimSupport(context.Background(), "q", answer, attributionTestSources()); got != answer {
		t.Fatal("claims without a verdict must be kept")
	}
}

func TestClaimSupportCanBeTurnedOff(t *testing.T) {
	t.Setenv("ATTRIBUTION_CHECK", "off")
	calls := fakeAttribution(t, nil, nil)
	answer := attributionTestAnswer()
	if got := checkClaimSupport(context.Background(), "q", answer, attributionTestSources()); got != answer || len(*calls) != 0 {
		t.Fatalf("ATTRIBUTION_CHECK=off must skip the check (calls=%d)", len(*calls))
	}
}

func TestClaimSupportNeverRewritesTableRows(t *testing.T) {
	fakeAttribution(t, []verdictReply{
		{ID: 0, Verdict: "contradicted", Corrected: "A rewrite {cite:0}."},
		{ID: 1, Verdict: "supported"},
	}, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "| System | Property |\n|---|---|\n| Raft | leader election {cite:0} |\n| LSM tree | sorted runs {cite:1} |",
		References: []AnswerReference{
			{SourceIndex: 1, Quote: "the leader appends the entry to its log"},
			{SourceIndex: 2, Quote: "flushing them to sorted runs on disk"},
		},
	}}}
	got := checkClaimSupport(context.Background(), "q", answer, attributionTestSources())
	want := "| System | Property |\n|---|---|\n| LSM tree | sorted runs {cite:0} |"
	if got.Parts[0].Markdown != want {
		t.Fatalf("table = %q\nwant %q", got.Parts[0].Markdown, want)
	}
}

func TestClaimSupportRemovesEmptiedListItem(t *testing.T) {
	fakeAttribution(t, []verdictReply{{ID: 0, Verdict: "supported"}, {ID: 1, Verdict: "unsupported"}}, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "Two designs:\n\n- A replicated log {cite:0}.\n- A merge tree that never compacts {cite:1}.\n\nBoth are common.",
		References: []AnswerReference{
			{SourceIndex: 1, Quote: "the leader appends the entry to its log"},
			{SourceIndex: 2, Quote: "flushing them to sorted runs on disk"},
		},
	}}}
	got := checkClaimSupport(context.Background(), "q", answer, attributionTestSources())
	want := "Two designs:\n\n- A replicated log {cite:0}.\n\nBoth are common."
	if got.Parts[0].Markdown != want || len(got.Parts[0].References) != 1 {
		t.Fatalf("markdown = %q (%d refs)\nwant %q", got.Parts[0].Markdown, len(got.Parts[0].References), want)
	}
}

func TestCollectClaimsIsBounded(t *testing.T) {
	var md strings.Builder
	for range maxAttributionClaims + 10 {
		md.WriteString("A cited sentence {cite:0}. ")
	}
	answer := &CitedAnswer{Parts: []AnswerPart{{Markdown: md.String(), References: []AnswerReference{{SourceIndex: 1, Quote: "x"}}}}}
	lines, blocks := layoutParts(answer)
	claims, inputs := collectClaims(answer, lines, blocks, attributionTestSources(), nil, false)
	if len(claims) != maxAttributionClaims || len(inputs) != maxAttributionClaims {
		t.Fatalf("claims = %d, want the cap %d", len(claims), maxAttributionClaims)
	}
}

// sentClaims decodes the claims the fake checker was sent.
func sentClaims(t *testing.T, calls *[][]llm.Message) []claimInput {
	t.Helper()
	if len(*calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(*calls))
	}
	user := (*calls)[0][1].Content
	_, payload, ok := strings.Cut(user, "Claims (JSON):\n")
	if !ok {
		t.Fatalf("no claims in %q", user)
	}
	var in struct {
		Claims []claimInput `json:"claims"`
	}
	if err := json.Unmarshal([]byte(payload), &in); err != nil {
		t.Fatal(err)
	}
	return in.Claims
}

// runAttribution checks answer against verdicts, as checkClaimSupport does,
// and returns the outcome too.
func runAttribution(t *testing.T, answer *CitedAnswer, verdicts []claimVerdict) (*CitedAnswer, attributionOutcome) {
	t.Helper()
	work := cloneAnswer(answer)
	lines, blocks := layoutParts(work)
	claims, inputs := collectClaims(work, lines, blocks, attributionTestSources(), nil, false)
	if len(claims) != len(verdicts) {
		t.Fatalf("claims = %d, verdicts = %d", len(claims), len(verdicts))
	}
	got, o := applyClaimVerdicts(answer, work, lines, blocks, claims, verdicts)
	countFraming(&o, inputs, claims)
	return got, o
}

var testRefs = []AnswerReference{
	{SourceIndex: 1, Quote: "the leader appends the entry to its log and then replicates it to the followers."},
	{SourceIndex: 1, Quote: "We assume crash faults are handled by the underlying replication layer"},
	{SourceIndex: 2, Quote: "An LSM tree buffers writes in memory before flushing them to sorted runs on disk."},
}

func TestSplitLeadIn(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{"**Write path:** Entries are batched {cite:0}.", []string{"**Write path:**", "Entries are batched {cite:0}."}},
		{"**Write path**: Entries are batched.", []string{"**Write path**:", "Entries are batched."}},
		{"**Batching** — entries are grouped.", []string{"**Batching** —", "entries are grouped."}},
		{"**Batching.** Entries are grouped.", []string{"**Batching.**", "Entries are grouped."}},
		{"**Batching**", []string{"**Batching**"}},
		{"**Raft** elects a leader.", []string{"**Raft** elects a leader."}},
		{"**Raft elects a leader {cite:0}.** More.", []string{"**Raft elects a leader {cite:0}.**", "More."}},
	} {
		segs := splitLeadIn(splitSentences(tc.in))
		var got []string
		for _, s := range segs {
			got = append(got, s.text)
		}
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("%q: got %q, want %q", tc.in, got, tc.want)
		}
		if lead := len(tc.want) > 1 || !strings.Contains(tc.in, " "); segs[0].leadIn != lead && !strings.Contains(tc.in, "{cite:") {
			t.Errorf("%q: leadIn = %v, want %v", tc.in, segs[0].leadIn, lead)
		}
	}
	md := "## Designs\n\n**Write path:** Entries are batched {cite:0}. More.\n\n- **Batching** — entries are grouped.\n  continued here.\n\n**Alone.**"
	if got := renderAnswerLines(splitAnswerLines(md)); got != md {
		t.Fatalf("round trip changed the markdown:\n%q\nwant\n%q", got, md)
	}
}

func TestClaimSupportSendsFraming(t *testing.T) {
	calls := fakeAttribution(t, nil, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "## Ways to tolerate crash faults\n\n### Delegation\n\n" +
			"**Delegating to the replication layer.** The protocol moves fault handling into a separate component. It leaves crash faults to the underlying replication layer {cite:1}. It adds no recovery code.\n\n" +
			"- **Write path:** An LSM tree buffers writes in memory {cite:2}.\n" +
			"  - Each run is sorted before it is flushed {cite:2}.\n\n" +
			"## Replication\n\nThe leader replicates each entry {cite:0}.",
		References: testRefs,
	}}}
	checkClaimSupport(context.Background(), "How do papers tolerate crash faults?", answer, attributionTestSources())
	got := sentClaims(t, calls)
	if len(got) != 4 {
		t.Fatalf("claims = %+v", got)
	}
	c := got[0]
	if c.Section != "Ways to tolerate crash faults › Delegation" || c.LeadIn != "Delegating to the replication layer." {
		t.Errorf("framing = %q / %q", c.Section, c.LeadIn)
	}
	if c.Claim != "The protocol moves fault handling into a separate component. It leaves crash faults to the underlying replication layer {cite:1}." {
		t.Errorf("the uncited sentence before the citation must be part of the claim: %q", c.Claim)
	}
	if c.Previous != "" || c.Next != "It adds no recovery code." {
		t.Errorf("neighbours = %q / %q", c.Previous, c.Next)
	}
	if got[1].LeadIn != "Write path" || got[1].Claim != "An LSM tree buffers writes in memory {cite:2}." {
		t.Errorf("list item claim = %+v", got[1])
	}
	if got[2].LeadIn != "Write path" {
		t.Errorf("a nested item must carry its parent's lead-in: %+v", got[2])
	}
	if got[3].Section != "Replication" || got[3].LeadIn != "" {
		t.Errorf("framing must not leak past a heading: %+v", got[3])
	}
	if !strings.Contains((*calls)[0][1].Content, "Question: How do papers tolerate crash faults?") {
		t.Error("the question must be sent")
	}
}

func TestClaimSupportSendsNeighbours(t *testing.T) {
	calls := fakeAttribution(t, nil, nil)
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown:   "The leader replicates each entry {cite:0}. Crash faults are left to another layer. The protocol does not change it {cite:1}. Both choices are common.",
		References: testRefs,
	}}}
	checkClaimSupport(context.Background(), "q", answer, attributionTestSources())
	got := sentClaims(t, calls)
	if len(got) != 2 {
		t.Fatalf("claims = %+v", got)
	}
	if got[1].Previous != "The leader replicates each entry {cite:0}." || got[1].Next != "Both choices are common." {
		t.Errorf("neighbours = %q / %q", got[1].Previous, got[1].Next)
	}
	if got[0].Next != "Crash faults are left to another layer." {
		t.Errorf("next of claim 0 = %q", got[0].Next)
	}
}

func TestClaimSupportRemovesSpanLeadInAndHeading(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "## Overview\n\nThe leader replicates each entry to the followers {cite:0}.\n\n" +
			"## Ways to tolerate crash faults\n\n" +
			"**Delegating to the replication layer.** The protocol moves fault handling into a separate component. It leaves crash faults to the underlying replication layer {cite:1}.",
		References: testRefs[:2],
	}}}
	got, o := runAttribution(t, answer, []claimVerdict{{verdict: verdictSupported}, {verdict: verdictContradicted}})
	want := "## Overview\n\nThe leader replicates each entry to the followers {cite:0}."
	if got.Parts[0].Markdown != want || len(got.Parts[0].References) != 1 {
		t.Fatalf("markdown = %q\nwant %q", got.Parts[0].Markdown, want)
	}
	if o.removed != 1 || o.leadInsDropped != 1 || o.sectionsDropped != 1 || o.spansWithUncited != 1 || o.framed != 2 {
		t.Fatalf("outcome = %+v", o)
	}
}

func TestClaimSupportReplacesSpanAsOne(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown:   "- **Write path:** Writes are slow on disk. An LSM tree avoids that and compacts in the background {cite:2}.\n- The leader replicates each entry {cite:0}.",
		References: testRefs,
	}}}
	got, o := runAttribution(t, answer, []claimVerdict{
		{verdict: verdictUnsupported, corrected: "An LSM tree buffers writes in memory before flushing them {cite:2}."},
		{verdict: verdictSupported},
	})
	want := "- **Write path:** An LSM tree buffers writes in memory before flushing them {cite:1}.\n- The leader replicates each entry {cite:0}."
	if got.Parts[0].Markdown != want {
		t.Fatalf("markdown = %q\nwant %q", got.Parts[0].Markdown, want)
	}
	if o.rewritten != 1 || o.leadInsDropped != 0 {
		t.Fatalf("outcome = %+v", o)
	}
}

func TestClaimSupportRemovesEmptiedLeadInItem(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "## Designs\n\n" +
			"- **Delegation:** Fault handling moves elsewhere. The protocol leaves crash faults to another layer {cite:1}. It changes nothing else.\n" +
			"  - Recovery is not described {cite:1}.\n" +
			"- **Write path:** An LSM tree buffers writes {cite:2}.",
		References: testRefs,
	}}}
	got, o := runAttribution(t, answer, []claimVerdict{{verdict: verdictContradicted}, {verdict: verdictUnsupported}, {verdict: verdictSupported}})
	want := "## Designs\n\n- **Write path:** An LSM tree buffers writes {cite:0}."
	if got.Parts[0].Markdown != want || o.leadInsDropped != 1 {
		t.Fatalf("markdown = %q (lead-ins dropped %d)\nwant %q", got.Parts[0].Markdown, o.leadInsDropped, want)
	}
}

func TestClaimSupportKeepsLeadInWithCitedContent(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown:   "**Replication.** The protocol leaves crash faults to another layer {cite:1}. The leader replicates each entry {cite:0}.",
		References: testRefs[:2],
	}}}
	got, o := runAttribution(t, answer, []claimVerdict{{verdict: verdictContradicted}, {verdict: verdictSupported}})
	if got.Parts[0].Markdown != "**Replication.** The leader replicates each entry {cite:0}." || o.leadInsDropped != 0 {
		t.Fatalf("markdown = %q, outcome %+v", got.Parts[0].Markdown, o)
	}
}

func TestClaimSupportDropsEmptiedLeadInParagraph(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "## Designs\n\n**Delegating.**\n\n- The protocol leaves crash faults to the replication layer {cite:1}.\n\n" +
			"**Replicating.**\n\n- The leader replicates each entry {cite:0}.",
		References: testRefs[:2],
	}}}
	calls := fakeAttribution(t, []verdictReply{{ID: 0, Verdict: "contradicted"}, {ID: 1, Verdict: "supported"}}, nil)
	got := checkClaimSupport(context.Background(), "q", answer, attributionTestSources())
	if sent := sentClaims(t, calls); sent[0].Section != "Designs › Delegating." || sent[1].Section != "Designs › Replicating." {
		t.Fatalf("sections = %q, %q", sent[0].Section, sent[1].Section)
	}
	want := "## Designs\n\n**Replicating.**\n\n- The leader replicates each entry {cite:0}."
	if got.Parts[0].Markdown != want {
		t.Fatalf("markdown = %q\nwant %q", got.Parts[0].Markdown, want)
	}
}

func TestClaimSupportKeepsOriginalWhenFramedClaimWouldEmptyIt(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown:   "## Ways to tolerate crash faults\n\n**Delegation.** The protocol moves fault handling elsewhere. It leaves crash faults to another layer {cite:1}.",
		References: testRefs[:2],
	}}}
	got, o := runAttribution(t, answer, []claimVerdict{{verdict: verdictContradicted}})
	if got != answer || !o.keptOriginal || o.leadInsDropped != 0 {
		t.Fatalf("an answer the check would empty must be kept: %+v", o)
	}
}

// The shape seen in practice: an uncited sentence, then a cited one whose
// correction restates it. The correction replaces both.
func TestClaimSupportCorrectionDoesNotRepeatUncitedSentence(t *testing.T) {
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown:   "The authors recommend batching writes for existing systems. The paper also proposes a new log format and a compaction scheme {cite:2}.",
		References: testRefs,
	}}}
	got, o := runAttribution(t, answer, []claimVerdict{{
		verdict:   verdictContradicted,
		corrected: "For existing systems the authors recommend batching writes; long term they recommend a compaction scheme {cite:2}.",
	}})
	want := "For existing systems the authors recommend batching writes; long term they recommend a compaction scheme {cite:0}."
	if got.Parts[0].Markdown != want || o.spansWithUncited != 1 {
		t.Fatalf("markdown = %q\nwant %q", got.Parts[0].Markdown, want)
	}
}

func TestClaimSupportDedupesCorrection(t *testing.T) {
	for _, tc := range []struct {
		name, md, corrected, want string
	}{{
		name:      "cited neighbour keeps both markers",
		md:        "The authors recommend batching writes for existing systems {cite:2}. The paper also proposes a new log format {cite:0}.",
		corrected: "For existing systems, the authors recommend batching writes {cite:0}.",
		want:      "The authors recommend batching writes for existing systems {cite:1}{cite:0}.",
	}, {
		name:      "non-adjacent sentence of the block",
		md:        "An LSM tree buffers writes in memory {cite:2}. The leader replicates each entry {cite:0}. Writes stay in memory forever {cite:2}.",
		corrected: "An LSM tree buffers writes in memory before flushing them {cite:2}.",
		// The correction says more, so it is the one kept.
		want: "The leader replicates each entry {cite:0}. An LSM tree buffers writes in memory before flushing them {cite:1}.",
	}, {
		name:      "uncited sentence after the claim",
		md:        "The leader replicates nothing {cite:0}. Each entry goes from the leader to the followers.",
		corrected: "The leader replicates each entry to the followers {cite:0}.",
		want:      "The leader replicates each entry to the followers {cite:0}.",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			answer := &CitedAnswer{Parts: []AnswerPart{{Markdown: tc.md, References: testRefs}}}
			work := cloneAnswer(answer)
			lines, blocks := layoutParts(work)
			claims, _ := collectClaims(work, lines, blocks, attributionTestSources(), nil, false)
			verdicts := make([]claimVerdict, len(claims))
			for i := range verdicts {
				verdicts[i].verdict = verdictSupported
			}
			verdicts[len(verdicts)-1] = claimVerdict{verdict: verdictContradicted, corrected: tc.corrected}
			got, o := applyClaimVerdicts(answer, work, lines, blocks, claims, verdicts)
			if got.Parts[0].Markdown != tc.want || o.deduped != 1 {
				t.Fatalf("markdown = %q (deduped %d)\nwant %q", got.Parts[0].Markdown, o.deduped, tc.want)
			}
		})
	}
}

func TestNearDuplicate(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		// Words are compared as written, without stemming.
		{"The leader replicates each entry {cite:0}.", "Each entry is replicated by the leader {cite:1}.", false},
		{"The leader replicates each entry {cite:0}.", "Each entry, the leader replicates {cite:1}.", true},
		{"The leader replicates each entry {cite:0}.", "The followers acknowledge each entry {cite:1}.", false},
		{"The leader replicates each entry {cite:0}.", "The leader replicates each entry to followers.", true},
		{"An LSM tree buffers writes.", "A B-tree updates pages in place.", false},
		{"Writes are batched.", "Writes are batched and flushed in sorted runs to disk.", false},
	} {
		if got := nearDuplicate(contentWords(tc.a), contentWords(tc.b)); got != tc.want {
			t.Errorf("nearDuplicate(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}
