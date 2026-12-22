package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// Honest abstentions.
//
// "The paper does not report this" is a correct answer that has no quote to
// cite, and grounding drops whatever is uncited. So the answer model also
// says in a field of its own (CitedAnswer.NotStated) what the question asks
// for that its sources do not state, and the reader is told so in a sentence
// written here. The model's own uncited prose is still never shown: the
// sentence is fixed, and takes from the model only a phrase made of the
// question's words (gapPhrase), so it cannot carry a claim about a paper.

// notStatedScope is how much of the question the sources leave open.
type notStatedScope string

const (
	notStatedPart notStatedScope = "part"
	notStatedAll  notStatedScope = "all"
)

// notStated is the model's report of what its sources do not state.
type notStated struct {
	Scope notStatedScope `json:"scope"`
	What  string         `json:"what"`
}

// abstentionError is errAnswerNotGrounded for a draft that cited nothing
// because it reported that the sources do not state what is asked.
type abstentionError struct{ gap notStated }

func (e *abstentionError) Error() string { return "the sources do not state what is asked" }
func (e *abstentionError) Unwrap() error { return errAnswerNotGrounded }

// notGroundedError is the error for a draft no part of which passed
// grounding: an abstentionError when the draft is one, else
// errAnswerNotGrounded. rawJSON is the draft as the model wrote it. A draft
// that tried to cite something is no abstention: its quotes failed, and it
// is withheld for that.
func notGroundedError(rawJSON string) error {
	var draft CitedAnswer
	if json.Unmarshal([]byte(rawJSON), &draft) != nil || draft.NotStated == nil || draft.NotStated.Scope != notStatedAll {
		return errAnswerNotGrounded
	}
	for _, p := range draft.Parts {
		if len(p.References) > 0 || strings.Contains(p.Markdown, "{cite") {
			return errAnswerNotGrounded
		}
	}
	return &abstentionError{gap: *draft.NotStated}
}

// answerBasis is what an answer was written from, for the sentence that says
// it does not state something.
type answerBasis int

const (
	basisLibrary   answerBasis = iota // passages retrieved from many papers
	basisExcerpts                     // passages retrieved from one paper
	basisFullPaper                    // one paper's full text
	basisFullTexts                    // a few papers' full texts
)

func (b answerBasis) subject() string {
	switch b {
	case basisExcerpts:
		return "The passages found in this paper do not state"
	case basisFullPaper:
		return "The paper does not appear to state"
	case basisFullTexts:
		return "The papers do not appear to state"
	}
	return "The passages found in your library do not state"
}

func (b answerBasis) advice() string {
	switch b {
	case basisExcerpts:
		return "I read the passages of this paper closest to your question, and none of them answers it. It may be stated elsewhere in the paper: naming the section, method or result can help find it."
	case basisFullPaper:
		return "I read the paper's full text and found no passage that answers this. Something shown only in a figure, an equation or a table can be missing from that text."
	case basisFullTexts:
		return "I read the papers' full text and found no passage that answers this. Something shown only in a figure, an equation or a table can be missing from that text."
	}
	return "I read the passages closest to your question, and none of them answers it. Naming a paper, method or result your library holds can help find it."
}

// notStatedResponse tells the reader that the sources do not state what they
// asked. question is the reader's question, with a follow-up's references
// resolved.
func notStatedResponse(id, query, traceID, question string, basis answerBasis, gap notStated, offerResearch bool) *createResponse {
	what := gapPhrase(gap.What, query, question)
	if what == "" {
		what = "what you asked for"
	}
	advice := basis.advice()
	if offerResearch {
		advice += " Researching the question, with the button below the answer, searches more widely and, if you allow it, beyond your library."
	}
	return cannedResponse(id, query, traceID, "not_stated", basis.subject()+" "+what+".", advice)
}

// unansweredReply is the reply when no part of the draft can be shown: that
// the sources do not state what is asked when the draft reported so (err is
// an abstentionError), else that the answer is withheld (ungroundedAnswer).
func unansweredReply(ctx context.Context, root oteltrace.Span, id, query, traceID, question string, basis answerBasis, first firstSearch, err error) *createResponse {
	var abstained *abstentionError
	if !errors.As(err, &abstained) {
		return ungroundedAnswer(ctx, root, id, query, traceID, first)
	}
	statsFrom(ctx).recordAbstained()
	root.SetAttributes(attribute.Bool("rag.answer.abstained", true))
	root.SetStatus(codes.Ok, "")
	return notStatedResponse(id, query, traceID, question, basis, abstained.gap, first.thin() && first.offerResearch)
}

// settleNotStated returns the answer to show and save, without NotStated,
// which only the server reads. When grounding removed an uncited part or
// section and the model reported that part of the question is not covered,
// the removed text may have been what said so: a closing sentence then says
// it, if the gap can be named in the question's words.
func settleNotStated(answer *CitedAnswer, basis answerBasis, query, question string) *CitedAnswer {
	if answer == nil || (answer.NotStated == nil && !answer.uncitedDropped) {
		return answer
	}
	out := *answer
	out.NotStated, out.uncitedDropped = nil, false
	if gap := answer.NotStated; gap != nil && gap.Scope == notStatedPart && answer.uncitedDropped {
		if what := gapPhrase(gap.What, query, question); what != "" {
			out.Parts = append(append([]AnswerPart(nil), answer.Parts...), AnswerPart{
				Markdown:   fmt.Sprintf("%s %s.", basis.subject(), what),
				References: []AnswerReference{},
			})
		}
	}
	return &out
}

// gapPhraseMaxWords bounds the phrase naming what is not stated.
const gapPhraseMaxWords = 25

// gapFillers are the words a gap may be named with besides the question's
// own: function words, and what a question word asks for ("how many" is a
// number, "who" a name). None of them says anything about a paper.
var gapFillers = wordSet(`a an the of for in on at to by with from and or as its their this that these those
	is are was were be been used using per each any whether which what who when where why how
	number count amount size length duration extent value values name names identity list type types kind kinds
	date time year place location reason reasons way method details information
	description definition explanation result results answer specific exact`)

func wordSet(s string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(s) {
		set[w] = true
	}
	return set
}

// gapPhrase returns the model's phrase for what is not stated when every
// word of it is the question's or a filler, else "". That keeps a claim out
// of the only model-written text shown without a citation: a number, a name
// or a finding the reader did not bring up themselves fails the check, and
// the caller words the gap without the phrase.
func gapPhrase(what string, questions ...string) string {
	what = strings.TrimRight(strings.TrimSpace(what), ".")
	if what == "" || strings.ContainsAny(what, "{}[]<>()|`*#\n;:!?") {
		return ""
	}
	words := gapWords(what)
	if len(words) == 0 || len(words) > gapPhraseMaxWords {
		return ""
	}
	asked := map[string]bool{}
	for _, q := range questions {
		for _, w := range gapWords(q) {
			asked[w] = true
		}
	}
	named := false
	for _, w := range words {
		if asked[w] || inflected(w, asked) {
			named = named || !gapFillers[w]
			continue
		}
		if !gapFillers[w] {
			return ""
		}
	}
	if !named {
		return ""
	}
	return what
}

func gapWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// inflected reports whether w is a form of one of words: they differ only in
// a short ending after a common start ("annotators", "annotated"). A word
// with a digit has no other form.
func inflected(w string, words map[string]bool) bool {
	const start, ending = 4, 4
	a := []rune(w)
	if len(a) < start || strings.ContainsFunc(w, unicode.IsDigit) {
		return false
	}
	for other := range words {
		b := []rune(other)
		n := 0
		for n < len(a) && n < len(b) && a[n] == b[n] {
			n++
		}
		if n >= start && len(a)-n <= ending && len(b)-n <= ending && 2*n >= max(len(a), len(b)) {
			return true
		}
	}
	return false
}
