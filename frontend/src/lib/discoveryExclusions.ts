import { authFetch } from "./authFetch";
import { loadDiscoveryOverview, getDiscoveryOverview } from "./discoveryOverview";
import { forgetPicksOf } from "./picksCache";

/**
 * Collections the reader took out of discovery, stored on the account. Each
 * covers itself and everything nested in it, never what it is nested in (see
 * backend/db/discovery_excluded.go). The library's picks menu takes one out;
 * Settings lists them and puts them back; whichever did tells the rest.
 */

const URL = "/api/user/discovery-exclusions";
const CHANGED = "discovery-exclusions";

/** Whether `collection` is `root` or nested anywhere in it. */
export function isWithinCollection(collection: string, root: string): boolean {
  return collection === root || collection.startsWith(`${root}/`);
}

async function readList(r: Response): Promise<string[]> {
  if (!r.ok) throw new Error(String(r.status));
  const body = (await r.json()) as { collections?: string[] };
  return body.collections ?? [];
}

export async function loadDiscoveryExclusions(): Promise<string[]> {
  return readList(await authFetch(URL, { credentials: "include" }));
}

/** Takes a collection out of discovery or puts it back. Resolves to every
 *  collection that is out afterwards; rejects when it was not saved. */
export async function setDiscoveryExcluded(collection: string, excluded: boolean): Promise<string[]> {
  const list = await readList(await authFetch(URL, {
    method: "PUT",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ collection, excluded }),
  }));
  if (excluded) forgetPicksOf((name) => isWithinCollection(name, collection));
  // The phone's Discover front page keeps one copy for the whole visit.
  if (getDiscoveryOverview().data) void loadDiscoveryOverview();
  window.dispatchEvent(new CustomEvent<string[]>(CHANGED, { detail: list }));
  return list;
}

export function onDiscoveryExclusions(fn: (excluded: string[]) => void): () => void {
  const handler = (e: Event) => fn((e as CustomEvent<string[]>).detail);
  window.addEventListener(CHANGED, handler);
  return () => window.removeEventListener(CHANGED, handler);
}
