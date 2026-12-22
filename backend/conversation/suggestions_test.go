package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/testdb"
)

// fakeSuggestions replaces the suggestions model call with reply and the
// overview lookup with overviews; it returns the messages each call sent.
func fakeSuggestions(t *testing.T, reply func(ctx context.Context) (string, error), overviews map[string]db.DocumentOverview) *[][]llm.Message {
	t.Helper()
	var calls [][]llm.Message
	prevChat, prevOverviews := suggestionsChat, suggestionOverviews
	suggestionsChat = func(ctx context.Context, messages []llm.Message, model string, _ ...llm.Option) (string, llm.Usage, error) {
		if model != suggestionsModel {
			t.Errorf("model = %q, want %q", model, suggestionsModel)
		}
		calls = append(calls, messages)
		out, err := reply(ctx)
		return out, llm.Usage{}, err
	}
	suggestionOverviews = func(context.Context, []string) (map[string]db.DocumentOverview, error) {
		return overviews, nil
	}
	t.Cleanup(func() { suggestionsChat, suggestionOverviews = prevChat, prevOverviews })
	return &calls
}

func replyWith(v any) func(context.Context) (string, error) {
	return func(context.Context) (string, error) {
		b, _ := json.Marshal(v)
		return string(b), nil
	}
}

func suggestionTestSources() []Source {
	return []Source{
		{DocID: "a", FileName: "a.pdf", Description: "A replicated log for distributed databases", SectionHeading: "3 Design", Text: "Passage one.", Score: 0.88},
		{DocID: "a", FileName: "a.pdf", Description: "A replicated log for distributed databases", SectionHeading: "Related work", Text: "Passage two.", Score: 0.4},
		{DocID: "b", FileName: "b.pdf", Description: "Register allocation in optimizing compilers", SectionHeading: "Evaluation", Text: "Passage three.", Score: 0.7},
		{DocID: "external:10.1/x", Description: "An outside paper", Text: "Abstract.", Score: 0.9, External: true},
	}
}

func cannedAnswer(t *testing.T, resp *createResponse) CitedAnswer {
	t.Helper()
	var a CitedAnswer
	if err := json.Unmarshal([]byte(resp.StructuredAnswer), &a); err != nil {
		t.Fatalf("structured answer: %v", err)
	}
	return a
}

func TestSuggestionPapers(t *testing.T) {
	fakeSuggestions(t, replyWith(nil), map[string]db.DocumentOverview{"b": {PubYear: "2019"}})
	papers := suggestionPapers(context.Background(), suggestionTestSources())
	if len(papers) != 2 {
		t.Fatalf("papers = %+v, want the two library papers", papers)
	}
	if papers[0].Title != "A replicated log for distributed databases" || papers[0].Section != "3 Design" || papers[0].docID != "a" {
		t.Errorf("paper 1 = %+v, want its best passage's heading", papers[0])
	}
	if papers[1].Year != "2019" || papers[1].Paper != 2 {
		t.Errorf("paper 2 = %+v, want the year from its overview", papers[1])
	}
}

func TestSuggestionsFromModel(t *testing.T) {
	calls := fakeSuggestions(t, replyWith(map[string]any{"suggestions": []map[string]any{
		{"question": "How does the replicated log order writes?", "paper": 1},
		{"question": "  How does the replicated   log order writes? ", "paper": 1}, // duplicate
		{"question": "", "paper": 2},                                        // empty
		{"question": strings.Repeat("x", maxSuggestionRunes+1), "paper": 2}, // too long
		{"question": "How is register allocation evaluated?", "paper": 2},
		{"question": "Which papers compare both?", "paper": 0},
		{"question": "What about the cost model?", "paper": 9},
		{"question": "One too many?", "paper": 1},
	}}), nil)
	resp := guardedResponse("id", "describe in detail how the replikated log works", "trace", RequestClarify)
	resp = withSuggestions(context.Background(), resp, "describe in detail how the replikated log works", suggestionTestSources())
	got := cannedAnswer(t, resp).Suggestions
	if _, source, _ := suggest(context.Background(), "q", suggestionPapers(context.Background(), suggestionTestSources())); source != "model" {
		t.Errorf("source = %q, want model", source)
	}
	if len(got) != maxSuggestions {
		t.Fatalf("suggestions = %+v, want %d", got, maxSuggestions)
	}
	if got[0].Question != "How does the replicated log order writes?" || got[0].Label != got[0].Question || got[0].DocID != "a" {
		t.Errorf("first = %+v", got[0])
	}
	if got[1].DocID != "b" || got[2].DocID != "" || got[3].DocID != "" {
		t.Errorf("doc ids = %q %q %q, want b, none (several papers), none (unknown paper)", got[1].DocID, got[2].DocID, got[3].DocID)
	}
	if len(*calls) != 2 {
		t.Fatalf("calls = %d", len(*calls))
	}
	user := (*calls)[0][1].Content
	if !strings.Contains(user, `"describe in detail how the replikated log works"`) || !strings.Contains(user, "Register allocation") {
		t.Errorf("prompt does not carry the question and papers: %s", user)
	}
	if strings.Contains(user, "Passage one") || strings.Contains(user, "outside paper") {
		t.Errorf("prompt carries passage text or an external paper: %s", user)
	}
}

func TestSuggestionsFallBack(t *testing.T) {
	cases := map[string]func(context.Context) (string, error){
		"error":   func(context.Context) (string, error) { return "", errors.New("model down") },
		"credits": func(context.Context) (string, error) { return "", aiusage.ErrAICreditsExhausted },
		"invalid json": func(context.Context) (string, error) {
			return "not json", nil
		},
		"no valid item": replyWith(map[string]any{"suggestions": []map[string]any{{"question": " ", "paper": 1}}}),
		"timeout": func(ctx context.Context) (string, error) {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(5 * suggestionsDeadline):
				t.Error("the call was not cut off at its deadline")
				return "", errors.New("late")
			}
		},
	}
	for name, reply := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { // the timeout passes on a fake clock
				fakeSuggestions(t, reply, nil)
				ctx := context.Background()
				_, source, timedOut := suggest(ctx, "q", suggestionPapers(ctx, suggestionTestSources()))
				if source != "fallback" || timedOut != (name == "timeout") {
					t.Errorf("source = %q, timed out = %v", source, timedOut)
				}
				resp := withSuggestions(ctx, guardedResponse("id", "q", "trace", RequestClarify), "q", suggestionTestSources())
				got := cannedAnswer(t, resp).Suggestions
				if len(got) != 2 {
					t.Fatalf("suggestions = %+v, want one per library paper", got)
				}
				if got[0].Label != "A replicated log for distributed databases" || got[0].DocID != "a" ||
					got[0].Question != "What does “A replicated log for distributed databases” say about this?" {
					t.Errorf("fallback = %+v", got[0])
				}
			})
		})
	}
}

func TestLabelTruncation(t *testing.T) {
	long := strings.Repeat("é", 80)
	got := fallbackSuggestions([]suggestionPaper{{Title: long, docID: "a"}})
	if len([]rune(got[0].Label)) != maxSuggestionLabelRunes || !strings.HasSuffix(got[0].Label, "…") {
		t.Errorf("label = %q", got[0].Label)
	}
	if n := len([]rune(got[0].Question)); n > maxSuggestionRunes {
		t.Errorf("question is %d runes", n)
	}
}

func TestSuggestionsOnlyForClarifyAndInsufficientEvidence(t *testing.T) {
	calls := fakeSuggestions(t, replyWith(map[string]any{"suggestions": []map[string]any{{"question": "How does it work?", "paper": 1}}}), nil)
	ctx := context.Background()
	if a := cannedAnswer(t, withSuggestions(ctx, guardedResponse("id", "q", "t", RequestDeny), "q", suggestionTestSources())); len(a.Suggestions) != 0 {
		t.Errorf("out_of_scope got suggestions %+v", a.Suggestions)
	}
	if a := cannedAnswer(t, withSuggestions(ctx, ungroundedResponse("id", "q", "t"), "q", suggestionTestSources())); len(a.Suggestions) != 0 {
		t.Errorf("ungrounded_answer got suggestions %+v", a.Suggestions)
	}
	if len(*calls) != 0 {
		t.Errorf("model called %d times for replies without suggestions", len(*calls))
	}
	// Insufficient evidence: with the first search's papers, and without.
	resp := insufficientEvidenceResponse("id", "q", "t", suggestionTestSources())
	if a := cannedAnswer(t, withSuggestions(ctx, resp, "q", suggestionTestSources())); len(a.Suggestions) != 1 {
		t.Errorf("insufficient_evidence suggestions = %+v", a.Suggestions)
	}
	if a := cannedAnswer(t, withSuggestions(ctx, insufficientEvidenceResponse("id", "q", "t", nil), "q", nil)); len(a.Suggestions) != 0 {
		t.Errorf("insufficient_evidence without sources got %+v", a.Suggestions)
	}
	if len(*calls) != 1 {
		t.Errorf("model calls = %d, want 1", len(*calls))
	}
}

// Suggestions are part of the stored structured answer, so the saved
// conversation, and the thread it is a follow-up in, return them on reload.
func TestSuggestionsStoredWithConversation(t *testing.T) {
	dsn := testdb.DSN(t)
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatalf("connecting to the test database: %v", err)
		}
	}
	fakeSuggestions(t, replyWith(map[string]any{"suggestions": []map[string]any{{"question": "How does the log order writes?", "paper": 1}}}), nil)
	resp := withSuggestions(context.Background(), guardedResponse("", "q", "", RequestClarify), "q", suggestionTestSources())

	const user = "suggestions-store@example.com"
	const rootID = "5e660000-0000-4000-8000-000000000001"
	const followID = "5e660000-0000-4000-8000-000000000002"
	cleanup := func() { db.DB.Exec(`DELETE FROM conversations WHERE user_email = $1`, user) }
	cleanup()
	t.Cleanup(cleanup)
	if err := db.InsertConversation(&db.Conversation{ID: rootID, UserEmail: user, Query: "first", StructuredAnswer: `{"tldr":"t","parts":[]}`}); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertConversation(&db.Conversation{ID: followID, UserEmail: user, Query: "q", StructuredAnswer: resp.StructuredAnswer, ParentConversationID: rootID}); err != nil {
		t.Fatal(err)
	}
	conv, err := db.GetConversation(followID)
	if err != nil {
		t.Fatal(err)
	}
	var a CitedAnswer
	if err := json.Unmarshal([]byte(conv.StructuredAnswer), &a); err != nil || len(a.Suggestions) != 1 || a.Suggestions[0].Question != "How does the log order writes?" {
		t.Fatalf("stored suggestions = %+v (%v)", a.Suggestions, err)
	}
	followUps, err := db.ListFollowUps(rootID)
	if err != nil || len(followUps) != 1 || !strings.Contains(followUps[0].StructuredAnswer, `"suggestions"`) {
		t.Fatalf("follow-ups = %+v (%v)", followUps, err)
	}
}
