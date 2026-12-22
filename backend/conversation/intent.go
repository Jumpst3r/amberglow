package conversation

import "context"

// How each kind of question spends retrieval and the answer model's effort.
//
// A lookup wants depth on one topic: a dozen passages, several from the same
// paper when that paper is the one that answers. A survey or a list of papers
// wants breadth, so it reaches the reranker with more candidates spread over
// more papers and keeps fewer passages from each. A comparison is retrieved
// side by side (retrieveCompare), so each compared item gets its share of the
// context instead of whichever side the corpus happens to say more about.

// retrievalShape sizes one retrieval.
type retrievalShape struct {
	// topK is how many reranked sources reach the answer prompt.
	topK int
	// perDoc is the soft per-paper cap diversifyTopK applies to them.
	perDoc int
	// candidates is how many fused candidates go to the reranker.
	candidates int
	// candidatePerDoc caps one paper's share of those candidates (0: none).
	candidatePerDoc int
	// rerankHeadroom is how many reranked sources beyond topK the reranker
	// returns for diversification to choose from (0: topK more). The
	// reranker bills by the documents sent, not by how many it returns, so
	// more headroom costs nothing.
	rerankHeadroom int
	// docsFirst diversifies with diversifyDocsFirst instead of
	// diversifyTopK: every relevant paper gets its best passage before any
	// paper gets a second.
	docsFirst bool
}

func shapeFor(intent questionIntent) retrievalShape {
	switch intent {
	case intentCompare:
		return retrievalShape{topK: 16, perDoc: maxChunksPerDoc, candidates: rerankCandidates}
	case intentSurvey:
		return retrievalShape{topK: 16, perDoc: 2, candidates: 80, candidatePerDoc: 4}
	case intentListPapers:
		// A list of papers is judged by the papers it names: each relevant
		// paper's best passage first (docsFirst), chosen from 60 reranked
		// passages rather than 40.
		return retrievalShape{topK: 20, perDoc: 1, candidates: 100, candidatePerDoc: 3, rerankHeadroom: 40, docsFirst: true}
	default:
		return retrievalShape{topK: rerankTopK, perDoc: maxChunksPerDoc, candidates: rerankCandidates}
	}
}

// synthesisReasoningEffort is the answer model's effort for questions whose
// answer has to be organised across papers (comparisons, surveys, lists).
// Unlike a lookup, structuring those is real work, and a little reasoning
// buys a better-organised answer for a short delay before the first token.
const synthesisReasoningEffort = "low"

func effortFor(intent questionIntent) string {
	switch intent {
	case intentCompare, intentSurvey, intentListPapers:
		return synthesisReasoningEffort
	default:
		return answerReasoningEffort
	}
}

type answerEffortKey struct{}

// withAnswerEffort sets the reasoning effort answer-writing calls under ctx
// use (generation, revision, grounding repair).
func withAnswerEffort(ctx context.Context, effort string) context.Context {
	if effort == "" {
		return ctx
	}
	return context.WithValue(ctx, answerEffortKey{}, effort)
}

// answerEffort is the reasoning effort for an answer-writing call: the one
// the pipeline chose for this question, else answerReasoningEffort.
func answerEffort(ctx context.Context) string {
	if e, ok := ctx.Value(answerEffortKey{}).(string); ok && e != "" {
		return e
	}
	return answerReasoningEffort
}

// surveyAppendix shapes an answer that spans many papers.
const surveyAppendix = `## Survey question

The question asks for an overview across the literature. Organise the answer by approach, theme or line of work rather than paper by paper, say which papers belong to each with "Authors (Year)" attribution, and draw on the breadth of the sources: an overview resting on one or two papers while others speak to the topic is incomplete.`

// listPapersAppendix shapes an answer that names the papers on a topic.
const listPapersAppendix = `## Paper list question

The question asks which papers in the library discuss something. Answer with the papers: for each relevant paper among the sources, name it ("Authors (Year)", and its title when that helps), say in a sentence how it treats the topic, and cite the passage that shows it. Leave out papers whose passages do not bear on the topic, and do not claim the list is complete: it covers what retrieval surfaced.`

// weakEvidenceAppendix replaces a canned refusal when retrieval found only
// loosely related passages: the reader learns what the library lacks and gets
// whatever it does support, instead of a dead end.
const weakEvidenceAppendix = `## Thin evidence

The library holds little that bears directly on this question: the sources above are the closest passages retrieval found, and they may only touch on it. Open the answer by saying plainly what the sources do not cover, then give only what they do support, cited as usual. Do not stretch a loosely related passage into an answer to the question; if nothing above is relevant at all, abstain as described under Grounding.`

// weakEvidenceMessage is the banner shown with a thin-evidence answer.
const weakEvidenceMessage = "Your library has little that addresses this question directly, so this answer draws on the closest passages found and says what they don't cover."

// answerGuidance returns the conditional prompt sections for this question,
// appended to the answer system prompt.
func answerGuidance(intent questionIntent, weak bool) []string {
	var out []string
	switch intent {
	case intentSurvey:
		out = append(out, surveyAppendix)
	case intentListPapers:
		out = append(out, listPapersAppendix)
	}
	if weak {
		out = append(out, weakEvidenceAppendix)
	}
	return out
}
