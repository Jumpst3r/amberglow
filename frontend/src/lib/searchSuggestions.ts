import type { Tag } from "../types/library";
import { collectionLabel } from "./collectionTree";
import { flattenSharedCollections, sharedCollectionPath, type SharedCollection } from "./sharing";

/** A filter the library search offers in place of the words typed: the reader
 *  typed a collection's or a tag's name, and probably wants that shelf rather
 *  than every paper that mentions it. */
export interface FilterSuggestion {
  kind: "collection" | "tag";
  /** What the filter is set to: a collection scope (a path, or
   *  `shared:<id>`) or a tag id. */
  value: string;
  /** The name as the reader knows it. A nested collection gives its path, so
   *  two "Drafts" can be told apart. */
  label: string;
  color?: string;
}

interface Sources {
  collections: string[];
  sharedCollections?: SharedCollection[];
  tags: Tag[];
  /** The collection scope already applied, which is not offered again. */
  activeCollection?: string;
  /** The tags already applied, which are not offered again. */
  activeTags?: string[];
  collectionColor?: (path: string) => string | undefined;
}

/** How many suggestions the menu shows at most. */
export const MAX_SUGGESTIONS = 6;

/** How well `name` answers `needle`: an exact name first, then a name that
 *  starts with it, then one with a word that does, then one that merely
 *  contains it. -1 is no match. */
function rank(name: string, needle: string): number {
  const n = name.toLowerCase();
  if (n === needle) return 0;
  if (n.startsWith(needle)) return 1;
  if (n.split(/[\s\-_/.]+/).some((w) => w.startsWith(needle))) return 2;
  if (n.includes(needle)) return 3;
  return -1;
}

/** The collections and tags whose name matches what is in the search field.
 *
 *  Matching is on a collection's own name rather than its path, as the reader
 *  types the name they remember: "the" should not offer everything filed
 *  under "Thesis". One letter offers nothing unless it is a whole name, or the
 *  menu would open on the first keystroke of every search. */
export function filterSuggestions(query: string, src: Sources, limit = MAX_SUGGESTIONS): FilterSuggestion[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return [];
  const minRank = needle.length < 2 ? 0 : 3;
  const activeTags = new Set(src.activeTags ?? []);

  const scored: Array<{ s: FilterSuggestion; r: number; order: number }> = [];
  const add = (s: FilterSuggestion, name: string) => {
    const r = rank(name, needle);
    if (r < 0 || r > minRank) return;
    scored.push({ s, r, order: scored.length });
  };

  for (const path of src.collections) {
    if (path === src.activeCollection) continue;
    add({ kind: "collection", value: path, label: path, color: src.collectionColor?.(path) }, collectionLabel(path));
  }
  // Shared collections are addressed by id; a nested one is labelled with
  // its path inside the share.
  const sharedRoots = src.sharedCollections ?? [];
  for (const { shared: c } of flattenSharedCollections(sharedRoots)) {
    const value = `shared:${c.id}`;
    if (value === src.activeCollection) continue;
    add({ kind: "collection", value, label: sharedCollectionPath(sharedRoots, c.id) ?? c.name }, c.name);
  }
  for (const tag of src.tags) {
    if (activeTags.has(tag.id)) continue;
    add({ kind: "tag", value: tag.id, label: tag.name, color: tag.color }, tag.name);
  }

  // Best match first; on a tie, collections before tags and then the order
  // the library keeps them in.
  scored.sort((a, b) => a.r - b.r
    || (a.s.kind === b.s.kind ? 0 : a.s.kind === "collection" ? -1 : 1)
    || a.order - b.order);
  return scored.slice(0, limit).map(({ s }) => s);
}
