package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/llm"
)

// Three storage papers (generated text): one that uses write-ahead logging,
// one that restarts from a peer's snapshot without a log, one that measures
// logging's cost.
func relevanceSources() []Source {
	return []Source{
		{DocID: "aries", Description: "ARIES: A Transaction Recovery Method Supporting Fine-Granularity Locking and Partial Rollbacks Using Write-Ahead Logging", Authors: "C. Mohan", Role: roleBody,
			Text: "Before a modified page is written back to disk, the log records describing its changes are forced to stable storage, so that recovery can redo and undo them."},
		{DocID: "peer", Description: "Peer Snapshots for Fast Restart of In-Memory Stores", Authors: "Jane Doe", Role: roleBody,
			Text: "After an interruption, a node treats its local state as stale and refreshes it by copying a snapshot from a peer replica."},
		{DocID: "cost", Description: "Measuring Logging Overhead in Transactional Storage", Authors: "Ravi Kumar", Role: roleBody,
			Text: "Forcing log records on every commit adds a synchronous write that dominates latency for small transactions."},
	}
}

const (
	ariesQuote = "the log records describing its changes are forced to stable storage"
	peerQuote  = "a node treats its local state as stale and refreshes it by copying a snapshot from a peer replica"
	costQuote  = "Forcing log records on every commit adds a synchronous write"
)

// relevanceAnswer has four claims: 0 the opening paragraph, 1 ARIES and
// 2 the peer-snapshot paper under a heading about write-ahead logging, 3
// logging's cost.
func relevanceAnswer() *CitedAnswer {
	return &CitedAnswer{TLDR: "Pages are logged before they are written.", Parts: []AnswerPart{{
		Markdown: "Write-ahead logging makes updates durable by forcing their log records out before the data changes {cite:0}.\n\n" +
			"## Recovering with write-ahead logging\n\n" +
			"- **ARIES** forces a page's log records to stable storage before the page is written {cite:0}.\n" +
			"- **Peer snapshots** Doe et al. describe a node that treats its state as stale after an interruption and refreshes it from a peer replica {cite:1}.\n\n" +
			"## Costs\n\n" +
			"Forcing log records on every commit adds a synchronous write {cite:2}.",
		References: []AnswerReference{
			{SourceIndex: 1, Quote: ariesQuote},
			{SourceIndex: 2, Quote: peerQuote},
			{SourceIndex: 3, Quote: costQuote},
		},
	}}}
}

const relevanceQuestion = "How does write-ahead logging work?"

// fakeRelevancePass answers the first pass with verdicts and records the
// messages it was sent.
func fakeRelevancePass(t *testing.T, verdicts []verdictReply) *[]llm.Message {
	t.Helper()
	var sent []llm.Message
	prev := attributionChat
	attributionChat = func(_ context.Context, messages []llm.Message, _ string, _ ...llm.Option) (string, llm.Usage, error) {
		sent = messages
		b, _ := json.Marshal(map[string]any{"verdicts": verdicts, "moves": []any{}, "recite": []any{}})
		return string(b), llm.Usage{}, nil
	}
	t.Cleanup(func() { attributionChat = prev })
	return &sent
}

func supportedWith(relevance map[int]string, n int) []verdictReply {
	out := make([]verdictReply, n)
	for i := range out {
		out[i] = verdictReply{ID: i, Verdict: "supported", Relevance: relevance[i]}
		if out[i].Relevance == "" {
			out[i].Relevance = "on_topic"
		}
	}
	return out
}

func runRelevance(t *testing.T, question string, answer *CitedAnswer, relations paperRelations) (*CitedAnswer, attributionOutcome) {
	t.Helper()
	x := buildPaperIndex(relevanceSources(), nil)
	x.setRelations(relations)
	return reviseAnswerBody(context.Background(), question, answer, relevanceSources(), x)
}

// The observed failure: a supported sentence about a paper that does not
// use the subject, under a heading about the subject, goes once the second
// judge confirms it, with its lead-in and its reference.
func TestRelevanceRemovesOffTopicClaim(t *testing.T) {
	sent := fakeRelevancePass(t, supportedWith(map[int]string{2: "off_topic"}, 4))
	judged := fakeSecondJudge(t, nil, nil)
	answer := relevanceAnswer()
	got, o := runRelevance(t, relevanceQuestion, answer, nil)

	if !strings.Contains((*sent)[0].Content, `Also judge each claim's "relevance"`) {
		t.Fatal("the first pass must be asked for relevance")
	}
	if len(*judged) != 1 || len((*judged)[0]) != 1 || (*judged)[0][0].Issue != issueOffTopic || (*judged)[0][0].Edit != "remove" {
		t.Fatalf("second judge items = %+v", *judged)
	}
	md := got.Parts[0].Markdown
	if strings.Contains(md, "Peer snapshots") || strings.Contains(md, "peer replica") {
		t.Fatalf("the off-topic item must go:\n%s", md)
	}
	if !strings.Contains(md, "**ARIES**") || !strings.Contains(md, "## Costs") || !strings.HasPrefix(md, "Write-ahead logging makes") {
		t.Fatalf("the rest must stay:\n%s", md)
	}
	if len(got.Parts[0].References) != 2 {
		t.Fatalf("the unused reference must be pruned: %+v", got.Parts[0].References)
	}
	if o.relevanceOffTopic != 1 || o.relevanceOnTopic != 3 || o.relevanceRemoved != 1 || o.removed != 0 {
		t.Fatalf("outcome = %+v", o)
	}
	if answer.Parts[0].Markdown != relevanceAnswer().Parts[0].Markdown {
		t.Fatal("the original answer must not be modified")
	}
}

func TestRelevanceKeptWhenJudgeRejects(t *testing.T) {
	fakeRelevancePass(t, supportedWith(map[int]string{2: "off_topic"}, 4))
	fakeSecondJudge(t, func(judgeItem) bool { return false }, nil)
	answer := relevanceAnswer()
	got, o := runRelevance(t, relevanceQuestion, answer, nil)
	if got != answer || o.relevanceRemoved != 0 || o.judgeOverruled != 1 {
		t.Fatalf("a rejected removal must keep the answer: outcome %+v", o)
	}
}

// Relevance edits are a judgement of the whole answer: unreviewed, only
// the support check's edits apply.
func TestRelevanceNeedsTheSecondJudge(t *testing.T) {
	t.Setenv("ATTRIBUTION_SECOND_JUDGE", "off")
	verdicts := supportedWith(map[int]string{2: "off_topic"}, 4)
	verdicts[3].Verdict = "unsupported"
	fakeRelevancePass(t, verdicts)
	got, o := runRelevance(t, relevanceQuestion, relevanceAnswer(), nil)
	md := got.Parts[0].Markdown
	if !strings.Contains(md, "Peer snapshots") || strings.Contains(md, "synchronous write") {
		t.Fatalf("only the unsupported claim must go:\n%s", md)
	}
	if o.relevanceRemoved != 0 || o.removed != 1 {
		t.Fatalf("outcome = %+v", o)
	}
}

// The opening paragraph sets out the subject's context: never removed for
// relevance, and the judge is not asked.
func TestRelevanceKeepsOpeningParagraph(t *testing.T) {
	fakeRelevancePass(t, supportedWith(map[int]string{0: "off_topic"}, 4))
	judged := fakeSecondJudge(t, nil, nil)
	answer := relevanceAnswer()
	got, _ := runRelevance(t, relevanceQuestion, answer, nil)
	if got != answer || len(*judged) != 0 {
		t.Fatalf("the opening paragraph must stay unjudged (judge calls %d)", len(*judged))
	}
}

// Context, limitations and asked-for comparisons are on topic by the
// prompts of both passes; a tangential claim with no reframing stays.
func TestRelevancePromptsProtectContextLimitsAndComparisons(t *testing.T) {
	first, judge := attributionPromptFor(true), secondJudgePromptFor(true)
	for _, want := range []string{"sets out the subject's context", "a limitation of, an attack on or a cost of the subject when the question asks how it works", "a comparison the question asks for", `When unsure, choose "on_topic"`} {
		if !strings.Contains(first, want) {
			t.Errorf("first pass prompt lacks %q", want)
		}
	}
	for _, want := range []string{`"off_topic":`, "comparisons the question asks for", "confirm only when the claim does not help answer the question", "When unsure, reject."} {
		if !strings.Contains(judge, want) {
			t.Errorf("second judge prompt lacks %q", want)
		}
	}

	fakeRelevancePass(t, supportedWith(map[int]string{3: "tangential"}, 4))
	judged := fakeSecondJudge(t, nil, nil)
	answer := relevanceAnswer()
	if got, o := runRelevance(t, relevanceQuestion, answer, nil); got != answer || len(*judged) != 0 || o.relevanceTangential != 1 {
		t.Fatalf("a tangential claim with no reframing must stay: %+v", o)
	}
}

// A tangential claim framed as part of the subject is reframed as related
// work once the judge confirms; a reframing that drops its paper's name is
// turned down and the claim kept.
func TestRelevanceReframesTangentialClaim(t *testing.T) {
	verdicts := supportedWith(map[int]string{2: "tangential"}, 4)
	verdicts[2].Corrected = "Taking a different route, Doe et al. refresh a node's stale state from a peer replica after an interruption {cite:1}."
	fakeRelevancePass(t, verdicts)
	judged := fakeSecondJudge(t, nil, nil)
	got, o := runRelevance(t, relevanceQuestion, relevanceAnswer(), nil)
	if !strings.Contains(got.Parts[0].Markdown, "Taking a different route, Doe et al.") || o.relevanceReframed != 1 || o.rewritten != 0 {
		t.Fatalf("reframing not applied (outcome %+v):\n%s", o, got.Parts[0].Markdown)
	}
	if it := (*judged)[0][0]; it.Issue != issueTangential || it.Edit != "rewrite" {
		t.Fatalf("judge item = %+v", it)
	}

	verdicts[2].Corrected = "This related design restarts from a peer replica {cite:1}."
	fakeRelevancePass(t, verdicts)
	judged = fakeSecondJudge(t, nil, nil)
	answer := relevanceAnswer()
	if got, _ := runRelevance(t, relevanceQuestion, answer, nil); got != answer || len(*judged) != 0 {
		t.Fatal("a reframing that drops the paper's name must keep the claim")
	}
}

// For a list question, a paper the relation labeller called "does" or
// "analyses" is never removed from its own item; one it called "mentions"
// can be. The labels reach the first pass's papers table.
func TestRelevanceListFollowsRelationLabels(t *testing.T) {
	t.Setenv("SUMMARY_CHECK", "off")
	sent := fakeRelevancePass(t, supportedWith(map[int]string{1: "off_topic", 2: "off_topic", 3: "off_topic"}, 4))
	judged := fakeSecondJudge(t, nil, nil)
	relations := paperRelations{
		"aries": {paper: 1, relation: relationDoes},
		"peer":  {paper: 2, relation: relationMentions},
		"cost":  {paper: 3, relation: relationAnalyses},
	}
	got := finalizeAnswer(context.Background(), "Which papers use write-ahead logging?", relevanceAnswer(), relevanceSources(), nil, relations)

	if !strings.Contains((*sent)[1].Content, `"relation":"does"`) || !strings.Contains((*sent)[1].Content, `"relation":"mentions"`) {
		t.Fatalf("the papers table must carry the labels:\n%s", (*sent)[1].Content)
	}
	if len(*judged) != 1 || len((*judged)[0]) != 1 || !strings.Contains((*judged)[0][0].Claim, "Doe et al.") {
		t.Fatalf("only the item on the paper that mentions it may be judged: %+v", *judged)
	}
	md := got.Parts[0].Markdown
	if strings.Contains(md, "Peer snapshots") || !strings.Contains(md, "**ARIES**") || !strings.Contains(md, "synchronous write") {
		t.Fatalf("markdown:\n%s", md)
	}
}

// At most a third of the checked claims (rounded up) go for relevance; the
// rest are kept.
func TestRelevanceRemovalsAreCapped(t *testing.T) {
	fakeRelevancePass(t, supportedWith(map[int]string{1: "off_topic", 2: "off_topic", 3: "off_topic"}, 4))
	judged := fakeSecondJudge(t, nil, nil)
	got, o := runRelevance(t, relevanceQuestion, relevanceAnswer(), nil)
	if relevanceRemovalCap(4) != 2 || len((*judged)[0]) != 2 {
		t.Fatalf("judged %d items, want 2", len((*judged)[0]))
	}
	if o.relevanceRemoved != 2 || o.relevanceCapped != 1 {
		t.Fatalf("outcome = %+v", o)
	}
	if md := got.Parts[0].Markdown; !strings.Contains(md, "synchronous write") || strings.Contains(md, "**ARIES**") {
		t.Fatalf("the claim past the cap must stay:\n%s", md)
	}
}

func TestRelevanceSwitchOff(t *testing.T) {
	t.Setenv("RELEVANCE_CHECK", "off")
	sent := fakeRelevancePass(t, supportedWith(map[int]string{2: "off_topic"}, 4))
	judged := fakeSecondJudge(t, nil, nil)
	answer := relevanceAnswer()
	got, o := runRelevance(t, relevanceQuestion, answer, nil)
	if got != answer || len(*judged) != 0 || o.relevanceOffTopic != 0 {
		t.Fatalf("RELEVANCE_CHECK=off must ignore relevance: %+v", o)
	}
	if strings.Contains((*sent)[0].Content, "relevance") || strings.Contains((*sent)[0].Content, "{{") {
		t.Fatal("the prompt must not ask for relevance when it is off")
	}
}

func TestRelevancePromptsAndSchemaVariants(t *testing.T) {
	for _, on := range []bool{true, false} {
		for name, p := range map[string]string{"first": attributionPromptFor(on), "judge": secondJudgePromptFor(on)} {
			if strings.Contains(p, "{{") {
				t.Errorf("%s prompt (relevance %v) has a placeholder left", name, on)
			}
		}
		var schema struct {
			JSONSchema struct {
				Schema struct {
					Properties struct {
						Verdicts struct {
							Items struct {
								Properties map[string]any `json:"properties"`
								Required   []string       `json:"required"`
							} `json:"items"`
						} `json:"verdicts"`
					} `json:"properties"`
				} `json:"schema"`
			} `json:"json_schema"`
		}
		if err := json.Unmarshal(attributionSchemaFor(on), &schema); err != nil {
			t.Fatalf("schema (relevance %v): %v", on, err)
		}
		items := schema.JSONSchema.Schema.Properties.Verdicts.Items
		_, has := items.Properties["relevance"]
		if has != on || (len(items.Required) == 4) != on {
			t.Errorf("schema (relevance %v): properties %v, required %v", on, items.Properties, items.Required)
		}
	}
	if parseRelevance(" Off_Topic ") != relevanceOffTopic || parseRelevance("unclear") != relevanceOnTopic {
		t.Error("parseRelevance")
	}
}
