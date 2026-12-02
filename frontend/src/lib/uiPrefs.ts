/**
 * Appearance preferences that follow the account rather than the browser.
 *
 * Theme, answer typography, highlight defaults and library density were all
 * written straight to localStorage, so signing in on a second machine meant a
 * fresh start: light theme, 16px sans, yellow highlights, comfortable rows —
 * whatever the reader had chosen, gone.
 *
 * The shape stays exactly what it was. Each preference still lives under its
 * own localStorage key, still read by the same code, still available before the
 * first paint (`public/theme-init.js` depends on that). This module adds a
 * mirror: writes go through `writeSyncedPref`, which saves locally and then
 * pushes the whole set to the account; `pullSyncedPrefs` runs once at sign-in
 * and replays the account's values back into localStorage, telling whoever is
 * listening that a value changed underneath them.
 *
 * The server holds the blob opaquely, so adding a preference here is the whole
 * change — no migration, no endpoint edit.
 */

import { authFetch } from "./authFetch";

/**
 * The localStorage keys that belong to the account.
 *
 * Deliberately not "everything in localStorage": the sidebar's collapsed
 * sections, the detail pane's width and a dismissed hint are properties of one
 * window on one screen, and syncing them would move furniture around on a
 * machine the reader is not looking at.
 */
export const SYNCED_PREF_KEYS = [
  "theme",
  // Reader display settings follow the account too. In addition to surviving a
  // new browser, the preference's change notification keeps simultaneously
  // mounted PDF surfaces (library and conversation) in step.
  "pdf-reading-theme",
  "answer-reading-prefs",
  "hl-default-color",
  "hl-default-style",
  "lib-density",
] as const;

export type SyncedPrefKey = (typeof SYNCED_PREF_KEYS)[number];

export type SyncedPrefs = Partial<Record<SyncedPrefKey, string>>;

const ENDPOINT = "/api/user/preferences/ui";

/** How long to wait for the typing to stop before writing to the account. */
const PUSH_DEBOUNCE_MS = 700;

type Listener = (value: string | null) => void;

const listeners = new Map<SyncedPrefKey, Set<Listener>>();

/**
 * Watch one preference for changes that did not come from this component —
 * the account's value arriving at sign-in, or another control on the settings
 * page writing the same key.
 *
 * Returns an unsubscribe function, so it drops straight into an effect.
 */
export function onSyncedPref(key: SyncedPrefKey, fn: Listener): () => void {
  let set = listeners.get(key);
  if (!set) {
    set = new Set();
    listeners.set(key, set);
  }
  set.add(fn);
  return () => { set?.delete(fn); };
}

function emit(key: SyncedPrefKey, value: string | null): void {
  for (const fn of listeners.get(key) ?? []) fn(value);
}

export function readSyncedPref(key: SyncedPrefKey): string | null {
  if (typeof localStorage === "undefined") return null;
  try {
    return localStorage.getItem(key);
  } catch {
    // Private mode or blocked site data. The caller falls back to its default.
    return null;
  }
}

/** Everything currently set locally, ready to be sent to the account. */
export function collectSyncedPrefs(): SyncedPrefs {
  const out: SyncedPrefs = {};
  for (const key of SYNCED_PREF_KEYS) {
    const value = readSyncedPref(key);
    if (value !== null) out[key] = value;
  }
  return out;
}

// Sync is off until a signed-in session turns it on, so a logged-out visitor
// never PUTs to an endpoint that would 401, and the login page's theme toggle
// still works locally.
let syncEnabled = false;
let pushTimer: ReturnType<typeof setTimeout> | null = null;

/**
 * Save a preference locally and, for a signed-in reader, to their account.
 *
 * Local first and unconditionally: the control the reader just touched must
 * respond whether or not the network does.
 */
export function writeSyncedPref(key: SyncedPrefKey, value: string): void {
  // A write of the value already stored is not a change. Controls re-assert
  // their preference on mount, and without this the app would announce a
  // change and push to the account every time one of them rendered.
  const unchanged = readSyncedPref(key) === value;
  if (typeof localStorage !== "undefined") {
    try {
      localStorage.setItem(key, value);
    } catch {
      /* private mode / quota — the preference just won't outlive the tab */
    }
  }
  if (unchanged) return;
  emit(key, value);
  schedulePush();
}

function schedulePush(): void {
  if (!syncEnabled) return;
  if (pushTimer) clearTimeout(pushTimer);
  pushTimer = setTimeout(() => {
    pushTimer = null;
    void pushSyncedPrefs();
  }, PUSH_DEBOUNCE_MS);
}

/** Write the whole local set to the account. Failure is silent by design. */
export async function pushSyncedPrefs(): Promise<void> {
  if (!syncEnabled) return;
  try {
    await authFetch(ENDPOINT, {
      method: "PUT",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(collectSyncedPrefs()),
    });
  } catch {
    // An unsaved preference is a small loss and the local copy still holds;
    // the next change tries again.
  }
}

/** Write the account's values into localStorage and wake their readers. */
export function applySyncedPrefs(prefs: SyncedPrefs): void {
  for (const key of SYNCED_PREF_KEYS) {
    const incoming = prefs[key];
    if (typeof incoming !== "string") continue;
    if (readSyncedPref(key) === incoming) continue;
    if (typeof localStorage !== "undefined") {
      try {
        localStorage.setItem(key, incoming);
      } catch {
        /* ignore */
      }
    }
    emit(key, incoming);
  }
}

/**
 * Load this account's appearance preferences, once, at sign-in.
 *
 * The account wins over the browser when it has anything stored: that is what
 * makes a second machine feel like the first one. An account with nothing
 * stored yet is seeded from whatever this browser already had, so turning the
 * sync on never costs a reader the setup they arrived with.
 */
export async function pullSyncedPrefs(): Promise<void> {
  let remote: SyncedPrefs = {};
  try {
    const res = await authFetch(ENDPOINT, { credentials: "include" });
    if (res.ok) remote = sanitize((await res.json()) as unknown);
  } catch {
    // Offline or logged out: the local copies are still there to read.
  }
  applySyncedPrefs(remote);
  // Pushing is enabled only now, after the account's values have landed. A
  // control that asserts its default while this request is in flight would
  // otherwise race the response and overwrite the stored preference with the
  // one this browser happened to start with.
  syncEnabled = true;
  // An account with nothing stored yet is seeded from this browser, so turning
  // the sync on never costs a reader the setup they arrived with.
  if (Object.keys(remote).length === 0 && Object.keys(collectSyncedPrefs()).length > 0) {
    await pushSyncedPrefs();
  }
}

/** Stop syncing — on sign-out, so the next account does not inherit a push. */
export function stopSyncingPrefs(): void {
  syncEnabled = false;
  if (pushTimer) {
    clearTimeout(pushTimer);
    pushTimer = null;
  }
}

/**
 * Clear every synced preference, locally and on the account, and tell their
 * readers so the app returns to its defaults without a reload.
 */
export async function resetSyncedPrefs(): Promise<void> {
  for (const key of SYNCED_PREF_KEYS) {
    if (typeof localStorage !== "undefined") {
      try {
        localStorage.removeItem(key);
      } catch {
        /* ignore */
      }
    }
    emit(key, null);
  }
  await pushSyncedPrefs();
}

/**
 * Keep only the keys we know, and only string values.
 *
 * The blob is round-tripped through a column any older client could have
 * written, so it is treated as untrusted input: a number where a string is
 * expected must not reach `localStorage.setItem` and come back as "[object
 * Object]" on the next read.
 */
export function sanitize(raw: unknown): SyncedPrefs {
  if (raw === null || typeof raw !== "object") return {};
  const source = raw as Record<string, unknown>;
  const out: SyncedPrefs = {};
  for (const key of SYNCED_PREF_KEYS) {
    const value = source[key];
    if (typeof value === "string") out[key] = value;
  }
  return out;
}
