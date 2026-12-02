package conversation

import (
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

func TestIsNoiseSection(t *testing.T) {
	cases := []struct {
		heading string
		want    bool
	}{
		{"References", true},
		{"Bibliography", true},
		{"Acknowledgements", true},
		{"Acknowledgments", true},
		{"Funding", true},
		{"Author Contributions", true},
		{"Appendix B. References", true},
		{"Methods", false},
		{"Results", false},
		{"3.2 Experimental Setup", false},
		{"", false},
	}
	for _, c := range cases {
		got := isNoiseSection(c.heading)
		if got != c.want {
			t.Errorf("isNoiseSection(%q) = %v, want %v", c.heading, got, c.want)
		}
	}
}

func TestPromptAppendicesAlwaysIncludesEvidenceDisciplines(t *testing.T) {
	got := promptAppendices()
	for _, want := range []string{"Quantitative fidelity", "Comparison discipline", "## Rendering"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt appendices missing %q: %q", want, got)
		}
	}
}

// TestPromptAppendicesAlwaysOfferRendering pins the reason renderingAppendix is
// unconditional: whether an answer wants a table, an equation, or a diagram is
// a decision the model makes from the material. Gating it on keywords in the
// question — as this used to — meant a question that never said "diagram"
// could not get one however much the content asked for it.
func TestPromptAppendicesAlwaysOfferRendering(t *testing.T) {
	for _, query := range []string{
		"Draw a sequence diagram of the algorithm",
		"What is a transformer?",
		"",
	} {
		got := promptAppendices()
		for _, want := range []string{"## Rendering", "mermaid", "$x^2 + y^2 = z^2$", "GFM pipe tables"} {
			if !strings.Contains(got, want) {
				t.Errorf("promptAppendices() for %q missing %q", query, want)
			}
		}
	}
}

func TestVerifyNumericClaims_GroundedAndUngrounded(t *testing.T) {
	sources := []Source{
		{DocID: "d1", ChunkIndex: 0, Text: "Our model achieves 91.4% accuracy with 175B parameters."},
	}
	answer := &CitedAnswer{
		Parts: []AnswerPart{
			{Markdown: "The model reaches 91.4% accuracy on the benchmark."},               // grounded
			{Markdown: "It uses 175B parameters."},                                         // grounded
			{Markdown: "It improves over the baseline by 12.7% on the held-out test set."}, // ungrounded percentage
		},
	}
	verifyNumericClaims(answer, sources, nil, nil)
	// verifyNumericClaims is advisory (no mutation); just confirm it doesn't panic
	// and the answer body is unchanged.
	if len(answer.Parts) != 3 {
		t.Fatalf("verifyNumericClaims must not drop parts")
	}
	if !strings.Contains(answer.Parts[0].Markdown, "91.4%") {
		t.Errorf("grounded number was unexpectedly modified: %q", answer.Parts[0].Markdown)
	}
}

func TestFormatSourceBlocksOmitsNeighborsAlreadySelectedAsPrimaries(t *testing.T) {
	sources := []Source{
		{DocID: "paper", ChunkIndex: 5, Text: "PRIMARY-ONE", Page: 3},
		{DocID: "paper", ChunkIndex: 6, Text: "PRIMARY-TWO", Page: 3},
	}
	neighbors := map[string]*rag.NeighborChunk{
		neighborKey("paper", 5): {DocID: "paper", ChunkIndex: 5, Text: "PRIMARY-ONE"},
		neighborKey("paper", 6): {DocID: "paper", ChunkIndex: 6, Text: "PRIMARY-TWO"},
	}

	got := formatSourceBlocksGrouped(sources, nil, neighbors, false)
	for _, primary := range []string{"PRIMARY-ONE", "PRIMARY-TWO"} {
		if n := strings.Count(got, primary); n != 1 {
			t.Errorf("%q appears %d times; selected primaries must not be duplicated as neighbor context\n%s", primary, n, got)
		}
	}
	if strings.Contains(got, "[context before]") || strings.Contains(got, "[context after]") {
		t.Errorf("selected neighboring primaries must not render redundant context blocks\n%s", got)
	}
}

func TestDemoteNoiseSections(t *testing.T) {
	sources := []Source{
		{SectionHeading: "References", Score: 0.95},
		{SectionHeading: "Results", Score: 0.60},
	}
	out := demoteNoiseSections(sources)
	if out[0].SectionHeading != "Results" {
		t.Errorf("expected References chunk to be demoted; first heading was %q (score=%.3f)", out[0].SectionHeading, out[0].Score)
	}
}

func TestQuoteMatchesExactAndFolded(t *testing.T) {
	// Source text as pdftotext extracts it: bracketed reference marker, an
	// "fi" ligature, and a non-breaking space.
	src := "Prior work \ufb01nds that the scheduler [12] preempts on every quantum boundary,\u00a0which bounds tail latency."
	norm := normalizeForMatch(src)
	fold := foldForMatch(src)

	cases := []struct {
		name  string
		quote string
		want  bool
	}{
		{"verbatim", "the scheduler [12] preempts on every quantum boundary", true},
		{"ligature normalized by the model", "Prior work finds that the scheduler [12] preempts", true},
		{"bracketed marker stripped by the model", "the scheduler preempts on every quantum boundary", true},
		{"trailing punctuation drift", "preempts on every quantum boundary, which bounds tail latency.", true},
		{"elided with an ellipsis", "Prior work finds that the scheduler ... bounds tail latency", true},
		{"not in the source", "the scheduler never preempts a running task at all", false},
		{"empty", "", false},
		{"short fragment, punctuation drift, too little evidence", "scheduler, [12]", false},
	}
	for _, c := range cases {
		if got := quoteMatches(c.quote, norm, fold); got != c.want {
			t.Errorf("%s: quoteMatches(%q) = %v, want %v", c.name, c.quote, got, c.want)
		}
	}
}

func TestVerifyCitationsKeepsBracketStrippedQuote(t *testing.T) {
	sources := []Source{
		{DocID: "d1", ChunkIndex: 0, Text: "The PCID feature [7] allows software to avoid TLB flushes on context switch."},
	}
	answer := &CitedAnswer{
		Parts: []AnswerPart{{
			Markdown: "PCIDs avoid full flushes. {cite:0}",
			References: []AnswerReference{
				// The prompt forbade brackets in quotes for years, so models
				// strip them; the citation must survive that.
				{SourceIndex: 1, Quote: "The PCID feature allows software to avoid TLB flushes on context switch."},
			},
		}},
	}
	verifyCitations(answer, sources, nil, nil)
	if len(answer.Parts[0].References) != 1 {
		t.Fatalf("expected the bracket-stripped quote to verify, got %d references", len(answer.Parts[0].References))
	}
	if !strings.Contains(answer.Parts[0].Markdown, "{cite:0}") {
		t.Errorf("marker was removed for a reference that should have been kept: %q", answer.Parts[0].Markdown)
	}
}

func TestVerifyCitationsStillDropsFabricatedQuote(t *testing.T) {
	sources := []Source{
		{DocID: "d1", ChunkIndex: 0, Text: "The PCID feature allows software to avoid TLB flushes on context switch."},
	}
	answer := &CitedAnswer{
		Parts: []AnswerPart{{
			Markdown: "The TLB is flushed on every write. {cite:0}",
			References: []AnswerReference{
				{SourceIndex: 1, Quote: "the processor unconditionally flushes the entire TLB on each CR3 write"},
			},
		}},
	}
	verifyCitations(answer, sources, nil, nil)
	if len(answer.Parts[0].References) != 0 {
		t.Fatalf("fabricated quote must be dropped, got %d references", len(answer.Parts[0].References))
	}
	if strings.Contains(answer.Parts[0].Markdown, "{cite:") {
		t.Errorf("marker for a dropped reference must be removed: %q", answer.Parts[0].Markdown)
	}
}

func TestAnswerHistoryQuestionSection(t *testing.T) {
	hist := answerHistory{
		PreviousQuery: "How does BERT pre-train?",
		PreviousTLDR:  "BERT uses masked language modelling and next-sentence prediction.",
		Standalone:    "How does BERT's masked language modelling objective scale with model size?",
	}
	got := hist.questionSection("and how does it scale?")
	for _, want := range []string{
		"## Conversation so far",
		"How does BERT pre-train?",
		"masked language modelling and next-sentence prediction",
		"## Question",
		"and how does it scale?",
		"Resolved to: How does BERT's masked language modelling objective scale",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("question section missing %q:\n%s", want, got)
		}
	}

	plain := answerHistory{}.questionSection("What is a transformer?")
	if strings.Contains(plain, "Conversation so far") {
		t.Errorf("first turn must not carry a history block: %q", plain)
	}
	if !strings.HasSuffix(plain, "What is a transformer?") {
		t.Errorf("expected the bare question, got %q", plain)
	}
}

func TestAnswerHistoryResolvedQuery(t *testing.T) {
	withStandalone := answerHistory{Standalone: "How does BERT's MLM objective scale with model size?"}
	if got := withStandalone.resolvedQuery("and how does it scale?"); got != withStandalone.Standalone {
		t.Errorf("resolvedQuery should prefer the contextualized restatement, got %q", got)
	}
	if got := (answerHistory{}).resolvedQuery("What is a transformer?"); got != "What is a transformer?" {
		t.Errorf("a first-turn question must pass through unchanged, got %q", got)
	}
}

// TestAnswerContractReachesSystemPrompt pins the reason answerContract exists
// separately from the persona prompts. The persona carries voice and style
// only; the grounding, citation, and shape rules the pipeline depends on are
// appended from answerContract, after the persona so they win on conflict.
// Earlier versions folded these rules into the prompt itself, where they were
// quietly lost — one shipped persona had no abstention clause and no rule tying
// quotes to the [primary] block the code emits.
func TestAnswerContractReachesSystemPrompt(t *testing.T) {
	sources := []Source{{DocID: "d1", ChunkIndex: 0, Text: "Some retrieved text.", Page: 2}}

	multiMsgs, _ := buildAnswerMessages("q", sources, nil, nil, answerHistory{})
	singleMsgs, _ := buildSingleDocAnswerMessages("q", sources, "", nil, answerHistory{})

	cases := []struct {
		name    string
		system  string
		persona string
		wantSrc string
	}{
		{name: "multi-doc", system: buildMessagesSystem(t, multiMsgs), persona: answerPersonaPrompt, wantSrc: "[Paper K]"},
		{name: "single-doc", system: buildMessagesSystem(t, singleMsgs), persona: singleDocAnswerPersonaPrompt, wantSrc: "## Paper Overview"},
	}

	// Each of these was absent from the stale prompt and is a direct cause of
	// one observed failure mode: an ungrounded paragraph, a fabricated quote,
	// or a two-paragraph answer over a dozen retrieved chunks.
	required := []string{
		"[primary]",
		"Abstaining is a correct answer",
		"character-for-character",
		"Never write a \"quote\" you did not copy",
		"There is no required number of parts",
		"Draw on every",
	}

	// The mirror image of the list above: shape mandates the contract used to
	// carry ("write at least three parts, each a full paragraph"). They made
	// every answer three paragraphs long whatever the question, so they must
	// not creep back in.
	forbidden := []string{
		"at least three parts",
		"A one-paragraph answer is almost always too short",
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !strings.HasPrefix(c.system, c.persona) {
				t.Error("the persona prompt must lead the system message")
			}
			for _, want := range required {
				if !strings.Contains(c.system, want) {
					t.Errorf("contract rule missing from system prompt: %q", want)
				}
			}
			for _, unwanted := range forbidden {
				if strings.Contains(c.system, unwanted) {
					t.Errorf("shape mandate must not be in the system prompt: %q", unwanted)
				}
			}
			if !strings.Contains(c.system, c.wantSrc) {
				t.Errorf("expected the context-format section to describe %q", c.wantSrc)
			}
			if strings.Index(c.system, c.persona) > strings.Index(c.system, "## Grounding") {
				t.Error("contract must be appended after the persona so it wins on conflict")
			}
		})
	}
}

// TestAnswerContractSingleDocOmitsPaperHeader guards the pairing between the
// contract and formatSourceBlocksGrouped: the single-doc pipeline passes
// includeBiblio=false, so no [Paper K] header is emitted and the contract must
// not describe one or ask for "Authors (Year)" attribution from it.
func TestAnswerContractSingleDocOmitsPaperHeader(t *testing.T) {
	got := answerContractFor(false)
	for _, unwanted := range []string{"[Paper K]", "Per-paper attribution"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("single-doc contract must not mention %q", unwanted)
		}
	}
	if !strings.Contains(answerContractFor(true), "[Paper K]") {
		t.Error("multi-doc contract must describe the [Paper K] header it receives")
	}
}

// TestAnswerContractPrecedesAppendices checks the assembly order: persona
// prompt, then contract, then the question-driven appendices.
func TestAnswerContractPrecedesAppendices(t *testing.T) {
	sources := []Source{{DocID: "d1", ChunkIndex: 0, Text: "text", Page: 1}}
	msgs, _ := buildAnswerMessages("Draw a diagram of the architecture", sources, nil, nil, answerHistory{})
	system := buildMessagesSystem(t, msgs)

	persona := strings.Index(system, answerPersonaPrompt)
	contract := strings.Index(system, "## Grounding")
	appendix := strings.Index(system, "## Rendering")
	if persona < 0 || contract < 0 || appendix < 0 {
		t.Fatalf("missing section: persona=%d contract=%d appendix=%d", persona, contract, appendix)
	}
	if !(persona < contract && contract < appendix) {
		t.Errorf("want persona < contract < appendix, got %d, %d, %d", persona, contract, appendix)
	}
}

// buildMessagesSystem extracts the system message from a buildAnswerMessages
// result.
func buildMessagesSystem(t *testing.T, msgs []llm.Message) string {
	t.Helper()
	if len(msgs) == 0 || msgs[0].Role != "system" {
		t.Fatal("expected a leading system message")
	}
	return msgs[0].Content
}
