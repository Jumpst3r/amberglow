/**
 * Candidate questions are stored on individual documents, but the new-chat
 * page can search a whole library or collection. Keep the suggestions useful
 * for that wider scope instead of presenting a single-paper prompt such as
 * "What does this study do?".
 */

type QuestionScope = "library" | "collection" | "collections" | "paper" | "papers" | "selection";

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

  // Common forms in questions stored by older versions. Rewrite the grammar
  // as well as the noun so we do not end up with "does the papers".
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

/** Words too common in questions to say what one is about. */
const NOT_TOPICS = new Set([
  "what", "which", "where", "when", "does", "this", "that", "these", "those", "with", "from", "into", "about",
  "their", "there", "they", "them", "have", "used", "using", "between", "compare", "compared", "other", "more",
  "most", "than", "how", "why", "paper", "papers", "study", "studies", "approach", "method", "methods", "work",
  "proposed", "propose", "authors", "results", "main", "role", "affect", "effect", "impact",
]);

/** The words a question is about: "Why does batch normalization speed up
 *  training?" → batch, normalization, speed, training. */
function topicWords(question: string): Set<string> {
  const words = question.toLowerCase().split(/[^\p{L}\p{N}]+/u);
  return new Set(
    words
      .filter((w) => w.length >= 4 && !NOT_TOPICS.has(w))
      .map((w) => (w.length > 4 && w.endsWith("s") && !w.endsWith("ss") ? w.slice(0, -1) : w)),
  );
}

/** Two questions about the same thing: they share two topic words. */
function sameTopic(a: Set<string>, b: Set<string>): boolean {
  let shared = 0;
  for (const w of a) if (b.has(w) && ++shared >= 2) return true;
  return false;
}

/**
 * Return a stable, de-duplicated set of scope-aware candidates.
 *
 * The library's stored questions come one paper at a time, so a few of them
 * can all be about one topic (three on batch normalization). At most half
 * the starts are stored questions, each on a topic of its own; the rest are
 * questions about the whole scope ("What are the main themes…"), which are
 * also the fallback when old cached questions are all document-specific.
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

  const storedMax = Math.max(1, Math.ceil(max / 2));
  const topics: Set<string>[] = [];
  for (const raw of questions) {
    if (result.length >= storedMax) break;
    const question = scopeQuestion(raw, scope);
    if (!question || seen.has(question)) continue;
    const words = topicWords(raw);
    if (topics.some((t) => sameTopic(t, words))) continue;
    seen.add(question);
    topics.push(words);
    result.push(question);
  }
  for (const question of fallbackQuestions(scope)) {
    if (result.length >= max) break;
    if (seen.has(question)) continue;
    seen.add(question);
    result.push(question);
  }

  return result;
}
