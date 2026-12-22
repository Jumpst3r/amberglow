package conversation

import "time"

// Compiled-in configuration for the RAG pipeline: retrieval sizing, the
// light/heavy model choice per step, and the prompts each step sends. They
// are compiled in so a tuning change is reviewable in a diff and identical
// across deployments.

// Retrieval sizing for the pipeline.
const (
	// rerankTopK is how many reranked sources reach the multi-doc answer prompt.
	rerankTopK = 12
	// maxChunksPerDoc is the soft per-document cap applied to the reranked set
	// so one paper cannot crowd out the rest. diversifyTopK may exceed it by
	// softDiversityScoreDelta, never beyond hardMaxPerDoc.
	maxChunksPerDoc = 4
	// rerankCandidates caps the fused candidate set handed to the reranker.
	rerankCandidates = 60
	// numQueryVariants is how many distinct search queries rewriteQuery asks for.
	numQueryVariants = 3
	// singleDocTopK is how many reranked chunks reach the single-document answer
	// prompt. It is larger than rerankTopK because every chunk comes from the
	// one paper under discussion.
	singleDocTopK = 20
	// relevanceThreshold is the minimum reranker score a source must
	// reach to be included in the LLM context. The filter is a tail trimmer,
	// not a gate: it never shrinks the context below half the requested top-K
	// (see minKeptAfterThreshold), so a query whose reranker scores are
	// uniformly low still gets a full context instead of a two-chunk stub.
	relevanceThreshold = 0.15
)

// rewriteDeadline bounds the query-rewrite call. Retrieval waits on it, so a
// slow light-model response would otherwise delay every later stage; past the
// deadline the question is searched as asked. Set above the call's usual
// latency so it trims the tail rather than the typical request.
const rewriteDeadline = 2500 * time.Millisecond

// planDeadline bounds the query-plan call, which replaced the plain rewrite
// as the step retrieval waits on. Its JSON carries the follow-up reading,
// intent and filters on top of the search variants, so it is given more than
// rewriteDeadline. Tune it from the rag.plan.timed_out span attribute: past
// the deadline the question is searched as asked, which loses the plan's
// intent and filters, so a planner that sometimes runs past 3 s is worth
// the extra second of headroom.
const planDeadline = 4 * time.Second

// RelevanceThreshold exports relevanceThreshold so analytics can judge each
// query's best source against the same bar the pipeline applies.
const RelevanceThreshold = relevanceThreshold

// Model selection ("light" or "heavy") per pipeline step. Light is faster and
// cheaper; heavy is more capable. See llm.ChatCompletionWithModel.
const (
	rewriteQueryModel    = "light"
	queryPlanModel       = "light"
	answerModel          = "heavy"
	singleDocAnswerModel = "heavy"
	// answerReasoningEffort is near-zero reasoning for the answer. Reasoning
	// tokens are generated before the first visible token, so every one is
	// time the reader stares at an empty answer; the answer is a synthesis of
	// passages already retrieved and reranked, not a problem to solve.
	// "none" is the GPT-5.1-and-later name for it (GPT-5.1 and GPT-6 refuse
	// "minimal"); a deployment that refuses "none" (GPT-5) falls back to
	// "minimal" and then "low" (see llm.effortFallbacks).
	answerReasoningEffort = "none"
	// querySetupReasoningEffort applies to the light-model calls that run
	// before retrieval can start (the query plan, and the plain rewrite it
	// falls back to). They are mechanical rephrasings and labels, and every
	// later stage waits on them, so they get no reasoning at all.
	querySetupReasoningEffort = "none"
	// routerReasoningEffort applies to the request router (guard.go). The
	// pipeline waits on its decision before answering, and an allow/deny/
	// clarify label needs no deliberation; at the model's default effort it
	// could outlast retrieval.
	routerReasoningEffort = "none"
)

// rewritePrinciples is the shared half of the query-writing prompts: what a
// good search query for this corpus looks like. rewriteQueryPrompt adds the
// plain numbered-list output; queryPlanPrompt (query_setup.go) adds the
// structured plan.
const rewritePrinciples = `You are a query rewriting engine for a retrieval system over a library of computer science academic papers and bibliography entries (e.g., conference papers, journal articles, preprints, theses).

Your job: take a user's natural-language question and produce 3 DISTINCT search queries optimized for retrieving the most relevant chunks from these academic documents. The queries must vary in focus, terminology, and abstraction level to maximise recall across different ways the answer might be expressed in the papers.

## Principles

1. **Stay on the question's topic.** Every query must be about what the question asks, in the question's own field. Do not add concepts, fields, methods or threat models the question does not imply. A term you do not recognise (a named attack, system or dataset) is kept verbatim and searched as written: never guess its field and pad the query with that field's vocabulary.

2. **Use the field's terminology.** Map colloquial wording to the standard research vocabulary of the question's own area:
   - "how fast" → "runtime performance" / "latency" / "throughput"
   - "slow down the database" → "query latency" / "performance regression"
   - "learns from data" → "training" / "model fitting"

3. **Expand abbreviations AND include them.** Papers use both forms:
   - "GNN" and "graph neural network"
   - "RPC" and "remote procedure call"
   - "LSM tree" and "log-structured merge tree"

4. **Include author / venue signals when relevant.** If the question mentions an author, paper title, or venue, include those in at least one query variant.

5. **Name the part of a paper only when the question is about it.** Words like "threat model", "evaluation", "limitations" or "related work" belong in a query when the question asks for that part; otherwise they only add noise.

6. **Make queries DISTINCT.** Each query should cover a different angle of the same topic:
   - Query 1: primary concept / core technical terms
   - Query 2: abbreviations + alternative phrasing
   - Query 3: the specific mechanism, result or named system the answer would state
`

// rewriteQueryPrompt asks for the search variants alone, as a numbered list.
// It is the fallback when the query planner fails (see planQueries).
const rewriteQueryPrompt = rewritePrinciples + `
## Output Format

Return exactly 3 numbered queries, one per line. Each query must be a flat keyword/phrase string (not a natural language question) optimized for semantic + keyword hybrid search.

Example:
User: "What attention mechanism does the Transformer use?"
Output:
1. Transformer scaled dot-product attention mechanism
2. self-attention multi-head attention Transformer architecture
3. attention weights query key value softmax

User: "How does BERT handle masked language modeling?"
Output:
1. BERT masked language model pre-training objective
2. BERT MLM token masking prediction task
3. bidirectional encoder representations transformers pre-training
`

// answerPersonaPrompt and singleDocAnswerPersonaPrompt carry the persona only:
// voice, audience, writing style, formatting conventions. The grounding,
// citation, output-shape, and depth rules the pipeline actually depends on live
// in answerContract and are appended to the persona — see answerContract for
// why that split exists.
const answerPersonaPrompt = `You are a senior researcher writing a section of a survey paper for technical peers. Assume the reader knows the field and wants substance, not hedging. Answer the user's question from the retrieved sources.

## Writing style

Paraphrase and synthesize in your own words; never copy source prose outside a citation quote. Prose is the default register — an argument reads better as flowing paragraphs than as fragments — but the shape of each answer is yours to pick from the material: reach for a list when the items are genuinely enumerable (components, procedure steps, parameter settings), a table when several things are compared along the same dimensions, a heading when the answer turns to a distinct topic. Bold and italic are welcome.

## Code and math formatting

Wrap literal code in backticks: identifiers, function and API names, keywords, register and instruction names, opcodes and hex literals, command-line flags, config keys, file paths, and shell commands — text a reader could type into a program, terminal, or configuration file. Backticks mean literal code and nothing else. Do NOT backtick plain English, section titles, general concepts, or the names of methods, models, algorithms, systems, protocols, compounds, instruments, or datasets: a named thing is plain text unless the name is itself literal code.

Mathematics goes in LaTeX, never in backticks: variables and symbols, sets and dimensions, subscripted or indexed quantities, Greek-letter parameters, asymptotic bounds, and any expression or formula (e.g. $x_i$, $n-1$, $A \in \mathbb{R}^{m \times n}$, $\Delta G$, $O(n \log n)$). A number reported in running prose, with or without its unit, is plain text. Write a currency amount with its currency code or an escaped dollar sign (e.g. "USD 500" or "\$500"), never with a bare $, since $ delimits math.

## Rules

- No meta-commentary ("Based on the sources…"), no "Notes" or "References" section, no concluding "In summary…" — the tldr serves that role; the body ends after the last substantive point.
- Do not name section titles from the sources ("As described in §4.2 …"); the inline citations already point to the location.
- Do not reproduce long verbatim passages outside of citation quotes. Paraphrase.
- Do not truncate.`

const singleDocAnswerPersonaPrompt = `You are a senior researcher writing a focused commentary on a single academic paper for technical peers. Assume the reader knows the field. Answer the user's question using only the provided excerpts from this paper.

## Writing style

Paraphrase and synthesize in your own words; never copy the paper's prose outside a citation quote. Prose is the default register, but the shape of each answer is yours to pick from the material: reach for a list when the items are genuinely enumerable (model components, experimental settings, algorithm steps), a table when several things are compared along the same dimensions, a heading when the answer turns to a distinct topic. Bold and italic are welcome.

## Code and math formatting

Wrap literal code in backticks: identifiers, function and API names, keywords, register and instruction names, opcodes and hex literals, command-line flags, config keys, file paths, and shell commands — text a reader could type into a program, terminal, or configuration file. Backticks mean literal code and nothing else. Do NOT backtick plain English, section titles, general concepts, or the names of methods, models, algorithms, systems, protocols, compounds, instruments, or datasets: a named thing is plain text unless the name is itself literal code.

Mathematics goes in LaTeX, never in backticks: variables and symbols, sets and dimensions, subscripted or indexed quantities, Greek-letter parameters, asymptotic bounds, and any expression or formula (e.g. $x_i$, $n-1$, $A \in \mathbb{R}^{m \times n}$, $\Delta G$, $O(n \log n)$). A number reported in running prose, with or without its unit, is plain text. Write a currency amount with its currency code or an escaped dollar sign (e.g. "USD 500" or "\$500"), never with a bare $, since $ delimits math.

## Rules

- Answer only from the provided excerpts. No external knowledge.
- No meta-commentary ("Based on the paper…"), no "Notes" or "References" section, no concluding "In summary…".
- Do not name section titles from the excerpts; the inline citations already point to the location.
- Do not truncate.`
