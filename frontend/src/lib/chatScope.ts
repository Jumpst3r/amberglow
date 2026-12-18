/**
 * What a chat is asked against: some collections, some individual papers, or,
 * when both are empty, the whole library.
 *
 * Kept free of React so the selection rules are unit-testable and the same
 * semantics back the desktop composer, the phone's ask screen and the
 * library's "Ask about these" action.
 *
 * The rules mirror what the backend searches:
 *   • the scope is the union of every collection (with everything nested
 *     under it) and every hand-picked paper;
 *   • a collection shared with the reader is indexed under its owner, so it
 *     is searched on its own: picking one replaces the rest of the scope,
 *     and picking anything of the reader's own drops it.
 */
import { ancestorPaths, collectionLabel, compareCollectionPathsBy, isInCollection, parentCollectionPath } from "./collectionTree";
import { fuzzyScore, fuzzyScoreLoose, normalizeText, WEAK_MATCH } from "./fuzzy";
import { shortAuthors } from "./authors";

export interface ChatScope {
  /** Own collection paths, or `shared:<id>` for a collection shared with the reader. */
  collections: string[];
  /** Individual papers of the reader's own. */
  docIds: string[];
}

export const EMPTY_SCOPE: ChatScope = { collections: [], docIds: [] };

/** The minimum a scope needs to know about a paper. */
export interface ScopeDoc {
  id: string;
  description: string;
  file_name: string;
  authors: string;
  pub_year?: string;
  collection: string;
  collections?: string[];
  created_at: string;
}

export interface ScopeSharedCollection {
  /** `shared:<id>` */
  key: string;
  label: string;
  owner: string;
  count: number;
}

/** Everything the composer can scope a chat to. */
export interface ScopeSources {
  /** Own collection paths. */
  collections: string[];
  shared: ScopeSharedCollection[];
  /** Own papers. */
  docs: ScopeDoc[];
  /** Each own collection's `sort_order`, so the picker lists collections in
   *  the sidebar's order. Without it, by name. */
  collectionOrder?: ReadonlyMap<string, number>;
}

export const isSharedKey = (key: string) => key.startsWith("shared:");

export function isScopeEmpty(scope: ChatScope): boolean {
  return scope.collections.length === 0 && scope.docIds.length === 0;
}

export function docTitle(doc: Pick<ScopeDoc, "description" | "file_name">): string {
  return doc.description?.trim() || doc.file_name || "Untitled paper";
}

/** A name a paper can go by in a sentence: the part of its title before a
 *  colon ("ColBERT", "FlashAttention"), or its first few words. */
export function shortDocTitle(doc: Pick<ScopeDoc, "description" | "file_name">): string {
  const title = docTitle(doc);
  const head = title.split(/:\s/)[0].trim();
  if (head.length > 0 && head.length <= 40) return head;
  const words = title.split(/\s+/);
  return words.length <= 5 ? title : `${words.slice(0, 5).join(" ")}…`;
}

/**
 * The scope as a line of names, for the header above an answer:
 * "1 collection + 3 papers: Transformers · ColBERT · Self-RAG +1". A single
 * collection or paper is just its name.
 */
function scopeDescription(scope: ChatScope, sources: ScopeSources, maxNames = 3): string {
  if (isScopeEmpty(scope)) return "All papers";
  if (scope.collections.length + scope.docIds.length === 1) return scopeSummary(scope, sources);
  const names = [
    ...scope.collections.map((c) =>
      isSharedKey(c) ? sources.shared.find((x) => x.key === c)?.label ?? "Shared collection" : collectionLabel(c),
    ),
    ...scope.docIds.map((id) => {
      const doc = sources.docs.find((d) => d.id === id);
      return doc ? shortDocTitle(doc) : "Paper";
    }),
  ];
  // Lead with the count, so it survives when the line is truncated.
  const shown = names.slice(0, maxNames).join(" · ");
  const list = names.length > maxNames ? `${shown} +${names.length - maxNames}` : shown;
  return `${scopeSummary(scope, sources)}: ${list}`;
}

/** The label a conversation carries for its scope, or undefined for the whole
 *  library. One paper is named in full (it titles a paper chat); a set is
 *  described by its first few names. */
export function chatScopeLabel(scope: ChatScope, sources: ScopeSources): string | undefined {
  if (isScopeEmpty(scope)) return undefined;
  return scope.collections.length === 0 && scope.docIds.length === 1
    ? scopeSummary(scope, sources)
    : scopeDescription(scope, sources);
}

function docCollections(doc: ScopeDoc): string[] {
  const all = doc.collections && doc.collections.length > 0 ? doc.collections : [doc.collection];
  return all.filter(Boolean);
}

/** The selected collection that already includes `path` through nesting, if any. */
export function coveringCollection(scope: ChatScope, path: string): string | null {
  for (const ancestor of ancestorPaths(path)) {
    if (scope.collections.includes(ancestor)) return ancestor;
  }
  return null;
}

/** The selected collection a paper is already searched through, if any. */
export function docCoveredBy(scope: ChatScope, doc: ScopeDoc): string | null {
  for (const c of docCollections(doc)) {
    for (const selected of scope.collections) {
      if (!isSharedKey(selected) && isInCollection(c, selected)) return selected;
    }
  }
  return null;
}

/** Add or remove a collection, keeping the scope minimal and searchable. */
export function toggleCollection(scope: ChatScope, key: string, docs: ScopeDoc[] = []): ChatScope {
  if (scope.collections.includes(key)) {
    return { ...scope, collections: scope.collections.filter((c) => c !== key) };
  }
  if (isSharedKey(key)) return { collections: [key], docIds: [] };

  // A collection selected under one already chosen adds nothing.
  if (coveringCollection(scope, key)) return scope;

  // Children of the new collection, and papers it already contains, are now
  // implied by it: drop them so the chips say what is actually being asked.
  const collections = [
    ...scope.collections.filter((c) => !isSharedKey(c) && !isInCollection(c, key)),
    key,
  ];
  const byId = new Map(docs.map((d) => [d.id, d]));
  const docIds = scope.docIds.filter((id) => {
    const doc = byId.get(id);
    return !doc || !docCollections(doc).some((c) => isInCollection(c, key));
  });
  return { collections, docIds };
}

/** Add or remove a single paper. */
export function toggleDoc(scope: ChatScope, id: string): ChatScope {
  if (scope.docIds.includes(id)) {
    return { ...scope, docIds: scope.docIds.filter((d) => d !== id) };
  }
  return {
    collections: scope.collections.filter((c) => !isSharedKey(c)),
    docIds: [...scope.docIds, id],
  };
}

/** Number of papers a question will be answered from. */
export function scopeDocCount(scope: ChatScope, sources: ScopeSources): number {
  if (isScopeEmpty(scope)) return sources.docs.length;
  let shared = 0;
  const own = scope.collections.filter((c) => {
    if (!isSharedKey(c)) return true;
    shared += sources.shared.find((s) => s.key === c)?.count ?? 0;
    return false;
  });
  const picked = new Set(scope.docIds);
  let ownCount = 0;
  for (const doc of sources.docs) {
    if (picked.has(doc.id) || docCollections(doc).some((dc) => own.some((c) => isInCollection(dc, c)))) {
      ownCount++;
    }
  }
  return ownCount + shared;
}

/** Papers in each own collection, its subtree included. */
export function collectionCounts(sources: ScopeSources): Map<string, number> {
  const counts = new Map<string, number>();
  for (const path of sources.collections) counts.set(path, 0);
  for (const doc of sources.docs) {
    // A paper filed in two collections under one parent counts once there.
    const seen = new Set<string>();
    for (const c of docCollections(doc)) {
      for (const p of [...ancestorPaths(c), c]) {
        if (seen.has(p) || !counts.has(p)) continue;
        seen.add(p);
        counts.set(p, (counts.get(p) ?? 0) + 1);
      }
    }
  }
  return counts;
}

/** A short description of the scope, for summaries and the phone. */
export function scopeSummary(scope: ChatScope, sources: ScopeSources): string {
  if (isScopeEmpty(scope)) return "All papers";
  const names = scope.collections.map((c) =>
    isSharedKey(c) ? sources.shared.find((s) => s.key === c)?.label ?? "Shared collection" : collectionLabel(c),
  );
  const nCols = scope.collections.length;
  const nDocs = scope.docIds.length;
  if (nDocs === 0 && nCols === 1) return names[0];
  if (nCols === 0 && nDocs === 1) {
    const doc = sources.docs.find((d) => d.id === scope.docIds[0]);
    return doc ? docTitle(doc) : "1 paper";
  }
  const parts: string[] = [];
  if (nCols) parts.push(`${nCols} collection${nCols === 1 ? "" : "s"}`);
  if (nDocs) parts.push(`${nDocs} paper${nDocs === 1 ? "" : "s"}`);
  return parts.join(" + ");
}

// ── Picker items ──────────────────────────────────────────────

export type PickerItem =
  | { kind: "section"; key: string; label: string; note?: string }
  | {
      kind: "collection";
      key: string;
      label: string;
      /** Parent path, shown when the list is flattened by a search. */
      context?: string;
      depth: number;
      hasChildren: boolean;
      expanded: boolean;
      count: number;
    }
  | { kind: "shared"; key: string; label: string; owner: string; count: number }
  | { kind: "doc"; key: string; label: string; meta: string };

export type SelectablePickerItem = Exclude<PickerItem, { kind: "section" }>;

export const isSelectable = (item: PickerItem): item is SelectablePickerItem => item.kind !== "section";

const RECENT_PAPERS = 5;
const MAX_MATCHED_PAPERS = 25;
const MAX_MATCHED_COLLECTIONS = 12;

/** "Example & Sample · 2020": authors the way the library's rows give them. */
function docMeta(doc: ScopeDoc): string {
  return [shortAuthors(doc.authors ?? ""), doc.pub_year].filter(Boolean).join(" · ");
}

/**
 * How well a picker query matches a paper. The title leads; then an author
 * ("khattab"); then a mix across fields ("khattab 2020", "attention 2017"),
 * so a paper can be found by whatever the reader remembers of it.
 */
export function docSearchScore(query: string, doc: ScopeDoc): number {
  const title = docTitle(doc);
  const byTitle = fuzzyScoreLoose(query, title);
  const byAuthor = doc.authors ? fuzzyScore(query, doc.authors) - 200 : 0;
  const combined = fuzzyScore(query, [title, doc.authors, doc.pub_year].filter(Boolean).join(" "));
  // Only the word-level rungs count across fields: a raw substring of the
  // joined string would match across the seam between title and authors.
  const byFields = combined >= 600 && combined <= 700 ? combined - 150 : 0;
  return Math.max(byTitle, byAuthor, byFields, 0);
}

/**
 * The rows the picker shows. With no query: the collection tree (collapsed to
 * what the reader expanded), shared collections, and the newest papers. With a
 * query: the best matches of each kind, flattened, collections named with
 * their parent so "Week 1" can be told apart from another "Week 1".
 */
export function buildPickerItems(
  query: string,
  sources: ScopeSources,
  expanded: ReadonlySet<string>,
  scope: ChatScope = EMPTY_SCOPE,
): PickerItem[] {
  const counts = collectionCounts(sources);
  const items: PickerItem[] = [];
  const q = query.trim();
  const sorted = [...sources.collections].sort(compareCollectionPathsBy(sources.collectionOrder));
  const hasChildren = (path: string) => sorted.some((c) => parentCollectionPath(c) === path);

  if (!q) {
    if (sorted.length > 0) {
      items.push({ kind: "section", key: "§collections", label: "Collections" });
      for (const path of sorted) {
        // Shown only when every ancestor is expanded.
        if (!ancestorPaths(path).every((a) => expanded.has(a))) continue;
        items.push({
          kind: "collection",
          key: path,
          label: collectionLabel(path),
          depth: ancestorPaths(path).length,
          hasChildren: hasChildren(path),
          expanded: expanded.has(path),
          count: counts.get(path) ?? 0,
        });
      }
    }
    if (sources.shared.length > 0) {
      items.push({ kind: "section", key: "§shared", label: "Shared with you", note: "searched on its own" });
      for (const s of sources.shared) items.push({ kind: "shared", ...s });
    }
    // Papers already picked come first, so every one of them can be seen and
    // unticked here; the newest of the rest fill in after.
    const picked = new Set(scope.docIds);
    const selected = sources.docs.filter((d) => picked.has(d.id));
    const recent = [...sources.docs]
      .filter((d) => !picked.has(d.id))
      .sort((a, b) => b.created_at.localeCompare(a.created_at))
      .slice(0, RECENT_PAPERS);
    if (selected.length + recent.length > 0) {
      items.push({
        kind: "section",
        key: "§papers",
        label: selected.length > 0 ? "Papers" : "Recent papers",
        note: "type to search all",
      });
      for (const d of [...selected, ...recent]) items.push({ kind: "doc", key: d.id, label: docTitle(d), meta: docMeta(d) });
    }
    return items;
  }

  // Weak matches (skeletons, scattered letters) only fill a list that would
  // otherwise be empty; beside a real hit they read as noise.
  const scoredCollections = sorted.map((path) => ({ path, score: Math.max(fuzzyScoreLoose(q, collectionLabel(path)), fuzzyScore(q, path) - 100) }));
  const scoredShared = sources.shared.map((s) => ({ s, score: fuzzyScoreLoose(q, s.label) }));
  const scoredDocs = sources.docs.map((d) => ({ d, score: docSearchScore(q, d) }));
  const anyStrong = [...scoredCollections, ...scoredShared, ...scoredDocs].some((m) => m.score >= WEAK_MATCH);
  const floor = anyStrong ? WEAK_MATCH : 1;

  const matchedCollections = scoredCollections
    .filter((m) => m.score >= floor)
    .sort((a, b) => b.score - a.score || compareCollectionPathsBy(sources.collectionOrder)(a.path, b.path))
    .slice(0, MAX_MATCHED_COLLECTIONS);
  if (matchedCollections.length > 0) {
    items.push({ kind: "section", key: "§collections", label: "Collections" });
    for (const { path } of matchedCollections) {
      items.push({
        kind: "collection",
        key: path,
        label: collectionLabel(path),
        context: parentCollectionPath(path) || undefined,
        depth: 0,
        hasChildren: false,
        expanded: false,
        count: counts.get(path) ?? 0,
      });
    }
  }

  const matchedShared = scoredShared.filter((m) => m.score >= floor).map((m) => m.s);
  if (matchedShared.length > 0) {
    items.push({ kind: "section", key: "§shared", label: "Shared with you", note: "searched on its own" });
    for (const s of matchedShared) items.push({ kind: "shared", ...s });
  }

  const matchedDocs = scoredDocs
    .filter((m) => m.score >= floor)
    .sort((a, b) => b.score - a.score);
  if (matchedDocs.length > 0) {
    const more = matchedDocs.length - MAX_MATCHED_PAPERS;
    matchedDocs.length = Math.min(matchedDocs.length, MAX_MATCHED_PAPERS);
    items.push({ kind: "section", key: "§papers", label: "Papers", note: more > 0 ? `best ${MAX_MATCHED_PAPERS} of ${MAX_MATCHED_PAPERS + more}` : undefined });
    for (const { d } of matchedDocs) items.push({ kind: "doc", key: d.id, label: docTitle(d), meta: docMeta(d) });
  }
  return items;
}

// ── Suggestions from the question ─────────────────────────────

const STOPWORDS = new Set(
  ("about above after again against also among an and any are because been before being between both but can could " +
    "did does doing down during each from further had has have having here how into its just more most much need " +
    "only other over paper papers same should some such than that their them then there these they this those " +
    "through under until very was were what when where which while who whom why will with work works would your " +
    "approach approaches method methods using used use compare between versus difference differences main key").split(" "),
);

function contentTokens(text: string): string[] {
  return normalizeText(text)
    .split(" ")
    .filter((t) => t.length >= 4 && !STOPWORDS.has(t) && !/^\d+$/.test(t));
}

/** Whether a question word names a word of a title: one is the other's stem. */
function tokenHits(q: string, t: string): boolean {
  if (q === t) return true;
  const [short, long] = q.length <= t.length ? [q, t] : [t, q];
  return short.length >= 5 && long.startsWith(short);
}

interface ScopeSuggestion {
  kind: "collection" | "doc";
  key: string;
  label: string;
}

/**
 * Collections and papers the question seems to be about, so the reader can
 * narrow the scope in one click instead of hunting for them. Deliberately
 * conservative: a suggestion that is plainly off reads as noise, so a paper
 * needs two distinct title words in the question (or one long, distinctive
 * one) before it is offered.
 */
export function suggestScope(question: string, sources: ScopeSources, scope: ChatScope, max = 3): ScopeSuggestion[] {
  const qTokens = [...new Set(contentTokens(question))];
  if (qTokens.length === 0) return [];
  if (scope.collections.some(isSharedKey)) return [];

  const scored: (ScopeSuggestion & { score: number })[] = [];

  for (const path of sources.collections) {
    if (scope.collections.includes(path) || coveringCollection(scope, path)) continue;
    const labelTokens = contentTokens(collectionLabel(path));
    if (labelTokens.length === 0) continue;
    const hits = labelTokens.filter((lt) => qTokens.some((qt) => tokenHits(qt, lt))).length;
    // Every word of a short label, or most of a longer one.
    if (hits === 0 || hits / labelTokens.length < 0.5) continue;
    scored.push({ kind: "collection", key: path, label: collectionLabel(path), score: 100 + hits * 10 - ancestorPaths(path).length });
  }

  for (const doc of sources.docs) {
    if (scope.docIds.includes(doc.id) || docCoveredBy(scope, doc)) continue;
    const titleTokens = new Set(contentTokens(docTitle(doc)));
    const hit = [...titleTokens].filter((tt) => qTokens.some((qt) => tokenHits(qt, tt)));
    const distinctive = hit.some((t) => t.length >= 8);
    if (hit.length >= 2 || distinctive) {
      scored.push({ kind: "doc", key: doc.id, label: docTitle(doc), score: hit.length * 10 + (distinctive ? 5 : 0) });
    }
  }

  // A paper inside a suggested collection would be offered twice over.
  const suggestedCollections = scored.filter((s) => s.kind === "collection").map((s) => s.key);
  const byId = new Map(sources.docs.map((d) => [d.id, d]));
  return scored
    .filter((s) => {
      if (s.kind !== "doc") return true;
      const doc = byId.get(s.key);
      return !doc || !docCollections(doc).some((c) => suggestedCollections.some((sc) => isInCollection(c, sc)));
    })
    .sort((a, b) => b.score - a.score || a.label.localeCompare(b.label))
    .slice(0, max)
    .map(({ kind, key, label }) => ({ kind, key, label }));
}

/**
 * The name a pick made with "@" leaves in the question: a paper's short name
 * ("ColBERT"), a collection's own name. The pick also scopes the chat, but
 * the question is saved and titled as typed, so it has to read as a sentence
 * without the chip beside it.
 */
export function mentionLabel(kind: "collection" | "shared" | "doc", key: string, sources: ScopeSources): string {
  if (kind === "doc") {
    const doc = sources.docs.find((d) => d.id === key);
    return doc ? inlineDocName(doc) : "this paper";
  }
  if (kind === "shared") return sources.shared.find((s) => s.key === key)?.label ?? "this collection";
  return collectionLabel(key);
}

/** Small words a cut title must not end on ("Sparse Lattice Methods for"). */
const DANGLING = /^(?:a|an|the|of|for|in|on|to|and|or|with|by|from|at|via|as|is|are|its|towards?)$/i;

/** A paper's name inside a sentence: its short name ("ColBERT"), or, for a
 *  title with none, its first few words without a trailing "…" or "for". */
function inlineDocName(doc: Pick<ScopeDoc, "description" | "file_name">): string {
  const title = docTitle(doc);
  const head = title.split(/:\s/)[0].trim();
  if (head.length > 0 && head.length <= 40) return head;
  const words = title.split(/\s+/).slice(0, 4);
  while (words.length > 1 && DANGLING.test(words[words.length - 1])) words.pop();
  return words.join(" ").replace(/[,;:.–—-]+$/, "");
}

/** "A", "A and B", "A, B and C". */
export function joinNames(names: string[]): string {
  if (names.length <= 1) return names[0] ?? "";
  return `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
}

/**
 * Puts `label` into `text` in place of `text.slice(start, end)` (the "@word"
 * being typed), spaced like a word: one space on each side where a word
 * follows or precedes, none before punctuation, and never two in a row.
 * Returns the new text and where the caret goes (after the label and its
 * trailing space, ready for the next word).
 */
export function insertMention(text: string, start: number, end: number, label: string): { text: string; caret: number } {
  let before = text.slice(0, start);
  let after = text.slice(end);
  if (!label) {
    // Nothing to put back: close the gap the mention leaves.
    if (/\s$/.test(before) && /^\s/.test(after)) after = after.replace(/^\s+/, "");
    if (before.trim() === "") before = "";
    return { text: before + after, caret: before.length };
  }
  if (before && !/\s$/.test(before)) before += " ";
  // A word or the end follows: one space after the label. Punctuation
  // follows: none. A space already follows: that one, and the caret after it.
  if (/^\s/.test(after)) after = after.replace(/^[ \t]+/, " ");
  const spaced = after === "" || !/^[\s.,;:!?)\]]/.test(after) ? `${label} ` : label;
  const caret = before.length + spaced.length + (after.startsWith(" ") ? 1 : 0);
  return { text: before + spaced + after, caret };
}

/** The text inserted by one edit of `before` into `after`, or "" for a
 *  deletion or a replacement. */
export function insertedText(before: string, after: string): string {
  const grew = after.length - before.length;
  if (grew <= 0) return "";
  let at = 0;
  while (at < before.length && before[at] === after[at]) at++;
  return after.slice(at + grew) === before.slice(at) ? after.slice(at, at + grew) : "";
}
