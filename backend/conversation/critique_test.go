package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func testAnswerJSON(t *testing.T, tldr string) string {
	t.Helper()
	b, err := json.Marshal(CitedAnswer{TLDR: tldr, Parts: []AnswerPart{{Markdown: tldr, References: []AnswerReference{}}}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func critiqueTestSources() []Source {
	return []Source{
		{DocID: "doc-a", FileName: "a.pdf", Page: 1, Text: "alpha", ChunkIndex: 0},
		{DocID: "doc-a", FileName: "a.pdf", Page: 2, Text: "beta", ChunkIndex: 3},
	}
}

func TestCritiqueLoopKeepsSufficientDraft(t *testing.T) {
	draft := testAnswerJSON(t, "draft")
	passes := 0
	final, sources, _ := runCritiqueLoop(context.Background(), "q", draft, critiqueTestSources(), nil, nil, critiqueLoopDeps{
		pass: func(_ context.Context, _, _, _ string, _ []string, iter int, model string) (*critiqueVerdict, error) {
			passes++
			if iter != 1 || model != critiqueInspectionModel {
				t.Fatalf("inspection = iteration %d, model %q", iter, model)
			}
			return &critiqueVerdict{QualitySufficient: true}, nil
		},
		revise: func(context.Context, string, string, string, []string, string) (string, error) {
			t.Fatal("sufficient draft must not be revised")
			return "", nil
		},
	})

	if passes != 1 || final != draft || len(sources) != 2 {
		t.Fatalf("passes=%d final=%s sources=%d", passes, final, len(sources))
	}
}

func TestCritiqueLoopRetrievesOnceThenRevisesOnce(t *testing.T) {
	passes, retrievals, revisions := 0, 0, 0
	var gotInstructions []string
	final, sources, _ := runCritiqueLoop(context.Background(), "q", testAnswerJSON(t, "draft"), critiqueTestSources(), nil, nil, critiqueLoopDeps{
		model: "heavy-test",
		pass: func(_ context.Context, _, _, _ string, _ []string, _ int, _ string) (*critiqueVerdict, error) {
			passes++
			return &critiqueVerdict{
				MissingInformation:   []string{"gamma ablation", "gamma results"},
				RevisionInstructions: []string{"Correct the unsupported comparison."},
			}, nil
		},
		retrieve: func(_ context.Context, queries []string) ([]Source, error) {
			retrievals++
			if len(queries) != 2 {
				t.Fatalf("queries=%v", queries)
			}
			return []Source{{DocID: "doc-b", FileName: "b.pdf", Text: "gamma", ChunkIndex: 7}}, nil
		},
		revise: func(_ context.Context, _ string, contextStr, _ string, instructions []string, model string) (string, error) {
			revisions++
			gotInstructions = instructions
			if model != "heavy-test" || !strings.Contains(contextStr, "gamma") {
				t.Fatalf("model=%q context missing retrieved source", model)
			}
			return testAnswerJSON(t, "revised"), nil
		},
	})

	if passes != 1 || retrievals != 1 || revisions != 1 {
		t.Fatalf("passes=%d retrievals=%d revisions=%d", passes, retrievals, revisions)
	}
	if len(sources) != 3 || !strings.Contains(final, "revised") || len(gotInstructions) != 1 {
		t.Fatalf("sources=%d final=%s instructions=%v", len(sources), final, gotInstructions)
	}
}

func TestCritiqueLoopCapsRetrievalQueries(t *testing.T) {
	var got []string
	runCritiqueLoop(context.Background(), "q", testAnswerJSON(t, "draft"), critiqueTestSources(), nil, nil, critiqueLoopDeps{
		pass: func(_ context.Context, _, _, _ string, _ []string, _ int, _ string) (*critiqueVerdict, error) {
			return &critiqueVerdict{MissingInformation: []string{"q1", "q2", "q3", "q4"}}, nil
		},
		retrieve: func(_ context.Context, queries []string) ([]Source, error) {
			got = queries
			return nil, nil
		},
		revise: func(context.Context, string, string, string, []string, string) (string, error) {
			return testAnswerJSON(t, "revised"), nil
		},
	})
	if len(got) != maxCritiqueQueriesPerIteration {
		t.Fatalf("got %d queries, want %d", len(got), maxCritiqueQueriesPerIteration)
	}
}

func TestCritiqueLoopFallsBackToDraftOnRevisionError(t *testing.T) {
	draft := testAnswerJSON(t, "draft")
	final, _, _ := runCritiqueLoop(context.Background(), "q", draft, critiqueTestSources(), nil, nil, critiqueLoopDeps{
		pass: func(_ context.Context, _, _, _ string, _ []string, _ int, _ string) (*critiqueVerdict, error) {
			return &critiqueVerdict{RevisionInstructions: []string{"Fix it"}}, nil
		},
		revise: func(context.Context, string, string, string, []string, string) (string, error) {
			return "", fmt.Errorf("unavailable")
		},
	})
	if final != draft {
		t.Fatalf("expected draft fallback, got %s", final)
	}
}

func TestCritiqueLoopKeepsDraftWhenRevisionLosesCitations(t *testing.T) {
	sources := []Source{{DocID: "doc-a", FileName: "a.pdf", Page: 1, ChunkIndex: 0,
		Text: "The kernel returns crafted values from system calls to subvert the protected process."}}
	answer := func(marker string) string {
		b, err := json.Marshal(CitedAnswer{TLDR: "t", Parts: []AnswerPart{{
			Markdown:   "A malicious kernel returns crafted system call results. " + marker,
			References: []AnswerReference{{SourceIndex: 1, Quote: "The kernel returns crafted values from system calls to subvert the protected process."}},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	draft := answer("{cite:0}")
	final, _, _ := runCritiqueLoop(context.Background(), "q", draft, sources, nil, nil, critiqueLoopDeps{
		pass: func(context.Context, string, string, string, []string, int, string) (*critiqueVerdict, error) {
			return &critiqueVerdict{RevisionInstructions: []string{"Tighten the wording."}}, nil
		},
		revise: func(context.Context, string, string, string, []string, string) (string, error) {
			return answer("[1]"), nil
		},
	})
	if final != draft {
		t.Fatalf("revision without verified citations replaced a grounded draft: %s", final)
	}
	if !answerGrounds(draft, sources, nil) {
		t.Fatal("draft should ground")
	}
}
