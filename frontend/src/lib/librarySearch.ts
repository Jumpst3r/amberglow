import { fuzzyScore, looseIncludes } from "./fuzzy";
import type { UserDocument } from "../types/library";

// ── What the library search box searches ──────────────────────
//
// One query runs against every field a paper carries, and the result records
// *where* it landed as well as how well. That "where" is what lets the list
// stay a list: a paper found by its abstract or by a note sits in the same
// table as one found by its title, wearing a small badge that says so, instead
// of being exiled to a separate results panel below the toolbar.

/** A field a query can land in. Ordered the way the badge reads them. */
export type MatchField =
  | "title"
  | "authors"
  | "venue"
  | "year"
  | "doi"
  | "file"
  | "tags"
  | "abstract"
  | "notes"
  | "highlights";

/** Short label for the badge on a row that matched somewhere other than its title. */
export const MATCH_FIELD_LABEL: Record<MatchField, string> = {
  title: "title",
  authors: "author",
  venue: "venue",
  year: "year",
  doi: "DOI",
  file: "filename",
  tags: "tag",
  abstract: "abstract",
  notes: "note",
  highlights: "highlight",
};

export interface DocMatch {
  /** Higher is a better match. Used to order results while a query is active. */
  score: number;
  /** Every field the query landed in, best first. */
  fields: MatchField[];
}

/** Field weights, so a title hit outranks an author hit at the same quality. */
const FIELD_WEIGHT: Record<MatchField, number> = {
  title: 1,
  authors: 0.6,
  venue: 0.45,
  doi: 0.45,
  year: 0.3,
  file: 0.3,
  tags: 0.5,
  abstract: 0.35,
  notes: 0.35,
  highlights: 0.35,
};

/** Score a server-side hit contributes when it is the only evidence we have. */
const SERVER_HIT_SCORE = 320;

/**
 * Match one document against a query.
 *
 * The title is matched fuzzily — a partial word, missing punctuation or a
 * single typo should still find the paper. Every other field is matched
 * loosely but literally: fuzz on an author list or a venue produces confident
 * nonsense, and those fields are how people confirm they found the right paper.
 *
 * Returns `null` when nothing matched.
 */
export function matchDocument(doc: UserDocument, query: string): DocMatch | null {
  const q = query.trim();
  if (!q) return null;

  const scored: { field: MatchField; score: number }[] = [];
  const add = (field: MatchField, score: number) => {
    if (score > 0) scored.push({ field, score: score * FIELD_WEIGHT[field] });
  };

  const title = doc.description || doc.file_name || "";
  add("title", fuzzyScore(q, title));
  if (doc.authors) add("authors", looseIncludes(q, doc.authors) ? 900 : 0);
  if (doc.venue) add("venue", looseIncludes(q, doc.venue) ? 900 : 0);
  if (doc.pub_year) add("year", looseIncludes(q, doc.pub_year) ? 900 : 0);
  if (doc.doi) add("doi", looseIncludes(q, doc.doi) ? 900 : 0);
  if (doc.file_name && doc.file_name !== title) add("file", looseIncludes(q, doc.file_name) ? 900 : 0);
  if (doc.tags?.length) add("tags", doc.tags.some((t) => looseIncludes(q, t.name)) ? 900 : 0);
  if (doc.abstract) add("abstract", looseIncludes(q, doc.abstract) ? 900 : 0);

  if (scored.length === 0) return null;
  scored.sort((a, b) => b.score - a.score);
  return { score: scored[0].score, fields: scored.map((s) => s.field) };
}

/** Where the server's full-text index says a hit landed, in our field names. */
const SERVER_SOURCE_FIELD: Record<string, MatchField> = {
  metadata: "title",
  notes: "notes",
  highlights: "highlights",
  tags: "tags",
  abstract: "abstract",
};

/**
 * Fold a server full-text hit into a client-side match.
 *
 * The server sees what the client cannot — note bodies, highlighted passages,
 * the full abstract — so its hits both admit new papers to the result set and
 * add fields to papers the client already matched. It never lowers a score: a
 * paper matched on its title stays a title match.
 */
export function mergeServerHit(
  existing: DocMatch | null,
  matchedIn: string[] | undefined,
): DocMatch | null {
  const fields: MatchField[] = [];
  for (const source of matchedIn ?? []) {
    const field = SERVER_SOURCE_FIELD[source];
    // "metadata" is the server's word for title-and-authors; the client already
    // decided that question with better information, so it is not re-asserted.
    if (field && field !== "title" && !fields.includes(field)) fields.push(field);
  }
  if (fields.length === 0) return existing;
  if (!existing) return { score: SERVER_HIT_SCORE, fields };
  return {
    score: existing.score,
    fields: [...existing.fields, ...fields.filter((f) => !existing.fields.includes(f))],
  };
}

/**
 * The fields to name on a row's badge.
 *
 * A paper found by its title needs no explanation — the reader can see the
 * query in the title. Only a paper found some other way gets a badge, and then
 * it names every place the query actually landed.
 */
export function nonTitleFields(match: DocMatch | undefined): MatchField[] {
  if (!match) return [];
  if (match.fields.includes("title")) return [];
  return match.fields;
}
