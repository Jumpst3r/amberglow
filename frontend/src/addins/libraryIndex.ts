import type { SearchHit } from "./api";

/**
 * The library's bibliographic fields, searched in the pane itself so results
 * follow every keystroke with no round trip. Words match by prefix ("atten"
 * finds "Attention"), accents and case aside; every word typed must match.
 */

interface Entry {
  hit: SearchHit;
  /** Order in the library, newest first: the tie-break. */
  order: number;
  title: string[];
  authors: string[];
  other: string[];
}

export interface LibraryIndex {
  search(query: string, limit: number): SearchHit[];
  size: number;
}

/** Lower case, accents dropped, split into words. */
export function words(s: string | undefined): string[] {
  return (s ?? "")
    .normalize("NFD")
    .replace(/[̀-ͯ]/g, "")
    .toLowerCase()
    .split(/[^\p{L}\p{N}]+/u)
    .filter(Boolean);
}

/** How well one typed word matches a field's words: 0 for not at all. */
function score(token: string, field: string[]): number {
  let best = 0;
  for (const w of field) {
    if (w === token) return 3;
    if (w.startsWith(token)) best = 2;
  }
  return best;
}

export function buildIndex(hits: SearchHit[]): LibraryIndex {
  const entries: Entry[] = hits.map((hit, order) => ({
    hit,
    order,
    title: words(hit.description),
    authors: words(hit.authors),
    other: [...words(hit.venue), ...words(hit.pub_year), ...words(hit.doi)],
  }));

  return {
    size: entries.length,
    search(query, limit) {
      const tokens = words(query);
      if (tokens.length === 0) return [];
      const found: { e: Entry; s: number }[] = [];
      for (const e of entries) {
        let total = 0;
        let ok = true;
        for (const t of tokens) {
          // Titles weigh most, then authors, then venue, year and DOI.
          const s = Math.max(score(t, e.title) * 3, score(t, e.authors) * 2, score(t, e.other));
          if (s === 0) { ok = false; break; }
          total += s;
        }
        if (ok) found.push({ e, s: total });
      }
      found.sort((a, b) => b.s - a.s || a.e.order - b.e.order);
      return found.slice(0, limit).map((f) => f.e.hit);
    },
  };
}
