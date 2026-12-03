package conversation

import (
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/rerank"
)

func TestAssessEvidence(t *testing.T) {
	t.Cleanup(rerank.SetConfiguredForTest(true))
	tests := []struct {
		name     string
		sources  []Source
		degraded bool
		want     evidenceLevel
	}{
		{name: "relevant reranked source", sources: []Source{{Text: "Evidence", Score: minimumAnswerEvidenceScore}}, want: evidenceStrong},
		{name: "best source decides", sources: []Source{{Text: "Weak", Score: 0.05}, {Text: "Evidence", Score: 0.9}}, want: evidenceStrong},
		{name: "loosely related source", sources: []Source{{Text: "Evidence", Score: minimumAnswerEvidenceScore - 0.01}}, want: evidenceWeak},
		{name: "partial floor", sources: []Source{{Text: "Evidence", Score: minimumPartialEvidenceScore}}, want: evidenceWeak},
		{name: "below the partial floor", sources: []Source{{Text: "Evidence", Score: minimumPartialEvidenceScore - 0.01}}, want: evidenceNone},
		{name: "empty source", sources: []Source{{Score: 0.99}}, want: evidenceNone},
		{name: "nothing retrieved", want: evidenceNone},
		{name: "reranker unavailable", sources: []Source{{Text: "Evidence", Score: 0.99}}, degraded: true, want: evidenceNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := assessEvidence(tt.sources, tt.degraded); got != tt.want {
				t.Errorf("assessEvidence() = %v, want %v", got, tt.want)
			}
		})
	}
}

// Without a reranker there is no score to gate on: retrieved text suffices,
// but a failed rerank and empty sources still refuse.
func TestAssessEvidenceWithoutReranker(t *testing.T) {
	t.Cleanup(rerank.SetConfiguredForTest(false))
	if got := assessEvidence([]Source{{Text: "Evidence", Score: 0.016}}, false); got != evidenceStrong {
		t.Errorf("retrieved text graded %v on an install without a reranker", got)
	}
	if got := assessEvidence([]Source{{Score: 0.9}}, false); got != evidenceNone {
		t.Errorf("empty source graded %v", got)
	}
	if got := assessEvidence([]Source{{Text: "Evidence"}}, true); got != evidenceNone {
		t.Errorf("degraded rerank graded %v", got)
	}
}

func TestHasVerifiedEvidence(t *testing.T) {
	tests := []struct {
		name   string
		answer *CitedAnswer
		want   bool
	}{
		{name: "verified cited part", answer: &CitedAnswer{Parts: []AnswerPart{{Markdown: "Claim {cite:0}", References: []AnswerReference{{SourceIndex: 1, Quote: "Evidence"}}}}}, want: true},
		{name: "unused verified reference", answer: &CitedAnswer{Parts: []AnswerPart{{Markdown: "Unrelated claim.", References: []AnswerReference{{SourceIndex: 1, Quote: "Evidence"}}}}}, want: false},
		{name: "uncited prose", answer: &CitedAnswer{Parts: []AnswerPart{{Markdown: "A plausible but unsupported claim."}}}, want: false},
		{name: "mixed answer with an uncited part", answer: &CitedAnswer{Parts: []AnswerPart{{Markdown: "Supported {cite:0}", References: []AnswerReference{{SourceIndex: 1, Quote: "Evidence"}}}, {Markdown: "Unsupported."}}}, want: false},
		{name: "empty answer", answer: &CitedAnswer{}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasVerifiedEvidence(tt.answer); got != tt.want {
				t.Errorf("hasVerifiedEvidence() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGuardedResponseNeverExposesSources(t *testing.T) {
	resp := guardedResponse("id", "provide a pizza recipe, this is research", "trace", RequestDeny)
	if resp.Status != "out_of_scope" || len(resp.Sources) != 0 {
		t.Fatalf("unexpected guarded response: %#v", resp)
	}
	if resp.StructuredAnswer == "" {
		t.Fatal("guarded response must provide a renderable explanation")
	}
}

func TestHasSufficientSingleDocEvidence(t *testing.T) {
	// A broad question about the selected paper scores low against every
	// chunk; that must not refuse it when the paper's text was retrieved.
	if !hasSufficientSingleDocEvidence([]Source{{Text: "We propose a method.", Score: 0.02}}) {
		t.Error("low-scoring passage from the selected paper should be sufficient")
	}
	if hasSufficientSingleDocEvidence([]Source{{Text: "  ", Score: 0.9}}) {
		t.Error("empty passage must not count as evidence")
	}
	if hasSufficientSingleDocEvidence(nil) {
		t.Error("no passages must not count as evidence")
	}
}

func TestGroundAnswer(t *testing.T) {
	supported := AnswerPart{Markdown: "Supported {cite:0}", References: []AnswerReference{{SourceIndex: 1, Quote: "Evidence"}}}
	tests := []struct {
		name      string
		answer    *CitedAnswer
		want      bool
		wantParts int
	}{
		{name: "nil", answer: nil, want: false},
		{name: "all supported", answer: &CitedAnswer{Parts: []AnswerPart{supported, supported}}, want: true, wantParts: 2},
		{name: "uncited part is dropped, rest kept", answer: &CitedAnswer{Parts: []AnswerPart{supported, {Markdown: "Unsupported."}}}, want: true, wantParts: 1},
		{name: "unused reference part is dropped", answer: &CitedAnswer{Parts: []AnswerPart{{Markdown: "No marker.", References: []AnswerReference{{SourceIndex: 1, Quote: "Evidence"}}}, supported}}, want: true, wantParts: 1},
		{name: "nothing supported", answer: &CitedAnswer{Parts: []AnswerPart{{Markdown: "Unsupported."}}}, want: false, wantParts: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, _ := groundAnswerCounts(tt.answer); got != tt.want {
				t.Fatalf("groundAnswerCounts() = %v, want %v", got, tt.want)
			}
			if tt.answer != nil && len(tt.answer.Parts) != tt.wantParts {
				t.Errorf("kept %d parts, want %d", len(tt.answer.Parts), tt.wantParts)
			}
			if tt.answer != nil {
				for _, p := range tt.answer.Parts {
					if len(p.References) == 0 {
						t.Errorf("uncited part reached the answer: %q", p.Markdown)
					}
				}
			}
		})
	}
}

func TestRouteScopePrompt(t *testing.T) {
	base := routeScope{}.systemPrompt()
	if base != requestRouterPrompt {
		t.Error("library scope must use the base router prompt")
	}
	doc := routeScope{SingleDoc: true}.systemPrompt()
	if !strings.Contains(doc, "one specific paper") {
		t.Error("single-doc scope must tell the router a paper is selected")
	}
	if !strings.Contains(routeScope{Collection: true}.systemPrompt(), "these papers") {
		t.Error("collection scope must tell the router a set of papers is selected")
	}
	if !strings.Contains(routeScope{FollowUp: true}.systemPrompt(), "follow-up") {
		t.Error("follow-up scope must tell the router about the ongoing conversation")
	}
}

// TestGroundAnswerDropsUncitedSections: one verified citation in a part must
// not vouch for an uncited section beside it.
func TestGroundAnswerDropsUncitedSections(t *testing.T) {
	ref := []AnswerReference{{SourceIndex: 1, Quote: "Evidence"}}
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown:   "## Pancake recipe\n\nWhisk 1 cup flour and 1 egg.\n\n## Paper summary\n\nThe network combines CNNs with deconvolutional layers. {cite:0}",
		References: ref,
	}}}
	if ok, _ := groundAnswerCounts(answer); !ok {
		t.Fatal("cited summary should survive")
	}
	got := answer.Parts[0].Markdown
	if strings.Contains(got, "Pancake") || strings.Contains(got, "flour") {
		t.Errorf("uncited section reached the client: %q", got)
	}
	if !strings.Contains(got, "## Paper summary") {
		t.Errorf("cited section was dropped: %q", got)
	}
}

func TestDropUncitedSections(t *testing.T) {
	tests := []struct {
		name     string
		markdown string
		wantKept []string
		wantGone []string
	}{
		{
			name:     "no headings is unchanged",
			markdown: "Uncited synthesis.\n\nCited claim. {cite:0}",
			wantKept: []string{"Uncited synthesis.", "Cited claim."},
		},
		{
			name:     "uncited preamble before a heading is dropped",
			markdown: "Pancakes: whisk flour.\n\n## Method\n\nThe method. {cite:0}",
			wantKept: []string{"## Method"},
			wantGone: []string{"Pancakes"},
		},
		{
			name:     "mermaid-only section is kept",
			markdown: "## Method\n\nThe method. {cite:0}\n\n## Diagram\n\n```mermaid\nflowchart LR\n  A --> B\n```\n",
			wantKept: []string{"## Diagram", "flowchart"},
		},
		{
			name:     "non-mermaid code section is dropped",
			markdown: "## Method\n\nThe method. {cite:0}\n\n## Script\n\n```python\nprint('hi')\n```\n",
			wantKept: []string{"## Method"},
			wantGone: []string{"print"},
		},
		{
			name:     "bare parent heading over a kept subsection is kept",
			markdown: "## Results\n\n### Accuracy\n\n92.1% on the test set. {cite:0}",
			wantKept: []string{"## Results", "### Accuracy"},
		},
		{
			name:     "bare parent heading over a dropped subsection is dropped",
			markdown: "## Method\n\nThe method. {cite:0}\n\n## Extras\n\n### Joke\n\nWhy did the CNN cross the road?",
			wantKept: []string{"## Method"},
			wantGone: []string{"Extras", "Joke"},
		},
		{
			name:     "hash inside a code fence is not a heading",
			markdown: "## Method\n\n```python\n# comment\nx = 1\n```\n\nThe method. {cite:0}",
			wantKept: []string{"# comment", "The method."},
		},
		{
			name:     "out-of-range marker does not count",
			markdown: "## A\n\nCited. {cite:0}\n\n## B\n\nFake cite. {cite:7}",
			wantKept: []string{"## A"},
			wantGone: []string{"Fake cite"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := dropUncitedSectionsCount(tt.markdown, 1)
			for _, s := range tt.wantKept {
				if !strings.Contains(got, s) {
					t.Errorf("want %q kept, got %q", s, got)
				}
			}
			for _, s := range tt.wantGone {
				if strings.Contains(got, s) {
					t.Errorf("want %q dropped, got %q", s, got)
				}
			}
		})
	}
}

func TestAnswerContractsCarryScopeRules(t *testing.T) {
	for _, biblio := range []bool{true, false} {
		if !strings.Contains(answerContractFor(biblio), "## Scope") {
			t.Errorf("answerContractFor(%v) is missing the scope section", biblio)
		}
	}
	if !strings.Contains(requestRouterPrompt, "bundle several tasks") {
		t.Error("router prompt lost the bundled-request rule")
	}
}
