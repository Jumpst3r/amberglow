import { useSyncExternalStore } from "react";
import { authFetch } from "./authFetch";
import {
  EMPTY_WATCHLIST, watchItemVerdictCollections, type Watchlist, type WatchlistAuthor, type WatchlistItem, type WatchlistWatch,
} from "./watchlist";

// ── What the reader watches, as one shared copy ────────────────
//
// The watching page and the sidebar's panel beside it show the same watches,
// authors and papers, and the rail shows how many papers are unseen. They read
// one copy held here, so a watch paused on the page is paused in the panel
// without either asking the server a second time.

export interface WatchlistState {
  /** The list as the reader sees it: without the watches and follows they
   *  have just dropped and can still take back. */
  data: Watchlist;
  /** The list has been heard from at least once. */
  loaded: boolean;
  loading: boolean;
  error: string | null;
  /** Papers found since the reader was last on the page: the rail's count. */
  unseen: number;
  /** A write that failed after the fact (a dropped watch the server kept). */
  notice: string | null;
}

let state: WatchlistState = { data: EMPTY_WATCHLIST, loaded: false, loading: false, error: null, unseen: 0, notice: null };
/** The list as the server last gave it, before pending removals are taken out. */
let raw: Watchlist = EMPTY_WATCHLIST;
const listeners = new Set<() => void>();
let generation = 0;
/** While the page is open nothing counts as unseen: the reader is looking. */
let onPage = false;

function set(next: Partial<WatchlistState>) {
  state = { ...state, ...next };
  listeners.forEach((l) => l());
}

// ── Removals that can still be taken back ──────────────────────
//
// Dropping a watch or a follow hides it at once and tells the server only
// when the undo window closes (or the page is left). Undo then gives back the
// very same watch — its id, links to it, its matches — rather than a new one
// made from its words.

export const UNDO_MS = 9000;

interface PendingRemoval {
  timer: ReturnType<typeof setTimeout>;
  commit: () => Promise<void>;
}

const pending = new Map<string, PendingRemoval>();
const hiddenWatches = new Set<number>();
const hiddenAuthors = new Set<string>();

function visibleList(list: Watchlist): Watchlist {
  if (hiddenWatches.size === 0 && hiddenAuthors.size === 0) return list;
  const items: WatchlistItem[] = [];
  for (const it of list.items) {
    const sources = it.sources.filter((s) =>
      !(s.kind === "topic" && s.watch_id != null && hiddenWatches.has(s.watch_id))
      && !(s.kind === "author" && s.author_id != null && hiddenAuthors.has(s.author_id)));
    if (sources.length) items.push(sources.length === it.sources.length ? it : { ...it, sources });
  }
  return {
    ...list,
    watches: list.watches.filter((w) => !hiddenWatches.has(w.id)),
    authors: list.authors.filter((a) => !hiddenAuthors.has(a.author_id)),
    items,
  };
}

/** Publish a new server list (or the same one with a different set hidden). */
function setRaw(next: Watchlist, extra: Partial<WatchlistState> = {}) {
  raw = next;
  set({ data: visibleList(raw), ...extra });
}

function stageRemoval(key: string, hide: () => void, unhide: () => void, commit: () => Promise<void>) {
  hide();
  setRaw(raw, { notice: null });
  const run = async () => {
    pending.delete(key);
    try {
      await commit();
    } catch (e) {
      unhide();
      setRaw(raw, { notice: e instanceof Error ? e.message : "Something went wrong." });
      return;
    }
    // Read the list before un-hiding, so the dropped row does not flash back.
    await loadWatchlist();
    unhide();
    setRaw(raw);
  };
  pending.set(key, { timer: setTimeout(() => void run(), UNDO_MS), commit: run });
}

/** Stop watching a topic, after the undo window. */
export function removeWatchLater(w: WatchlistWatch): string {
  const key = `topic:${w.id}`;
  stageRemoval(key, () => hiddenWatches.add(w.id), () => hiddenWatches.delete(w.id), () => removeWatch(w.id, false));
  return key;
}

/** Stop following an author, after the undo window. */
export function unfollowAuthorLater(a: WatchlistAuthor): string {
  const key = `author:${a.author_id}`;
  stageRemoval(key, () => hiddenAuthors.add(a.author_id), () => hiddenAuthors.delete(a.author_id), () => unfollowAuthor(a.author_id, false));
  return key;
}

/** Take a staged removal back; nothing has reached the server. */
export function undoRemoval(key: string): void {
  const p = pending.get(key);
  if (!p) return;
  clearTimeout(p.timer);
  pending.delete(key);
  if (key.startsWith("topic:")) hiddenWatches.delete(Number(key.slice(6)));
  else hiddenAuthors.delete(key.slice(7));
  setRaw(raw);
}

/** Send every staged removal now: the reader is leaving. */
export function flushRemovals(): void {
  for (const [key, p] of [...pending]) {
    clearTimeout(p.timer);
    pending.delete(key);
    void p.commit();
  }
}

if (typeof window !== "undefined") window.addEventListener("pagehide", flushRemovals);

const subscribe = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l); }; };
const snapshot = () => state;

/** The current state, outside React (tests, event handlers). */
export const getWatchlistState = (): WatchlistState => state;

export function useWatchlistState(): WatchlistState {
  return useSyncExternalStore(subscribe, snapshot, snapshot);
}

async function errorOf(r: Response, fallback: string): Promise<Error> {
  const body = (await r.json().catch(() => ({}))) as { error?: string };
  return new Error(body.error || fallback);
}

function normalise(raw: Partial<Watchlist>): Watchlist {
  return {
    ...EMPTY_WATCHLIST,
    ...raw,
    watches: raw.watches ?? [],
    authors: raw.authors ?? [],
    items: (raw.items ?? []).map((it) => ({ ...it, sources: it.sources ?? [] })),
  };
}

/** Reads the list. Quiet reloads keep what is on screen until the answer lands. */
export async function loadWatchlist(): Promise<void> {
  const gen = ++generation;
  set({ loading: true });
  try {
    const r = await authFetch("/api/user/watchlist", { credentials: "include" });
    if (!r.ok) throw new Error(String(r.status));
    const data = normalise((await r.json()) as Partial<Watchlist>);
    if (gen !== generation) return;
    setRaw(data, { loaded: true, loading: false, error: null, unseen: onPage ? 0 : data.unseen });
  } catch {
    if (gen !== generation) return;
    set({ loading: false, error: "Couldn't load what you watch." });
  }
}

/** The rail's count alone: one small request, made without opening the page.
 *  Callers that ask while a read is in flight share it: the sidebar and the
 *  phone tab bar are both mounted and each asks on mount. */
let unseenInFlight: Promise<void> | null = null;
export function refreshWatchlistUnseen(): Promise<void> {
  if (onPage) return Promise.resolve();
  if (unseenInFlight) return unseenInFlight;
  unseenInFlight = (async () => {
    try {
      const r = await authFetch("/api/user/watchlist/unseen", { credentials: "include" });
      if (!r.ok) return;
      const body = (await r.json()) as { unseen?: number };
      if (!onPage) set({ unseen: body.unseen ?? 0 });
    } catch { /* the count is a convenience */ }
  })().finally(() => { unseenInFlight = null; });
  return unseenInFlight;
}

async function recordVisit(keepalive = false): Promise<void> {
  try {
    await authFetch("/api/user/watchlist/visit", { method: "POST", credentials: "include", keepalive });
  } catch { /* the next visit records itself */ }
}

/**
 * The page opened: record the visit first, so the list that follows is marked
 * "new" against the visit before this one, then read it.
 */
export async function enterWatchlistPage(): Promise<void> {
  onPage = true;
  set({ unseen: 0 });
  await recordVisit();
  await loadWatchlist();
}

/** The page closed: what turned up while it was open has been seen. */
export function leaveWatchlistPage(): void {
  onPage = false;
  flushRemovals();
  void recordVisit(true);
}

/** Forget everything, for a sign-out. */
export function resetWatchlist(): void {
  generation++;
  onPage = false;
  for (const p of pending.values()) clearTimeout(p.timer);
  pending.clear();
  hiddenWatches.clear();
  hiddenAuthors.clear();
  setRaw(EMPTY_WATCHLIST, { loaded: false, loading: false, error: null, unseen: 0, notice: null });
}

// A follow or a watch can also change elsewhere (the author page, the
// library's search): those surfaces say so, and an open copy re-reads.
export const WATCHLIST_CHANGED = "watchlist:changed";
export function announceWatchlistChange(): void {
  window.dispatchEvent(new Event(WATCHLIST_CHANGED));
}
if (typeof window !== "undefined") {
  window.addEventListener(WATCHLIST_CHANGED, () => { if (state.loaded) void loadWatchlist(); });
}

// ── Writes ─────────────────────────────────────────────────────
// Each one re-reads the list afterwards: counts, "new" marks and the merged
// papers all move when a watch or a follow does.

async function write(path: string, init: RequestInit, fallback: string, reload = true): Promise<void> {
  const r = await authFetch(path, {
    credentials: "include",
    // A removal sent as the page closes still has to arrive.
    keepalive: init.method === "DELETE",
    ...init,
    headers: init.body ? { "Content-Type": "application/json" } : undefined,
  });
  if (!r.ok) throw await errorOf(r, fallback);
  if (reload) await loadWatchlist();
}

export const createWatch = (collection: string, query: string) =>
  write("/api/user/discovery-watches", { method: "POST", body: JSON.stringify({ collection, query }) }, "Couldn't watch that topic.");

export const updateWatch = (id: number, patch: { query?: string; collection?: string; paused?: boolean }) =>
  write(`/api/user/discovery-watches/${id}`, { method: "PATCH", body: JSON.stringify(patch) }, "Couldn't update that watch.");

export const removeWatch = (id: number, reload = true) =>
  write(`/api/user/discovery-watches/${id}`, { method: "DELETE" }, "Couldn't stop watching that topic.", reload);

export const followAuthor = (a: { author_id: string; name: string; affiliation?: string }) =>
  write("/api/user/discovery-authors", { method: "POST", body: JSON.stringify(a) }, "Couldn't follow this author.");

export const unfollowAuthor = (authorId: string, reload = true) =>
  write(`/api/user/discovery-authors/${encodeURIComponent(authorId)}`, { method: "DELETE" }, "Couldn't unfollow this author.", reload);

/** Clear the line a failed write left on the page. */
export const clearWatchlistNotice = () => set({ notice: null });

// ── Verdicts on a paper ────────────────────────────────────────
// The same record a collection's feed keeps ("hidden", "saved"), written for
// the collections the paper was found for, so it leaves this page and those
// feeds together and the feed's own undo list knows about it.

async function postVerdict(item: WatchlistItem, verdict: "hidden" | "saved"): Promise<void> {
  const results = await Promise.all(watchItemVerdictCollections(item).map((collection) =>
    authFetch("/api/user/discovery-feedback", {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ collection, doi: item.doi, state: verdict, title: item.title }),
    })));
  if (results.some((r) => !r.ok)) throw new Error("Couldn't record that.");
}

function withoutItem(doi: string): { item: WatchlistItem; at: number } | null {
  const at = raw.items.findIndex((it) => it.doi === doi);
  if (at < 0) return null;
  const item = raw.items[at];
  setRaw({ ...raw, items: raw.items.filter((it) => it.doi !== doi) });
  return { item, at };
}

/** Take a paper off the page. Optimistic; put back if the server refuses. */
export async function dismissWatchItem(item: WatchlistItem): Promise<void> {
  const removed = withoutItem(item.doi);
  try {
    await postVerdict(item, "hidden");
  } catch (e) {
    if (removed) restore(removed.item, removed.at);
    throw e;
  }
}

function restore(item: WatchlistItem, at: number) {
  if (raw.items.some((it) => it.doi === item.doi)) return;
  const items = [...raw.items];
  items.splice(Math.min(at, items.length), 0, item);
  setRaw({ ...raw, items });
}

/**
 * Undo a dismissal. Put back at once; if the server keeps the verdict, the
 * paper goes again and the caller hears why, as a dismissal that fails does.
 */
export async function restoreWatchItem(item: WatchlistItem, at: number): Promise<void> {
  restore(item, at);
  const results = await Promise.all(watchItemVerdictCollections(item).map((collection) =>
    authFetch(`/api/user/discovery-feedback?collection=${encodeURIComponent(collection)}&doi=${encodeURIComponent(item.doi)}`, {
      method: "DELETE",
      credentials: "include",
    }).catch(() => null)));
  if (results.some((r) => !r || !r.ok)) {
    withoutItem(item.doi);
    throw new Error("Couldn't bring that paper back. Try again in a moment.");
  }
  await loadWatchlist();
}

/** A paper was sent to the library: it stays on the page, marked, until the
 *  next read, and the feeds stop recommending it. */
export function noteWatchItemSaved(item: WatchlistItem): void {
  void postVerdict(item, "saved").catch(() => undefined);
}

// ── Requests from elsewhere ────────────────────────────────────
// The sidebar's menus ask for things the page owns: a dialog, or a removal
// with its undo. A request made while the page is not open waits for it, so
// the sidebar can navigate there and ask in the same breath.

export type WatchAction =
  | { kind: "add-topic"; collection?: string | null }
  | { kind: "follow-author" }
  | { kind: "edit-topic"; watch: WatchlistWatch }
  | { kind: "remove-topic"; watch: WatchlistWatch }
  | { kind: "unfollow-author"; author: WatchlistAuthor };

const actionListeners = new Set<(a: WatchAction) => void>();
let waitingAction: WatchAction | null = null;

export function requestWatchAction(a: WatchAction): void {
  if (actionListeners.size === 0) { waitingAction = a; return; }
  actionListeners.forEach((l) => l(a));
}

/** The page's ear: takes any request that was waiting for it, then the rest. */
export function onWatchAction(l: (a: WatchAction) => void): () => void {
  actionListeners.add(l);
  if (waitingAction) { const a = waitingAction; waitingAction = null; l(a); }
  return () => { actionListeners.delete(l); };
}

/** Pause a watch, or set a paused one going again. */
export const setWatchPaused = (id: number, paused: boolean) => updateWatch(id, { paused });
