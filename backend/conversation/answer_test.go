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
	// verifyNumericClaims is advisory: it must not change the answer.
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
	out := demoteNoiseSections(sources, "")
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
				// Models often strip bracketed reference markers from quotes;
				// the citation must survive that.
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
		Turns: []priorTurn{
			{Query: "What is masked language modelling?", TLDR: "Predicting masked tokens.", Body: "An early answer body."},
			{Query: "How does BERT pre-train?", TLDR: "BERT uses masked language modelling and next-sentence prediction.", Body: "BERT is pre-trained with two objectives."},
		},
		Standalone: "How does BERT's masked language modelling objective scale with model size?",
	}
	got := hist.questionSection("and how does it scale?")
	for _, want := range []string{
		"## Conversation so far",
		"not sources",
		"### Turn 1",
		"What is masked language modelling?",
		"### Turn 2",
		"How does BERT pre-train?",
		"masked language modelling and next-sentence prediction",
		"BERT is pre-trained with two objectives.",
		"do not answer the previous question again",
		"## Question",
		"and how does it scale?",
		"Resolved to: How does BERT's masked language modelling objective scale",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("question section missing %q:\n%s", want, got)
		}
	}
	if strings.Index(got, "Turn 1") > strings.Index(got, "Turn 2") {
		t.Error("turns must be rendered oldest first")
	}

	plain := answerHistory{}.questionSection("What is a transformer?")
	if strings.Contains(plain, "Conversation so far") {
		t.Errorf("first turn must not carry a history block: %q", plain)
	}
	if !strings.HasSuffix(plain, "What is a transformer?") {
		t.Errorf("expected the bare question, got %q", plain)
	}

	reformat := hist
	reformat.FollowUp = followUpReformat
	if got := reformat.questionSection("make it a table"); !strings.Contains(got, "rework the previous answer") || strings.Contains(got, "do not answer the previous question again") {
		t.Errorf("a reformat follow-up must be told to rework the previous answer:\n%s", got)
	}
}

// The last answer is carried in full up to its budget; older ones are cut
// shorter, so a long thread cannot crowd the sources out of the prompt.
func TestAnswerHistoryBodyBudgets(t *testing.T) {
	long := strings.Repeat("word ", 2000)
	hist := answerHistory{Turns: []priorTurn{{Query: "q1", Body: long}, {Query: "q2", Body: long}}}
	got := hist.questionSection("q3")
	turn1 := got[strings.Index(got, "### Turn 1"):strings.Index(got, "### Turn 2")]
	turn2 := got[strings.Index(got, "### Turn 2"):]
	if n := len([]rune(turn1)); n > earlierTurnBodyRunes+200 {
		t.Errorf("earlier turn rendered %d runes, budget %d", n, earlierTurnBodyRunes)
	}
	if n := len([]rune(turn2)); n < lastTurnBodyRunes || n > lastTurnBodyRunes+800 {
		t.Errorf("last turn rendered %d runes, budget %d", n, lastTurnBodyRunes)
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

	// Each guards against a failure mode: an ungrounded paragraph, a
	// fabricated quote, or a two-paragraph answer over a dozen retrieved chunks.
	required := []string{
		"[primary]",
		"Abstaining is a correct answer",
		"character-for-character",
		"Never write a \"quote\" you did not copy",
		"There is no required number of parts",
		"Draw on every",
	}

	// Shape mandates make every answer the same length whatever the question.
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

// A quote copied from the passage next to the one cited verifies through the
// neighbour window. When that passage is a source of its own, the reference
// is moved to it, so the reader is shown where the quote comes from.
func TestVerifyCitationsReattributesQuoteToAdjacentSource(t *testing.T) {
	first := "The enclave measures its code before any secret is provisioned to it."
	second := "Attestation evidence is signed by a key fused into the processor at manufacture."
	elsewhere := "An unrelated passage about memory encryption engines and their counters."
	sources := []Source{
		{DocID: "paper", ChunkIndex: 5, Text: first, Page: 3},
		{DocID: "paper", ChunkIndex: 6, Text: second, Page: 4},
		{DocID: "other", ChunkIndex: 6, Text: elsewhere, Page: 1},
	}
	neighbors := map[string]*rag.NeighborChunk{
		neighborKey("paper", 5): {DocID: "paper", ChunkIndex: 5, Text: first},
		neighborKey("paper", 6): {DocID: "paper", ChunkIndex: 6, Text: second},
		neighborKey("paper", 7): {DocID: "paper", ChunkIndex: 7, Text: "Context after: the verifier checks the signature chain."},
	}
	answer := &CitedAnswer{Parts: []AnswerPart{{
		Markdown: "Keys are fused in {cite:0}; the verifier checks the chain {cite:1}; code is measured {cite:2}.",
		References: []AnswerReference{
			// Cites Source 1, but the words are Source 2's.
			{SourceIndex: 1, Quote: "signed by a key fused into the processor at manufacture"},
			// Only in non-source context after Source 2: verified, left in place.
			{SourceIndex: 2, Quote: "the verifier checks the signature chain"},
			// Its own passage: untouched.
			{SourceIndex: 1, Quote: "measures its code before any secret is provisioned"},
		},
	}}}

	c := verifyCitationsCount(answer, sources, neighbors)
	refs := answer.Parts[0].References
	if c.kept != 3 || c.dropped != 0 || c.reattributed != 1 {
		t.Fatalf("counts = %+v", c)
	}
	if refs[0].SourceIndex != 2 || refs[1].SourceIndex != 2 || refs[2].SourceIndex != 1 {
		t.Errorf("source indices = %d, %d, %d; want 2, 2, 1", refs[0].SourceIndex, refs[1].SourceIndex, refs[2].SourceIndex)
	}
}

func TestDemoteMetadataAndReferenceFormatChunks(t *testing.T) {
	refBlock := "ACM Reference Format:\nA. Author and B. Author. 2024. A Log-Structured Merge Tree for Tiered Storage. In Proceedings of a Systems Conference. ACM, New York, NY, USA, 14 pages. https://doi.org/10.1145/0000000.0000000"
	sources := []Source{
		{SectionHeading: rag.MetaHeading, Text: "Permission to make digital or hard copies | Copyright held by the owner", Score: 0.93},
		{SectionHeading: "", Text: refBlock, Score: 0.92},
		{SectionHeading: "Abstract", Text: "We present a compaction policy for LSM trees that halves write amplification.", Score: 0.80},
	}
	out := demoteNoiseSections(sources, "")
	if out[0].SectionHeading != "Abstract" {
		t.Fatalf("first source = %q (%.2f), want the abstract", out[0].SectionHeading, out[0].Score)
	}
}

func TestIsReferenceFormatBlock(t *testing.T) {
	block := "ACM Reference Format: C. Author. 2023. Raft Revisited. In Proceedings of a Distributed Systems Workshop. ACM, New York, NY, USA, 8 pages. https://doi.org/10.1145/1111111.1111111"
	prose := strings.Repeat("Leader election completes within two round trips in the common case, and the log is replicated to a quorum before commit. ", 6)
	cases := []struct {
		name string
		text string
		want bool
	}{
		{"block alone", block, true},
		{"block after a short line", "KEYWORDS consensus, replication\n" + block, true},
		{"block then a long introduction", block + "\n1 INTRODUCTION\n" + prose, false},
		{"no block", prose, false},
		{"phrase in passing inside prose", prose + " The ACM reference format is described elsewhere.", false},
	}
	for _, c := range cases {
		if got := isReferenceFormatBlock(c.text); got != c.want {
			t.Errorf("%s: isReferenceFormatBlock = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAnswerContractsSayMentioningIsNotDoing(t *testing.T) {
	for _, biblio := range []bool{true, false} {
		c := answerContractFor(biblio)
		for _, want := range []string{"Mentioning is not doing", "threat model or related work", "out of scope"} {
			if !strings.Contains(c, want) {
				t.Errorf("contract (biblio=%v) lacks %q", biblio, want)
			}
		}
	}
}
