import { useSyncExternalStore } from "react";

/**
 * Questions still being answered. A streamed answer keeps running on the
 * server when the reader leaves its page, and is saved when it finishes; this
 * store is how the sidebar shows it in the meantime, and how the app knows to
 * refresh the chat list until it lands.
 */
export interface PendingChat {
  /** Client-side key, stable from the moment the question is sent. */
  key: string;
  /** Server id, once the stream has announced it. */
  id?: string;
  query: string;
  startedAt: number;
  /** The page showing it was left before the answer finished. */
  detached?: boolean;
}

// Past this an entry is dropped whatever happened to it: the server gives up
// on a pipeline after ten minutes.
const MAX_AGE_MS = 11 * 60_000;

let chats: PendingChat[] = [];
const listeners = new Set<() => void>();
let seq = 0;

function set(next: PendingChat[]) {
  chats = next;
  listeners.forEach((l) => l());
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

function snapshot() {
  return chats;
}

export function addPendingChat(query: string): string {
  const key = `pending-${Date.now()}-${++seq}`;
  const now = Date.now();
  set([{ key, query, startedAt: now }, ...chats.filter((c) => now - c.startedAt < MAX_AGE_MS)]);
  return key;
}

export function setPendingChatId(key: string, id: string) {
  if (!chats.some((c) => c.key === key && c.id !== id)) return;
  set(chats.map((c) => (c.key === key ? { ...c, id } : c)));
}

/** The reader left the answer's page; it is still being written server-side. */
export function detachPendingChat(key: string) {
  if (!chats.some((c) => c.key === key && !c.detached)) return;
  set(chats.map((c) => (c.key === key ? { ...c, detached: true } : c)));
}

export function removePendingChat(key: string) {
  if (!chats.some((c) => c.key === key)) return;
  set(chats.filter((c) => c.key !== key));
}

/** Drop every entry whose answer is now in the saved chat list. */
export function settlePendingChats(savedIds: Iterable<string>) {
  const saved = new Set(savedIds);
  const now = Date.now();
  const next = chats.filter((c) => !(c.id && saved.has(c.id)) && now - c.startedAt < MAX_AGE_MS);
  if (next.length !== chats.length) set(next);
}

export function findPendingChat(id: string): PendingChat | undefined {
  return chats.find((c) => c.id === id);
}

export function usePendingChats(): PendingChat[] {
  return useSyncExternalStore(subscribe, snapshot, snapshot);
}
