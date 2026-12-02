import { useSyncExternalStore } from "react";
import { authFetch } from "./authFetch";
import type { UserDocument } from "../types/library";
import { readList, writeList } from "./listCache";

/**
 * The one copy of the user's document list. The app shell (counts, onboarding
 * gates, the sidebar tree) and the library page used to hold a copy each and
 * fetch it independently — three whole-library downloads on opening the
 * library, and two more for every change. They now read this store, and every
 * reason to re-read the list funnels through one request at a time.
 */

export interface DocumentsState {
  documents: UserDocument[];
  /** At least one fetch has succeeded. Onboarding gates read this: an
   *  unknown count must not be mistaken for an empty library. */
  loaded: boolean;
  /** At least one fetch has finished, successfully or not. */
  settled: boolean;
  error: string;
}

let state: DocumentsState = { documents: [], loaded: false, settled: false, error: "" };
const listeners = new Set<() => void>();

// Fingerprint of the list last fetched, as sent by the server alongside it.
// The change check compares against it, so a list we already hold is never
// downloaded again just to learn it has not moved.
let version: string | null = null;
// A change check waiting for the running fetch to finish (see
// refreshDocumentsIfChanged); later calls in the meantime share it.
let checkQueued: Promise<void> | null = null;

// Whose library this is, once the session says so: the key the copy kept
// between visits is filed and read under (lib/listCache).
let owner = "";
// Whether the network has answered since the last reset. A cached copy that
// is read back after that is older than what is on screen and is dropped.
let fetchedFromNetwork = false;

let inFlight: Promise<void> | null = null;
let queued: Promise<void> | null = null;
let debounceTimer: ReturnType<typeof setTimeout> | undefined;

// Papers that turned up in a re-read of the list, by when they did — an import
// finishing, a paper saved from the extension. The list washes their rows
// once so the eye finds them; the very first load is the library as it was,
// not news, and a re-read that brings in a crowd (an archive import) marks
// none of them rather than lighting up the whole screen.
const ARRIVAL_MS = 8000;
const MAX_ARRIVALS = 20;
const arrivals = new Map<string, number>();

function noteArrivals(prev: UserDocument[], next: UserDocument[]) {
  const known = new Set(prev.map((d) => d.id));
  const fresh = next.filter((d) => !known.has(d.id));
  if (fresh.length === 0 || fresh.length > MAX_ARRIVALS) return;
  const now = Date.now();
  for (const d of fresh) arrivals.set(d.id, now);
}

/** Whether this paper arrived in the list a moment ago (see noteArrivals). */
export function justArrived(id: string): boolean {
  const at = arrivals.get(id);
  if (at === undefined) return false;
  if (Date.now() - at < ARRIVAL_MS) return true;
  arrivals.delete(id);
  return false;
}

function setState(next: Partial<DocumentsState>) {
  state = { ...state, ...next };
  for (const l of listeners) l();
}

function load(): Promise<void> {
  return authFetch("/api/user/documents", { credentials: "include" })
    .then(async (res) => {
      if (!res.ok) throw new Error(`documents request failed (${res.status})`);
      const serverVersion = res.headers.get("X-Library-Version");
      const data = await res.json();
      version = serverVersion;
      const documents: UserDocument[] = Array.isArray(data) ? data : [];
      if (state.loaded) noteArrivals(state.documents, documents);
      fetchedFromNetwork = true;
      setState({ documents, loaded: true, settled: true, error: "" });
      writeList("documents", owner, documents);
    })
    .catch(() => {
      // Keep the last list rather than falling through to an empty one: for a
      // document store, "your library is empty" is the most alarming thing we
      // could say, and it is what a dropped request used to produce.
      setState({ settled: true, error: "Couldn't load your library." });
    });
}

/**
 * Show the copy of this account's library kept from the last visit, if there
 * is one and the network has not already answered. Call it alongside
 * refreshDocuments(), never instead: the fetch still runs and replaces it, and
 * papers that arrived since last time are marked as arrivals when it does.
 */
export function hydrateDocuments(email: string): Promise<void> {
  owner = email;
  return readList<UserDocument[]>("documents", email).then((cached) => {
    if (!cached || !Array.isArray(cached) || fetchedFromNetwork || owner !== email) return;
    setState({ documents: cached, loaded: true, settled: true, error: "" });
  });
}

/**
 * Re-read the list. Calls made while a fetch is running share one follow-up
 * fetch that starts when it finishes, so a burst of changes costs at most two
 * requests and the last caller still sees every change made before it asked.
 */
export function refreshDocuments(): Promise<void> {
  if (inFlight) {
    queued ??= inFlight.then(() => {
      queued = null;
      return refreshDocuments();
    });
    return queued;
  }
  inFlight = load().finally(() => {
    inFlight = null;
  });
  return inFlight;
}

/**
 * Re-read the list shortly, folding every call in the window into one fetch.
 * For signals that arrive in bursts — job events during an import — where
 * reacting to each one would re-download the library dozens of times.
 */
export function scheduleDocumentsRefresh(delayMs = 250): void {
  clearTimeout(debounceTimer);
  debounceTimer = setTimeout(() => {
    void refreshDocuments();
  }, delayMs);
}

/** Fetch the list if nothing has fetched it yet. */
export function ensureDocumentsLoaded(): void {
  if (!state.loaded && !inFlight) void refreshDocuments();
}

/**
 * Ask the server for the library's cheap fingerprint and re-read the list only
 * if it moved. An idle library then costs one indexed aggregate per check
 * instead of the whole list.
 */
export function refreshDocumentsIfChanged(): Promise<void> {
  // A fetch already running may have read the list before the change this
  // call was told about, so check again once it lands rather than share it.
  if (inFlight) {
    checkQueued ??= inFlight.then(() => {
      checkQueued = null;
      return refreshDocumentsIfChanged();
    });
    return checkQueued;
  }
  return authFetch("/api/user/documents/version", { credentials: "include" })
    .then((res) => (res.ok ? res.json() : null))
    .then((data) => {
      if (!data) return;
      const next = `${data.count}:${data.updated_at}`;
      if (state.loaded && version === next) return;
      return refreshDocuments();
    })
    .catch(() => {
      // The fingerprint is an optimisation; if it is unreachable, fall back to
      // the list so a dropped request cannot freeze the library.
      return refreshDocuments();
    });
}

/** Forget everything, for sign-out. */
export function resetDocuments(): void {
  clearTimeout(debounceTimer);
  version = null;
  owner = "";
  fetchedFromNetwork = false;
  arrivals.clear();
  setState({ documents: [], loaded: false, settled: false, error: "" });
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

function snapshot() {
  return state;
}

/** The current state, outside React. */
export const getDocumentsState = snapshot;

/** Resolves once the library list has loaded (from cache or the network). */
export function whenDocumentsLoaded(): Promise<void> {
  if (state.loaded) return Promise.resolve();
  return new Promise((resolve) => {
    const off = subscribe(() => {
      if (!state.loaded) return;
      off();
      resolve();
    });
  });
}

export function useDocuments(): DocumentsState {
  return useSyncExternalStore(subscribe, snapshot, snapshot);
}
