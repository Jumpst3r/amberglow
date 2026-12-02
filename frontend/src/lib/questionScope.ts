/**
 * Candidate questions are stored on individual documents, but the new-chat
 * page can search a whole library or collection. Keep the suggestions useful
 * for that wider scope instead of presenting a single-paper prompt such as
 * "What does this study do?".
 */

export type QuestionScope = "library" | "collection" | "collections" | "paper" | "papers" | "selection";

export function questionScopeFor(activeCollections: string[], docIds: string[] = []): QuestionScope {
  if (docIds.length > 0) {
    if (activeCollections.length > 0) return "selection";
    return docIds.length === 1 ? "paper" : "papers";
  }
  if (activeCollections.length === 0) return "library";
  return activeCollections.length === 1 ? "collection" : "collections";
}

interface ScopeCopy {
  context: string;
  papers: string;
}

const SCOPE_COPY: Record<QuestionScope, ScopeCopy> = {
  library: { context: "your library", papers: "the papers in your library" },
  collection: { context: "this collection", papers: "the papers in this collection" },
  collections: { context: "these collections", papers: "the papers in these collections" },
  paper: { context: "this paper", papers: "this paper" },
  papers: { context: "these papers", papers: "these papers" },
  selection: { context: "your selection", papers: "the selected papers" },
};

/** Hand-picked papers get their own starts: the library's stored questions
 *  are about other papers, and "Across this paper, …" is not English. */
const PICKED_PAPER_QUESTIONS: Partial<Record<QuestionScope, string[]>> = {
  paper: [
    "What is the main contribution of this paper?",
    "How is the method evaluated, and what are the results?",
    "What are the limitations of this paper?",
    "What open questions does this paper leave?",
  ],
  papers: [
    "How do these papers differ in their approach?",
    "Where do these papers agree or disagree?",
    "What are the key findings across these papers?",
    "What gaps or open questions emerge across these papers?",
  ],
};

function lowerFirst(value: string): string {
  return value.length > 0 ? value[0].toLowerCase() + value.slice(1) : value;
}

/** Turn a document-level question into one that is meaningful for the active corpus. */
function scopeQuestion(question: string, scope: ScopeCopy): string | null {
  const trimmed = question.trim();
  if (!trimmed) return null;

  // These are the common forms produced by the older summary prompt. Rewrite
  // the grammar as well as the noun so we do not end up with "does the papers".
  if (/^what does this (?:study|paper|document) do\??$/i.test(trimmed)) {
    return `What do ${scope.papers} do?`;
  }
  if (/^what is this (?:study|paper|document) about\??$/i.test(trimmed)) {
    return `What are ${scope.papers} about?`;
  }
  if (/^how does this (?:study|paper|document) work\??$/i.test(trimmed)) {
    return `How do ${scope.papers} work?`;
  }

  // A remaining singular-source reference is not safe to show on a corpus
  // chat. Pronoun-only questions are equally ambiguous ("How does it work?").
  if (/\bthis (?:study|paper|document)\b/i.test(trimmed) || /\b(?:it|its)\b/i.test(trimmed)) {
    return null;
  }

  // The whole library is what a question means by default: no anchor needed.
  if (scope === SCOPE_COPY.library) return trimmed;
  // Narrower corpora get an explicit anchor, so the question says what it covers.
  return `Across ${scope.context}, ${lowerFirst(trimmed)}`;
}

function fallbackQuestions(scope: ScopeCopy): string[] {
  return [
    `What are the main themes in ${scope.context}?`,
    `What are the key findings across ${scope.context}?`,
    `Where do ${scope.papers} agree or disagree?`,
    `What gaps or open questions emerge across ${scope.context}?`,
  ];
}

/**
 * Return a stable, de-duplicated set of scope-aware candidates. Fallbacks are
 * intentional: old cached questions may all be document-specific, and the
 * new-conversation page should still offer useful starts in that case.
 */
export function scopeCandidateQuestions(
  questions: string[],
  activeCollections: string[],
  max = 4,
  docIds: string[] = [],
): string[] {
  if (max <= 0) return [];

  const kind = questionScopeFor(activeCollections, docIds);
  const picked = PICKED_PAPER_QUESTIONS[kind];
  if (picked) return picked.slice(0, max);
  // The library's stored questions describe whatever the collections hold;
  // with hand-picked papers mixed in they would point at the wrong papers.
  if (kind === "selection") questions = [];
  const scope = SCOPE_COPY[kind];
  const seen = new Set<string>();
  const result: string[] = [];

  for (const question of [...questions.map((q) => scopeQuestion(q, scope)), ...fallbackQuestions(scope)]) {
    if (!question || seen.has(question)) continue;
    seen.add(question);
    result.push(question);
    if (result.length >= max) break;
  }

  return result;
}
