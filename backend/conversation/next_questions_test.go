package conversation

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func nextAnswer() *CitedAnswer {
	return &CitedAnswer{TLDR: "Writes are ordered by the log.", Parts: []AnswerPart{{
		Markdown:   "The log orders writes by term. {cite:0} Registers are spilled last. {cite:1}",
		References: []AnswerReference{{SourceIndex: 3, Quote: "q"}, {SourceIndex: 4, Quote: "q"}},
	}}}
}

func TestNextQuestions(t *testing.T) {
	calls := fakeSuggestions(t, replyWith(map[string]any{"suggestions": []map[string]any{
		{"question": "how are writes ordered?", "paper": 1},   // just asked
		{"question": "What is a replicated log?", "paper": 1}, // asked before
		{"question": "When does the log lose its order?", "paper": 1},
		{"question": "How is spilling measured?", "paper": 1},
	}}), nil)
	hist := answerHistory{Turns: []priorTurn{{Query: "What is a replicated log?"}}, Standalone: "How are writes ordered?"}
	in := nextAnswer()
	out := startNextQuestions(context.Background(), "and the order?", hist, in, suggestionTestSources()).addTo(context.Background(), in)
	var got []string
	for _, s := range out.Suggestions {
		got = append(got, s.Question)
	}
	if strings.Join(got, "|") != "When does the log lose its order?|How is spilling measured?" {
		t.Errorf("questions = %q", got)
	}
	if in.Suggestions != nil {
		t.Error("the answer passed in was changed")
	}
	if len(*calls) != 1 {
		t.Fatalf("%d calls", len(*calls))
	}
	user := (*calls)[0][1].Content
	for _, want := range []string{"The log orders writes by term.", "How are writes ordered?", "What is a replicated log?", "Register allocation"} {
		if !strings.Contains(user, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	if strings.Contains(user, "{cite") || strings.Contains(user, "replicated log for distributed") || strings.Contains(user, "An outside paper") {
		t.Errorf("the prompt has markers, an uncited paper or one from outside: %s", user)
	}
}

func TestNextQuestionsLeftOut(t *testing.T) {
	calls := fakeSuggestions(t, func(context.Context) (string, error) { return "", errors.New("down") }, nil)
	in := nextAnswer()
	run := func() *CitedAnswer {
		return startNextQuestions(context.Background(), "q", answerHistory{}, in, suggestionTestSources()).addTo(context.Background(), in)
	}
	if out := run(); out != in {
		t.Error("a failed call changed the answer")
	}
	made := len(*calls)
	outside := nextAnswer()
	outside.Parts[0].References = outside.Parts[0].References[1:]
	if startNextQuestions(context.Background(), "q", answerHistory{}, outside, suggestionTestSources()) != nil {
		t.Error("asked for an answer that cites no paper of the library")
	}
	t.Setenv("NEXT_QUESTIONS", "off")
	if out := run(); out != in || len(*calls) != made {
		t.Error("asked although turned off")
	}
}

// An answer is not held up for its questions.
func TestNextQuestionsLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fakeSuggestions(t, func(ctx context.Context) (string, error) { <-ctx.Done(); return "", ctx.Err() }, nil)
		in, began := nextAnswer(), time.Now()
		if out := startNextQuestions(context.Background(), "q", answerHistory{}, in, suggestionTestSources()).addTo(context.Background(), in); out != in {
			t.Error("answer changed")
		}
		if waited := time.Since(began); waited != nextQuestionsGrace {
			t.Errorf("waited %s", waited)
		}
		synctest.Wait()
	})
}
