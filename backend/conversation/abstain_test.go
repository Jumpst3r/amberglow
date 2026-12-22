package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	oteltrace "go.opentelemetry.io/otel/trace"
)

const gapQuestion = "How many annotators labelled the corpus?"

func reply(t *testing.T, raw string, basis answerBasis) (*createResponse, CitedAnswer) {
	t.Helper()
	ctx := context.Background()
	r := unansweredReply(ctx, oteltrace.SpanFromContext(ctx), "id", gapQuestion, "", gapQuestion, basis, firstSearch{}, notGroundedError(raw))
	return r, cannedAnswer(t, r)
}

func TestAbstentionIsShownInTheServersWords(t *testing.T) {
	r, a := reply(t, `{"tldr":"The paper reports no number.","parts":[{"markdown":"The corpus was labelled twice, but no number is given.","references":[]}],"not_stated":{"scope":"all","what":"the number of annotators who labelled the corpus"}}`, basisFullPaper)
	if r.Status != "not_stated" {
		t.Fatalf("status = %q", r.Status)
	}
	if want := "The paper does not appear to state the number of annotators who labelled the corpus."; a.TLDR != want {
		t.Errorf("tldr = %q, want %q", a.TLDR, want)
	}
	// The draft's own uncited claim beside the abstention stays out.
	if strings.Contains(r.StructuredAnswer, "twice") || strings.Contains(r.StructuredAnswer, `"not_stated"`) {
		t.Errorf("draft text leaked: %s", r.StructuredAnswer)
	}
	if len(a.Parts) != 1 || a.Parts[0].References == nil {
		t.Errorf("parts = %+v, want one with an empty references array", a.Parts)
	}
}

func TestClaimInTheGapIsNotShown(t *testing.T) {
	for _, what := range []string{
		"the 14 annotators who labelled the corpus",
		"the number of annotators, who were students",
		"the number of annotators. The corpus was labelled by experts",
		"annotators labelled the corpus {cite:0}",
		"the number of [annotators](https://example.com)",
		"",
	} {
		raw, _ := json.Marshal(map[string]any{"tldr": "x", "parts": []any{}, "not_stated": map[string]string{"scope": "all", "what": what}})
		r, a := reply(t, string(raw), basisLibrary)
		if r.Status != "not_stated" || a.TLDR != "The passages found in your library do not state what you asked for." {
			t.Errorf("%q: status %q, tldr %q", what, r.Status, a.TLDR)
		}
	}
}

func TestUncitedOrMiscitedAnswerIsStillWithheld(t *testing.T) {
	for name, raw := range map[string]string{
		"no gap reported":      `{"tldr":"Three.","parts":[{"markdown":"Three annotators.","references":[]}],"not_stated":{"scope":"none","what":""}}`,
		"field missing":        `{"tldr":"Three.","parts":[{"markdown":"Three annotators.","references":[]}]}`,
		"only part is missing": `{"tldr":"Three.","parts":[{"markdown":"Three annotators.","references":[]}],"not_stated":{"scope":"part","what":"how the corpus was labelled"}}`,
		"quote that failed":    `{"tldr":"Three.","parts":[{"markdown":"Three annotators. {cite:0}","references":[{"source_index":1,"quote":"made up"}]}],"not_stated":{"scope":"all","what":"the number of annotators"}}`,
		"marker, no reference": `{"tldr":"Three.","parts":[{"markdown":"Three annotators. {cite:0}","references":[]}],"not_stated":{"scope":"all","what":"the number of annotators"}}`,
		"unreadable":           `{"tldr":`,
	} {
		if r, _ := reply(t, raw, basisFullPaper); r.Status != "ungrounded_answer" {
			t.Errorf("%s: status = %q, want ungrounded_answer", name, r.Status)
		}
	}
	if !errors.Is(notGroundedError(`{"parts":[],"not_stated":{"scope":"all","what":""}}`), errAnswerNotGrounded) {
		t.Error("an abstention must stay an errAnswerNotGrounded for callers that only test for that")
	}
}

func TestPartialGapClosesACitedAnswer(t *testing.T) {
	question := "Which corpus is used, and how many annotators labelled it?"
	draft := func(scope, what string, second AnswerPart) *CitedAnswer {
		a := &CitedAnswer{TLDR: "t", NotStated: &notStated{Scope: notStatedScope(scope), What: what}, Parts: []AnswerPart{
			{Markdown: "A news corpus. {cite:0}", References: []AnswerReference{{SourceIndex: 1, Quote: "a news corpus"}}}, second,
		}}
		if ok, _ := groundAnswerCounts(a); !ok {
			t.Fatal("the cited part should ground")
		}
		return cloneAnswer(a) // as the final pass may
	}
	uncited := AnswerPart{Markdown: "Three students labelled it."}
	cited := AnswerPart{Markdown: "No number is given. {cite:0}", References: []AnswerReference{{SourceIndex: 1, Quote: "a news corpus"}}}

	got := settleNotStated(draft("part", "the number of annotators", uncited), basisLibrary, question, question)
	if len(got.Parts) != 2 || got.Parts[1].Markdown != "The passages found in your library do not state the number of annotators." || got.Parts[1].References == nil {
		t.Errorf("parts = %+v", got.Parts)
	}
	saved := mustJSON(got)
	if strings.Contains(saved, "Three students") || strings.Contains(saved, `"not_stated"`) {
		t.Errorf("saved = %s", saved)
	}
	for name, a := range map[string]*CitedAnswer{
		"claim in the gap":              draft("part", "the three students who labelled it", uncited),
		"nothing reported missing":      draft("none", "", uncited),
		"the answer says it, with cite": draft("part", "the number of annotators", cited),
	} {
		n := len(a.Parts)
		if got := settleNotStated(a, basisLibrary, question, question); len(got.Parts) != n || got.NotStated != nil {
			t.Errorf("%s: got %+v", name, got)
		}
	}
}

func TestGapPhraseKeepsToTheQuestion(t *testing.T) {
	cases := []struct{ what, question, want string }{
		{"the size of the evaluation set", "How big is the evaluation set?", "the size of the evaluation set"},
		{"the number of human evaluators.", "How many humans evaluated the results?", "the number of human evaluators"},
		{"whether the errors depend on the topic", "Do errors depend on topic?", "whether the errors depend on the topic"},
		{"die Anzahl der Annotatoren", "Wie ist die Anzahl der Annotatoren?", "die Anzahl der Annotatoren"},
		{"the BLEU score", "What is the score?", ""},
		{"the score of 41", "What is the score?", ""},
		{"the score of 41", "Is the score 41?", "the score of 41"},
		{"the score without fine tuning", "What is the score?", ""},
		{"the details", "What is the score?", ""},
	}
	for _, c := range cases {
		if got := gapPhrase(c.what, c.question); got != c.want {
			t.Errorf("gapPhrase(%q, %q) = %q, want %q", c.what, c.question, got, c.want)
		}
	}
	// A follow-up's words count in its resolved form.
	if got := gapPhrase("the size of the corpus", "And its size?", "What is the size of the corpus?"); got == "" {
		t.Error("the resolved question's words should count")
	}
}

func TestStreamedAbstentionIsTakenBack(t *testing.T) {
	var events []SSEEvent
	v, e := newTestVerifier([]Source{{DocID: "d1", Text: "A passage."}}, &events)
	raw := `{"tldr":"No number is given.","parts":[{"markdown":"No number is given.","references":[]}],"not_stated":{"scope":"all","what":"the number of annotators"}}`
	feedFlushing(v, e, raw, 4)
	v.takeBack()
	if got := verifiedOnly(events); len(got) != 0 {
		t.Errorf("unverified text confirmed: %+v", got)
	}
	if last := events[len(events)-1]; last.Event != "pending_reset" || !strings.Contains(last.Data, "answer") {
		t.Errorf("last event = %+v, want the draft taken back", last)
	}
	var a *abstentionError
	if !errors.As(notGroundedError(e.FullJSON()), &a) {
		t.Error("the streamed draft should read as an abstention")
	}
}

func TestContractsDescribeNotStated(t *testing.T) {
	for _, biblio := range []bool{true, false} {
		if !strings.Contains(answerContractFor(biblio), notStatedField) {
			t.Errorf("answerContractFor(%v) lacks the not_stated field", biblio)
		}
	}
	if !json.Valid(citedAnswerSchema) {
		t.Error("citedAnswerSchema is not valid JSON")
	}
}

func TestRouterClarifyIsLiftedWhenPapersAreOpen(t *testing.T) {
	const clarify, deny, allow = `{"decision":"clarify"}`, `{"decision":"deny"}`, `{"decision":"allow"}`
	open := []routeScope{{SingleDoc: true}, {Collection: true, Papers: true}}
	wide := []routeScope{{}, {Collection: true}, {FollowUp: true}}
	decide := func(s routeScope, response string, err error) RequestDecision {
		return routerDecision(context.Background(), response, err, s)
	}
	for _, s := range open {
		if got := decide(s, clarify, nil); got != RequestAllow {
			t.Errorf("%+v: clarify = %q, want allow", s, got)
		}
	}
	for _, s := range wide {
		if got := decide(s, clarify, nil); got != RequestClarify {
			t.Errorf("%+v: clarify = %q, want it kept", s, got)
		}
	}
	for _, s := range append(open, wide...) {
		if got := decide(s, deny, nil); got != RequestDeny {
			t.Errorf("%+v: deny = %q", s, got)
		}
		if got := decide(s, allow, nil); got != RequestAllow {
			t.Errorf("%+v: allow = %q", s, got)
		}
		// Fail closed: a router that did not decide lifts nothing.
		for _, bad := range []string{"", "nonsense", `{"decision":"maybe"}`} {
			if got := decide(s, bad, nil); got != RequestClarify {
				t.Errorf("%+v: reply %q = %q, want clarify", s, bad, got)
			}
		}
		if got := decide(s, "", errors.New("unavailable")); got != RequestClarify {
			t.Errorf("%+v: router error = %q, want clarify", s, got)
		}
	}
}
