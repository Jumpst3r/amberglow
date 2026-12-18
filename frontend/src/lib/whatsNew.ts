import { useCallback, useEffect, useSyncExternalStore } from "react";
import { useLocation } from "react-router-dom";
import { hosted, type WhatsNew } from "../ext";

/**
 * The "What's new" entry a deployment can add (HostedApp.whatsNew), and the
 * dot beside it while this browser has not seen the newest entry.
 *
 * A browser that has never recorded anything takes the current entry as seen,
 * silently: nobody, new or long-standing, is told that everything is new. The
 * dot appears only once the deployment publishes an entry after that.
 */

export const WHATS_NEW_SEEN_KEY = "whats-new-seen";

/** Minimal view of the storage API, so the rules can be tested without a DOM. */
export interface SeenStore {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
}

function defaultStore(): SeenStore | null {
  if (typeof window === "undefined") return null;
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

/** The id this browser last saw, or null when it has none (or cannot say). */
export function readSeen(store: SeenStore | null = defaultStore()): string | null {
  if (!store) return null;
  try {
    return store.getItem(WHATS_NEW_SEEN_KEY);
  } catch {
    return null;
  }
}

/** Records `latest` as seen. False when storage refused it. */
export function writeSeen(latest: string, store: SeenStore | null = defaultStore()): boolean {
  if (!store) return false;
  try {
    store.setItem(WHATS_NEW_SEEN_KEY, latest);
    return true;
  } catch {
    return false;
  }
}

/**
 * Whether to show the dot, given the newest entry and what this browser saw.
 * Nothing recorded means nothing to announce (the first load records it);
 * the ids are opaque, so any other id than the newest is older.
 */
export function isUnread(latest: string | undefined, seen: string | null): boolean {
  if (!latest) return false;
  return seen !== null && seen !== latest;
}

/** Whether `href` is a page of the app rather than another site. */
export function isInternalHref(href: string): boolean {
  return href.startsWith("/") && !href.startsWith("//");
}

/** Whether the reader is on the page `href` points to. */
export function isOnWhatsNew(href: string, pathname: string): boolean {
  if (!isInternalHref(href)) return false;
  const path = href.replace(/[?#].*$/, "").replace(/(.)\/+$/, "$1");
  return pathname.replace(/(.)\/+$/, "$1") === path;
}

// One value shared by every place that shows the entry, so opening it from
// the menu clears the dot on the menu's trigger too.
let memorySeen: string | null = null;
const listeners = new Set<() => void>();

function notify() {
  for (const l of listeners) l();
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  const onStorage = (e: StorageEvent) => {
    if (e.key === null || e.key === WHATS_NEW_SEEN_KEY) listener();
  };
  window.addEventListener("storage", onStorage);
  return () => {
    listeners.delete(listener);
    window.removeEventListener("storage", onStorage);
  };
}

function snapshot(): string | null {
  return readSeen() ?? memorySeen;
}

/** Records `latest` as seen and clears the dot everywhere. */
export function markWhatsNewSeen(latest: string): void {
  if (snapshot() === latest) return;
  memorySeen = latest;
  writeSeen(latest);
  notify();
}

/** Forgets the in-memory fallback; for tests. */
export function resetWhatsNewForTests(): void {
  memorySeen = null;
  notify();
}

export interface WhatsNewEntry {
  href: string;
  label: string;
  /** A page of the app (opened in place) rather than another site. */
  internal: boolean;
  unread: boolean;
  /** Call when the reader opens the entry. */
  markSeen: () => void;
}

/**
 * The deployment's "What's new" entry for a signed-in reader, or null when
 * the deployment has none. Visiting its page counts as seeing it.
 */
export function useWhatsNew(config: WhatsNew | undefined = hosted.whatsNew): WhatsNewEntry | null {
  const seen = useSyncExternalStore(subscribe, snapshot, () => null);
  const { pathname } = useLocation();
  const latest = config?.latest;
  const href = config?.href;

  // First load in this browser: what is there now counts as seen.
  useEffect(() => {
    if (latest && snapshot() === null) markWhatsNewSeen(latest);
  }, [latest]);

  useEffect(() => {
    if (latest && href && isOnWhatsNew(href, pathname)) markWhatsNewSeen(latest);
  }, [latest, href, pathname]);

  const markSeen = useCallback(() => {
    if (latest) markWhatsNewSeen(latest);
  }, [latest]);

  if (!config || !href || !latest) return null;
  return {
    href,
    label: config.label || "What's new",
    internal: isInternalHref(href),
    unread: isUnread(latest, seen),
    markSeen,
  };
}
