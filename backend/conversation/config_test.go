package conversation

import (
	"strings"
	"testing"
)

// TestPersonaPromptsCarryPersonaNotContract locks in the split between the two
// halves of the answer system prompt: the persona constants hold voice and
// style, while the grounding and citation rules come from answerContract at
// request time. A persona that re-stated the contract would drift from it the
// first time one of the two was edited.
func TestPersonaPromptsCarryPersonaNotContract(t *testing.T) {
	for _, prompt := range []string{answerPersonaPrompt, singleDocAnswerPersonaPrompt} {
		if !strings.Contains(prompt, "## Writing style") {
			t.Error("persona prompt should carry the persona sections")
		}
		for _, contractOnly := range []string{"## Grounding", "## Citations", "## Length and shape", "[primary]"} {
			if strings.Contains(prompt, contractOnly) {
				t.Errorf("%q belongs in answerContract, not in the persona prompt", contractOnly)
			}
		}
	}
}

// TestMaxChunksPerDocAllowsDiversity guards the relationship the retrieval
// sizing depends on: the per-document cap must leave room for several papers
// inside the top-K, or diversifyTopK can be satisfied by a single document.
func TestMaxChunksPerDocAllowsDiversity(t *testing.T) {
	if maxChunksPerDoc >= rerankTopK {
		t.Errorf("maxChunksPerDoc (%d) must be less than rerankTopK (%d)", maxChunksPerDoc, rerankTopK)
	}
	if maxChunksPerDoc > hardMaxPerDoc {
		t.Errorf("maxChunksPerDoc (%d) must not exceed hardMaxPerDoc (%d)", maxChunksPerDoc, hardMaxPerDoc)
	}
	if rerankCandidates < rerankTopK {
		t.Errorf("rerankCandidates (%d) must be at least rerankTopK (%d)", rerankCandidates, rerankTopK)
	}
}

// TestPersonaPromptsSendMathToLaTeX guards against answers that put
// variables, tensor shapes, and model names in inline code: backticks are for
// literal code only, and mathematics belongs in LaTeX, which the client renders.
func TestPersonaPromptsSendMathToLaTeX(t *testing.T) {
	for _, prompt := range []string{answerPersonaPrompt, singleDocAnswerPersonaPrompt} {
		if !strings.Contains(prompt, "Mathematics goes in LaTeX, never in backticks") {
			t.Error("persona prompt should route mathematics to LaTeX rather than inline code")
		}
		if strings.Contains(prompt, "variable names") {
			t.Error("persona prompt must not ask for variable names in backticks")
		}
	}
}

// TestPersonaPromptsShareCodeRule keeps the two personas' inline-code rule
// identical and field-neutral, so neither one steers answers toward the
// domain of its examples.
func TestPersonaPromptsShareCodeRule(t *testing.T) {
	rule := func(p string) string {
		i := strings.Index(p, "Wrap literal code in backticks:")
		if i < 0 {
			t.Fatal("persona prompt is missing the inline-code rule")
		}
		return p[i : i+strings.Index(p[i:], "\n")]
	}
	if rule(answerPersonaPrompt) != rule(singleDocAnswerPersonaPrompt) {
		t.Error("multi-doc and single-doc personas should state the same inline-code rule")
	}
}
