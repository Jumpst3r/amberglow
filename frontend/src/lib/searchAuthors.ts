import { splitAuthors } from "./authors";
import { normalizeText } from "./fuzzy";

// ── Authors in a library search ────────────────────────────────
//
// The library search lists, under the papers, the people whose names match
// the query: taken from the bylines already in the library, so the section is
// instant and needs no round trip. Who each name is — profile, ORCID,
// affiliation — is looked up afterwards (see useAuthorIdentities).

/** Enough of a paper to read its byline from. */
export interface BylineSource {
  id: string;
  authors?: string | null;
  doi?: string | null;
  pub_year?: string | null;
  created_at?: string | null;
}

export interface AuthorMatch {
  /** The name as most often printed in the library. */
  name: string;
  /** Normalised name: the grouping key. */
  key: string;
  /** Papers in the library listing this name, newest first. */
  docIds: string[];
  /** The newest of those papers that has a DOI: the one the name is resolved
   *  against, since its affiliation is the most current. */
  doi?: string;
  /** Range of publication years in the library, when known. */
  firstYear?: number;
  lastYear?: number;
}

/** Each query word must begin some word of the name: "ka he" finds
 *  "Kaiming He", "karp" finds "Andrej Karpathy", "ming" finds neither. */
export function nameMatchesQuery(name: string, query: string): boolean {
  const q = normalizeText(query).split(" ").filter(Boolean);
  if (q.length === 0) return false;
  const words = normalizeText(name).split(" ").filter(Boolean);
  // A word may also run on into the next, so a hyphenated family name
  // ("Ben-Efraim", which normalizeText splits) is reachable typed whole.
  return q.every((qw) => words.some((w, i) => w.startsWith(qw) || words.slice(i).join("").startsWith(qw)));
}

const yearOf = (v?: string | null): number | undefined => {
  const n = v ? parseInt(v, 10) : NaN;
  return Number.isFinite(n) && n > 0 ? n : undefined;
};

/**
 * The authors in `docs` whose names match `query`, most papers first.
 *
 * The same person spelled two ways ("K. He", "Kaiming He") stays two rows:
 * merging on initials would just as readily merge two different people.
 */
export function matchAuthors(docs: readonly BylineSource[], query: string, limit = 50): AuthorMatch[] {
  if (!normalizeText(query)) return [];
  const groups = new Map<string, { spellings: Map<string, number>; docs: BylineSource[] }>();
  for (const doc of docs) {
    if (!doc.authors) continue;
    const seen = new Set<string>();
    for (const raw of splitAuthors(doc.authors)) {
      if (!nameMatchesQuery(raw, query)) continue;
      const key = normalizeText(raw);
      if (!key || seen.has(key)) continue;
      seen.add(key);
      let g = groups.get(key);
      if (!g) { g = { spellings: new Map(), docs: [] }; groups.set(key, g); }
      g.spellings.set(raw, (g.spellings.get(raw) ?? 0) + 1);
      g.docs.push(doc);
    }
  }

  const newest = (a: BylineSource, b: BylineSource) =>
    (yearOf(b.pub_year) ?? 0) - (yearOf(a.pub_year) ?? 0) ||
    (b.created_at ?? "").localeCompare(a.created_at ?? "");

  const out: AuthorMatch[] = [];
  for (const [key, g] of groups) {
    const docsSorted = [...g.docs].sort(newest);
    const name = [...g.spellings.entries()].sort((a, b) => b[1] - a[1] || b[0].length - a[0].length)[0][0];
    const years = docsSorted.map((d) => yearOf(d.pub_year)).filter((y): y is number => y !== undefined);
    out.push({
      name,
      key,
      docIds: docsSorted.map((d) => d.id),
      doi: docsSorted.find((d) => d.doi && d.doi.trim())?.doi?.trim() || undefined,
      firstYear: years.length ? Math.min(...years) : undefined,
      lastYear: years.length ? Math.max(...years) : undefined,
    });
  }
  out.sort((a, b) => b.docIds.length - a.docIds.length || a.name.localeCompare(b.name));
  return out.slice(0, limit);
}

/** A search snippet's [[hl]]…[[/hl]] markers, split into plain and marked
 *  runs. The text itself is never parsed as markup. */
export function snippetRuns(snippet: string): { text: string; mark: boolean }[] {
  const runs: { text: string; mark: boolean }[] = [];
  const re = /\[\[hl\]\]([\s\S]*?)\[\[\/hl\]\]/g;
  let last = 0;
  for (let m = re.exec(snippet); m; m = re.exec(snippet)) {
    if (m.index > last) runs.push({ text: snippet.slice(last, m.index), mark: false });
    if (m[1]) runs.push({ text: m[1], mark: true });
    last = m.index + m[0].length;
  }
  if (last < snippet.length) runs.push({ text: snippet.slice(last), mark: false });
  return runs;
}
