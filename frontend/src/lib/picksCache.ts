/**
 * The last picks each shelf showed, so the library's strip is there at once
 * when the reader comes back to it (another tab of the library, another
 * shelf and back, a new visit) rather than holding placeholders while the
 * picks are fetched again. Kept in memory for this tab and in IndexedDB
 * between visits, under the account (lib/listCache), which signing out
 * clears. The network copy is still fetched every time and replaces this.
 */
import type { LibraryPick } from "./libraryPicks";
import { documentsOwner } from "./documentsStore";
import { readList, writeList } from "./listCache";

export interface CachedPicks {
  enabled: boolean;
  items: LibraryPick[];
}

/** How many shelves are remembered; the one fetched longest ago goes first. */
const MAX_SHELVES = 24;

const memory = new Map<string, CachedPicks>();
let hydrated: { owner: string; done: Promise<void> } | null = null;

export function cachedPicks(scopeKey: string): CachedPicks | undefined {
  return memory.get(scopeKey);
}

export function rememberPicks(scopeKey: string, picks: CachedPicks): void {
  memory.delete(scopeKey);
  memory.set(scopeKey, picks);
  while (memory.size > MAX_SHELVES) memory.delete(memory.keys().next().value as string);
  const owner = documentsOwner();
  if (owner) writeList("library-picks", owner, [...memory]);
}

/** Drops what was remembered for the collections `gone` names: their shelves,
 *  and their picks on "All papers". */
export function forgetPicksOf(gone: (collection: string) => boolean): void {
  for (const [key, picks] of [...memory]) {
    if (key.startsWith("=") && gone(key.slice(1))) memory.set(key, { ...picks, items: [] });
    else memory.set(key, { ...picks, items: picks.items.filter((p) => !gone(p.collection)) });
  }
  const owner = documentsOwner();
  if (owner) writeList("library-picks", owner, [...memory]);
}

/** Reads the copy kept between visits into memory, once per account. Shelves
 *  already fetched in this tab keep what the network said. */
export function hydratePicks(): Promise<void> {
  const owner = documentsOwner();
  if (!owner) return Promise.resolve();
  if (hydrated?.owner === owner) return hydrated.done;
  const done = readList<Array<[string, CachedPicks]>>("library-picks", owner).then((rows) => {
    if (!Array.isArray(rows)) return;
    for (const row of rows) {
      if (!Array.isArray(row) || typeof row[0] !== "string" || !row[1] || !Array.isArray(row[1].items)) continue;
      if (!memory.has(row[0])) memory.set(row[0], { enabled: !!row[1].enabled, items: row[1].items });
    }
  }).catch(() => undefined);
  hydrated = { owner, done };
  return done;
}

/** Tests only. */
export function resetPicksCacheForTest(): void {
  memory.clear();
  hydrated = null;
}
