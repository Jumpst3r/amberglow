import { authFetch } from "./authFetch";
import type { ConversationData } from "../types/conversation";

/**
 * Saved conversations fetched ahead of a click. Hovering a chat in the sidebar
 * starts the request, so by the time the click lands the page usually renders
 * at once instead of showing its skeleton. Entries are short-lived: a saved
 * conversation only changes when renamed, and a stale title for a few seconds
 * is harmless.
 */
const TTL_MS = 30_000;
const MAX_ENTRIES = 20;

interface Entry { at: number; promise: Promise<ConversationData | null> }
const cache = new Map<string, Entry>();

/** A server that is down or busy has not said the conversation is missing. */
export function isTemporaryFailure(status: number): boolean {
  return status >= 500 || status === 429;
}

/** Null when there is no such conversation; rejects when it could not be read. */
function load(id: string): Promise<ConversationData | null> {
  return authFetch(`/api/conversation/${encodeURIComponent(id)}`, { credentials: "include" })
    .then((res) => {
      if (res.ok) return res.json() as Promise<ConversationData>;
      if (isTemporaryFailure(res.status)) throw new Error(`conversation: ${res.status}`);
      return null;
    });
}

/** Start fetching a conversation, if it is not already fresh in the cache. */
export function prefetchConversation(id: string): void {
  const hit = cache.get(id);
  if (hit && Date.now() - hit.at < TTL_MS) return;
  const promise = load(id);
  cache.set(id, { at: Date.now(), promise });
  // A miss (null) is not worth remembering: the next attempt should ask again.
  promise.then((d) => { if (!d) cache.delete(id); }, () => { cache.delete(id); });
  if (cache.size > MAX_ENTRIES) {
    const oldest = cache.keys().next().value;
    if (oldest !== undefined) cache.delete(oldest);
  }
}

/** The conversation, from the cache when it is fresh, else from the server. */
export function getConversation(id: string): Promise<ConversationData | null> {
  const hit = cache.get(id);
  if (hit && Date.now() - hit.at < TTL_MS) return hit.promise;
  return load(id);
}

export function forgetConversation(id: string): void {
  cache.delete(id);
}

// Settings can delete conversations the chat list is showing (auto-delete);
// the app re-reads the list when it does.

const DELETED_EVENT = "conversations-deleted";

export function announceConversationsDeleted(): void {
  cache.clear();
  window.dispatchEvent(new Event(DELETED_EVENT));
}

export function onConversationsDeleted(fn: () => void): () => void {
  window.addEventListener(DELETED_EVENT, fn);
  return () => window.removeEventListener(DELETED_EVENT, fn);
}
