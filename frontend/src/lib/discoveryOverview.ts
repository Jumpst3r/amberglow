import { useSyncExternalStore } from "react";
import { authFetch } from "./authFetch";
import type { DiscoveryItem } from "./discovery";

// ── The phone's Discover front page, as one shared copy ───────────────
//
// GET /api/user/discovery-overview returns, for the collections the reader
// works in most, the first few papers of each feed and how many arrived since
// that feed was last opened. Three things read it: the front page ("All"),
// the chips (which collections have something new) and the tab bar's dot.
// They share this copy so opening the tab costs one request, and opening a
// collection's feed clears its "new" count everywhere at once.

export interface OverviewCollection {
  name: string;
  /** Papers in the collection's feed now. */
  total: number;
  /** Of those, arrived since the feed was last opened. */
  new_count: number;
  /** The feed's first papers, in its own order. */
  items: DiscoveryItem[];
}

export interface DiscoveryOverview {
  collections: OverviewCollection[];
  new_total: number;
  /** Collections with papers the overview did not read (a cap). */
  more: number;
}

export interface OverviewState {
  data: DiscoveryOverview | null;
  loading: boolean;
  error: string | null;
}

let state: OverviewState = { data: null, loading: false, error: null };
const listeners = new Set<() => void>();
let generation = 0;

function set(next: Partial<OverviewState>) {
  state = { ...state, ...next };
  listeners.forEach((l) => l());
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => { listeners.delete(l); };
}

/** The current copy, outside React (tests, event handlers). */
export function getDiscoveryOverview(): OverviewState {
  return state;
}

export function useDiscoveryOverview(): OverviewState {
  return useSyncExternalStore(subscribe, () => state, () => state);
}

export async function loadDiscoveryOverview(): Promise<void> {
  const gen = ++generation;
  set({ loading: true, error: null });
  try {
    const r = await authFetch("/api/user/discovery-overview", { credentials: "include" });
    if (!r.ok) throw new Error(`Discovery failed (${r.status})`);
    const data = (await r.json()) as DiscoveryOverview;
    if (gen !== generation) return;
    set({ data: { ...data, collections: data.collections ?? [] }, loading: false });
  } catch {
    if (gen !== generation) return;
    set({ loading: false, error: "Couldn't load your recommendations." });
  }
}

function withCollections(map: (c: OverviewCollection) => OverviewCollection) {
  if (!state.data) return;
  const collections = state.data.collections.map(map);
  set({
    data: {
      ...state.data,
      collections,
      new_total: collections.reduce((n, c) => n + c.new_count, 0),
    },
  });
}

/** A collection's feed was opened: nothing in it is new any more. */
export function noteCollectionOpened(name: string): void {
  withCollections((c) => (c.name !== name || c.new_count === 0
    ? c
    : { ...c, new_count: 0, items: c.items.map((it) => (it.is_new ? { ...it, is_new: false } : it)) }));
}

/** A paper was answered for (added or hidden) from the front page. */
export function dropOverviewPaper(collection: string, doi: string): void {
  const key = doi.toLowerCase();
  withCollections((c) => {
    if (c.name !== collection) return c;
    const gone = c.items.find((it) => it.doi.toLowerCase() === key);
    if (!gone) return c;
    return {
      ...c,
      total: Math.max(0, c.total - 1),
      new_count: gone.is_new ? Math.max(0, c.new_count - 1) : c.new_count,
      items: c.items.filter((it) => it !== gone),
    };
  });
}

/** Put back a paper dropped by mistake, where it was. */
export function restoreOverviewPaper(collection: string, item: DiscoveryItem, at: number): void {
  withCollections((c) => {
    if (c.name !== collection || c.items.some((it) => it.doi === item.doi)) return c;
    const items = [...c.items];
    items.splice(Math.min(at, items.length), 0, item);
    return { ...c, total: c.total + 1, new_count: item.is_new ? c.new_count + 1 : c.new_count, items };
  });
}

/** Forget everything, for a sign-out. */
export function resetDiscoveryOverview(): void {
  generation++;
  set({ data: null, loading: false, error: null });
}
